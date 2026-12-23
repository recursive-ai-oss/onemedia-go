package matroska

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// track is what reading needs of a track beyond its public description.
type track struct {
	number    uint64
	prefix    []byte // the stripped header, put back before every frame
	tickNS    int64  // nanoseconds in a tick of the track's timebase
	delayNS   int64  // subtracted from every block time
	defaultNS int64  // DefaultDuration
	frame     int    // audio frames one packet decodes to, 0 if it varies
	rate      int
	delay     int64 // delayNS in audio frames
	opus      bool
	vorbis    *vorbisModes
}

// maxStripped bounds a stripped header. Muxers strip a few bytes of frame
// header; a long one would let a small file expand without bound.
const maxStripped = 64

func (r *Reader) parseTracks(b []byte, off int64) error {
	var vp9 []int
	for {
		id, p, rest, ok := next(b)
		if !ok {
			break
		}
		b = rest
		if id != idTrackEntry {
			continue
		}
		number := uintValue(find(p, idTrackNumber), 0)
		if number == 0 || number > math.MaxInt32 || r.index(int(number)) >= 0 {
			continue
		}
		if len(r.tracks) >= r.limits.MaxTracks {
			return limitError(off, "more tracks than MaxTracks")
		}
		t := &track{number: number}
		ct := container.Track{ID: int(number)}
		if r.parseTrack(p, &ct, t) {
			vp9 = append(vp9, len(r.tracks))
		}
		r.maxDelay = max(r.maxDelay, t.delayNS)
		r.tracks = append(r.tracks, ct)
		r.parsed = append(r.parsed, t)
	}
	if len(r.tracks) == 0 {
		return formatError(off, "no tracks")
	}
	return r.describeVP9(vp9)
}

// parseTrack fills ct and t from a TrackEntry, and reports a VP9 track whose
// configuration needs the first keyframe.
func (r *Reader) parseTrack(p []byte, ct *container.Track, t *track) (needKeyframe bool) {
	var codec, language, bcp47 string
	var private, video, audio, encodings []byte
	var delay uint64
	ct.Default = true
	for {
		id, v, rest, ok := next(p)
		if !ok {
			break
		}
		p = rest
		switch id {
		case idTrackType:
			switch uintValue(v, 0) {
			case 1:
				ct.Kind = container.KindVideo
			case 2:
				ct.Kind = container.KindAudio
			case 17:
				ct.Kind = container.KindSubtitle
			}
		case idFlagDefault:
			ct.Default = uintValue(v, 1) != 0
		case idDefaultDuration:
			if d := uintValue(v, 0); d <= maxTime {
				t.defaultNS = int64(d)
			}
		case idLanguage:
			language = cString(v)
		case idLanguageBCP47:
			bcp47 = cString(v)
		case idCodecID:
			codec = cString(v)
		case idCodecPrivate:
			private = v
		case idCodecDelay:
			delay = uintValue(v, 0)
		case idVideo:
			video = v
		case idAudio:
			audio = v
		case idContentEncodings:
			encodings = v
		}
	}
	if bcp47 != "" {
		language = bcp47
	}
	if language != "und" {
		ct.Language = language
	}

	var privatePrefix []byte
	t.prefix, privatePrefix, ct.Err = contentEncodings(encodings)
	if len(privatePrefix) > 0 {
		private = append(privatePrefix, private...)
	}
	private = bytes.Clone(private)

	ct.CodecString = codec
	switch ct.Kind {
	case container.KindVideo:
		needKeyframe = videoTrack(codec, private, video, ct)
		if t.defaultNS > 0 {
			ct.Video.FrameRate = reduce(1e9, t.defaultNS)
		}
	case container.KindAudio:
		audioTrack(codec, private, audio, ct, t)
	default:
		ct.Config = private
	}

	if delay == 0 && t.opus {
		// An Opus track that gives no CodecDelay still has its pre-skip.
		if _, preSkip, ok := codecconf.OpusHead(ct.Config); ok {
			delay = (uint64(preSkip)*1e9 + 24000) / 48000
		}
	}
	// A delay of over a minute is not an encoder's.
	if delay <= 60e9 {
		t.delayNS = int64(delay)
	}
	// Ticks are the Segment's, made finer where the codec delay needs it.
	t.tickNS = gcd(r.scale, t.delayNS)
	ct.Timebase = reduce(t.tickNS, 1e9)
	if t.rate = ct.Audio.SampleRate; t.rate > 0 {
		t.delay = framesOf(t.delayNS, t.rate)
	}
	return needKeyframe
}

