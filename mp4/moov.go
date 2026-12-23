package mp4

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// maxTime bounds every time and duration taken from a file, so that sums of
// them cannot overflow.
const maxTime = 1 << 60

// track is what the reader keeps about a track beside its description.
type track struct {
	id        int
	timescale uint32
	table     sampleTable
	elst      editTable
	segments  []segment
	tolerance int64 // half a movie tick, in media ticks
	frame     int   // frames one audio packet decodes to, 0 if it varies
	opus      bool
	trimmed   bool // the file says where the audio ends
	sbrRate   int  // AAC core rate when the configuration declares SBR, else 0

	// Fragment defaults from trex.
	defDuration, defSize, defFlags uint32
}

type editTable struct {
	data []byte
	wide bool // version 1
}

func (e editTable) stride() int {
	if e.wide {
		return 20
	}
	return 12
}

func (e editTable) count() int { return len(e.data) / e.stride() }

func (e editTable) at(i int) Edit {
	p := e.data[i*e.stride():]
	if e.wide {
		return Edit{be.Uint64(p), int64(be.Uint64(p[8:])), int32(be.Uint32(p[16:]))}
	}
	d := uint64(be.Uint32(p))
	if d == math.MaxUint32 {
		d = math.MaxUint64
	}
	return Edit{d, int64(int32(be.Uint32(p[4:]))), int32(be.Uint32(p[8:]))}
}

// scale converts v ticks of one timescale into another, rounding to nearest
// and saturating at maxTime. Both timescales are positive.
func scale(v uint64, from, to uint32) int64 {
	q, rem := v/uint64(from), v%uint64(from)
	if q >= maxTime/uint64(to) {
		return maxTime
	}
	return min(int64(q*uint64(to)+(rem*uint64(to)+uint64(from)/2)/uint64(from)), maxTime)
}

func (r *Reader) parseMoov(moov []byte, at int64) error {
	if child(moov, "cmov") != nil {
		return &container.Error{Offset: at, Detail: "mp4: compressed moov box", Err: errors.ErrUnsupported}
	}
	rotate := matrix{1, 0, 0, 1}
	if p := child(moov, "mvhd"); len(p) >= 20 {
		m := 36
		if p[0] == 1 && len(p) >= 32 {
			r.movieTimescale = be.Uint32(p[20:])
			m = 48
		} else if p[0] == 0 {
			r.movieTimescale = be.Uint32(p[12:])
		}
		if len(p) >= m+36 {
			rotate = readMatrix(p[m:])
		}
	}
	gapless := parseITunSMPB(moov)
	mvex := child(moov, "mvex")
	r.fragmented = mvex != nil
	traks := 0
	for b := (boxes{data: moov}); ; {
		typ, p, off, ok := b.next()
		if !ok {
			break
		}
		if typ != "trak" {
			continue
		}
		if traks++; traks > r.limits.MaxTracks {
			return limitError(at+int64(off), "more tracks than MaxTracks")
		}
		r.parseTrak(p, rotate, gapless)
	}
	if traks > 0 && len(r.tracks) == 0 {
		return formatError(at, "no usable track")
	}
	if mvex != nil {
		r.parseMvex(mvex)
	}
	return nil
}

func (r *Reader) parseMvex(mvex []byte) {
	if p := child(mvex, "mehd"); len(p) >= 8 && r.movieTimescale > 0 {
		d := uint64(be.Uint32(p[4:]))
		if p[0] == 1 && len(p) >= 12 {
			d = be.Uint64(p[4:])
		}
		if ms := scale(d, r.movieTimescale, 1000); ms < int64(math.MaxInt64/2/time.Millisecond) {
			r.duration = container.Rational{Num: 1, Den: int64(r.movieTimescale)}.Duration(int64(min(d, maxTime)))
		}
	}
	for b := (boxes{data: mvex}); ; {
		typ, p, _, ok := b.next()
		if !ok {
			return
		}
		if typ == "trex" && len(p) >= 24 {
			if i := r.index(int(be.Uint32(p[4:]))); i >= 0 {
				t := r.parsed[i]
				t.defDuration, t.defSize, t.defFlags = be.Uint32(p[12:]), be.Uint32(p[16:]), be.Uint32(p[20:])
			}
		}
	}
}

// matrix is the a, b, c, d part of a transformation matrix in 16.16.
type matrix [4]float64

func readMatrix(p []byte) matrix {
	f := func(i int) float64 { return float64(int32(be.Uint32(p[i:]))) / 65536 }
	return matrix{f(0), f(4), f(12), f(16)}
}

// rotation gives the clockwise quarter turn nearest to what applying m then n
// does to the x axis.
func rotation(m, n matrix) int {
	x := m[0]*n[0] + m[1]*n[2]
	y := m[0]*n[1] + m[1]*n[3]
	switch {
	case math.Abs(x) >= math.Abs(y) && x >= 0:
		return 0
	case math.Abs(x) >= math.Abs(y):
		return 180
	case y > 0:
		return 90
	}
	return 270
}

