package vp9

import (
	"encoding/binary"

	"recursiveai.org/go/onemedia/internal/bits"
)

// refState is what a header needs to know of the frame in a reference entry.
// The zero value is an empty entry.
type refState struct {
	width, height             int
	renderWidth, renderHeight int
	color                     ColorConfig
}

// state is what carries over from one frame header to the next.
type state struct {
	color         ColorConfig // BitDepth 0 before the first is known
	filter        InterpolationFilter
	refDeltas     [MaxRefFrames]int8
	modeDeltas    [2]int8
	seg           Segmentation // only the parts that persist
	width, height int          // of the last frame decoded, 0 before the first
	shown         bool         // its show_frame
}

// Parser reads the frame headers of one stream, in decoding order. The zero
// value is ready to use.
type Parser struct {
	refs    [NumRefFrames]refState
	last    state
	started bool
	config  Config // the last record given
}

// Reset forgets the stream, as before a seek. What [Parser.AddConfig] gave is
// kept.
func (p *Parser) Reset() {
	c := p.config
	*p = Parser{}
	// The zero Config, when none was given, adds nothing.
	_ = p.AddConfig(c)
}

// AddConfig takes the track's configuration record. Its bit depth and
// subsampling stand in until a key or intra-only frame gives a colour
// configuration, which only matters when decoding starts elsewhere. A record of
// another stream than the frames is overruled by them. The error is nil for
// every record today.
func (p *Parser) AddConfig(c Config) error {
	p.start()
	if c.BitDepth != 8 && c.BitDepth != 10 && c.BitDepth != 12 {
		return nil
	}
	p.config = c
	p.config.CodecInitializationData = nil // a view of the caller's record
	if p.last.color.BitDepth != 0 {
		return nil
	}
	color := ColorConfig{BitDepth: c.BitDepth, SubsamplingX: 1, SubsamplingY: 1}
	switch c.ChromaSubsampling {
	case 2:
		color.SubsamplingY = 0
	case 3:
		color.SubsamplingX, color.SubsamplingY = 0, 0
	}
	color.ColorRange = c.VideoFullRange
	p.last.color = color
	return nil
}

func (p *Parser) start() {
	if p.started {
		return
	}
	p.started = true
	p.last.setupPastIndependence()
	for i := range p.last.seg.TreeProbs {
		p.last.seg.TreeProbs[i] = 255
	}
	p.last.seg.PredProb = [3]uint8{255, 255, 255}
}

// setupPastIndependence does the part of setup_past_independence() that lives
// in headers (clause 7.2). The probability tables and the segmentation map are
// the decoder's.
func (s *state) setupPastIndependence() {
	s.seg.FeatureEnabled = [MaxSegments][SegLvlMax]bool{}
	s.seg.FeatureData = [MaxSegments][SegLvlMax]int16{}
	s.seg.AbsOrDelta = false
	s.refDeltas = [MaxRefFrames]int8{1, 0, -1, -1}
	s.modeDeltas = [2]int8{}
}

// Parse reads the header of a frame and finds its tiles, filling f, whose
// Tiles slice it reuses. On an error the Parser is as before the call and f
// holds nothing of use.
//
// A frame that takes its size from a reference that is missing gets the size of
// the frame decoded before; with none, after a Reset, Parse fails, as the frame
// cannot be decoded.
func (p *Parser) Parse(c CodedFrame, f *Frame) error {
	p.start()
	tiles := f.Tiles[:0]
	*f = Frame{Data: c.Data, Offset: c.Offset, Tiles: tiles}
	s := p.last
	h := &f.Header
	r := bits.NewReader(c.Data)
	if err := p.header(&r, h, &s); err != nil {
		return err
	}
	f.UncompressedHeaderSize = (r.Pos() + 7) / 8
	if h.ShowExistingFrame {
		return nil
	}
	if err := f.tiles(); err != nil {
		f.UncompressedHeaderSize = 0 // so that Begin refuses the frame
		return err
	}
	p.commit(h, &s)
	return nil
}

