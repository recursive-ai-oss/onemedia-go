package h264

import (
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
	return fmt.Errorf("%w: h264: "+format, append([]any{ErrFormat}, args...)...)
}

// NALType is nal_unit_type (Table 7-1).
type NALType uint8

// The NAL unit types of Table 7-1.
const (
	NALSlice          NALType = 1  // coded slice of a non-IDR picture
	NALSliceDataA     NALType = 2  // coded slice data partition A
	NALSliceDataB     NALType = 3  // coded slice data partition B
	NALSliceDataC     NALType = 4  // coded slice data partition C
	NALIDRSlice       NALType = 5  // coded slice of an IDR picture
	NALSEI            NALType = 6  // supplemental enhancement information
	NALSPS            NALType = 7  // sequence parameter set
	NALPPS            NALType = 8  // picture parameter set
	NALAUD            NALType = 9  // access unit delimiter
	NALEndOfSequence  NALType = 10 // end of sequence
	NALEndOfStream    NALType = 11 // end of stream
	NALFiller         NALType = 12 // filler data
	NALSPSExtension   NALType = 13 // sequence parameter set extension
	NALPrefix         NALType = 14 // prefix NAL unit (scalable and multiview)
	NALSubsetSPS      NALType = 15 // subset sequence parameter set
	NALAuxiliarySlice NALType = 19 // slice of an auxiliary picture
	NALSliceExtension NALType = 20 // slice extension (scalable and multiview)
)

// IsSlice reports whether t is a slice of a primary or redundant picture that
// this package parses: types 1 and 5. Data partitions, auxiliary pictures and
// the slices of the scalable and multiview extensions are not.
func (t NALType) IsSlice() bool { return t == NALSlice || t == NALIDRSlice }

// NAL is one NAL unit (clause 7.3.1).
type NAL struct {
	// RefIDC is nal_ref_idc; 0 marks a unit of a non-reference picture.
	RefIDC uint8
	// Type is nal_unit_type.
	Type NALType
	// Data is the whole unit as stored: the header byte and then the payload,
	// emulation prevention bytes included. It is a view of the input.
	Data []byte
	// Offset is the position of Data[0] in the input that was split.
	Offset int
}

// IsSlice reports whether the unit is a slice to decode; see [NALType.IsSlice].
func (n NAL) IsSlice() bool { return n.Type.IsSlice() }

// ParseNAL reads the header byte of a NAL unit. It refers to data rather than
// copying it. An empty unit, or one with forbidden_zero_bit set, is an
// ErrFormat error.
func ParseNAL(data []byte) (NAL, error) {
	if len(data) == 0 {
		return NAL{}, formatError("empty NAL unit")
	}
	if data[0]&0x80 != 0 {
		return NAL{}, formatError("forbidden_zero_bit is set")
	}
	return NAL{RefIDC: data[0] >> 5 & 3, Type: NALType(data[0] & 0x1f), Data: data}, nil
}

// AppendNALs splits a packet whose NAL units each follow a big-endian length of
// lengthSize bytes (1 to 4), as containers store them, and appends the units to
// dst. Zero lengths are skipped. On a damaged packet it returns the units
// before the damage along with the error.
func AppendNALs(dst []NAL, packet []byte, lengthSize int) ([]NAL, error) {
	if lengthSize < 1 || lengthSize > 4 {
		return dst, formatError("NAL length size %d", lengthSize)
	}
	for off := 0; off < len(packet); {
		if len(packet)-off < lengthSize {
			return dst, formatError("packet ends inside a NAL length")
		}
		var n uint64
		for _, b := range packet[off : off+lengthSize] {
			n = n<<8 | uint64(b)
		}
		off += lengthSize
		if n > uint64(len(packet)-off) {
			return dst, formatError("NAL length %d passes the end of the packet", n)
		}
		if n == 0 {
			continue
		}
		end := off + int(n)
		nal, err := ParseNAL(packet[off:end:end])
		if err != nil {
			return dst, err
		}
		nal.Offset = off
		dst = append(dst, nal)
		off = end
	}
	return dst, nil
}

// nextStartCode returns the position of the next 00 00 01 at or after from, or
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
// first start code and the zero bytes that trail a unit are ignored. A unit
// with forbidden_zero_bit set ends the split with an error.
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
// (00 00 01), the form hardware decoders read. For each slice among them it
// appends to offsets the index in the returned buffer of the slice's start
// code; the NAL header byte is three bytes further on.
func AppendAnnexB(dst []byte, offsets []int, nals []NAL) ([]byte, []int) {
	for _, n := range nals {
		if n.Type.IsSlice() {
			offsets = append(offsets, len(dst))
		}
		dst = append(dst, 0, 0, 1)
		dst = append(dst, n.Data...)
	}
	return dst, offsets
}