func (r *Reader) parseTrak(trak []byte, movie matrix, gapless itunSMPB) {
	tkhd := child(trak, "tkhd")
	mdia := child(trak, "mdia")
	mdhd, hdlr := child(mdia, "mdhd"), child(mdia, "hdlr")
	stbl := child(child(mdia, "minf"), "stbl")
	if len(tkhd) < 24 || len(mdhd) < 22 || len(hdlr) < 12 {
		return
	}
	var ct container.Track
	t := &track{}

	// tkhd: the fields after the duration are at the same distance from it in
	// both versions.
	idAt, rest := 12, 24
	if tkhd[0] == 1 {
		idAt, rest = 20, 36
	}
	if len(tkhd) < idAt+4 {
		return
	}
	t.id = int(be.Uint32(tkhd[idAt:]))
	if t.id == 0 || r.index(t.id) >= 0 {
		return
	}
	ct.ID = t.id
	ct.Default = tkhd[3]&1 != 0
	var showWidth, showHeight, turn int
	if len(tkhd) >= rest+60 {
		turn = rotation(readMatrix(tkhd[rest+16:]), movie)
		showWidth = int(be.Uint32(tkhd[rest+52:]) >> 16)
		showHeight = int(be.Uint32(tkhd[rest+56:]) >> 16)
	}

	var lang uint16
	if mdhd[0] == 1 {
		if len(mdhd) < 34 {
			return
		}
		t.timescale, lang = be.Uint32(mdhd[20:]), be.Uint16(mdhd[32:])
	} else {
		t.timescale, lang = be.Uint32(mdhd[12:]), be.Uint16(mdhd[20:])
	}
	if t.timescale == 0 {
		return
	}
	ct.Timebase = container.Rational{Num: 1, Den: int64(t.timescale)}
	ct.Language = language(lang)
	if p := child(mdia, "elng"); len(p) > 4 {
		tag, _, _ := strings.Cut(string(p[4:min(len(p), 68)]), "\x00")
		if tag != "und" && tag != "" {
			ct.Language = tag
		}
	}

	switch string(hdlr[8:12]) {
	case "vide":
		ct.Kind = container.KindVideo
	case "soun":
		ct.Kind = container.KindAudio
	case "text", "sbtl", "subt", "clcp", "subp":
		ct.Kind = container.KindSubtitle
	}
	t.table = parseTable(stbl, r.limits.MaxSamples)
	if ext := dataReference(child(mdia, "minf"), child(stbl, "stsd")); ext {
		ct.Err = fmt.Errorf("mp4: media in another file: %w", errors.ErrUnsupported)
	}
	r.parseSampleEntry(child(stbl, "stsd"), &ct, t)
	if ct.Kind == container.KindVideo {
		v := &ct.Video
		v.Rotation = turn
		if v.DisplayWidth == 0 {
			v.DisplayWidth, v.DisplayHeight = v.Width, v.Height
			if showWidth > 0 && showHeight > 0 {
				v.DisplayWidth, v.DisplayHeight = showWidth, showHeight
			}
		}
	}

	mediaDuration := t.table.duration()
	if p := child(child(trak, "edts"), "elst"); len(p) >= 8 && p[0] <= 1 {
		t.elst.wide = p[0] == 1
		t.elst.data = table(p, t.elst.stride())
	}
	if r.movieTimescale > 0 {
		t.tolerance = int64(t.timescale) / int64(r.movieTimescale) / 2
	}
	presented := r.timeline(t, &ct, gapless, t.table.compositionEnd())
	if !r.fragmented {
		ct.Duration = presented
	} else if last := t.segments[len(t.segments)-1]; last.end < maxTime {
		ct.Duration = last.end + last.shift
	}
	if ct.Kind == container.KindVideo && mediaDuration > 0 {
		ct.Video.FrameRate = ratio(int64(t.table.n), int64(t.timescale), mediaDuration)
	}
	r.tracks = append(r.tracks, ct)
	r.parsed = append(r.parsed, t)
}

