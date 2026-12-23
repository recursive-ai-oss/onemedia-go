package h265

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
)

// PPSRangeExtension is pps_range_extension() (clause 7.3.2.3.2).
type PPSRangeExtension struct {
	Log2MaxTransformSkipBlockSizeMinus2 int     // log2_max_transform_skip_block_size_minus2
	CrossComponentPredictionEnabled     bool    // cross_component_prediction_enabled_flag
	ChromaQPOffsetListEnabled           bool    // chroma_qp_offset_list_enabled_flag
	DiffCUChromaQPOffsetDepth           int     // diff_cu_chroma_qp_offset_depth
	ChromaQPOffsetListLenMinus1         int     // chroma_qp_offset_list_len_minus1
	CbQPOffsetList                      [6]int8 // cb_qp_offset_list
	CrQPOffsetList                      [6]int8 // cr_qp_offset_list
	Log2SAOOffsetScaleLuma              int     // log2_sao_offset_scale_luma
	Log2SAOOffsetScaleChroma            int     // log2_sao_offset_scale_chroma
}

// PPSSCCExtension is pps_scc_extension() (clause 7.3.2.3.3).
type PPSSCCExtension struct {
	CurrPicRefEnabled                   bool       // pps_curr_pic_ref_enabled_flag
	ResidualAdaptiveColourTransform     bool       // residual_adaptive_colour_transform_enabled_flag
	SliceActQPOffsetsPresent            bool       // pps_slice_act_qp_offsets_present_flag
	ActYQPOffsetPlus5                   int        // pps_act_y_qp_offset_plus5
	ActCbQPOffsetPlus5                  int        // pps_act_cb_qp_offset_plus5
	ActCrQPOffsetPlus3                  int        // pps_act_cr_qp_offset_plus3
	PalettePredictorInitializersPresent bool       // pps_palette_predictor_initializers_present_flag
	NumPalettePredictorInitializers     int        // pps_num_palette_predictor_initializers
	MonochromePalette                   bool       // monochrome_palette_flag
	LumaBitDepthEntryMinus8             int        // luma_bit_depth_entry_minus8
	ChromaBitDepthEntryMinus8           int        // chroma_bit_depth_entry_minus8
	PalettePredictorInitializer         [][]uint16 // pps_palette_predictor_initializer, by component
}

