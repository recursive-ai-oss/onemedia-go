package h265

import (
	"encoding/binary"
	"fmt"

	"recursiveai.org/go/onemedia/internal/core"
)

var (
	// ErrFormat reports data that breaks the rules of the specification.
	ErrFormat = core.ErrFormat
	// ErrLimit reports data that needs more than the package allows.
	ErrLimit = core.ErrLimit
)

func formatError(format string, args ...any) error {
	return fmt.Errorf("%w: h265: "+format, append([]any{ErrFormat}, args...)...)
}

// ErrMissingSlice reports a dependent slice segment whose slice the parser
// does not have: it was lost or did not parse, or the segment is out of order.
// The segment cannot be decoded. It matches [ErrFormat] too.
var ErrMissingSlice = fmt.Errorf("%w: h265: dependent slice segment without the slice it continues", ErrFormat)

// NALType is nal_unit_type (Table 7-1).
type NALType uint8

// The NAL unit types of Table 7-1. The reserved and unspecified values have no
// names.
const (
	NALTrailN    NALType = 0  // TRAIL_N: trailing picture, sub-layer non-reference
	NALTrailR    NALType = 1  // TRAIL_R: trailing picture, sub-layer reference
	NALTSAN      NALType = 2  // TSA_N
	NALTSAR      NALType = 3  // TSA_R
	NALSTSAN     NALType = 4  // STSA_N
	NALSTSAR     NALType = 5  // STSA_R
	NALRADLN     NALType = 6  // RADL_N: decodable leading picture
	NALRADLR     NALType = 7  // RADL_R
	NALRASLN     NALType = 8  // RASL_N: skipped leading picture
	NALRASLR     NALType = 9  // RASL_R
	NALBLAWLP    NALType = 16 // BLA_W_LP: broken link access picture
	NALBLAWRADL  NALType = 17 // BLA_W_RADL
	NALBLANLP    NALType = 18 // BLA_N_LP
	NALIDRWRADL  NALType = 19 // IDR_W_RADL: instantaneous decoding refresh
	NALIDRNLP    NALType = 20 // IDR_N_LP
	NALCRA       NALType = 21 // CRA_NUT: clean random access
	NALVPS       NALType = 32 // video parameter set
	NALSPS       NALType = 33 // sequence parameter set
	NALPPS       NALType = 34 // picture parameter set
	NALAUD       NALType = 35 // access unit delimiter
	NALEOS       NALType = 36 // end of sequence; see [Tracker.EndOfSequence]
	NALEOB       NALType = 37 // end of bitstream
	NALFiller    NALType = 38 // filler data
	NALPrefixSEI NALType = 39 // supplemental enhancement information before a picture's slices
	NALSuffixSEI NALType = 40 // supplemental enhancement information after them
)

// IsSlice reports whether t is a coded slice segment of a type this version of
// the specification defines: 0 to 9 and 16 to 21.
func (t NALType) IsSlice() bool { return t <= NALRASLR || t >= NALBLAWLP && t <= NALCRA }

// IsIRAP reports whether t belongs to an intra random access point picture:
// BLA, IDR, CRA and the two reserved IRAP types.
func (t NALType) IsIRAP() bool { return t >= NALBLAWLP && t <= 23 }

// IsIDR reports whether t belongs to an IDR picture.
func (t NALType) IsIDR() bool { return t == NALIDRWRADL || t == NALIDRNLP }

// IsBLA reports whether t belongs to a BLA picture.
func (t NALType) IsBLA() bool { return t >= NALBLAWLP && t <= NALBLANLP }

// IsRASL reports whether t belongs to a random access skipped leading picture.
func (t NALType) IsRASL() bool { return t == NALRASLN || t == NALRASLR }

// IsRADL reports whether t belongs to a random access decodable leading
// picture.
func (t NALType) IsRADL() bool { return t == NALRADLN || t == NALRADLR }

// IsSubLayerNonRef reports whether t belongs to a sub-layer non-reference
// picture: no picture of its temporal sub-layer refers to it (clause 7.4.2.2).
func (t NALType) IsSubLayerNonRef() bool { return t < 16 && t&1 == 0 }