// contentEncodings returns the bytes stripped from each frame and from the
// private data (RFC 9559 5.1.4.1.31), or why the track cannot be read.
func contentEncodings(p []byte) (frames, private []byte, err error) {
	type encoding struct {
		order, scope, kind, algo uint64
		settings                 []byte
	}
	var list []encoding
	for {
		id, v, rest, ok := next(p)
		if !ok {
			break
		}
		p = rest
		if id != idContentEncoding {
			continue
		}
		comp := find(v, idContentCompression)
		e := encoding{
			order:    uintValue(find(v, idContentEncodingOrder), 0),
			scope:    uintValue(find(v, idContentEncodingScope), 1),
			kind:     uintValue(find(v, idContentEncodingType), 0),
			algo:     uintValue(find(comp, idContentCompAlgo), 0),
			settings: find(comp, idContentCompSettings),
		}
		if e.kind == 1 {
			return nil, nil, &container.Error{Detail: "matroska: encrypted track", Err: container.ErrEncrypted}
		}
		if len(list) == 8 {
			return nil, nil, fmt.Errorf("matroska: more than 8 content encodings: %w", errors.ErrUnsupported)
		}
		list = append(list, e)
	}
	// Decoding goes from the highest order down, so the lowest order's bytes
	// end up in front.
	slices.SortStableFunc(list, func(a, b encoding) int { return int(min(b.order, 1<<30)) - int(min(a.order, 1<<30)) })
	for _, e := range list {
		if e.kind != 0 || e.algo != 3 || e.scope&^3 != 0 {
			return nil, nil, fmt.Errorf("matroska: content encoding other than header stripping: %w", errors.ErrUnsupported)
		}
		if len(e.settings)+max(len(frames), len(private)) > maxStripped {
			return nil, nil, fmt.Errorf("matroska: stripped header longer than %d bytes: %w", maxStripped, errors.ErrUnsupported)
		}
		if e.scope&1 != 0 {
			frames = append(bytes.Clone(e.settings), frames...)
		}
		if e.scope&2 != 0 {
			private = append(bytes.Clone(e.settings), private...)
		}
	}
	return frames, private, nil
}