func (p *Parser) header(r *bits.Reader, h *FrameHeader, s *state) error {
	h.SizeFromRef = -1
	if m := r.U(2); m != 2 && r.Err() == nil {
		return formatError("frame_marker is %d", m)
	}
	low := r.U(1)
	h.Profile = uint8(r.U(1)<<1 | low)
	if h.Profile == 3 && r.Flag() {
		return formatError("reserved_zero is set")
	}
	h.ShowExistingFrame = r.Flag()
	if h.ShowExistingFrame {
		h.FrameToShowMapIdx = uint8(r.U(3))
		ref := &p.refs[h.FrameToShowMapIdx]
		h.FrameType = NonKeyFrame
		h.FrameWidth, h.FrameHeight = ref.width, ref.height
		h.RenderWidth, h.RenderHeight = ref.renderWidth, ref.renderHeight
		h.ColorConfig = ref.color
		return r.Err()
	}
	h.FrameType = FrameType(r.U(1))
	h.ShowFrame = r.Flag()
	h.ErrorResilientMode = r.Flag()
	var color bool // the frame codes or implies a colour configuration
	if h.FrameType == KeyFrame {
		if err := syncCode(r); err != nil {
			return err
		}
		if err := colorConfig(r, h.Profile, &s.color); err != nil {
			return err
		}
		color = true
		frameSize(r, h)
		renderSize(r, h)
		h.RefreshFrameFlags = 0xff
	} else {
		if !h.ShowFrame {
			h.IntraOnly = r.Flag()
		}
		if !h.ErrorResilientMode {
			h.ResetFrameContext = uint8(r.U(2))
		}
		if h.IntraOnly {
			if err := syncCode(r); err != nil {
				return err
			}
			if h.Profile > 0 {
				if err := colorConfig(r, h.Profile, &s.color); err != nil {
					return err
				}
			} else {
				s.color.ColorSpace, s.color.BitDepth = CSBT601, 8
				s.color.SubsamplingX, s.color.SubsamplingY = 1, 1
			}
			color = true
			h.RefreshFrameFlags = uint8(r.U(8))
			frameSize(r, h)
			renderSize(r, h)
		} else {
			h.RefreshFrameFlags = uint8(r.U(8))
			for i := range h.RefFrameIdx {
				h.RefFrameIdx[i] = uint8(r.U(3))
				h.RefFrameSignBias |= uint8(r.U(1)) << (LastFrame + i)
			}
			if err := p.frameSizeWithRefs(r, h, s); err != nil {
				return err
			}
			h.AllowHighPrecisionMV = r.Flag()
			if r.Flag() { // is_filter_switchable
				s.filter = Switchable
			} else {
				// literal_to_type (clause 6.2.7).
				s.filter = [4]InterpolationFilter{EighttapSmooth, Eighttap, EighttapSharp, Bilinear}[r.U(2)]
			}
		}
	}
	if !color && s.color.BitDepth == 0 {
		// Decoding started at an inter frame: take what the profile implies.
		s.color = ColorConfig{BitDepth: 8, SubsamplingX: 1, SubsamplingY: 1}
		if h.Profile >= 2 {
			s.color.BitDepth = 10
		}
		if h.Profile&1 != 0 {
			s.color.SubsamplingX, s.color.SubsamplingY = 0, 0
		}
	}
	h.ColorConfig = s.color
	h.InterpolationFilter = s.filter

	if !h.ErrorResilientMode {
		h.RefreshFrameContext = r.Flag()
		h.FrameParallelDecodingMode = r.Flag()
	} else {
		h.FrameParallelDecodingMode = true
	}
	h.FrameContextIdx = uint8(r.U(2))
	if h.PastIndependent() {
		s.setupPastIndependence()
	}

	loopFilterParams(r, &h.LoopFilter, s)
	q := &h.Quantization
	q.BaseQIdx = uint8(r.U(8))
	q.DeltaQYDc = deltaQ(r)
	q.DeltaQUvDc = deltaQ(r)
	q.DeltaQUvAc = deltaQ(r)
	segmentationParams(r, &h.Segmentation, &s.seg)
	if err := tileInfo(r, h); err != nil {
		return err
	}
	h.HeaderSizeInBytes = uint16(r.U(16))
	if err := r.Err(); err != nil {
		return err
	}
	if h.HeaderSizeInBytes == 0 {
		return formatError("header_size_in_bytes is 0")
	}
	// clause 7.2.6: LastWidth, LastHeight and LastShowFrame are those of the
	// last frame that had a size.
	h.UsePrevFrameMVs = h.FrameWidth == s.width && h.FrameHeight == s.height && s.shown &&
		!h.ErrorResilientMode && !h.IsIntra()
	return nil
}

