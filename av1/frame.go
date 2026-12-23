package av1

import (
	"recursiveai.org/go/onemedia/internal/bits"
)

// uncompressedHeader reads uncompressed_header() of clause 5.9.2 into
// f.Header. Errors stay in r; every loop is bounded by a constant or checks it.
func (p *Parser) uncompressedHeader(r *bits.Reader, f *Frame) {
	s := f.Sequence
	h := &f.Header
	*h = FrameHeader{PrimaryRefFrame: PrimaryRefNone, FoundRef: -1, SuperresDenom: superresNum}
	idLen := s.FrameIDLength()
	if s.ReducedStillPictureHeader {
		h.FrameType, h.ShowFrame = KeyFrame, true
	} else {
		h.ShowExistingFrame = r.Flag()
		if h.ShowExistingFrame {
			p.showExisting(r, f)
			return
		}
		h.FrameType = FrameType(r.U(2))
		h.ShowFrame = r.Flag()
		if h.ShowFrame && s.DecoderModelInfoPresentFlag && !s.TimingInfo.EqualPictureInterval {
			h.FramePresentationTime = r.U(int(s.DecoderModelInfo.FramePresentationTimeLengthMinus1) + 1)
		}
		if h.ShowFrame {
			h.ShowableFrame = h.FrameType != KeyFrame
		} else {
			h.ShowableFrame = r.Flag()
		}
		if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
			h.ErrorResilientMode = true
		} else {
			h.ErrorResilientMode = r.Flag()
		}
	}
	intra := h.IsIntra()
	// RefValid and RefOrderHint as this frame sees them. They become the
	// parser's state only through the refresh of a whole frame.
	var valid [NumRefFrames]bool
	var hints [NumRefFrames]uint8
	if !(h.FrameType == KeyFrame && h.ShowFrame) {
		for i := range p.refs {
			valid[i], hints[i] = p.refs[i].valid, p.refs[i].orderHint
		}
	}
	h.DisableCdfUpdate = r.Flag()
	if s.SeqForceScreenContentTools == SelectScreenContentTools {
		h.AllowScreenContentTools = r.Flag()
	} else {
		h.AllowScreenContentTools = s.SeqForceScreenContentTools != 0
	}
	if h.AllowScreenContentTools {
		if s.SeqForceIntegerMV == SelectIntegerMV {
			h.ForceIntegerMV = r.Flag()
		} else {
			h.ForceIntegerMV = s.SeqForceIntegerMV != 0
		}
	}
	if intra {
		h.ForceIntegerMV = true
	}
	if s.FrameIDNumbersPresentFlag {
		h.CurrentFrameID = r.U(idLen)
		p.markRefFrames(s, h.CurrentFrameID, &valid)
	}
	switch {
	case h.FrameType == SwitchFrame:
		h.FrameSizeOverrideFlag = true
	case !s.ReducedStillPictureHeader:
		h.FrameSizeOverrideFlag = r.Flag()
	}
	h.OrderHint = uint8(r.U(s.OrderHintBits()))
	if !intra && !h.ErrorResilientMode {
		h.PrimaryRefFrame = uint8(r.U(3))
	}
	if s.DecoderModelInfoPresentFlag {
		h.BufferRemovalTimePresentFlag = r.Flag()
		if h.BufferRemovalTimePresentFlag {
			for i := 0; i <= int(s.OperatingPointsCntMinus1); i++ {
				op := &s.OperatingPoints[i]
				if !op.DecoderModelPresentForThisOp {
					continue
				}
				if op.IDC == 0 || (op.IDC>>f.TemporalID&1 != 0 && op.IDC>>(f.SpatialID+8)&1 != 0) {
					h.BufferRemovalTime[i] = r.U(int(s.DecoderModelInfo.BufferRemovalTimeLengthMinus1) + 1)
				}
			}
		}
	}
	if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
		h.RefreshFrameFlags = allFrames
	} else {
		h.RefreshFrameFlags = uint8(r.U(8))
	}
	if h.FrameType == IntraOnlyFrame && h.RefreshFrameFlags == allFrames {
		r.Fail(formatError("intra only frame refreshes every entry"))
	}
	if (!intra || h.RefreshFrameFlags != allFrames) && h.ErrorResilientMode && s.EnableOrderHint {
		for i := range NumRefFrames {
			h.RefOrderHint[i] = uint8(r.U(s.OrderHintBits()))
			if h.RefOrderHint[i] != hints[i] {
				// The frame was lost: its order hint is known, its
				// picture is not.
				valid[i], hints[i] = false, h.RefOrderHint[i]
			}
		}
	}
	for i := range valid {
		if valid[i] {
			h.ValidRefs |= 1 << i
		}
	}
	if intra {
		p.frameSize(r, s, h)
		renderSize(r, h)
		if h.AllowScreenContentTools && h.UpscaledWidth == h.FrameWidth {
			h.AllowIntraBC = r.Flag()
		}
	} else {
		if s.EnableOrderHint {
			h.FrameRefsShortSignaling = r.Flag()
			if h.FrameRefsShortSignaling {
				h.LastFrameIdx = uint8(r.U(3))
				h.GoldFrameIdx = uint8(r.U(3))
				setFrameRefs(s, h, &hints)
			}
		}
		for i := range RefsPerFrame {
			if !h.FrameRefsShortSignaling {
				h.RefFrameIdx[i] = uint8(r.U(3))
			}
			if s.FrameIDNumbersPresentFlag {
				h.DeltaFrameIDMinus1[i] = r.U(int(s.DeltaFrameIDLengthMinus2) + 2)
				m := uint32(1) << idLen
				h.ExpectedFrameID[i] = (h.CurrentFrameID + m - (h.DeltaFrameIDMinus1[i] + 1)) % m
			}
		}
		if h.FrameSizeOverrideFlag && !h.ErrorResilientMode {
			p.frameSizeWithRefs(r, s, h)
		} else {
			p.frameSize(r, s, h)
			renderSize(r, h)
		}
		if !h.ForceIntegerMV {
			h.AllowHighPrecisionMV = r.Flag()
		}
		h.IsFilterSwitchable = r.Flag()
		if h.IsFilterSwitchable {
			h.InterpolationFilter = Switchable
		} else {
			h.InterpolationFilter = InterpolationFilter(r.U(2))
		}
		h.IsMotionModeSwitchable = r.Flag()
		if !h.ErrorResilientMode && s.EnableRefFrameMVs {
			h.UseRefFrameMVs = r.Flag()
		}
		for i := range RefsPerFrame {
			hint := hints[h.RefFrameIdx[i]]
			h.OrderHints[LastFrame+i] = hint
			if s.RelativeDist(int(hint), int(h.OrderHint)) > 0 {
				h.RefFrameSignBias |= 1 << (LastFrame + i)
			}
		}
	}
	if s.ReducedStillPictureHeader || h.DisableCdfUpdate {
		h.DisableFrameEndUpdateCdf = true
	} else {
		h.DisableFrameEndUpdateCdf = r.Flag()
	}

	// setup_past_independence() or load_previous().
	h.GlobalMotion = identityMotion()
	prevGm := h.GlobalMotion.GmParams
	h.LoopFilter.RefDeltas = [NumRefFrames]int8{1, 0, 0, 0, -1, 0, -1, -1}
	h.LoopFilter.DeltaEnabled = true
	if h.PrimaryRefFrame != PrimaryRefNone && valid[h.RefFrameIdx[h.PrimaryRefFrame]] {
		prev := &p.refs[h.RefFrameIdx[h.PrimaryRefFrame]]
		prevGm = prev.gm
		h.LoopFilter.RefDeltas, h.LoopFilter.ModeDeltas = prev.refDeltas, prev.modeDeltas
		h.Segmentation.FeatureEnabled, h.Segmentation.FeatureData = prev.enabled, prev.data
	}

	if r.Err() != nil {
		return
	}
	tileInfo(r, s, h)
	quantizationParams(r, s, &h.Quantization)
	segmentationParams(r, h)
	if h.Quantization.BaseQIdx > 0 {
		h.DeltaQPresent = r.Flag()
	}
	if h.DeltaQPresent {
		h.DeltaQRes = uint8(r.U(2))
		if !h.AllowIntraBC {
			h.DeltaLFPresent = r.Flag()
		}
		if h.DeltaLFPresent {
			h.DeltaLFRes = uint8(r.U(2))
			h.DeltaLFMulti = r.Flag()
		}
	}
	lossless := h.CodedLossless()
	loopFilterParams(r, s, h, lossless)
	cdefParams(r, s, h, lossless)
	lrParams(r, s, h, lossless && h.FrameWidth == h.UpscaledWidth)
	if !lossless {
		h.TxModeSelect = r.Flag()
		h.TxMode = TxModeLargest
		if h.TxModeSelect {
			h.TxMode = TxModeSelect
		}
	}
	if !intra {
		h.ReferenceSelect = r.Flag()
	}
	skipModeParams(r, s, h, &hints)
	if !intra && !h.ErrorResilientMode && s.EnableWarpedMotion {
		h.AllowWarpedMotion = r.Flag()
	}
	h.ReducedTxSet = r.Flag()
	if !intra {
		globalMotionParams(r, h, &prevGm)
	}
	p.filmGrainParams(r, s, h)
}

