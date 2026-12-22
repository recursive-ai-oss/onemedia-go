package codecconf

import (
	"encoding/binary"
	"fmt"
	mathbits "math/bits"
	"strings"
)

// VideoInfo is what a video configuration says.
type VideoInfo struct {
	String   string
	BitDepth int // 0 when the record does not say
}

// AVC reads an AVCDecoderConfigurationRecord. entry is the sample entry type,
// "avc1" or "avc3" (RFC 6381 3.3).
func AVC(entry string, c []byte) (VideoInfo, bool) {
	if len(c) < 7 || c[0] != 1 {
		return VideoInfo{}, false
	}
	info := VideoInfo{String: fmt.Sprintf("%s.%02x%02x%02x", entry, c[1], c[2], c[3])}
	switch c[1] {
	case 66, 77, 88, 100: // Baseline, Main, Extended, High are 8-bit
		info.BitDepth = 8
		return info, true
	}
	// Higher profiles append chroma_format and the bit depths after the
	// parameter sets.
	pos, sets := 6, int(c[5]&31)
	for list := 0; list < 2; list++ {
		for ; sets > 0; sets-- {
			if pos+2 > len(c) {
				return info, true
			}
			pos += 2 + int(binary.BigEndian.Uint16(c[pos:]))
		}
		if list == 0 {
			if pos >= len(c) {
				return info, true
			}
			sets = int(c[pos])
			pos++
		}
	}
	if pos+2 <= len(c) {
		info.BitDepth = int(c[pos+1]&7) + 8
	}
	return info, true
}

// HEVC reads an HEVCDecoderConfigurationRecord. entry is "hvc1" or "hev1".
// The string has the form of ISO/IEC 14496-15 Annex E as publicly described:
// profile space and number, compatibility flags in reverse bit order, tier and
// level, then the constraint bytes up to the last non-zero one.
func HEVC(entry string, c []byte) (VideoInfo, bool) {
	if len(c) < 23 || c[0] != 1 {
		return VideoInfo{}, false
	}
	space := []string{"", "A", "B", "C"}[c[1]>>6]
	tier := "L"
	if c[1]&0x20 != 0 {
		tier = "H"
	}
	var s strings.Builder
	fmt.Fprintf(&s, "%s.%s%d.%X.%s%d", entry, space, c[1]&31, mathbits.Reverse32(binary.BigEndian.Uint32(c[2:])), tier, c[12])
	last := 11
	for last >= 6 && c[last] == 0 {
		last--
	}
	for _, b := range c[6 : last+1] {
		fmt.Fprintf(&s, ".%X", b)
	}
	return VideoInfo{String: s.String(), BitDepth: int(c[17]&7) + 8}, true
}

// CICP is a colour description in ITU-T H.273 code points.
type CICP struct {
	Primaries, Transfer, Matrix uint8
	FullRange                   bool
}

// AV1 reads an AV1CodecConfigurationRecord. colour is what the container
// declares, or nil. The optional fields of the string are written only when one
// differs from its default (AV1 Codec ISO Media File Format Binding, 5).
func AV1(c []byte, colour *CICP) (VideoInfo, bool) {
	if len(c) < 4 || c[0] != 0x81 {
		return VideoInfo{}, false
	}
	profile, level := c[1]>>5, c[1]&31
	tier := "M"
	if c[2]&0x80 != 0 {
		tier = "H"
	}
	depth := 8
	if c[2]&0x40 != 0 {
		depth = 10
		if profile == 2 && c[2]&0x20 != 0 {
			depth = 12
		}
	}
	s := fmt.Sprintf("av01.%d.%02d%s.%02d", profile, level, tier, depth)
	mono := c[2] >> 4 & 1
	subX, subY, position := c[2]>>3&1, c[2]>>2&1, c[2]&3
	if subX == 0 || subY == 0 {
		position = 0
	}
	chroma := fmt.Sprintf("%d%d%d", subX, subY, position)
	cp := CICP{Primaries: 1, Transfer: 1, Matrix: 1}
	if colour != nil {
		cp = *colour
	}
	if mono != 0 || chroma != "110" || cp != (CICP{Primaries: 1, Transfer: 1, Matrix: 1}) {
		full := 0
		if cp.FullRange {
			full = 1
		}
		s += fmt.Sprintf(".%d.%s.%02d.%02d.%02d.%d", mono, chroma, cp.Primaries, cp.Transfer, cp.Matrix, full)
	}
	return VideoInfo{String: s, BitDepth: depth}, true
}

// VP9 reads the contents of a vpcC box, version 1, after its version and
// flags (VP Codec ISO Media File Format Binding). colour is what the record
// declares.
func VP9(c []byte) (info VideoInfo, colour CICP, ok bool) {
	if len(c) < 8 {
		return VideoInfo{}, CICP{}, false
	}
	profile, level, depth := c[0], c[1], c[2]>>4
	subsampling := c[2] >> 1 & 7
	colour = CICP{Primaries: c[3], Transfer: c[4], Matrix: c[5], FullRange: c[2]&1 != 0}
	s := fmt.Sprintf("vp09.%02d.%02d.%02d", profile, level, depth)
	if subsampling != 1 || colour != (CICP{Primaries: 1, Transfer: 1, Matrix: 1}) {
		full := 0
		if colour.FullRange {
			full = 1
		}
		s += fmt.Sprintf(".%02d.%02d.%02d.%02d.%02d", subsampling, colour.Primaries, colour.Transfer, colour.Matrix, full)
	}
	return VideoInfo{String: s, BitDepth: int(depth)}, colour, true
}
