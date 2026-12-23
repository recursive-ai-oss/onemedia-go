package vp9

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemedia/internal/core"
)

// ErrFormat reports data that breaks the rules of the specification.
var ErrFormat = core.ErrFormat

func formatError(format string, args ...any) error {
	return fmt.Errorf("%w: vp9: "+format, append([]any{ErrFormat}, args...)...)
}

func supported(profile, depth uint8) error {
	if profile == 0 && depth == 8 || profile == 2 && depth == 10 {
		return nil
	}
	return fmt.Errorf("vp9: profile %d at %d bits: %w", profile, depth, errors.ErrUnsupported)
}

// Sizes fixed by the specification (clause 3).
const (
	NumRefFrames = 8 // NUM_REF_FRAMES, the reference entries
	RefsPerFrame = 3 // REFS_PER_FRAME, the references of an inter frame
	MaxRefFrames = 4 // MAX_REF_FRAMES, the reference names with IntraFrame
	MaxSegments  = 8 // MAX_SEGMENTS
	SegLvlMax    = 4 // SEG_LVL_MAX, the segmentation features
)

// The reference names (ref_frame).
const (
	IntraFrame  = 0
	LastFrame   = 1
	GoldenFrame = 2
	AltrefFrame = 3
)

// The segmentation features.
const (
	SegLvlAltQ     = 0 // SEG_LVL_ALT_Q: quantizer index
	SegLvlAltL     = 1 // SEG_LVL_ALT_L: loop filter level
	SegLvlRefFrame = 2 // SEG_LVL_REF_FRAME: reference of every block
	SegLvlSkip     = 3 // SEG_LVL_SKIP: every block skipped
)

// FrameType is frame_type.
type FrameType uint8

