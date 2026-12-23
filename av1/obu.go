package av1

import (
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
	"recursiveai.org/go/onemedia/internal/core"
)

var (
	// ErrFormat reports data that breaks the rules of the specification.
	ErrFormat = core.ErrFormat
	// ErrLimit reports data that needs more than the package allows.
	ErrLimit = core.ErrLimit
)

func formatError(format string, args ...any) error {
	return fmt.Errorf("%w: av1: "+format, append([]any{ErrFormat}, args...)...)
}

// OBUType is obu_type (clause 6.2.2).
type OBUType uint8

// The OBU types. The other values are reserved and ignored.
const (
	OBUSequenceHeader       OBUType = 1
	OBUTemporalDelimiter    OBUType = 2
	OBUFrameHeader          OBUType = 3
	OBUTileGroup            OBUType = 4
	OBUMetadata             OBUType = 5
	OBUFrame                OBUType = 6
	OBURedundantFrameHeader OBUType = 7
	OBUTileList             OBUType = 8
	OBUPadding              OBUType = 15
)

// OBU is one open bitstream unit (clause 5.3).
type OBU struct {
	Type         OBUType
	HasExtension bool  // obu_extension_flag
	HasSizeField bool  // obu_has_size_field
	TemporalID   uint8 // temporal_id, 0 without an extension
	SpatialID    uint8 // spatial_id, 0 without an extension
	// Offset is where the unit's header starts in the data it was read from,
	// and PayloadOffset where Data starts.
	Offset, PayloadOffset int
	// Data is the payload, the obu_size bytes after the header and size. It is
	// a view of the data it was read from.
	Data []byte
}

// ParseOBU reads the unit at the start of data and returns the number of bytes
// it takes. A unit without a size field takes all of data.
func ParseOBU(data []byte) (OBU, int, error) {
	var o OBU
	r := bits.NewReader(data)
	if r.Flag() {
		return o, 0, formatError("obu_forbidden_bit is set")
	}
	o.Type = OBUType(r.U(4))
	o.HasExtension = r.Flag()
	o.HasSizeField = r.Flag()
	r.Skip(1) // obu_reserved_1bit
	if o.HasExtension {
		o.TemporalID = uint8(r.U(3))
		o.SpatialID = uint8(r.U(2))
		r.Skip(3)
	}
	var size uint32
	if o.HasSizeField {
		size = r.LEB128()
	}
	if err := r.Err(); err != nil {
		return OBU{}, 0, fmt.Errorf("av1: OBU header: %w", err)
	}
	start := r.Pos() / 8
	end := len(data)
	if o.HasSizeField {
		if uint64(size) > uint64(len(data)-start) {
			return OBU{}, 0, formatError("obu_size %d with %d bytes left", size, len(data)-start)
		}
		end = start + int(size)
	}
	o.PayloadOffset = start
	o.Data = data[start:end]
	return o, end, nil
}

// AppendOBUs appends to dst the units of data, in the low overhead bitstream
// format of clause 5.2: a packet of an MP4 or Matroska track, or the
// configOBUs of a configuration record. Offsets count from the start of data.
// On an error, dst holds the units before the bad one.
func AppendOBUs(dst []OBU, data []byte) ([]OBU, error) {
	for pos := 0; pos < len(data); {
		o, n, err := ParseOBU(data[pos:])
		if err != nil {
			return dst, err
		}
		o.Offset = pos
		o.PayloadOffset += pos
		dst = append(dst, o)
		pos += n
	}
	return dst, nil
}
