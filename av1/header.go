package av1

// FrameType is frame_type (clause 6.8.2).
type FrameType uint8

// The frame types.
const (
	KeyFrame       FrameType = 0
	InterFrame     FrameType = 1
	IntraOnlyFrame FrameType = 2
	SwitchFrame    FrameType = 3
)

// The reference frame names, which index the arrays of eight in a frame
// header. RefFrameIdx and the others of seven are indexed by name minus LastFrame.
const (
	IntraFrame   = 0
	LastFrame    = 1
	Last2Frame   = 2
	Last3Frame   = 3
	GoldenFrame  = 4
	BwdrefFrame  = 5
	Altref2Frame = 6
	AltrefFrame  = 7
)

// Constants of clause 3.
const (
	NumRefFrames     = 8 // reference entries
	RefsPerFrame     = 7 // references an inter frame chooses
	PrimaryRefNone   = 7
	MaxSegments      = 8
	SegLvlMax        = 8 // segmentation features
	MaxTileCols      = 64
	MaxTileRows      = 64
	superresNum      = 8
	superresDenomMin = 9
	warpedPrecBits   = 16
	maxTileWidth     = 4096
	maxTileArea      = 4096 * 2304
	restorationMax   = 256
	allFrames        = 0xFF
	maxLoopFilter    = 63
	gmAbsAlphaBits   = 12
	gmAlphaPrecBits  = 15
	gmAbsTransBits   = 12
	gmTransPrecBits  = 6
	gmAbsTransOnly   = 9
	gmTransOnlyPrec  = 3
	warpReduceBits   = 6
	divLutBits       = 8
	divLutPrecBits   = 14
	segLvlRefFrame   = 5
	segLvlAltQ       = 0
)

// InterpolationFilter is interpolation_filter.
type InterpolationFilter uint8

// The interpolation filters.
const (
	Eighttap       InterpolationFilter = 0
	EighttapSmooth InterpolationFilter = 1
	EighttapSharp  InterpolationFilter = 2
	Bilinear       InterpolationFilter = 3
	Switchable     InterpolationFilter = 4 // chosen block by block
)

// The values of TxMode.
const (
	TxOnly4x4     = 0
	TxModeLargest = 1
	TxModeSelect  = 2
)

// The values of FrameRestorationType.
const (
	RestoreNone       = 0
	RestoreWiener     = 1
	RestoreSgrproj    = 2
	RestoreSwitchable = 3
)

// The values of GmType.
const (
	WarpIdentity    = 0
	WarpTranslation = 1
	WarpRotZoom     = 2
	WarpAffine      = 3
)

// TileInfo is tile_info() (clause 5.9.15).
type TileInfo struct {
	UniformTileSpacingFlag bool
	TileCols, TileRows     int
	TileColsLog2           int
	TileRowsLog2           int
	// MiColStarts and MiRowStarts give where each tile starts in units of 4
	// luma samples; the entry after the last tile is MiCols or MiRows.
	MiColStarts [MaxTileCols + 1]uint32
	MiRowStarts [MaxTileRows + 1]uint32
	// WidthInSbsMinus1 and HeightInSbsMinus1 are the sizes of the tiles in
	// superblocks, minus one. They are filled with uniform spacing too.
	WidthInSbsMinus1    [MaxTileCols]uint16
	HeightInSbsMinus1   [MaxTileRows]uint16
	ContextUpdateTileID uint16
	TileSizeBytes       int // tile_size_bytes_minus_1 plus one, 0 for a single tile
}

// NumTiles is TileCols times TileRows.
func (t *TileInfo) NumTiles() int { return t.TileCols * t.TileRows }

// Quantization is quantization_params() (clause 5.9.12).
type Quantization struct {
	BaseQIdx     uint8
	DeltaQYDc    int8
	DiffUVDelta  bool
	DeltaQUDc    int8
	DeltaQUAc    int8
	DeltaQVDc    int8
	DeltaQVAc    int8
	UsingQMatrix bool
	QMY          uint8
	QMU          uint8
	QMV          uint8
}

// Segmentation is segmentation_params() (clause 5.9.14). The features are
// those in effect for the frame, whether sent with it or carried over.
type Segmentation struct {
	Enabled        bool // segmentation_enabled
	UpdateMap      bool
	TemporalUpdate bool
	UpdateData     bool
	// FeatureEnabled and FeatureData are indexed by segment and feature.
	FeatureEnabled [MaxSegments][SegLvlMax]bool
	FeatureData    [MaxSegments][SegLvlMax]int16
}