func (p *Parser) showExisting(r *bits.Reader, f *Frame) {
	s, h := f.Sequence, &f.Header
	h.FrameToShowMapIdx = uint8(r.U(3))
	if s.DecoderModelInfoPresentFlag && !s.TimingInfo.EqualPictureInterval {
		h.FramePresentationTime = r.U(int(s.DecoderModelInfo.FramePresentationTimeLengthMinus1) + 1)
	}
	if s.FrameIDNumbersPresentFlag {
		h.DisplayFrameID = r.U(s.FrameIDLength())
	}
	e := &p.refs[h.FrameToShowMapIdx]
	h.FrameType = InterFrame
	h.GlobalMotion = identityMotion()
	if !e.valid {
		return
	}
	h.ValidRefs = 1 << h.FrameToShowMapIdx
	h.FrameType = e.frameType
	if h.FrameType == KeyFrame {
		h.RefreshFrameFlags = allFrames
	}
	h.CurrentFrameID, h.OrderHint = e.frameID, e.orderHint
	h.UpscaledWidth, h.FrameWidth, h.FrameHeight = e.upscaledWidth, e.upscaledWidth, e.frameHeight
	h.RenderWidth, h.RenderHeight = e.renderWidth, e.renderHeight
	h.GlobalMotion.GmParams = e.gm
	h.LoopFilter.RefDeltas, h.LoopFilter.ModeDeltas = e.refDeltas, e.modeDeltas
	h.Segmentation.FeatureEnabled, h.Segmentation.FeatureData = e.enabled, e.data
	if s.FilmGrainParamsPresent {
		h.FilmGrain = e.grain // load_grain_params()
	}
}