func syncCode(r *bits.Reader) error {
	if c := r.U(24); c != 0x498342 && r.Err() == nil {
		return formatError("frame_sync_code is %#06x", c)
	}
	return r.Err()
}

func colorConfig(r *bits.Reader, profile uint8, c *ColorConfig) error {
	c.BitDepth = 8
	if profile >= 2 {
		c.BitDepth = 10
		if r.Flag() { // ten_or_twelve_bit
			c.BitDepth = 12
		}
	}
	c.ColorSpace = ColorSpace(r.U(3))
	odd := profile&1 != 0
	var reserved bool
	if c.ColorSpace != CSRGB {
		c.ColorRange = r.Flag()
		c.SubsamplingX, c.SubsamplingY = 1, 1
		if odd {
			c.SubsamplingX = uint8(r.U(1))
			c.SubsamplingY = uint8(r.U(1))
			reserved = r.Flag()
		}
	} else {
		c.ColorRange = true
		if !odd {
			return formatError("RGB colour in profile %d", profile)
		}
		c.SubsamplingX, c.SubsamplingY = 0, 0
		reserved = r.Flag()
	}
	if reserved {
		return formatError("reserved_zero is set")
	}
	return r.Err()
}

func frameSize(r *bits.Reader, h *FrameHeader) {
	h.FrameWidth = int(r.U(16)) + 1
	h.FrameHeight = int(r.U(16)) + 1
}

func renderSize(r *bits.Reader, h *FrameHeader) {
	h.RenderAndFrameSizeDiffer = r.Flag()
	if h.RenderAndFrameSizeDiffer {
		h.RenderWidth = int(r.U(16)) + 1
		h.RenderHeight = int(r.U(16)) + 1
	} else {
		h.RenderWidth, h.RenderHeight = h.FrameWidth, h.FrameHeight
	}
}

func (p *Parser) frameSizeWithRefs(r *bits.Reader, h *FrameHeader, s *state) error {
	for i := range h.RefFrameIdx {
		if r.Flag() { // found_ref
			h.SizeFromRef = int8(i)
			ref := &p.refs[h.RefFrameIdx[i]]
			h.FrameWidth, h.FrameHeight = ref.width, ref.height
			if ref.width == 0 {
				h.FrameWidth, h.FrameHeight = s.width, s.height
				if s.width == 0 && r.Err() == nil {
					return formatError("frame size taken from a missing reference")
				}
			}
			break
		}
	}
	if h.SizeFromRef < 0 {
		frameSize(r, h)
	}
	renderSize(r, h)
	return nil
}

func loopFilterParams(r *bits.Reader, f *LoopFilter, s *state) {
	f.Level = uint8(r.U(6))
	f.Sharpness = uint8(r.U(3))
	f.DeltaEnabled = r.Flag()
	if f.DeltaEnabled {
		f.DeltaUpdate = r.Flag()
		if f.DeltaUpdate {
			for i := range s.refDeltas {
				if r.Flag() {
					f.UpdateRefDelta |= 1 << i
					s.refDeltas[i] = int8(r.S(6))
				}
			}
			for i := range s.modeDeltas {
				if r.Flag() {
					f.UpdateModeDelta |= 1 << i
					s.modeDeltas[i] = int8(r.S(6))
				}
			}
		}
	}
	f.RefDeltas, f.ModeDeltas = s.refDeltas, s.modeDeltas
}

func deltaQ(r *bits.Reader) int8 {
	if r.Flag() { // delta_coded
		return int8(r.S(4))
	}
	return 0
}

func readProb(r *bits.Reader) uint8 {
	if r.Flag() { // prob_coded
		return uint8(r.U(8))
	}
	return 255
}

// segmentationFeatureBits and segmentationFeatureSigned are the tables of
// clause 6.2.11.
var (
	segmentationFeatureBits   = [SegLvlMax]int{8, 6, 2, 0}
	segmentationFeatureSigned = [SegLvlMax]bool{true, true, false, false}
)