// LastActiveSegID is LastActiveSegId.
func (s *Segmentation) LastActiveSegID() int {
	last := 0
	for i := range s.FeatureEnabled {
		for _, on := range s.FeatureEnabled[i] {
			if on {
				last = i
			}
		}
	}
	return last
}

// SegIDPreSkip is SegIdPreSkip.
func (s *Segmentation) SegIDPreSkip() bool {
	for i := range s.FeatureEnabled {
		for j := segLvlRefFrame; j < SegLvlMax; j++ {
			if s.FeatureEnabled[i][j] {
				return true
			}
		}
	}
	return false
}

// LoopFilter is loop_filter_params() (clause 5.9.11). The deltas are those in
// effect for the frame, whether sent with it or carried over.
type LoopFilter struct {
	Level        [4]uint8 // loop_filter_level
	Sharpness    uint8
	DeltaEnabled bool
	DeltaUpdate  bool
	// UpdateRefDelta and UpdateModeDelta are the update_ref_delta and
	// update_mode_delta bits, bit i for entry i.
	UpdateRefDelta  uint8
	RefDeltas       [NumRefFrames]int8 // loop_filter_ref_deltas, by reference name
	UpdateModeDelta uint8
	ModeDeltas      [2]int8
}

// CDEF is cdef_params() (clause 5.9.19). Secondary strengths are those of the
// specification after its adjustment: 0, 1, 2 or 4 (a coded 3 means 4).
type CDEF struct {
	DampingMinus3 uint8 // cdef_damping_minus_3
	Bits          uint8 // cdef_bits
	YPriStrength  [8]uint8
	YSecStrength  [8]uint8
	UVPriStrength [8]uint8
	UVSecStrength [8]uint8
}

// LoopRestoration is lr_params() (clause 5.9.20).
type LoopRestoration struct {
	LrType               [3]uint8 // lr_type as coded
	FrameRestorationType [3]uint8
	LrUnitShift          uint8 // after lr_unit_extra_shift is added
	LrUVShift            uint8
	// Size is LoopRestorationSize, 0 when no plane is restored.
	Size         [3]uint16
	UsesLr       bool
	UsesChromaLr bool
}

// GlobalMotion is global_motion_params() (clause 5.9.24), indexed by reference
// name. Entry 0, for intra, holds the identity.
type GlobalMotion struct {
	GmType   [NumRefFrames]uint8
	GmParams [NumRefFrames][6]int32
}

func identityMotion() GlobalMotion {
	var g GlobalMotion
	for i := range g.GmParams {
		g.GmParams[i][2], g.GmParams[i][5] = 1<<warpedPrecBits, 1<<warpedPrecBits
	}
	return g
}

// FilmGrain is film_grain_params() (clause 5.9.30). With update_grain 0 the
// points and coefficients are those loaded from the reference named by
// FilmGrainParamsRefIdx.
type FilmGrain struct {
	ApplyGrain            bool
	GrainSeed             uint16
	UpdateGrain           bool
	FilmGrainParamsRefIdx uint8
	NumYPoints            uint8
	PointYValue           [14]uint8
	PointYScaling         [14]uint8
	ChromaScalingFromLuma bool
	NumCbPoints           uint8
	PointCbValue          [10]uint8
	PointCbScaling        [10]uint8
	NumCrPoints           uint8
	PointCrValue          [10]uint8
	PointCrScaling        [10]uint8
	GrainScalingMinus8    uint8
	ArCoeffLag            uint8
	ArCoeffsYPlus128      [24]uint8
	ArCoeffsCbPlus128     [25]uint8
	ArCoeffsCrPlus128     [25]uint8
	ArCoeffShiftMinus6    uint8
	GrainScaleShift       uint8
	CbMult                uint8
	CbLumaMult            uint8
	CbOffset              uint16
	CrMult                uint8
	CrLumaMult            uint8
	CrOffset              uint16
	OverlapFlag           bool
	ClipToRestrictedRange bool
}

