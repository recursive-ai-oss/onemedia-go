package matroska

import (
	"errors"
	"io"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/bits"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// vp9Config is the content of a VPCodecConfigurationRecord after its version
// and flags (VP Codec ISO Media File Format Binding).
func vp9Config(profile, level, depth, subsampling uint8, c codecconf.CICP) []byte {
	full := uint8(0)
	if c.FullRange {
		full = 1
	}
	return []byte{profile, level, depth<<4 | subsampling<<1 | full, c.Primaries, c.Transfer, c.Matrix, 0, 0}
}

// vp9Features reads the CodecPrivate of V_VP9 (WebM container guidelines, VP9
// codec feature metadata): profile, level, bit depth and chroma subsampling as
// ID, length and value, zero-based by ID; -1 where absent.
func vp9Features(p []byte) (f [4]int) {
	f = [4]int{-1, -1, -1, -1}
	for len(p) >= 2 {
		id, n := int(p[0]), int(p[1])
		if n > len(p)-2 {
			break
		}
		if n == 1 && id >= 1 && id <= 4 {
			f[id-1] = int(p[2])
		}
		p = p[2+n:]
	}
	return f
}

// vp9Colour is the record's colour: what the track declares, or unspecified.
func vp9Colour(c *container.Color) codecconf.CICP {
	if c == nil {
		return codecconf.CICP{Primaries: 2, Transfer: 2, Matrix: 2}
	}
	return codecconf.CICP{Primaries: c.Primaries, Transfer: c.Transfer, Matrix: c.Matrix, FullRange: c.FullRange}
}

// vp9FromPrivate builds the configuration from CodecPrivate alone, when it
// states all four features.
func vp9FromPrivate(private []byte, colour *container.Color, siting uint64) ([]byte, bool) {
	f := vp9Features(private)
	if f[0] < 0 || f[1] < 0 || f[2] < 0 || f[3] < 0 {
		return nil, false
	}
	return vp9Config(uint8(f[0]), uint8(f[1]), uint8(f[2])&15, uint8(f[3])&7, vp9Colour(colour)), true
}

// vp9Keyframe is what the uncompressed header of a key frame says (VP9
// Bitstream Specification 6.2).
type vp9Keyframe struct {
	profile, depth, subsampling uint8
	space                       uint8 // color_space
	full                        bool
	width, height               int
}

func parseVP9Keyframe(p []byte) (k vp9Keyframe, ok bool) {
	r := bits.NewReader(p)
	if r.U(2) != 2 { // frame_marker
		return k, false
	}
	low := r.U(1)
	k.profile = uint8(r.U(1)<<1 | low)
	if k.profile == 3 {
		r.U(1)
	}
	if r.Flag() || r.Flag() { // show_existing_frame, frame_type
		return k, false
	}
	r.U(2) // show_frame, error_resilient_mode
	if r.U(24) != 0x498342 {
		return k, false
	}
	k.depth = 8
	if k.profile >= 2 {
		k.depth = 10
		if r.Flag() {
			k.depth = 12
		}
	}
	k.space = uint8(r.U(3))
	odd := k.profile == 1 || k.profile == 3
	x, y := true, true
	if k.space != 7 { // not CS_RGB
		k.full = r.Flag()
		if odd {
			x, y = r.Flag(), r.Flag()
			r.U(1)
		}
	} else {
		k.full, x, y = true, false, false
		if odd {
			r.U(1)
		}
	}
	// The record's codes: 1 is 4:2:0 co-located, 2 is 4:2:2, 3 is 4:4:4.
	switch {
	case x && y:
		k.subsampling = 1
	case x:
		k.subsampling = 2
	default:
		k.subsampling = 3
	}
	k.width, k.height = int(r.U(16))+1, int(r.U(16))+1
	return k, r.Err() == nil
}

// vp9Level returns the lowest level whose picture size and sample rate hold
// the stream (webmproject.org/vp9/levels), times ten. A rate of 0 is unknown.
func vp9Level(width, height int, frameRate float64) uint8 {
	levels := []struct {
		level         uint8
		picture, rate int64
		side          int
	}{
		{10, 36864, 829440, 512}, {11, 73728, 2764800, 768}, {20, 122880, 4608000, 960},
		{21, 245760, 9216000, 1344}, {30, 552960, 20736000, 2048}, {31, 983040, 36864000, 2752},
		{40, 2228224, 83558400, 4160}, {41, 2228224, 160432128, 4160}, {50, 8912896, 311951360, 8384},
		{51, 8912896, 588251136, 8384}, {52, 8912896, 1176502272, 8384}, {60, 35651584, 1176502272, 16832},
		{61, 35651584, 2353004544, 16832}, {62, 35651584, 4706009088, 16832},
	}
	size := int64(width) * int64(height)
	for _, l := range levels {
		if size <= l.picture && width <= l.side && height <= l.side && float64(size)*frameRate <= float64(l.rate) {
			return l.level
		}
	}
	return 62
}

// maxProbeBlocks bounds the search for the first keyframe of a VP9 track.
const maxProbeBlocks = 1 << 12

// describeVP9 completes the configuration of the tracks in want from the first
// keyframe of each. A track whose keyframe is not found keeps what CodecPrivate
// held.
func (r *Reader) describeVP9(want []int) error {
	if len(want) == 0 {
		return nil
	}
	done := make([]bool, len(r.tracks))
	need := make([]bool, len(r.tracks))
	for _, i := range want {
		need[i] = true
	}
	c := cursor{pos: r.first}
	var b block
	left := len(want)
	for n := 0; n < maxProbeBlocks && left > 0; n++ {
		if err := r.nextBlock(&c, &b); err != nil {
			if err == io.EOF || errors.Is(err, container.ErrLimit) {
				break
			}
			return err
		}
		i := b.track
		if !need[i] || done[i] || !b.key {
			continue
		}
		var head [16]byte
		n := copy(head[:], r.parsed[i].prefix)
		m := int(min(int64(len(head)-n), int64(b.sizes[0])))
		if _, err := r.src.ReadAt(head[n:n+m], b.data); err != nil {
			continue
		}
		k, ok := parseVP9Keyframe(head[:n+m])
		if !ok {
			continue
		}
		done[i] = true
		left--
		r.completeVP9(&r.tracks[i], k)
	}
	return nil
}

func (r *Reader) completeVP9(ct *container.Track, k vp9Keyframe) {
	v := &ct.Video
	f := vp9Features(ct.Config)
	level := int(vp9Level(k.width, k.height, v.FrameRate.Float()))
	colour := vp9Colour(v.Color)
	if v.Color == nil {
		// color_space (6.2) gives the matrix alone.
		colour.Matrix = [8]uint8{2, 5, 1, 6, 7, 9, 2, 0}[k.space&7]
		colour.FullRange = k.full
	}
	given := [4]int{int(k.profile), level, int(k.depth), int(k.subsampling)}
	for i, x := range f {
		if x >= 0 {
			given[i] = x
		}
	}
	ct.Config = vp9Config(uint8(given[0]), uint8(given[1]), uint8(given[2])&15, uint8(given[3])&7, colour)
	if info, _, ok := codecconf.VP9(ct.Config); ok {
		ct.CodecString, v.BitDepth = info.String, info.BitDepth
	}
}