// segmentationParams reads the syntax into out and updates kept, the state
// that persists.
func segmentationParams(r *bits.Reader, out, kept *Segmentation) {
	enabled := r.Flag()
	var updateMap, temporal, updateData bool
	if enabled {
		updateMap = r.Flag()
		if updateMap {
			for i := range kept.TreeProbs {
				kept.TreeProbs[i] = readProb(r)
			}
			temporal = r.Flag()
			for i := range kept.PredProb {
				if temporal {
					kept.PredProb[i] = readProb(r)
				} else {
					kept.PredProb[i] = 255
				}
			}
		}
		updateData = r.Flag()
		if updateData {
			kept.AbsOrDelta = r.Flag()
			for i := range MaxSegments {
				for j := range SegLvlMax {
					v := int16(0)
					on := r.Flag()
					if on {
						v = int16(r.U(segmentationFeatureBits[j]))
						if segmentationFeatureSigned[j] && r.Flag() {
							v = -v
						}
					}
					kept.FeatureEnabled[i][j] = on
					kept.FeatureData[i][j] = v
				}
			}
		}
	}
	*out = *kept
	out.Enabled, out.UpdateMap, out.TemporalUpdate, out.UpdateData = enabled, updateMap, temporal, updateData
}

// Tile widths in superblocks (clause 3).
const (
	minTileWidthB64 = 4
	maxTileWidthB64 = 64
)

func tileInfo(r *bits.Reader, h *FrameHeader) error {
	sb64Cols := h.Sb64Cols()
	lo := 0
	for maxTileWidthB64<<lo < sb64Cols {
		lo++
	}
	hi := 1
	for sb64Cols>>hi >= minTileWidthB64 {
		hi++
	}
	hi--
	n := lo
	for n < hi && r.Flag() {
		n++
	}
	// clause 7.2.11: tile_cols_log2 is at most 6.
	if n > 6 {
		return formatError("tile_cols_log2 is %d", n)
	}
	h.TileInfo.TileColsLog2 = uint8(n)
	if r.Flag() {
		h.TileInfo.TileRowsLog2 = 1 + uint8(r.U(1))
	}
	return nil
}

// tiles checks that the frame holds its headers and finds the tiles (clause
// 6.4).
func (f *Frame) tiles() error {
	h := &f.Header
	start := f.UncompressedHeaderSize + int(h.HeaderSizeInBytes)
	if start > len(f.Data) {
		return formatError("compressed header of %d bytes passes the end of the frame", h.HeaderSizeInBytes)
	}
	f.TileDataOffset = f.Offset + start
	rows, cols := 1<<h.TileInfo.TileRowsLog2, 1<<h.TileInfo.TileColsLog2
	data, pos := f.Data, start
	for row := range rows {
		for col := range cols {
			var size int
			if row == rows-1 && col == cols-1 {
				size = len(data) - pos
			} else {
				if len(data)-pos < 4 {
					return formatError("frame ends before the size of a tile")
				}
				n := binary.BigEndian.Uint32(data[pos:])
				pos += 4
				if uint64(n) > uint64(len(data)-pos) {
					return formatError("tile of %d bytes passes the end of the frame", n)
				}
				size = int(n)
			}
			// clause 9.2.1: the Boolean decoder needs at least one byte.
			if size < 1 {
				return formatError("empty tile")
			}
			f.Tiles = append(f.Tiles, Tile{Offset: f.Offset + pos, Size: size, Row: row, Col: col})
			pos += size
		}
	}
	return nil
}

// commit keeps what the next headers need of a frame.
func (p *Parser) commit(h *FrameHeader, s *state) {
	newFormat := differentFormat(p.last.color, s.color)
	s.width, s.height, s.shown = h.FrameWidth, h.FrameHeight, h.ShowFrame
	p.last = *s
	ref := refState{
		width: h.FrameWidth, height: h.FrameHeight,
		renderWidth: h.RenderWidth, renderHeight: h.RenderHeight,
		color: h.ColorConfig,
	}
	for i := range p.refs {
		switch {
		case h.RefreshFrameFlags>>i&1 != 0:
			p.refs[i] = ref
		case h.IsIntra() && newFormat:
			p.refs[i] = refState{}
		}
	}
	if !h.IsIntra() {
		// A missing reference stands, from now on, for a picture of this
		// frame's size, as in the Tracker.
		for _, i := range h.RefFrameIdx {
			if p.refs[i].width == 0 {
				p.refs[i] = ref
			}
		}
	}
}

// differentFormat reports whether pictures of the two configurations cannot
// reference each other.
func differentFormat(a, b ColorConfig) bool {
	return a.BitDepth != b.BitDepth || a.SubsamplingX != b.SubsamplingX || a.SubsamplingY != b.SubsamplingY
}