// markRefFrames is mark_ref_frames() of clause 5.9.4.
func (p *Parser) markRefFrames(s *SequenceHeader, current uint32, valid *[NumRefFrames]bool) {
	idLen := s.FrameIDLength()
	diff := int64(1) << (int(s.DeltaFrameIDLengthMinus2) + 2)
	cur := int64(current)
	for i := range p.refs {
		id := int64(p.refs[i].frameID)
		if cur > diff {
			if id > cur || id < cur-diff {
				valid[i] = false
			}
		} else if id > cur && id < 1<<idLen+cur-diff {
			valid[i] = false
		}
	}
}

func (p *Parser) frameSize(r *bits.Reader, s *SequenceHeader, h *FrameHeader) {
	if h.FrameSizeOverrideFlag {
		h.FrameWidthMinus1 = r.U(int(s.FrameWidthBitsMinus1) + 1)
		h.FrameHeightMinus1 = r.U(int(s.FrameHeightBitsMinus1) + 1)
		h.FrameWidth, h.FrameHeight = int(h.FrameWidthMinus1)+1, int(h.FrameHeightMinus1)+1
	} else {
		h.FrameWidth, h.FrameHeight = s.MaxFrameWidth(), s.MaxFrameHeight()
	}
	superresParams(r, s, h)
}

func superresParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader) {
	if s.EnableSuperres {
		h.UseSuperres = r.Flag()
	}
	if h.UseSuperres {
		h.CodedDenom = uint8(r.U(3))
		h.SuperresDenom = int(h.CodedDenom) + superresDenomMin
	}
	h.UpscaledWidth = h.FrameWidth
	h.FrameWidth = (h.UpscaledWidth*superresNum + h.SuperresDenom/2) / h.SuperresDenom
}