// PPS is a picture parameter set (clause 7.3.2.3, semantics 7.4.3.3). Its
// syntax does not depend on the sequence parameter set it names, so the two are
// checked against each other when a slice uses them.
type PPS struct {
	ID                             int  // pps_pic_parameter_set_id, 0 to 63
	SPSID                          int  // pps_seq_parameter_set_id
	DependentSliceSegmentsEnabled  bool // dependent_slice_segments_enabled_flag
	OutputFlagPresent              bool // output_flag_present_flag
	NumExtraSliceHeaderBits        int  // num_extra_slice_header_bits
	SignDataHidingEnabled          bool // sign_data_hiding_enabled_flag
	CabacInitPresent               bool // cabac_init_present_flag
	NumRefIdxL0DefaultActiveMinus1 int  // num_ref_idx_l0_default_active_minus1
	NumRefIdxL1DefaultActiveMinus1 int  // num_ref_idx_l1_default_active_minus1
	InitQPMinus26                  int  // init_qp_minus26
	ConstrainedIntraPred           bool // constrained_intra_pred_flag
	TransformSkipEnabled           bool // transform_skip_enabled_flag
	CUQPDeltaEnabled               bool // cu_qp_delta_enabled_flag
	DiffCUQPDeltaDepth             int  // diff_cu_qp_delta_depth
	CbQPOffset                     int  // pps_cb_qp_offset
	CrQPOffset                     int  // pps_cr_qp_offset
	SliceChromaQPOffsetsPresent    bool // pps_slice_chroma_qp_offsets_present_flag
	WeightedPred                   bool // weighted_pred_flag
	WeightedBipred                 bool // weighted_bipred_flag
	TransquantBypassEnabled        bool // transquant_bypass_enabled_flag
	TilesEnabled                   bool // tiles_enabled_flag
	EntropyCodingSyncEnabled       bool // entropy_coding_sync_enabled_flag

	NumTileColumnsMinus1 int  // num_tile_columns_minus1
	NumTileRowsMinus1    int  // num_tile_rows_minus1
	UniformSpacing       bool // uniform_spacing_flag
	// ColumnWidthMinus1 and RowHeightMinus1 are column_width_minus1 and
	// row_height_minus1, empty with uniform spacing. See [PPS.ColumnWidths].
	ColumnWidthMinus1               []uint32
	RowHeightMinus1                 []uint32
	LoopFilterAcrossTilesEnabled    bool // loop_filter_across_tiles_enabled_flag
	LoopFilterAcrossSlicesEnabled   bool // pps_loop_filter_across_slices_enabled_flag
	DeblockingFilterControlPresent  bool // deblocking_filter_control_present_flag
	DeblockingFilterOverrideEnabled bool // deblocking_filter_override_enabled_flag
	DeblockingFilterDisabled        bool // pps_deblocking_filter_disabled_flag
	BetaOffsetDiv2                  int  // pps_beta_offset_div2
	TcOffsetDiv2                    int  // pps_tc_offset_div2
	ScalingListDataPresent          bool // pps_scaling_list_data_present_flag
	// ScalingLists is nil without pps_scaling_list_data_present_flag. See
	// [PPS.ScalingMatrix] for the lists in effect.
	ScalingLists                       *ScalingLists
	ListsModificationPresent           bool // lists_modification_present_flag
	Log2ParallelMergeLevelMinus2       int  // log2_parallel_merge_level_minus2
	SliceSegmentHeaderExtensionPresent bool // slice_segment_header_extension_present_flag

	ExtensionPresent    bool  // pps_extension_present_flag
	RangeExtensionFlag  bool  // pps_range_extension_flag
	MultilayerExtension bool  // pps_multilayer_extension_flag; the extension is not read
	ThreeDExtension     bool  // pps_3d_extension_flag; the extension is not read
	SCCExtensionFlag    bool  // pps_scc_extension_flag
	Extension4Bits      uint8 // pps_extension_4bits

	RangeExtension PPSRangeExtension
	SCCExtension   PPSSCCExtension
}

// maxTiles bounds the tile columns and rows: the coding tree blocks across the
// largest picture.
const maxTiles = (maxSide + 15) / 16