// The frame types.
const (
	KeyFrame    FrameType = 0
	NonKeyFrame FrameType = 1 // an inter or intra-only frame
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

// ColorSpace is color_space.
type ColorSpace uint8

// The colour spaces.
const (
	CSUnknown  ColorSpace = 0
	CSBT601    ColorSpace = 1
	CSBT709    ColorSpace = 2
	CSSMPTE170 ColorSpace = 3
	CSSMPTE240 ColorSpace = 4
	CSBT2020   ColorSpace = 5
	CSReserved ColorSpace = 6
	CSRGB      ColorSpace = 7
)

// ColorConfig is color_config() (clause 6.2.2). Inter frames do not code it:
// theirs is that of the key or intra-only frame before them.
type ColorConfig struct {
	BitDepth   uint8 // 8, 10 (ten_or_twelve_bit 0) or 12
	ColorSpace ColorSpace
	ColorRange bool // color_range: the full range, not studio swing
	// SubsamplingX and SubsamplingY are subsampling_x and subsampling_y: 1
	// and 1 for 4:2:0.
	SubsamplingX, SubsamplingY uint8
}

// LoopFilter is loop_filter_params() (clause 6.2.8), with the deltas resolved:
// those not coded here keep their earlier values or the ones
// setup_past_independence() gave them.
type LoopFilter struct {
	Level     uint8 // loop_filter_level
	Sharpness uint8 // loop_filter_sharpness

	DeltaEnabled bool // loop_filter_delta_enabled
	DeltaUpdate  bool // loop_filter_delta_update
	// UpdateRefDelta and UpdateModeDelta are the update_ref_delta and
	// update_mode_delta flags, bit i for entry i of the deltas.
	UpdateRefDelta  uint8
	UpdateModeDelta uint8
	RefDeltas       [MaxRefFrames]int8 // loop_filter_ref_deltas, by reference name
	ModeDeltas      [2]int8            // loop_filter_mode_deltas
}

// Quantization is quantization_params() (clause 6.2.9).
type Quantization struct {
	BaseQIdx  uint8 // base_q_idx
	DeltaQYDc int8  // delta_q_y_dc
	DeltaQUvDc,
	DeltaQUvAc int8 // delta_q_uv_dc, delta_q_uv_ac
}

// Segmentation is segmentation_params() (clause 6.2.11). The features and the
// probabilities are resolved: what a frame does not code keeps its earlier
// value, and setup_past_independence() clears the features.
type Segmentation struct {
	Enabled bool // segmentation_enabled
	// UpdateMap, TemporalUpdate and UpdateData are false where the frame does
	// not code them.
	UpdateMap      bool // segmentation_update_map
	TemporalUpdate bool // segmentation_temporal_update
	UpdateData     bool // segmentation_update_data
	AbsOrDelta     bool // segmentation_abs_or_delta_update: values replace, not adjust

	// TreeProbs and PredProb are those last coded with the map
	// (segmentation_tree_probs, segmentation_pred_prob), 255 before the
	// first. A frame uses them only if UpdateMap is set.
	TreeProbs [7]uint8
	PredProb  [3]uint8

	FeatureEnabled [MaxSegments][SegLvlMax]bool
	FeatureData    [MaxSegments][SegLvlMax]int16
}

// Active reports whether a segment uses a feature (seg_feature_active).
func (s *Segmentation) Active(segment, feature int) bool {
	return s.Enabled && s.FeatureEnabled[segment][feature]
}

// TileInfo is tile_info() (clause 6.2.13).
type TileInfo struct {
	TileColsLog2 uint8 // tile_cols_log2
	TileRowsLog2 uint8 // tile_rows_log2
}

// FrameHeader is uncompressed_header() (clause 6.2). A header that shows an
// existing frame codes only Profile, ShowExistingFrame and FrameToShowMapIdx;
// its sizes and colour configuration are those of the frame shown, and zero if
// that frame is missing, and RefreshFrameFlags, HeaderSizeInBytes and the loop
// filter level are zero.
type FrameHeader struct {
	Profile           uint8
	ShowExistingFrame bool
	FrameToShowMapIdx uint8 // frame_to_show_map_idx, a reference entry

	FrameType          FrameType
	ShowFrame          bool
	ErrorResilientMode bool
	IntraOnly          bool // intra_only
	ResetFrameContext  uint8

	ColorConfig ColorConfig

	RefreshFrameFlags uint8               // bit i: the frame is stored in entry i
	RefFrameIdx       [RefsPerFrame]uint8 // entries of Last, Golden and Altref
	// RefFrameSignBias is ref_frame_sign_bias as coded, bit n for reference
	// name n; 0 on intra frames. An error resilient inter frame codes it, and
	// setup_past_independence() (clause 7.2) then sets it to 0, so a decoder
	// takes [FrameHeader.SignBias], not this field.
	RefFrameSignBias uint8
	// SizeFromRef is the i, 0 to 2, whose found_ref gave the frame the size of
	// reference RefFrameIdx[i], or -1 if the size is coded.
	SizeFromRef int8

	FrameWidth, FrameHeight   int
	RenderAndFrameSizeDiffer  bool // render_and_frame_size_different
	RenderWidth, RenderHeight int  // renderWidth, renderHeight: a display hint

	AllowHighPrecisionMV bool
	// InterpolationFilter is that of the last inter frame on intra frames,
	// which have none of their own.
	InterpolationFilter InterpolationFilter

	RefreshFrameContext       bool // refresh_frame_context
	FrameParallelDecodingMode bool // frame_parallel_decoding_mode
	// FrameContextIdx is frame_context_idx as coded. See
	// [FrameHeader.LoadContextIdx].
	FrameContextIdx uint8

	LoopFilter   LoopFilter
	Quantization Quantization
	Segmentation Segmentation
	TileInfo     TileInfo

	HeaderSizeInBytes uint16 // header_size_in_bytes, of the compressed header

	// UsePrevFrameMVs is the variable of that name (clause 7.2.6): motion
	// vectors of the frame decoded before may predict this one's.
	UsePrevFrameMVs bool
}

// Supported returns nil for a frame of profile 0, or of profile 2 at 10 bits,
// and an error wrapping errors.ErrUnsupported otherwise. A header showing an
// existing frame that is missing has no bit depth and is judged by its profile.
func (h *FrameHeader) Supported() error {
	depth := h.ColorConfig.BitDepth
	if h.ShowExistingFrame && depth == 0 {
		depth = 8 + h.Profile
	}
	return supported(h.Profile, depth)
}

// IsIntra is FrameIsIntra: a key frame or an intra-only frame.
func (h *FrameHeader) IsIntra() bool { return h.FrameType == KeyFrame || h.IntraOnly }

// PastIndependent reports whether the frame calls setup_past_independence():
// it is intra or error resilient.
func (h *FrameHeader) PastIndependent() bool { return h.IsIntra() || h.ErrorResilientMode }

// SignBias is ref_frame_sign_bias as the frame is decoded with it, bit n for
// reference name n: 0 after setup_past_independence(), else RefFrameSignBias.
func (h *FrameHeader) SignBias() uint8 {
	if h.PastIndependent() {
		return 0
	}
	return h.RefFrameSignBias
}

// LoadContextIdx is frame_context_idx as the frame's probabilities are loaded
// from and saved to: 0 after setup_past_independence(), else FrameContextIdx. The coded
// value still names the context that ResetFrameContext 2 resets.
func (h *FrameHeader) LoadContextIdx() uint8 {
	if h.PastIndependent() {
		return 0
	}
	return h.FrameContextIdx
}

// MiCols and MiRows are the frame's size in 8x8 blocks (clause 6.2.6).
func (h *FrameHeader) MiCols() int { return (h.FrameWidth + 7) >> 3 }

// MiRows is the height in 8x8 blocks.
func (h *FrameHeader) MiRows() int { return (h.FrameHeight + 7) >> 3 }

// Sb64Cols is the width in 64x64 superblocks.
func (h *FrameHeader) Sb64Cols() int { return (h.MiCols() + 7) >> 3 }

// Sb64Rows is the height in 64x64 superblocks.
func (h *FrameHeader) Sb64Rows() int { return (h.MiRows() + 7) >> 3 }

// Lossless is the variable of that name (clause 6.2.9).
func (h *FrameHeader) Lossless() bool {
	q := &h.Quantization
	return q.BaseQIdx == 0 && q.DeltaQYDc == 0 && q.DeltaQUvDc == 0 && q.DeltaQUvAc == 0
}

// QIndex is get_qindex() for a segment from 0 to 7 (clause 8.6.1).
func (h *FrameHeader) QIndex(segment int) int {
	base := int(h.Quantization.BaseQIdx)
	s := &h.Segmentation
	if !s.Active(segment, SegLvlAltQ) {
		return base
	}
	v := int(s.FeatureData[segment][SegLvlAltQ])
	if !s.AbsOrDelta {
		v += base
	}
	return clip(v, 255)
}

// Quantizers are the dequantization factors of a segment (get_dc_quant and
// get_ac_quant, clause 8.6.1).
type Quantizers struct {
	YDc, YAc, UvDc, UvAc int16
}

// Quantizers returns the factors of a segment from 0 to 7. A bit depth of 0,
// that of a missing shown frame, counts as 8.
func (h *FrameHeader) Quantizers(segment int) Quantizers {
	depth := 0
	switch h.ColorConfig.BitDepth {
	case 10:
		depth = 1
	case 12:
		depth = 2
	}
	q, qi := &h.Quantization, h.QIndex(segment)
	return Quantizers{
		YDc:  dcQ[depth][clip(qi+int(q.DeltaQYDc), 255)],
		YAc:  acQ[depth][qi],
		UvDc: dcQ[depth][clip(qi+int(q.DeltaQUvDc), 255)],
		UvAc: acQ[depth][clip(qi+int(q.DeltaQUvAc), 255)],
	}
}

// FilterLevels is LvlLookup[segment] of the loop filter frame init process
// (clause 8.8.1), indexed by reference name and then mode_deltas entry. A block
// of IntraFrame has only mode 0; its mode 1 holds the same level. The deltas
// are scaled by the frame's loop_filter_level, whatever the segment's level.
// The loop filter runs only if that Level is not 0 (clause 8.1): a frame of
// level 0 is not filtered, whatever a segment gives here.
func (h *FrameHeader) FilterLevels(segment int) (levels [MaxRefFrames][2]uint8) {
	f, s := &h.LoopFilter, &h.Segmentation
	seg := int(f.Level)
	if s.Active(segment, SegLvlAltL) {
		v := int(s.FeatureData[segment][SegLvlAltL])
		if !s.AbsOrDelta {
			v += seg
		}
		seg = clip(v, 63)
	}
	shift := f.Level >> 5 // nShift
	for ref := range levels {
		for mode := range levels[ref] {
			v := seg
			if f.DeltaEnabled {
				v += int(f.RefDeltas[ref]) << shift
				if ref != IntraFrame {
					v += int(f.ModeDeltas[mode]) << shift
				}
			}
			levels[ref][mode] = uint8(clip(v, 63))
		}
	}
	return levels
}

func clip(v, max int) int {
	switch {
	case v < 0:
		return 0
	case v > max:
		return max
	}
	return v
}

// Tile is the data of one tile.
type Tile struct {
	// Offset is where the tile's data starts in the packet, after its
	// tile_size, and Size how many bytes it has.
	Offset, Size int
	Row, Col     int
}

// Frame is one frame as a [Parser] read it. The offsets count from the start
// of the packet the frame was split from.
type Frame struct {
	Header FrameHeader
	// Data is the whole frame, a view of the packet, and Offset where it
	// starts there.
	Data   []byte
	Offset int
	// UncompressedHeaderSize is the number of bytes of the uncompressed header
	// with its trailing bits. The compressed header follows it, and has
	// Header.HeaderSizeInBytes bytes. Both lie at the start of Data.
	UncompressedHeaderSize int
	// TileDataOffset is where the tile data starts in the packet, the
	// tile_size fields included; it runs to the end of the frame.
	TileDataOffset int
	// Tiles are the tiles, row by row. A frame that shows an existing one has
	// none. The slice is reused by the next Parse into the same Frame.
	Tiles []Tile
}