// NAL is one NAL unit (clause 7.3.1).
type NAL struct {
	// Type is nal_unit_type.
	Type NALType
	// LayerID is nuh_layer_id. Units of layers above 0 belong to the scalable
	// and multiview extensions: the package ignores them.
	LayerID uint8
	// TemporalID is TemporalId, nuh_temporal_id_plus1 less 1.
	TemporalID uint8
	// Data is the whole unit as stored: the two header bytes and then the
	// payload, emulation prevention bytes included. It is a view of the input.
	Data []byte
	// Offset is the position of Data[0] in the input that was split.
	Offset int
}

// IsSlice reports whether the unit is a slice segment to decode: a slice type
// (see [NALType.IsSlice]) in layer 0.
func (n NAL) IsSlice() bool { return n.LayerID == 0 && n.Type.IsSlice() }

// ParseNAL reads the header of a NAL unit. It refers to data rather than
// copying it. A unit shorter than its two header bytes, or with
// forbidden_zero_bit set or nuh_temporal_id_plus1 0, is an ErrFormat error.
func ParseNAL(data []byte) (NAL, error) {
	if len(data) < 2 {
		return NAL{}, formatError("NAL unit of %d bytes", len(data))
	}
	if data[0]&0x80 != 0 {
		return NAL{}, formatError("forbidden_zero_bit set")
	}
	if data[1]&7 == 0 {
		return NAL{}, formatError("nuh_temporal_id_plus1 is 0")
	}
	return NAL{
		Type:       NALType(data[0] >> 1),
		LayerID:    data[0]&1<<5 | data[1]>>3,
		TemporalID: data[1]&7 - 1,
		Data:       data,
	}, nil
}

// AppendNALs splits a packet of NAL units, each behind its length in
// lengthSize bytes (1 to 4), as MP4 and Matroska store them, and appends the
// units to dst. Empty units are skipped. It stops at the first damaged unit
// and returns the ones before it with the error.
func AppendNALs(dst []NAL, packet []byte, lengthSize int) ([]NAL, error) {
	if lengthSize < 1 || lengthSize > 4 {
		return dst, formatError("NAL length of %d bytes", lengthSize)
	}
	for pos := 0; pos < len(packet); {
		if len(packet)-pos < lengthSize {
			return dst, formatError("packet ends inside a NAL length")
		}
		var b [4]byte
		copy(b[4-lengthSize:], packet[pos:pos+lengthSize])
		size := binary.BigEndian.Uint32(b[:])
		pos += lengthSize
		if uint64(size) > uint64(len(packet)-pos) {
			return dst, formatError("NAL unit of %d bytes passes the end of the packet", size)
		}
		if size == 0 {
			continue
		}
		end := pos + int(size)
		nal, err := ParseNAL(packet[pos:end:end])
		if err != nil {
			return dst, err
		}
		nal.Offset = pos
		dst = append(dst, nal)
		pos = end
	}
	return dst, nil
}

// nextStartCode returns the index of the next 00 00 01 at or after from, or
// len(data).
func nextStartCode(data []byte, from int) int {
	for i := from + 2; i < len(data); {
		switch {
		case data[i] > 1:
			i += 3
		case data[i] == 1 && data[i-1] == 0 && data[i-2] == 0:
			return i - 2
		default:
			i++
		}
	}
	return len(data)
}

// AppendNALsAnnexB splits a byte stream in the format of Annex B, where start
// codes separate NAL units, and appends the units to dst. Bytes before the
// first start code and the zero bytes that trail a unit are ignored. A damaged
// unit ends the split with an error.
func AppendNALsAnnexB(dst []NAL, data []byte) ([]NAL, error) {
	for i := nextStartCode(data, 0); i < len(data); {
		start := i + 3
		i = nextStartCode(data, start)
		end := i
		for end > start && data[end-1] == 0 {
			end--
		}
		if end == start {
			continue
		}
		nal, err := ParseNAL(data[start:end:end])
		if err != nil {
			return dst, err
		}
		nal.Offset = start
		dst = append(dst, nal)
	}
	return dst, nil
}

// AppendAnnexB appends each unit to dst behind a three-byte start code
// (00 00 01), the form hardware decoders read. For each slice segment among
// them (see [NAL.IsSlice]) it appends to offsets the index in the returned
// buffer of its start code; the NAL header is three bytes further on.
func AppendAnnexB(dst []byte, offsets []int, nals []NAL) ([]byte, []int) {
	for _, n := range nals {
		if n.IsSlice() {
			offsets = append(offsets, len(dst))
		}
		dst = append(dst, 0, 0, 1)
		dst = append(dst, n.Data...)
	}
	return dst, offsets
}