// ParsePPS parses a picture parameter set NAL unit of layer 0, header
// included.
func ParsePPS(nal []byte) (*PPS, error) {
	r, err := rbspReader(nal, NALPPS, "picture parameter set")
	if err != nil {
		return nil, err
	}
	p := &PPS{ID: int(r.UEMax(63)), SPSID: int(r.UEMax(15)), UniformSpacing: true, LoopFilterAcrossTilesEnabled: true}
	p.DependentSliceSegmentsEnabled = r.Flag()
	p.OutputFlagPresent = r.Flag()
	p.NumExtraSliceHeaderBits = int(r.U(3))
	p.SignDataHidingEnabled = r.Flag()
	p.CabacInitPresent = r.Flag()
	p.NumRefIdxL0DefaultActiveMinus1 = int(r.UEMax(14))
	p.NumRefIdxL1DefaultActiveMinus1 = int(r.UEMax(14))
	p.InitQPMinus26 = int(r.SERange(-(26 + 48), 25))
	p.ConstrainedIntraPred = r.Flag()
	p.TransformSkipEnabled = r.Flag()
	p.CUQPDeltaEnabled = r.Flag()
	if p.CUQPDeltaEnabled {
		p.DiffCUQPDeltaDepth = int(r.UEMax(3))
	}
	p.CbQPOffset = int(r.SERange(-12, 12))
	p.CrQPOffset = int(r.SERange(-12, 12))
	p.SliceChromaQPOffsetsPresent = r.Flag()
	p.WeightedPred = r.Flag()
	p.WeightedBipred = r.Flag()
	p.TransquantBypassEnabled = r.Flag()
	p.TilesEnabled = r.Flag()
	p.EntropyCodingSyncEnabled = r.Flag()
	if p.TilesEnabled {
		p.NumTileColumnsMinus1 = int(r.UEMax(maxTiles - 1))
		p.NumTileRowsMinus1 = int(r.UEMax(maxTiles - 1))
		p.UniformSpacing = r.Flag()
		if !p.UniformSpacing {
			for i := 0; i < p.NumTileColumnsMinus1 && r.Err() == nil; i++ {
				p.ColumnWidthMinus1 = append(p.ColumnWidthMinus1, r.UEMax(maxTiles-1))
			}
			for i := 0; i < p.NumTileRowsMinus1 && r.Err() == nil; i++ {
				p.RowHeightMinus1 = append(p.RowHeightMinus1, r.UEMax(maxTiles-1))
			}
		}
		p.LoopFilterAcrossTilesEnabled = r.Flag()
	}
	p.LoopFilterAcrossSlicesEnabled = r.Flag()
	p.DeblockingFilterControlPresent = r.Flag()
	if p.DeblockingFilterControlPresent {
		p.DeblockingFilterOverrideEnabled = r.Flag()
		p.DeblockingFilterDisabled = r.Flag()
		if !p.DeblockingFilterDisabled {
			p.BetaOffsetDiv2 = int(r.SERange(-6, 6))
			p.TcOffsetDiv2 = int(r.SERange(-6, 6))
		}
	}
	p.ScalingListDataPresent = r.Flag()
	if p.ScalingListDataPresent {
		p.ScalingLists = new(ScalingLists)
		p.ScalingLists.parse(&r)
	}
	p.ListsModificationPresent = r.Flag()
	p.Log2ParallelMergeLevelMinus2 = int(r.UEMax(4))
	p.SliceSegmentHeaderExtensionPresent = r.Flag()
	p.ExtensionPresent = r.Flag()
	if p.ExtensionPresent {
		p.parseExtensions(&r)
	}
	if r.Err() != nil {
		return nil, r.Err()
	}
	return p, nil
}

func (p *PPS) parseExtensions(r *bits.Reader) {
	p.RangeExtensionFlag = r.Flag()
	p.MultilayerExtension = r.Flag()
	p.ThreeDExtension = r.Flag()
	p.SCCExtensionFlag = r.Flag()
	p.Extension4Bits = uint8(r.U(4))
	if p.RangeExtensionFlag {
		e := &p.RangeExtension
		if p.TransformSkipEnabled {
			e.Log2MaxTransformSkipBlockSizeMinus2 = int(r.UEMax(3))
		}
		e.CrossComponentPredictionEnabled = r.Flag()
		e.ChromaQPOffsetListEnabled = r.Flag()
		if e.ChromaQPOffsetListEnabled {
			e.DiffCUChromaQPOffsetDepth = int(r.UEMax(3))
			e.ChromaQPOffsetListLenMinus1 = int(r.UEMax(5))
			for i := 0; i <= e.ChromaQPOffsetListLenMinus1; i++ {
				e.CbQPOffsetList[i] = int8(r.SERange(-12, 12))
				e.CrQPOffsetList[i] = int8(r.SERange(-12, 12))
			}
		}
		e.Log2SAOOffsetScaleLuma = int(r.UEMax(6))
		e.Log2SAOOffsetScaleChroma = int(r.UEMax(6))
	}
	if p.MultilayerExtension || p.ThreeDExtension || !p.SCCExtensionFlag {
		return // the rest is of no use to layer 0, or cannot be reached
	}
	e := &p.SCCExtension
	e.CurrPicRefEnabled = r.Flag()
	e.ResidualAdaptiveColourTransform = r.Flag()
	if e.ResidualAdaptiveColourTransform {
		e.SliceActQPOffsetsPresent = r.Flag()
		e.ActYQPOffsetPlus5 = int(r.SERange(-7, 17))
		e.ActCbQPOffsetPlus5 = int(r.SERange(-7, 17))
		e.ActCrQPOffsetPlus3 = int(r.SERange(-9, 15))
	}
	e.PalettePredictorInitializersPresent = r.Flag()
	if !e.PalettePredictorInitializersPresent {
		return
	}
	e.NumPalettePredictorInitializers = int(r.UEMax(192))
	if e.NumPalettePredictorInitializers == 0 {
		return
	}
	e.MonochromePalette = r.Flag()
	e.LumaBitDepthEntryMinus8 = int(r.UEMax(8))
	comps := 1
	if !e.MonochromePalette {
		e.ChromaBitDepthEntryMinus8 = int(r.UEMax(8))
		comps = 3
	}
	e.PalettePredictorInitializer = make([][]uint16, comps)
	for c := range e.PalettePredictorInitializer {
		depth := 8 + e.LumaBitDepthEntryMinus8
		if c > 0 {
			depth = 8 + e.ChromaBitDepthEntryMinus8
		}
		for i := 0; i < e.NumPalettePredictorInitializers && r.Err() == nil; i++ {
			e.PalettePredictorInitializer[c] = append(e.PalettePredictorInitializer[c], uint16(r.U(depth)))
		}
	}
}