func renderSize(r *bits.Reader, h *FrameHeader) {
	h.RenderAndFrameSizeDifferent = r.Flag()
	if h.RenderAndFrameSizeDifferent {
		h.RenderWidthMinus1 = uint16(r.U(16))
		h.RenderHeightMinus1 = uint16(r.U(16))
		h.RenderWidth, h.RenderHeight = int(h.RenderWidthMinus1)+1, int(h.RenderHeightMinus1)+1
	} else {
		h.RenderWidth, h.RenderHeight = h.UpscaledWidth, h.FrameHeight
	}
}

func (p *Parser) frameSizeWithRefs(r *bits.Reader, s *SequenceHeader, h *FrameHeader) {
	for i := range RefsPerFrame {
		if !r.Flag() { // found_ref
			continue
		}
		h.FoundRef = int8(i)
		e := &p.refs[h.RefFrameIdx[i]]
		h.FrameWidth, h.FrameHeight = e.upscaledWidth, e.frameHeight
		h.RenderWidth, h.RenderHeight = e.renderWidth, e.renderHeight
		if e.upscaledWidth == 0 {
			// The reference is missing and was never seen: take the
			// sequence's size, so that decoding can carry on.
			h.FrameWidth, h.FrameHeight = s.MaxFrameWidth(), s.MaxFrameHeight()
			h.RenderWidth, h.RenderHeight = h.FrameWidth, h.FrameHeight
		}
		superresParams(r, s, h)
		return
	}
	p.frameSize(r, s, h)
	renderSize(r, h)
}

// setFrameRefs is the set frame refs process of clause 7.8.
func setFrameRefs(s *SequenceHeader, h *FrameHeader, hints *[NumRefFrames]uint8) {
	var idx [RefsPerFrame]int
	for i := range idx {
		idx[i] = -1
	}
	var used [NumRefFrames]bool
	set := func(name, ref int) {
		if ref >= 0 {
			idx[name-LastFrame] = ref
			used[ref] = true
		}
	}
	set(LastFrame, int(h.LastFrameIdx))
	set(GoldenFrame, int(h.GoldFrameIdx))
	current := 1 << (s.OrderHintBits() - 1)
	var shifted [NumRefFrames]int
	for i := range shifted {
		shifted[i] = current + s.RelativeDist(int(hints[i]), int(h.OrderHint))
	}
	// find_latest_backward, find_earliest_backward and find_latest_forward.
	find := func(backward, latest bool) int {
		ref, best := -1, 0
		for i, hint := range shifted {
			if used[i] || (hint >= current) != backward {
				continue
			}
			if ref < 0 || (latest && hint >= best) || (!latest && hint < best) {
				ref, best = i, hint
			}
		}
		return ref
	}
	set(AltrefFrame, find(true, true))
	set(BwdrefFrame, find(true, false))
	set(Altref2Frame, find(true, false))
	for _, name := range [...]int{Last2Frame, Last3Frame, BwdrefFrame, Altref2Frame, AltrefFrame} {
		if idx[name-LastFrame] < 0 {
			set(name, find(false, true))
		}
	}
	earliest := 0
	for i := range shifted {
		if shifted[i] < shifted[earliest] {
			earliest = i
		}
	}
	for i := range idx {
		if idx[i] < 0 {
			idx[i] = earliest
		}
		h.RefFrameIdx[i] = uint8(idx[i])
	}
}

// tileLog2 is tile_log2(): the smallest k with blk<<k at least target.
func tileLog2(blk, target int) int {
	k := 0
	for blk<<k < target {
		k++
	}
	return k
}

