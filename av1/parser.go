package av1

import (
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
)

// refState is what the parser keeps of the frame in a reference entry: the
// parts of the reference frame update process (clause 7.20) that later headers
// read.
type refState struct {
	valid         bool // RefValid
	frameType     FrameType
	frameID       uint32
	upscaledWidth int
	frameHeight   int
	renderWidth   int
	renderHeight  int
	orderHint     uint8
	gm            [NumRefFrames][6]int32
	refDeltas     [NumRefFrames]int8
	modeDeltas    [2]int8
	enabled       [MaxSegments][SegLvlMax]bool
	data          [MaxSegments][SegLvlMax]int16
	grain         FilmGrain
}

// Parser reads the OBUs of a stream in order: it holds the sequence header and
// what the headers of later frames take from the reference frames. The zero
// value is ready to use.
type Parser struct {
	// OperatingPoint selects one of the sequence header's operating points; the
	// units of layers outside it are dropped (clause 5.3.1). The default, 0,
	// is the stream's preferred one, normally every layer. A number the
	// sequence header does not have counts as 0.
	OperatingPoint int

	seq     *SequenceHeader
	refs    [NumRefFrames]refState
	pending *Frame // a frame whose tiles are not all read
}

// Sequence returns the sequence header in effect, or nil before the first.
func (p *Parser) Sequence() *SequenceHeader { return p.seq }

// Reset forgets every reference frame and any frame partly read, as before a
// seek. The sequence header and OperatingPoint are kept.
func (p *Parser) Reset() {
	p.refs = [NumRefFrames]refState{}
	p.pending = nil
}

// AddConfig reads the sequence header of a configuration record.
func (p *Parser) AddConfig(c Config) error {
	for data := c.ConfigOBUs; len(data) > 0; {
		o, n, err := ParseOBU(data)
		if err != nil {
			return err
		}
		if o.Type == OBUSequenceHeader {
			if err := p.sequence(o.Data); err != nil {
				return err
			}
		}
		data = data[n:]
	}
	return nil
}

func (p *Parser) sequence(payload []byte) error {
	var s SequenceHeader
	if err := parseSequence(payload, &s); err != nil {
		return err
	}
	if p.seq == nil || *p.seq != s {
		c := new(SequenceHeader)
		*c = s
		p.seq = c
		p.pending = nil
	}
	return nil
}

// Parse reads one OBU of a packet and collects the frame it belongs to in f,
// which the caller keeps from one call to the next. It reports true when f
// holds a whole frame: its header and every tile, or a header that shows an
// existing frame. The offsets in f count from the start of the data the OBUs
// were split from, so all the units of one frame must come from the same
// packet.
//
// Sequence headers and temporal delimiters update the parser; padding,
// metadata (see [ParseMetadata]), tile lists, reserved types and units of
// layers outside the operating point are ignored, as are redundant copies of a
// frame header. A frame left incomplete when the next one starts is dropped,
// and refreshes no entry; what its header told of lost references is kept.
//
// After an error the frame in progress is dropped and parsing may continue
// with the next unit.
func (p *Parser) Parse(o OBU, f *Frame) (bool, error) {
	if o.HasExtension && p.seq != nil && o.Type != OBUSequenceHeader && o.Type != OBUTemporalDelimiter {
		op := p.OperatingPoint
		if op < 0 || op > int(p.seq.OperatingPointsCntMinus1) {
			op = 0
		}
		if idc := p.seq.OperatingPoints[op].IDC; idc != 0 &&
			(idc>>o.TemporalID&1 == 0 || idc>>(o.SpatialID+8)&1 == 0) {
			return false, nil
		}
	}
	switch o.Type {
	case OBUSequenceHeader:
		return false, p.sequence(o.Data)
	case OBUTemporalDelimiter:
		p.pending = nil
	case OBUFrameHeader, OBUFrame:
		return p.frame(o, f)
	case OBUTileGroup:
		if p.pending == nil {
			return false, formatError("tile group without a frame header")
		}
		if p.pending != f {
			p.pending = nil
			return false, formatError("tile group for another Frame")
		}
		return p.tileGroup(o.Data, o.PayloadOffset, f)
	}
	return false, nil
}