// check reports whether the set fits the sequence parameter set it is used
// with.
func (p *PPS) check(s *SPS) error {
	if p.DiffCUQPDeltaDepth > s.Log2DiffMaxMinLumaCodingBlockSize {
		return formatError("diff_cu_qp_delta_depth of %d", p.DiffCUQPDeltaDepth)
	}
	if p.InitQPMinus26 < -(26 + 6*s.BitDepthLumaMinus8) {
		return formatError("init_qp_minus26 of %d", p.InitQPMinus26)
	}
	if p.Log2ParallelMergeLevelMinus2 > s.CtbLog2SizeY()-2 {
		return formatError("log2_parallel_merge_level_minus2 of %d", p.Log2ParallelMergeLevelMinus2)
	}
	// Clause 7.4.3.3.2; the elements are 0 without the range extension.
	e := &p.RangeExtension
	maxTb := s.Log2MinLumaTransformBlockSizeMinus2 + 2 + s.Log2DiffMaxMinLumaTransformBlockSize
	if e.Log2MaxTransformSkipBlockSizeMinus2 > maxTb-2 ||
		e.DiffCUChromaQPOffsetDepth > s.Log2DiffMaxMinLumaCodingBlockSize ||
		e.Log2SAOOffsetScaleLuma > max(0, s.BitDepthLuma()-10) ||
		e.Log2SAOOffsetScaleChroma > max(0, s.BitDepthChroma()-10) {
		return formatError("range extension values out of range")
	}
	if !p.TilesEnabled {
		return nil
	}
	if !fits(p.NumTileColumnsMinus1, p.ColumnWidthMinus1, s.PicWidthInCtbsY()) ||
		!fits(p.NumTileRowsMinus1, p.RowHeightMinus1, s.PicHeightInCtbsY()) {
		return formatError("tiles larger than the picture")
	}
	return nil
}

// fits reports whether n+1 tiles, the first n of the sizes given, leave each at
// least one of size blocks.
func fits(n int, minus1 []uint32, size int) bool {
	if n >= size {
		return false
	}
	for _, w := range minus1 {
		size -= int(w) + 1
		if size <= 0 {
			return false
		}
	}
	return true
}

func tileSizes(dst []int, n int, minus1 []uint32, uniform bool, size int) []int {
	if uniform {
		// Equations 6-3 and 6-4.
		for i := 0; i <= n; i++ {
			dst = append(dst, (i+1)*size/(n+1)-i*size/(n+1))
		}
		return dst
	}
	for _, w := range minus1 {
		dst = append(dst, int(w)+1)
		size -= int(w) + 1
	}
	return append(dst, size)
}