// tileInfo reads tile_info() of clause 5.9.15.
func tileInfo(r *bits.Reader, s *SequenceHeader, h *FrameHeader) {
	t := &h.TileInfo
	miCols, miRows := h.MiCols(), h.MiRows()
	shift := 4
	if s.Use128x128Superblock {
		shift = 5
	}
	sbCols := (miCols + 1<<shift - 1) >> shift
	sbRows := (miRows + 1<<shift - 1) >> shift
	sbSize := shift + 2
	maxWidthSb := maxTileWidth >> sbSize
	maxAreaSb := maxTileArea >> (2 * sbSize)
	minLog2Cols := tileLog2(maxWidthSb, sbCols)
	maxLog2Cols := tileLog2(1, min(sbCols, MaxTileCols))
	maxLog2Rows := tileLog2(1, min(sbRows, MaxTileRows))
	minLog2Tiles := max(minLog2Cols, tileLog2(maxAreaSb, sbRows*sbCols))

	tooMany := func() { r.Fail(formatError("more than 64 tile columns or rows")) }
	// split cuts sbs superblocks into tiles of size, and returns how many.
	split := func(starts []uint32, sizes []uint16, sbs, size, end int) int {
		n := 0
		for start := 0; start < sbs; start += size {
			if n == len(sizes) {
				tooMany()
				break
			}
			starts[n] = uint32(start << shift)
			sizes[n] = uint16(min(size, sbs-start) - 1)
			n++
		}
		starts[n] = uint32(end)
		return n
	}
	// sent reads the tile sizes of a spacing that is not uniform.
	sent := func(starts []uint32, sizes []uint16, sbs, maxSb, end int) (n, widest int) {
		widest = 1
		for start := 0; start < sbs && r.Err() == nil; {
			if n == len(sizes) {
				tooMany()
				break
			}
			starts[n] = uint32(start << shift)
			sizes[n] = uint16(r.NS(uint32(min(sbs-start, maxSb))))
			size := int(sizes[n]) + 1
			widest = max(widest, size)
			start += size
			n++
		}
		starts[n] = uint32(end)
		return n, widest
	}

	t.UniformTileSpacingFlag = r.Flag()
	if t.UniformTileSpacingFlag {
		t.TileColsLog2 = minLog2Cols
		for t.TileColsLog2 < maxLog2Cols && r.Flag() {
			t.TileColsLog2++
		}
		width := (sbCols + 1<<t.TileColsLog2 - 1) >> t.TileColsLog2
		t.TileCols = split(t.MiColStarts[:], t.WidthInSbsMinus1[:], sbCols, width, miCols)
		t.TileRowsLog2 = max(minLog2Tiles-t.TileColsLog2, 0)
		for t.TileRowsLog2 < maxLog2Rows && r.Flag() {
			t.TileRowsLog2++
		}
		height := (sbRows + 1<<t.TileRowsLog2 - 1) >> t.TileRowsLog2
		t.TileRows = split(t.MiRowStarts[:], t.HeightInSbsMinus1[:], sbRows, height, miRows)
	} else {
		cols, widest := sent(t.MiColStarts[:], t.WidthInSbsMinus1[:], sbCols, maxWidthSb, miCols)
		t.TileCols, t.TileColsLog2 = cols, tileLog2(1, cols)
		if minLog2Tiles > 0 {
			maxAreaSb = (sbRows * sbCols) >> (minLog2Tiles + 1)
		} else {
			maxAreaSb = sbRows * sbCols
		}
		maxHeightSb := max(maxAreaSb/widest, 1)
		rows, _ := sent(t.MiRowStarts[:], t.HeightInSbsMinus1[:], sbRows, maxHeightSb, miRows)
		t.TileRows, t.TileRowsLog2 = rows, tileLog2(1, rows)
	}
	if t.TileColsLog2 > 0 || t.TileRowsLog2 > 0 {
		t.ContextUpdateTileID = uint16(r.U(t.TileRowsLog2 + t.TileColsLog2))
		t.TileSizeBytes = int(r.U(2)) + 1
		if int(t.ContextUpdateTileID) >= t.NumTiles() {
			r.Fail(formatError("context_update_tile_id %d of %d tiles", t.ContextUpdateTileID, t.NumTiles()))
		}
	}
}

func deltaQ(r *bits.Reader) int8 {
	if r.Flag() { // delta_coded
		return int8(r.SU(7))
	}
	return 0
}

func quantizationParams(r *bits.Reader, s *SequenceHeader, q *Quantization) {
	q.BaseQIdx = uint8(r.U(8))
	q.DeltaQYDc = deltaQ(r)
	if s.NumPlanes() > 1 {
		if s.ColorConfig.SeparateUVDeltaQ {
			q.DiffUVDelta = r.Flag()
		}
		q.DeltaQUDc = deltaQ(r)
		q.DeltaQUAc = deltaQ(r)
		if q.DiffUVDelta {
			q.DeltaQVDc = deltaQ(r)
			q.DeltaQVAc = deltaQ(r)
		} else {
			q.DeltaQVDc, q.DeltaQVAc = q.DeltaQUDc, q.DeltaQUAc
		}
	}
	q.UsingQMatrix = r.Flag()
	if q.UsingQMatrix {
		q.QMY = uint8(r.U(4))
		q.QMU = uint8(r.U(4))
		if s.ColorConfig.SeparateUVDeltaQ {
			q.QMV = uint8(r.U(4))
		} else {
			q.QMV = q.QMU
		}
	}
}