func (p *Parser) frame(o OBU, f *Frame) (bool, error) {
	p.pending = nil
	if p.seq == nil {
		return false, formatError("frame header before any sequence header")
	}
	f.Sequence = p.seq
	f.Tiles = f.Tiles[:0]
	f.TemporalID, f.SpatialID = o.TemporalID, o.SpatialID
	f.HeaderOffset = o.Offset
	r := bits.NewReader(o.Data)
	p.uncompressedHeader(&r, f)
	if err := r.Err(); err != nil {
		return false, fmt.Errorf("av1: frame header: %w", err)
	}
	if o.Type == OBUFrame {
		if f.Header.ShowExistingFrame {
			return false, formatError("OBU_FRAME shows an existing frame")
		}
		r.Align() // byte_alignment()
	}
	if !f.Header.ShowExistingFrame {
		p.lose(f.Sequence, &f.Header)
	}
	n := len(o.Data)
	if o.Type == OBUFrame {
		n = r.Pos() / 8
	}
	f.HeaderSize = o.PayloadOffset - o.Offset + n
	if f.Header.ShowExistingFrame {
		p.refresh(&f.Header)
		return true, nil
	}
	p.pending = f
	if o.Type == OBUFrame {
		return p.tileGroup(o.Data[n:], o.PayloadOffset+n, f)
	}
	return false, nil
}

// lose keeps what a header has told of lost references (clauses 5.9.2 and
// 5.9.4): an entry it found unusable has RefValid 0 until a frame refreshes it,
// for the later headers too, and an entry whose ref_order_hint differed takes
// that order hint, as the frame it should hold is the one later headers count
// from. A shown key frame replaces every entry, and only once it is whole.
func (p *Parser) lose(s *SequenceHeader, h *FrameHeader) {
	if h.FrameType == KeyFrame && h.ShowFrame {
		return
	}
	sent := h.ErrorResilientMode && s.EnableOrderHint && (!h.IsIntra() || h.RefreshFrameFlags != allFrames)
	for i := range p.refs {
		if h.ValidRefs>>i&1 == 0 {
			p.refs[i].valid = false
		}
		if sent {
			p.refs[i].orderHint = h.RefOrderHint[i]
		}
	}
}

// tileGroup reads tile_group_obu() of clause 5.11.1, without decoding tiles.
func (p *Parser) tileGroup(data []byte, offset int, f *Frame) (bool, error) {
	ti := &f.Header.TileInfo
	num := ti.NumTiles()
	r := bits.NewReader(data)
	start, end := 0, num-1
	if num > 1 && r.Flag() {
		n := ti.TileColsLog2 + ti.TileRowsLog2
		start, end = int(r.U(n)), int(r.U(n))
	}
	r.Align()
	if err := r.Err(); err != nil {
		p.pending = nil
		return false, fmt.Errorf("av1: tile group: %w", err)
	}
	if start != len(f.Tiles) || end < start || end >= num {
		p.pending = nil
		return false, formatError("tile group of tiles %d to %d, with %d of %d read", start, end, len(f.Tiles), num)
	}
	pos := r.Pos() / 8
	for i := start; i <= end; i++ {
		size := len(data) - pos
		if i != end {
			if size < ti.TileSizeBytes {
				p.pending = nil
				return false, formatError("tile %d: no room for its size", i)
			}
			var v uint64
			for k := range ti.TileSizeBytes {
				v |= uint64(data[pos+k]) << (8 * k)
			}
			pos += ti.TileSizeBytes
			if v >= uint64(len(data)-pos) {
				p.pending = nil
				return false, formatError("tile %d of %d bytes with %d left", i, v+1, len(data)-pos)
			}
			size = int(v) + 1
		}
		if size <= 0 {
			p.pending = nil
			return false, formatError("tile %d is empty", i)
		}
		f.Tiles = append(f.Tiles, Tile{Offset: offset + pos, Size: size, Row: i / ti.TileCols, Col: i % ti.TileCols})
		pos += size
	}
	if end != num-1 {
		return false, nil
	}
	p.pending = nil
	p.refresh(&f.Header)
	return true, nil
}

// refresh is the reference frame update process of clause 7.20, with the
// reference frame loading process of 7.21 for a shown key frame.
func (p *Parser) refresh(h *FrameHeader) {
	if h.RefreshFrameFlags == 0 {
		return
	}
	var s refState
	if h.ShowExistingFrame {
		s = p.refs[h.FrameToShowMapIdx]
	} else {
		s = refState{
			valid:         true,
			frameType:     h.FrameType,
			frameID:       h.CurrentFrameID,
			upscaledWidth: h.UpscaledWidth,
			frameHeight:   h.FrameHeight,
			renderWidth:   h.RenderWidth,
			renderHeight:  h.RenderHeight,
			orderHint:     h.OrderHint,
			gm:            h.GlobalMotion.GmParams,
			refDeltas:     h.LoopFilter.RefDeltas,
			modeDeltas:    h.LoopFilter.ModeDeltas,
			enabled:       h.Segmentation.FeatureEnabled,
			data:          h.Segmentation.FeatureData,
			grain:         h.FilmGrain,
		}
	}
	for i := range p.refs {
		if h.RefreshFrameFlags>>i&1 != 0 {
			p.refs[i] = s
		}
	}
}