// FrameHeader is uncompressed_header() (clause 5.9.2), with the values the
// specification derives while reading it.
type FrameHeader struct {
	ShowExistingFrame     bool
	FrameToShowMapIdx     uint8
	FramePresentationTime uint32
	DisplayFrameID        uint32

	// For a shown existing frame, FrameType is that of the frame shown and
	// RefreshFrameFlags is 0xFF if it is a key frame.
	FrameType               FrameType
	ShowFrame               bool
	ShowableFrame           bool
	ErrorResilientMode      bool
	DisableCdfUpdate        bool
	AllowScreenContentTools bool
	ForceIntegerMV          bool
	CurrentFrameID          uint32
	FrameSizeOverrideFlag   bool
	OrderHint               uint8
	PrimaryRefFrame         uint8

	BufferRemovalTimePresentFlag bool
	BufferRemovalTime            [MaxOperatingPoints]uint32

	RefreshFrameFlags uint8
	RefOrderHint      [NumRefFrames]uint8 // ref_order_hint, as sent

	FrameWidthMinus1            uint32 // as sent with frame_size_override_flag
	FrameHeightMinus1           uint32
	RenderAndFrameSizeDifferent bool
	RenderWidthMinus1           uint16
	RenderHeightMinus1          uint16
	UseSuperres                 bool
	CodedDenom                  uint8
	AllowIntraBC                bool

	FrameRefsShortSignaling bool
	LastFrameIdx            uint8
	GoldFrameIdx            uint8
	// RefFrameIdx is the reference entry each of LastFrame to AltrefFrame uses, sent or
	// derived by the set frame refs process (clause 7.8).
	RefFrameIdx          [RefsPerFrame]uint8
	DeltaFrameIDMinus1   [RefsPerFrame]uint32
	ExpectedFrameID      [RefsPerFrame]uint32 // expectedFrameId
	FoundRef             int8                 // the i of a found_ref of 1, or -1
	AllowHighPrecisionMV bool
	IsFilterSwitchable   bool
	InterpolationFilter  InterpolationFilter

	IsMotionModeSwitchable   bool
	UseRefFrameMVs           bool
	DisableFrameEndUpdateCdf bool

	TileInfo     TileInfo
	Quantization Quantization
	Segmentation Segmentation

	DeltaQPresent  bool
	DeltaQRes      uint8
	DeltaLFPresent bool
	DeltaLFRes     uint8
	DeltaLFMulti   bool

	LoopFilter      LoopFilter
	CDEF            CDEF
	LoopRestoration LoopRestoration

	TxModeSelect      bool  // tx_mode_select
	TxMode            uint8 // TxMode
	ReferenceSelect   bool
	SkipModeAllowed   bool     // skipModeAllowed
	SkipModeFrame     [2]uint8 // reference names, when allowed
	SkipModePresent   bool
	AllowWarpedMotion bool
	ReducedTxSet      bool

	GlobalMotion GlobalMotion
	FilmGrain    FilmGrain

	// The frame's size: FrameWidth is the width it is coded at and
	// UpscaledWidth its width after superres. RenderWidth and RenderHeight are
	// the size the stream asks to have it shown at.
	FrameWidth    int
	UpscaledWidth int
	FrameHeight   int
	RenderWidth   int
	RenderHeight  int
	SuperresDenom int

	// OrderHints are OrderHints, the order hints of the frame's references, by
	// reference name; RefFrameSignBias has bit n set when RefFrameSignBias of
	// name n is 1. Both are zero for intra frames.
	OrderHints       [NumRefFrames]uint8
	RefFrameSignBias uint8

	// ValidRefs has bit n set when reference entry n held a usable frame
	// (RefValid) as the references of this frame were read.
	ValidRefs uint8
}

// IsIntra is FrameIsIntra: a key frame or an intra only frame.
func (h *FrameHeader) IsIntra() bool {
	return h.FrameType == KeyFrame || h.FrameType == IntraOnlyFrame
}

// MiCols is MiCols, the width in units of 4 luma samples (clause 5.9.9).
func (h *FrameHeader) MiCols() int { return 2 * ((h.FrameWidth + 7) >> 3) }

// MiRows is MiRows, the height in units of 4 luma samples.
func (h *FrameHeader) MiRows() int { return 2 * ((h.FrameHeight + 7) >> 3) }