// Segmentation_Feature_Bits, _Signed and _Max of clause 5.9.14.
var (
	featureBits   = [SegLvlMax]int{8, 6, 6, 6, 6, 3, 0, 0}
	featureSigned = [SegLvlMax]bool{true, true, true, true, true, false, false, false}
	featureMax    = [SegLvlMax]int32{255, maxLoopFilter, maxLoopFilter, maxLoopFilter, maxLoopFilter, 7, 0, 0}
)

func segmentationParams(r *bits.Reader, h *FrameHeader) {
	s := &h.Segmentation
	s.Enabled = r.Flag()
	if !s.Enabled {
		s.FeatureEnabled = [MaxSegments][SegLvlMax]bool{}
		s.FeatureData = [MaxSegments][SegLvlMax]int16{}
		return
	}
	if h.PrimaryRefFrame == PrimaryRefNone {
		s.UpdateMap, s.UpdateData = true, true
	} else {
		s.UpdateMap = r.Flag()
		if s.UpdateMap {
			s.TemporalUpdate = r.Flag()
		}
		s.UpdateData = r.Flag()
	}
	if !s.UpdateData {
		return
	}
	for i := range MaxSegments {
		for j := range SegLvlMax {
			s.FeatureEnabled[i][j] = r.Flag()
			var v int32
			if s.FeatureEnabled[i][j] {
				if featureSigned[j] {
					v = min(max(r.SU(1+featureBits[j]), -featureMax[j]), featureMax[j])
				} else {
					v = min(int32(r.U(featureBits[j])), featureMax[j])
				}
			}
			s.FeatureData[i][j] = int16(v)
		}
	}
}

func loopFilterParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader, lossless bool) {
	l := &h.LoopFilter
	if lossless || h.AllowIntraBC {
		l.RefDeltas = [NumRefFrames]int8{1, 0, 0, 0, -1, 0, -1, -1}
		l.ModeDeltas = [2]int8{}
		return
	}
	l.Level[0] = uint8(r.U(6))
	l.Level[1] = uint8(r.U(6))
	if s.NumPlanes() > 1 && (l.Level[0] != 0 || l.Level[1] != 0) {
		l.Level[2] = uint8(r.U(6))
		l.Level[3] = uint8(r.U(6))
	}
	l.Sharpness = uint8(r.U(3))
	l.DeltaEnabled = r.Flag()
	if !l.DeltaEnabled {
		return
	}
	l.DeltaUpdate = r.Flag()
	if !l.DeltaUpdate {
		return
	}
	for i := range NumRefFrames {
		if r.Flag() {
			l.UpdateRefDelta |= 1 << i
			l.RefDeltas[i] = int8(r.SU(7))
		}
	}
	for i := range 2 {
		if r.Flag() {
			l.UpdateModeDelta |= 1 << i
			l.ModeDeltas[i] = int8(r.SU(7))
		}
	}
}

func cdefParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader, lossless bool) {
	c := &h.CDEF
	if lossless || h.AllowIntraBC || !s.EnableCdef {
		return
	}
	c.DampingMinus3 = uint8(r.U(2))
	c.Bits = uint8(r.U(2))
	secondary := func() uint8 {
		v := uint8(r.U(2))
		if v == 3 {
			v = 4
		}
		return v
	}
	for i := range 1 << c.Bits {
		c.YPriStrength[i] = uint8(r.U(4))
		c.YSecStrength[i] = secondary()
		if s.NumPlanes() > 1 {
			c.UVPriStrength[i] = uint8(r.U(4))
			c.UVSecStrength[i] = secondary()
		}
	}
}

// remapLrType is Remap_Lr_Type of clause 5.9.20.
var remapLrType = [4]uint8{RestoreNone, RestoreSwitchable, RestoreWiener, RestoreSgrproj}

func lrParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader, allLossless bool) {
	l := &h.LoopRestoration
	if allLossless || h.AllowIntraBC || !s.EnableRestoration {
		return
	}
	for i := range s.NumPlanes() {
		l.LrType[i] = uint8(r.U(2))
		l.FrameRestorationType[i] = remapLrType[l.LrType[i]]
		if l.FrameRestorationType[i] != RestoreNone {
			l.UsesLr = true
			if i > 0 {
				l.UsesChromaLr = true
			}
		}
	}
	if !l.UsesLr {
		return
	}
	l.LrUnitShift = uint8(r.U(1))
	if s.Use128x128Superblock {
		l.LrUnitShift++
	} else if l.LrUnitShift != 0 {
		l.LrUnitShift += uint8(r.U(1))
	}
	l.Size[0] = restorationMax >> (2 - l.LrUnitShift)
	if s.ColorConfig.SubsamplingX != 0 && s.ColorConfig.SubsamplingY != 0 && l.UsesChromaLr {
		l.LrUVShift = uint8(r.U(1))
	}
	l.Size[1] = l.Size[0] >> l.LrUVShift
	l.Size[2] = l.Size[1]
}

// skipModeParams reads skip_mode_params() of clause 5.9.22.
func skipModeParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader, hints *[NumRefFrames]uint8) {
	if h.IsIntra() || !h.ReferenceSelect || !s.EnableOrderHint {
		return
	}
	forward, backward, second := -1, -1, -1
	var forwardHint, backwardHint, secondHint int
	for i := range RefsPerFrame {
		hint := int(hints[h.RefFrameIdx[i]])
		if d := s.RelativeDist(hint, int(h.OrderHint)); d < 0 {
			if forward < 0 || s.RelativeDist(hint, forwardHint) > 0 {
				forward, forwardHint = i, hint
			}
		} else if d > 0 {
			if backward < 0 || s.RelativeDist(hint, backwardHint) < 0 {
				backward, backwardHint = i, hint
			}
		}
	}
	if forward < 0 {
		return
	}
	other := backward
	if other < 0 {
		for i := range RefsPerFrame {
			hint := int(hints[h.RefFrameIdx[i]])
			if s.RelativeDist(hint, forwardHint) < 0 &&
				(second < 0 || s.RelativeDist(hint, secondHint) > 0) {
				second, secondHint = i, hint
			}
		}
		if second < 0 {
			return
		}
		other = second
	}
	h.SkipModeAllowed = true
	h.SkipModeFrame = [2]uint8{uint8(LastFrame + min(forward, other)), uint8(LastFrame + max(forward, other))}
	h.SkipModePresent = r.Flag()
}

// globalMotionParams reads global_motion_params() of clause 5.9.24, for an
// inter frame, with prev as PrevGmParams.
func globalMotionParams(r *bits.Reader, h *FrameHeader, prev *[NumRefFrames][6]int32) {
	g := &h.GlobalMotion
	for name := LastFrame; name <= AltrefFrame && r.Err() == nil; name++ {
		typ := uint8(WarpIdentity)
		if r.Flag() { // is_global
			switch {
			case r.Flag(): // is_rot_zoom
				typ = WarpRotZoom
			case r.Flag(): // is_translation
				typ = WarpTranslation
			default:
				typ = WarpAffine
			}
		}
		g.GmType[name] = typ
		read := func(i int) {
			absBits, precBits := gmAbsAlphaBits, gmAlphaPrecBits
			if i < 2 {
				if typ == WarpTranslation {
					low := 1
					if h.AllowHighPrecisionMV {
						low = 0
					}
					absBits, precBits = gmAbsTransOnly-low, gmTransOnlyPrec-low
				} else {
					absBits, precBits = gmAbsTransBits, gmTransPrecBits
				}
			}
			precDiff := warpedPrecBits - precBits
			var round, sub int32
			if i%3 == 2 {
				round, sub = 1<<warpedPrecBits, 1<<precBits
			}
			mx := int32(1) << absBits
			ref := prev[name][i]>>precDiff - sub
			g.GmParams[name][i] = signedSubexp(r, -mx, mx+1, ref)<<precDiff + round
		}
		if typ >= WarpRotZoom {
			read(2)
			read(3)
			if typ == WarpAffine {
				read(4)
				read(5)
			} else {
				g.GmParams[name][4] = -g.GmParams[name][3]
				g.GmParams[name][5] = g.GmParams[name][2]
			}
		}
		if typ >= WarpTranslation {
			read(0)
			read(1)
		}
	}
}