// ColumnWidths appends to dst the width of each tile column in coding tree
// blocks, colWidth of clause 6.5.1, for pictures of s. A set without tiles has
// one column. s must be the set a slice used the two with.
func (p *PPS) ColumnWidths(dst []int, s *SPS) []int {
	return tileSizes(dst, p.NumTileColumnsMinus1, p.ColumnWidthMinus1, p.UniformSpacing, s.PicWidthInCtbsY())
}

// RowHeights appends to dst the height of each tile row in coding tree blocks,
// as [PPS.ColumnWidths] does for columns.
func (p *PPS) RowHeights(dst []int, s *SPS) []int {
	return tileSizes(dst, p.NumTileRowsMinus1, p.RowHeightMinus1, p.UniformSpacing, s.PicHeightInCtbsY())
}

// tileScanAddress is CtbAddrRsToTs[addr] (equation 6-7): where the coding
// tree block with raster scan address addr comes in decoding order. p must
// have passed check for s.
func (p *PPS) tileScanAddress(s *SPS, addr int) int {
	if !p.TilesEnabled {
		return addr
	}
	width := s.PicWidthInCtbsY()
	x, y := addr%width, addr/width
	left, columns := tileAt(x, p.NumTileColumnsMinus1, p.ColumnWidthMinus1, p.UniformSpacing, width)
	top, rows := tileAt(y, p.NumTileRowsMinus1, p.RowHeightMinus1, p.UniformSpacing, s.PicHeightInCtbsY())
	// The tile rows above, the tiles to the left, then the tile's own rows.
	return top*width + left*rows + (y-top)*columns + x - left
}

// tileAt returns the start and size, along one direction, of the tile that
// holds block at, in the layout tileSizes gives.
func tileAt(at, n int, minus1 []uint32, uniform bool, size int) (start, length int) {
	if uniform {
		i := n
		for i > 0 && at < i*size/(n+1) {
			i--
		}
		return i * size / (n + 1), (i+1)*size/(n+1) - i*size/(n+1)
	}
	for _, m := range minus1 {
		if at < start+int(m)+1 {
			return start, int(m) + 1
		}
		start += int(m) + 1
	}
	return start, size - start
}

// ScalingMatrix returns the scaling lists in effect for pictures of s, before
// any picture set: those of s if it carries lists, else the default ones, in
// coded order. With scaling_list_enabled_flag 0 every factor is 16.
func (s *SPS) ScalingMatrix() ScalingMatrix {
	switch {
	case !s.ScalingListEnabled:
		return flatMatrix()
	case s.ScalingLists != nil:
		return s.ScalingLists.matrix()
	}
	var d ScalingLists
	d.defaults()
	return d.matrix()
}

// ScalingMatrix returns the scaling lists in effect for pictures using p and
// s, in coded order: those of p if it carries lists, else [SPS.ScalingMatrix].
// With scaling_list_enabled_flag 0 every factor is 16.
func (p *PPS) ScalingMatrix(s *SPS) ScalingMatrix {
	if s.ScalingListEnabled && p.ScalingLists != nil {
		return p.ScalingLists.matrix()
	}
	return s.ScalingMatrix()
}

// Supported returns nil when a picture using p and s stays within what
// [SPS.Supported] describes, and otherwise an error that wraps
// errors.ErrUnsupported.
func (p *PPS) Supported(s *SPS) error {
	if err := s.Supported(); err != nil {
		return err
	}
	r := p.RangeExtension
	if r.Log2MaxTransformSkipBlockSizeMinus2 != 0 || r.CrossComponentPredictionEnabled || r.ChromaQPOffsetListEnabled ||
		r.Log2SAOOffsetScaleLuma != 0 || r.Log2SAOOffsetScaleChroma != 0 {
		return fmt.Errorf("h265: range extension coding tools: %w", errors.ErrUnsupported)
	}
	if p.SCCExtensionFlag {
		return fmt.Errorf("h265: screen content coding: %w", errors.ErrUnsupported)
	}
	return nil
}