// timeline fills t.segments, which map media time to presentation time, and
// returns the presented duration in media ticks. mediaEnd is where the media
// ends in composition time.
func (r *Reader) timeline(t *track, ct *container.Track, gapless itunSMPB, mediaEnd int64) int64 {
	var at, mediaAt int64 // presentation position, and how far into the media
	if r.movieTimescale > 0 {
		for i, n := 0, t.elst.count(); i < n && at < maxTime; i++ {
			e := t.elst.at(i)
			var length int64 = maxTime
			if e.SegmentDuration < math.MaxInt64 {
				length = scale(e.SegmentDuration, r.movieTimescale, t.timescale)
			}
			if e.MediaTime == -1 {
				at = min(at+length, maxTime)
				continue
			}
			if e.MediaTime < mediaAt || e.MediaTime >= maxTime || e.Rate == 0 {
				break
			}
			end := int64(maxTime)
			if length > 0 && length < maxTime {
				end = min(e.MediaTime+length, maxTime)
			}
			t.segments = append(t.segments, segment{e.MediaTime, end, at - e.MediaTime})
			if end == maxTime {
				break
			}
			at, mediaAt = min(at+length, maxTime), end
		}
	}
	if len(t.segments) > 0 {
		last := t.segments[len(t.segments)-1]
		t.trimmed = last.end < maxTime
		return max(min(last.end, max(mediaEnd, last.start))+last.shift, 0)
	}
	start, end := int64(0), int64(maxTime)
	switch {
	case ct.Kind == container.KindAudio && gapless.ok && ct.Audio.SampleRate > 0:
		rate, delay := uint32(ct.Audio.SampleRate), uint64(0)
		if t.sbrRate > 0 {
			// The tag counts frames of the AAC core.
			rate, delay = uint32(t.sbrRate), sbrDelay
		}
		start = scale(gapless.priming+delay, rate, t.timescale)
		if gapless.frames > 0 {
			end = min(start+scale(gapless.frames, rate, t.timescale), maxTime)
			t.trimmed = true
		}
	case t.opus:
		if _, preSkip, ok := codecconf.OpusHead(ct.Config); ok {
			start = scale(uint64(preSkip), 48000, t.timescale)
		}
	}
	// An empty edit alone moves the track without trimming it.
	first := int64(math.MinInt64 / 2)
	if start > 0 {
		first = start
	}
	t.segments = append(t.segments, segment{first, end, at - start})
	return max(min(end, mediaEnd)-start+at, 0)
}

// ratio returns n*scale/d in lowest terms, or zero if it cannot be held.
func ratio(n, scale, d int64) container.Rational {
	if n <= 0 || d <= 0 || n > math.MaxInt64/scale {
		return container.Rational{}
	}
	a, b := n*scale, d
	for b != 0 {
		a, b = b, a%b
	}
	return container.Rational{Num: n * scale / a, Den: d / a}
}

// language unpacks the three letters of mdhd. Values below 0x400 are old
// Macintosh language numbers, of which only English is kept.
func language(v uint16) string {
	if v < 0x400 {
		if v == 0 {
			return "eng"
		}
		return ""
	}
	if v == 0x7fff {
		return ""
	}
	code := []byte{byte(v>>10&31) + 0x60, byte(v>>5&31) + 0x60, byte(v&31) + 0x60}
	if slices.ContainsFunc(code, func(c byte) bool { return c < 'a' || c > 'z' }) || string(code) == "und" {
		return ""
	}
	return string(code)
}

// dataReference reports whether the samples of the track are kept elsewhere:
// whether the first sample entry names a data reference that is not flagged as
// this file.
func dataReference(minf, stsd []byte) bool {
	if len(stsd) < 8+16 {
		return false
	}
	index := int(be.Uint16(stsd[8+14:]))
	dref := child(child(minf, "dinf"), "dref")
	if len(dref) < 8 {
		return false
	}
	for b := (boxes{data: dref[8:]}); ; {
		_, p, _, ok := b.next()
		if !ok {
			return false
		}
		if index--; index == 0 {
			return len(p) >= 4 && p[3]&1 == 0
		}
	}
}

// sbrDelay is what an SBR decoder adds to the delay of its AAC core, in frames
// at the core's rate: 962 at the output rate. The iTunSMPB tag leaves it out of
// the priming it records.
const sbrDelay = 481

// itunSMPB is the gapless information iTunes writes: encoder delay, padding
// and the number of real frames.
type itunSMPB struct {
	priming, frames uint64
	ok              bool
}

func parseITunSMPB(moov []byte) itunSMPB {
	meta := child(child(moov, "udta"), "meta")
	if len(meta) >= 4 && be.Uint32(meta) == 0 { // a full box, except in old QuickTime files
		meta = meta[4:]
	}
	for b := (boxes{data: child(meta, "ilst")}); ; {
		typ, p, _, ok := b.next()
		if !ok {
			return itunSMPB{}
		}
		if typ != "----" {
			continue
		}
		name, data := child(p, "name"), child(p, "data")
		if len(name) < 4 || string(name[4:]) != "iTunSMPB" || len(data) < 8 {
			continue
		}
		fields := strings.Fields(string(data[8:min(len(data), 264)]))
		if len(fields) < 4 {
			return itunSMPB{}
		}
		priming, err1 := strconv.ParseUint(fields[1], 16, 32)
		frames, err2 := strconv.ParseUint(fields[3], 16, 48)
		return itunSMPB{priming, frames, err1 == nil && err2 == nil}
	}
}