// QIndex is get_qindex(1, segment): the quantiser index of a segment before
// any per block change (clause 7.12.2). A segment outside 0 to 7 gives
// BaseQIdx.
func (h *FrameHeader) QIndex(segment int) int {
	q := int(h.Quantization.BaseQIdx)
	if h.Segmentation.Enabled && segment >= 0 && segment < MaxSegments && h.Segmentation.FeatureEnabled[segment][segLvlAltQ] {
		q = min(max(q+int(h.Segmentation.FeatureData[segment][segLvlAltQ]), 0), 255)
	}
	return q
}

// Lossless is LosslessArray of a segment.
func (h *FrameHeader) Lossless(segment int) bool {
	q := &h.Quantization
	return h.QIndex(segment) == 0 && q.DeltaQYDc == 0 && q.DeltaQUAc == 0 &&
		q.DeltaQUDc == 0 && q.DeltaQVAc == 0 && q.DeltaQVDc == 0
}

// CodedLossless is CodedLossless: every segment is lossless.
func (h *FrameHeader) CodedLossless() bool {
	for i := range MaxSegments {
		if !h.Lossless(i) {
			return false
		}
	}
	return true
}

// AllLossless is AllLossless.
func (h *FrameHeader) AllLossless() bool {
	return h.CodedLossless() && h.FrameWidth == h.UpscaledWidth
}

// ShearValid is warpValid of the setup shear process (clause 7.11.3.6) for the
// global motion of a reference name, LastFrame to AltrefFrame: whether its parameters
// can be used to warp. Another name gives false.
func (h *FrameHeader) ShearValid(name int) bool {
	if name < LastFrame || name > AltrefFrame {
		return false
	}
	p := &h.GlobalMotion.GmParams[name]
	d := int64(p[2])
	if d == 0 {
		return false
	}
	// The resolve divisor process, clause 7.11.3.7.
	a := d
	if a < 0 {
		a = -a
	}
	n := 0
	for a>>(n+1) != 0 {
		n++
	}
	e := a - 1<<n
	var f int64
	if n > divLutBits {
		f = round2(e, n-divLutBits)
	} else {
		f = e << (divLutBits - n)
	}
	// Div_Lut[f] is 1<<22 / (256+f), rounded to the nearest integer.
	factor := (1<<(divLutPrecBits+divLutBits) + (256+f)/2) / (256 + f)
	if d < 0 {
		factor = -factor
	}
	shift := n + divLutPrecBits
	clip := func(v int64) int64 { return min(max(v, -32768), 32767) }
	alpha := clip(int64(p[2]) - 1<<warpedPrecBits)
	beta := clip(int64(p[3]))
	gamma := clip(round2Signed((int64(p[4])<<warpedPrecBits)*factor, shift))
	delta := clip(int64(p[5]) - round2Signed(int64(p[3])*int64(p[4])*factor, shift) - 1<<warpedPrecBits)
	reduce := func(v int64) int64 {
		v = round2Signed(v, warpReduceBits) << warpReduceBits
		return max(v, -v)
	}
	return 4*reduce(alpha)+7*reduce(beta) < 1<<warpedPrecBits && 4*reduce(gamma)+4*reduce(delta) < 1<<warpedPrecBits
}

func round2(x int64, n int) int64 {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

func round2Signed(x int64, n int) int64 {
	if x >= 0 {
		return round2(x, n)
	}
	return -round2(-x, n)
}

// Tile is one tile of a frame. Offset and Size place its data in the bytes the
// frame's OBUs were read from, as given by [OBU.PayloadOffset].
type Tile struct {
	Offset, Size int
	Row, Col     int
}

// Frame is a frame as [Parser.Parse] collects it: its header and its tiles.
type Frame struct {
	// Sequence is the sequence header the frame belongs to. It is not changed
	// afterwards: a different sequence header gets a new one.
	Sequence *SequenceHeader
	Header   FrameHeader
	// HeaderOffset is where the OBU carrying the frame header starts
	// ([OBU.Offset]). HeaderSize counts that unit's bytes from there: all of a
	// frame header unit, or of a frame unit the bytes before its tile group.
	HeaderOffset, HeaderSize int
	TemporalID, SpatialID    uint8
	// Tiles are the frame's tiles in the order of the tile number: none for a
	// shown existing frame, else Header.TileInfo.NumTiles of them.
	Tiles []Tile
}