func videoTrack(codec string, private, p []byte, ct *container.Track) (needKeyframe bool) {
	v := &ct.Video
	// dim reads a picture dimension; absurd ones count as absent.
	dim := func(id uint32) int {
		if n := uintValue(find(p, id), 0); n < 1<<24 {
			return int(n)
		}
		return 0
	}
	v.Width, v.Height = dim(idPixelWidth), dim(idPixelHeight)
	w := max(v.Width-dim(idCropLeft)-dim(idCropRight), 0)
	h := max(v.Height-dim(idCropTop)-dim(idCropBottom), 0)
	if w == 0 || h == 0 {
		w, h = v.Width, v.Height
	}
	v.DisplayWidth, v.DisplayHeight = w, h
	dw, dh := dim(idDisplayWidth), dim(idDisplayHeight)
	switch uintValue(find(p, idDisplayUnit), 0) {
	case 0: // pixels
		if dw > 0 {
			v.DisplayWidth = dw
		}
		if dh > 0 {
			v.DisplayHeight = dh
		}
	case 1, 2, 3: // centimetres, inches and aspect ratio all give the shape
		if dw > 0 && dh > 0 {
			if wide := math.Round(float64(h) * float64(dw) / float64(dh)); wide >= 1 && wide < 1<<24 {
				v.DisplayWidth = int(wide)
			}
		}
	}
	v.Rotation = rotation(find(p, idProjection))

	colour := find(p, idColour)
	siting := uintValue(find(colour, idSitingVert), 0)
	var declared *codecconf.CICP
	mx, tr, pr, rg := find(colour, idMatrix), find(colour, idTransfer), find(colour, idPrimaries), find(colour, idRange)
	if mx != nil || tr != nil || pr != nil || rg != nil {
		v.Color = &container.Color{Primaries: code(uintValue(pr, 2)), Transfer: code(uintValue(tr, 2)),
			Matrix: code(uintValue(mx, 2)), FullRange: uintValue(rg, 0) == 2}
		c := v.Color
		// A range alone says nothing about the colour space.
		if c.Primaries != 2 || c.Transfer != 2 || c.Matrix != 2 {
			declared = &codecconf.CICP{Primaries: c.Primaries, Transfer: c.Transfer, Matrix: c.Matrix, FullRange: c.FullRange}
		}
	}
	if m := find(colour, idMastering); m != nil {
		var x [8]float64
		for i := range x {
			// The eight chromaticity elements have consecutive IDs.
			x[i] = floatValue(find(m, idRedX+uint32(i)), 0)
		}
		v.Mastering = &container.MasteringDisplay{
			Red: container.Chromaticity{X: x[0], Y: x[1]}, Green: container.Chromaticity{X: x[2], Y: x[3]},
			Blue: container.Chromaticity{X: x[4], Y: x[5]}, WhitePoint: container.Chromaticity{X: x[6], Y: x[7]},
			MaxLuminance: floatValue(find(m, idLuminanceMax), 0), MinLuminance: floatValue(find(m, idLuminanceMin), 0),
		}
	}
	if cll, fall := find(colour, idMaxCLL), find(colour, idMaxFALL); cll != nil || fall != nil {
		v.ContentLight = &container.ContentLight{
			MaxCLL:  int(min(uintValue(cll, 0), math.MaxInt32)),
			MaxFALL: int(min(uintValue(fall, 0), math.MaxInt32)),
		}
	}

	var info codecconf.VideoInfo
	var ok bool
	switch codec {
	case "V_MPEG4/ISO/AVC":
		ct.Codec, ct.Config = container.CodecH264, private
		info, ok = codecconf.AVC("avc1", private)
	case "V_MPEGH/ISO/HEVC":
		ct.Codec, ct.Config = container.CodecH265, private
		info, ok = codecconf.HEVC("hvc1", private)
	case "V_AV1":
		ct.Codec, ct.Config, ct.CodecString = container.CodecAV1, private, "av01"
		info, ok = codecconf.AV1(private, declared)
	case "V_VP9":
		ct.Codec, ct.CodecString = container.CodecVP9, "vp09"
		cfg, complete := vp9FromPrivate(private, v.Color, siting)
		if !complete {
			// describeVP9 finishes it from the stream.
			ct.Config = private
			return ct.Err == nil
		}
		ct.Config = cfg
		info, _, ok = codecconf.VP9(cfg)
	default:
		ct.Config = private
	}
	if ok {
		ct.CodecString, v.BitDepth = info.String, info.BitDepth
	}
	if v.BitDepth == 0 {
		v.BitDepth = int(min(uintValue(find(colour, idBitsPerChannel), 0), 64))
	}
	return false
}

// code narrows an H.273 code point; values that do not fit are unspecified.
func code(v uint64) uint8 {
	if v > 255 {
		return 2
	}
	return uint8(v)
}

// rotation turns ProjectionPoseRoll, which is counter-clockwise, into the
// clockwise quarter turns of Video.Rotation (RFC 9559 15.2). Other projections
// and angles are left alone.
func rotation(p []byte) int {
	if uintValue(find(p, idProjectionType), 0) != 0 || floatValue(find(p, idProjectionYaw), 0) != 0 ||
		floatValue(find(p, idProjectionPitch), 0) != 0 {
		return 0
	}
	roll := floatValue(find(p, idProjectionRoll), 0)
	if roll < -180 || roll > 180 {
		return 0
	}
	quarters := math.Round(roll / 90)
	if math.Abs(roll-90*quarters) > 1 {
		return 0
	}
	return (4 - int(quarters)) % 4 * 90
}