// signedSubexp is decode_signed_subexp_with_ref() and the functions it calls
// (clauses 5.9.26 to 5.9.29).
func signedSubexp(r *bits.Reader, low, high, ref int32) int32 {
	mx, rel := high-low, ref-low
	const k = 3
	var v, mk int32
	for i := 0; ; i++ {
		b := k
		if i > 0 {
			b = k + i - 1
		}
		a := int32(1) << b
		if mx <= mk+3*a {
			v = int32(r.NS(uint32(mx-mk))) + mk
			break
		}
		if !r.Flag() { // subexp_more_bits
			v = int32(r.U(b)) + mk
			break
		}
		mk += a
	}
	recenter := func(ref, v int32) int32 {
		switch {
		case v > 2*ref:
			return v
		case v&1 != 0:
			return ref - (v+1)>>1
		}
		return ref + v>>1
	}
	if rel<<1 <= mx {
		return recenter(rel, v) + low
	}
	return mx - 1 - recenter(mx-1-rel, v) + low
}

// filmGrainParams reads film_grain_params() of clause 5.9.30.
func (p *Parser) filmGrainParams(r *bits.Reader, s *SequenceHeader, h *FrameHeader) {
	if !s.FilmGrainParamsPresent || (!h.ShowFrame && !h.ShowableFrame) {
		return // reset_grain_params()
	}
	g := &h.FilmGrain
	g.ApplyGrain = r.Flag()
	if !g.ApplyGrain {
		return
	}
	g.GrainSeed = uint16(r.U(16))
	g.UpdateGrain = true
	if h.FrameType == InterFrame {
		g.UpdateGrain = r.Flag()
	}
	if !g.UpdateGrain {
		seed, idx := g.GrainSeed, uint8(r.U(3))
		*g = p.refs[idx].grain // load_grain_params()
		g.ApplyGrain, g.UpdateGrain = true, false
		g.GrainSeed, g.FilmGrainParamsRefIdx = seed, idx
		return
	}
	points := func(value, scaling []uint8) uint8 {
		n := int(r.U(4))
		if n > len(value) {
			r.Fail(formatError("%d film grain points, more than %d", n, len(value)))
			return 0
		}
		for i := range n {
			value[i] = uint8(r.U(8))
			scaling[i] = uint8(r.U(8))
		}
		return uint8(n)
	}
	g.NumYPoints = points(g.PointYValue[:], g.PointYScaling[:])
	c := &s.ColorConfig
	if !c.MonoChrome {
		g.ChromaScalingFromLuma = r.Flag()
	}
	if !(c.MonoChrome || g.ChromaScalingFromLuma ||
		(c.SubsamplingX == 1 && c.SubsamplingY == 1 && g.NumYPoints == 0)) {
		g.NumCbPoints = points(g.PointCbValue[:], g.PointCbScaling[:])
		g.NumCrPoints = points(g.PointCrValue[:], g.PointCrScaling[:])
	}
	g.GrainScalingMinus8 = uint8(r.U(2))
	g.ArCoeffLag = uint8(r.U(2))
	coeffs := func(dst []uint8) {
		for i := range dst {
			dst[i] = uint8(r.U(8))
		}
	}
	luma := 2 * int(g.ArCoeffLag) * (int(g.ArCoeffLag) + 1)
	chroma := luma
	if g.NumYPoints != 0 {
		chroma++
		coeffs(g.ArCoeffsYPlus128[:luma])
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
		coeffs(g.ArCoeffsCbPlus128[:chroma])
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
		coeffs(g.ArCoeffsCrPlus128[:chroma])
	}
	g.ArCoeffShiftMinus6 = uint8(r.U(2))
	g.GrainScaleShift = uint8(r.U(2))
	if g.NumCbPoints != 0 {
		g.CbMult = uint8(r.U(8))
		g.CbLumaMult = uint8(r.U(8))
		g.CbOffset = uint16(r.U(9))
	}
	if g.NumCrPoints != 0 {
		g.CrMult = uint8(r.U(8))
		g.CrLumaMult = uint8(r.U(8))
		g.CrOffset = uint16(r.U(9))
	}
	g.OverlapFlag = r.Flag()
	g.ClipToRestrictedRange = r.Flag()
}