func audioTrack(codec string, private, p []byte, ct *container.Track, t *track) {
	a := &ct.Audio
	rate := func(v float64) int {
		if v >= 1 && v < 1<<30 {
			return int(math.Round(v))
		}
		return 0
	}
	// The defaults are those of RFC 9559 5.1.4.1.29.
	sampling := rate(floatValue(find(p, idSamplingFreq), 8000))
	output := rate(floatValue(find(p, idOutputSampling), 0))
	a.SampleRate = sampling
	if output > 0 {
		a.SampleRate = output
	}
	if n := uintValue(find(p, idChannels), 1); n <= 1024 {
		a.Channels = int(n)
	}
	a.BitDepth = int(min(uintValue(find(p, idBitDepth), 0), 64))

	var info codecconf.AudioInfo
	var ok bool
	switch {
	case codec == "A_AAC" || strings.HasPrefix(codec, "A_AAC/"):
		ct.Codec, ct.Config = container.CodecAAC, private
		if len(private) == 0 {
			ct.Config = legacyAAC(codec, sampling, a.Channels)
		}
		info, ok = codecconf.AAC(ct.Config)
		// SBR may show only in the track's output rate.
		if ok && output == 2*info.Rate {
			info.Rate, info.FrameSize = output, 2*info.FrameSize
		}
	case codec == "A_MPEG/L3":
		ct.Codec = container.CodecMP3
		info = codecconf.MP3(a.SampleRate)
		info.String, ok = "mp4a.6b", true
	case codec == "A_OPUS":
		ct.Codec, ct.Config, ct.CodecString, t.opus = container.CodecOpus, private, "opus", true
		a.SampleRate = 48000
		info, _, ok = codecconf.OpusHead(private)
	case codec == "A_FLAC":
		ct.Codec, ct.Config, ct.CodecString = container.CodecFLAC, private, "flac"
		info, ok = codecconf.FLAC(private)
	case codec == "A_VORBIS":
		ct.Codec, ct.Config, ct.CodecString = container.CodecVorbis, private, "vorbis"
		t.vorbis = parseVorbis(private)
		return
	default:
		ct.Config = private
	}
	if !ok {
		return
	}
	if info.String != "" {
		ct.CodecString = info.String
	}
	if info.Rate > 0 {
		a.SampleRate = info.Rate
	}
	if info.Channels > 0 {
		a.Channels = info.Channels
	}
	if info.BitDepth > 0 {
		a.BitDepth = info.BitDepth
	}
	t.frame = info.FrameSize
}

// legacyAAC builds the AudioSpecificConfig for the old codec IDs that name the
// profile and carry no private data.
func legacyAAC(codec string, rate, channels int) []byte {
	profile := strings.Split(codec, "/")
	if len(profile) < 3 || channels < 1 || channels > 7 {
		return nil
	}
	object := map[string]int{"MAIN": 1, "LC": 2, "SSR": 3, "LTP": 4}[profile[2]]
	index := slices.Index([]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}, rate)
	if object == 0 || index < 0 {
		return nil
	}
	return []byte{byte(object<<3 | index>>1), byte(index<<7 | channels<<3)}
}

func cString(p []byte) string {
	// Strings may be padded with zero bytes (RFC 8794 7.4).
	s, _, _ := bytes.Cut(p[:min(len(p), 256)], []byte{0})
	return string(s)
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func reduce(num, den int64) container.Rational {
	g := gcd(num, den)
	return container.Rational{Num: num / g, Den: den / g}
}

// framesOf returns the nearest number of audio frames to ns nanoseconds,
// saturated to maxTime.
func framesOf(ns int64, rate int) int64 {
	neg := ns < 0
	if neg {
		ns = -ns
	}
	hi, lo := bits.Mul64(uint64(ns), uint64(rate))
	lo, carry := bits.Add64(lo, 5e8, 0)
	hi += carry
	v := int64(maxTime)
	if hi < 1e9 {
		q, _ := bits.Div64(hi, lo, 1e9)
		v = int64(min(q, maxTime))
	}
	if neg {
		return -v
	}
	return v
}
