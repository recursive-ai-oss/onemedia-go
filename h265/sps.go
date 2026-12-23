package h265

import (
	"errors"
	"fmt"
	"io"
	mathbits "math/bits"

	"recursiveai.org/go/onemedia/internal/bits"
)

// SPSRangeExtension is sps_range_extension() (clause 7.3.2.2.2).
type SPSRangeExtension struct {
	TransformSkipRotationEnabled    bool // transform_skip_rotation_enabled_flag
	TransformSkipContextEnabled     bool // transform_skip_context_enabled_flag
	ImplicitRdpcmEnabled            bool // implicit_rdpcm_enabled_flag
	ExplicitRdpcmEnabled            bool // explicit_rdpcm_enabled_flag
	ExtendedPrecisionProcessing     bool // extended_precision_processing_flag
	IntraSmoothingDisabled          bool // intra_smoothing_disabled_flag
	HighPrecisionOffsetsEnabled     bool // high_precision_offsets_enabled_flag
	PersistentRiceAdaptationEnabled bool // persistent_rice_adaptation_enabled_flag
	CabacBypassAlignmentEnabled     bool // cabac_bypass_alignment_enabled_flag
}

// SPSSCCExtension is sps_scc_extension() (clause 7.3.2.2.3).
type SPSSCCExtension struct {
	CurrPicRefEnabled                   bool       // sps_curr_pic_ref_enabled_flag
	PaletteModeEnabled                  bool       // palette_mode_enabled_flag
	PaletteMaxSize                      int        // palette_max_size
	DeltaPaletteMaxPredictorSize        int        // delta_palette_max_predictor_size
	PalettePredictorInitializersPresent bool       // sps_palette_predictor_initializers_present_flag
	PalettePredictorInitializers        [][]uint16 // sps_palette_predictor_initializer, by component
	MotionVectorResolutionControlIDC    uint8      // motion_vector_resolution_control_idc
	IntraBoundaryFilteringDisabled      bool       // intra_boundary_filtering_disabled_flag
}

// LongTermRefPic is one candidate long-term reference picture of a sequence
// parameter set.
type LongTermRefPic struct {
	PocLsb        uint32 // lt_ref_pic_poc_lsb_sps
	UsedByCurrPic bool   // used_by_curr_pic_lt_sps_flag
}

// SPS is a sequence parameter set (clause 7.3.2.2, semantics 7.4.3.2).
type SPS struct {
	VPSID              int  // sps_video_parameter_set_id
	MaxSubLayersMinus1 int  // sps_max_sub_layers_minus1, 0 to 6
	TemporalIDNesting  bool // sps_temporal_id_nesting_flag
	ProfileTierLevel   ProfileTierLevel
	ID                 int // sps_seq_parameter_set_id, 0 to 15

	ChromaFormatIDC        int  // chroma_format_idc
	SeparateColourPlane    bool // separate_colour_plane_flag
	PicWidthInLumaSamples  int  // pic_width_in_luma_samples
	PicHeightInLumaSamples int  // pic_height_in_luma_samples
	ConformanceWindow      bool // conformance_window_flag
	ConfWinLeftOffset      int  // conf_win_left_offset
	ConfWinRightOffset     int  // conf_win_right_offset
	ConfWinTopOffset       int  // conf_win_top_offset
	ConfWinBottomOffset    int  // conf_win_bottom_offset
	BitDepthLumaMinus8     int  // bit_depth_luma_minus8
	BitDepthChromaMinus8   int  // bit_depth_chroma_minus8

	Log2MaxPicOrderCntLsbMinus4 int                 // log2_max_pic_order_cnt_lsb_minus4
	SubLayerOrderingInfoPresent bool                // sps_sub_layer_ordering_info_present_flag
	SubLayerOrdering            [7]SubLayerOrdering // by sub-layer, inferred values filled in

	Log2MinLumaCodingBlockSizeMinus3     int // log2_min_luma_coding_block_size_minus3
	Log2DiffMaxMinLumaCodingBlockSize    int // log2_diff_max_min_luma_coding_block_size
	Log2MinLumaTransformBlockSizeMinus2  int // log2_min_luma_transform_block_size_minus2
	Log2DiffMaxMinLumaTransformBlockSize int // log2_diff_max_min_luma_transform_block_size
	MaxTransformHierarchyDepthInter      int // max_transform_hierarchy_depth_inter
	MaxTransformHierarchyDepthIntra      int // max_transform_hierarchy_depth_intra

	ScalingListEnabled     bool // scaling_list_enabled_flag
	ScalingListDataPresent bool // sps_scaling_list_data_present_flag
	// ScalingLists is nil without sps_scaling_list_data_present_flag. See
	// [PPS.ScalingMatrix] for the lists in effect.
	ScalingLists *ScalingLists

	AMPEnabled                  bool // amp_enabled_flag
	SampleAdaptiveOffsetEnabled bool // sample_adaptive_offset_enabled_flag

	PCMEnabled                           bool // pcm_enabled_flag
	PCMSampleBitDepthLumaMinus1          int  // pcm_sample_bit_depth_luma_minus1
	PCMSampleBitDepthChromaMinus1        int  // pcm_sample_bit_depth_chroma_minus1
	Log2MinPCMLumaCodingBlockSizeMinus3  int  // log2_min_pcm_luma_coding_block_size_minus3
	Log2DiffMaxMinPCMLumaCodingBlockSize int  // log2_diff_max_min_pcm_luma_coding_block_size
	PCMLoopFilterDisabled                bool // pcm_loop_filter_disabled_flag

	// ShortTermRefPicSets are the st_ref_pic_set() structures; their number
	// is num_short_term_ref_pic_sets.
	ShortTermRefPicSets    []ShortTermRefPicSet
	LongTermRefPicsPresent bool             // long_term_ref_pics_present_flag
	LongTermRefPics        []LongTermRefPic // num_long_term_ref_pics_sps of them

	TemporalMVPEnabled          bool // sps_temporal_mvp_enabled_flag
	StrongIntraSmoothingEnabled bool // strong_intra_smoothing_enabled_flag
	VUIParametersPresent        bool // vui_parameters_present_flag
	VUI                         VUI  // vui_parameters(), with inferred values where absent

	ExtensionPresent    bool  // sps_extension_present_flag
	RangeExtensionFlag  bool  // sps_range_extension_flag
	MultilayerExtension bool  // sps_multilayer_extension_flag
	ThreeDExtension     bool  // sps_3d_extension_flag; the extension is not read
	SCCExtensionFlag    bool  // sps_scc_extension_flag
	Extension4Bits      uint8 // sps_extension_4bits

	RangeExtension            SPSRangeExtension
	InterViewMVVertConstraint bool // inter_view_mv_vert_constraint_flag, of the multilayer extension
	SCCExtension              SPSSCCExtension
}

// Picture size limits: MaxLumaPs of level 6 (Table A.8) and the width and
// height that clause A.4.1 allows with it.
const (
	maxLumaPs = 35651584
	maxSide   = 16888
)

// ceilLog2 is Ceil(Log2(n)) for n of 1 or more.
func ceilLog2(n int) int { return mathbits.Len(uint(max(n, 1) - 1)) }

// ParseSPS parses a sequence parameter set NAL unit of layer 0, header
// included. A picture larger than any level of Table A.8 allows is an ErrLimit
// error. A set that ends inside its VUI parameters is accepted.
func ParseSPS(nal []byte) (*SPS, error) {
	r, err := rbspReader(nal, NALSPS, "sequence parameter set")
	if err != nil {
		return nil, err
	}
	s := &SPS{VPSID: int(r.U(4)), MaxSubLayersMinus1: int(r.U(3)), VUI: defaultVUI()}
	if s.MaxSubLayersMinus1 > 6 {
		return nil, formatError("sps_max_sub_layers_minus1 of 7")
	}
	s.TemporalIDNesting = r.Flag()
	s.ProfileTierLevel.parse(&r, true, s.MaxSubLayersMinus1)
	s.ID = int(r.UEMax(15))
	s.ChromaFormatIDC = int(r.UEMax(3))
	if s.ChromaFormatIDC == 3 {
		s.SeparateColourPlane = r.Flag()
	}
	width, height := r.UE(), r.UE()
	if r.Err() == nil {
		if width == 0 || height == 0 {
			return nil, formatError("picture of no size")
		}
		if width > maxSide || height > maxSide || uint64(width)*uint64(height) > maxLumaPs {
			return nil, fmt.Errorf("%w: h265: picture of %d by %d", ErrLimit, width, height)
		}
	}
	s.PicWidthInLumaSamples, s.PicHeightInLumaSamples = int(width), int(height)
	s.ConformanceWindow = r.Flag()
	if s.ConformanceWindow {
		left, right, top, bottom := r.UE(), r.UE(), r.UE(), r.UE()
		if r.Err() == nil {
			x, y := s.SubWidthC(), s.SubHeightC()
			if (uint64(left)+uint64(right))*uint64(x) >= uint64(width) ||
				(uint64(top)+uint64(bottom))*uint64(y) >= uint64(height) {
				return nil, formatError("conformance window leaves no picture")
			}
			s.ConfWinLeftOffset, s.ConfWinRightOffset = int(left), int(right)
			s.ConfWinTopOffset, s.ConfWinBottomOffset = int(top), int(bottom)
		}
	}
	s.BitDepthLumaMinus8 = int(r.UEMax(8))
	s.BitDepthChromaMinus8 = int(r.UEMax(8))
	s.Log2MaxPicOrderCntLsbMinus4 = int(r.UEMax(12))
	s.SubLayerOrderingInfoPresent = r.Flag()
	parseOrdering(&r, &s.SubLayerOrdering, s.SubLayerOrderingInfoPresent, s.MaxSubLayersMinus1)
	s.Log2MinLumaCodingBlockSizeMinus3 = int(r.UEMax(3))
	s.Log2DiffMaxMinLumaCodingBlockSize = int(r.UEMax(3))
	s.Log2MinLumaTransformBlockSizeMinus2 = int(r.UEMax(3))
	s.Log2DiffMaxMinLumaTransformBlockSize = int(r.UEMax(3))
	if r.Err() == nil {
		// CtbLog2SizeY is 4 to 6 in every profile (clause A.3).
		if n := s.CtbLog2SizeY(); n < 4 || n > 6 {
			return nil, formatError("coding tree blocks of 1<<%d", n)
		}
		maxTb := s.Log2MinLumaTransformBlockSizeMinus2 + 2 + s.Log2DiffMaxMinLumaTransformBlockSize
		if maxTb > min(s.CtbLog2SizeY(), 5) || s.Log2MinLumaTransformBlockSizeMinus2+2 >= s.MinCbLog2SizeY() {
			return nil, formatError("transform block sizes out of range")
		}
		if w, h := s.PicWidthInLumaSamples, s.PicHeightInLumaSamples; w%(1<<s.MinCbLog2SizeY()) != 0 || h%(1<<s.MinCbLog2SizeY()) != 0 {
			return nil, formatError("picture size %d by %d is no multiple of the minimum coding block", w, h)
		}
	}
	s.MaxTransformHierarchyDepthInter = int(r.UEMax(4))
	s.MaxTransformHierarchyDepthIntra = int(r.UEMax(4))
	if r.Err() == nil {
		// Clause 7.4.3.2.1: no deeper than from a coding tree block to the
		// smallest transform block.
		deepest := s.CtbLog2SizeY() - (s.Log2MinLumaTransformBlockSizeMinus2 + 2)
		if s.MaxTransformHierarchyDepthInter > deepest || s.MaxTransformHierarchyDepthIntra > deepest {
			return nil, formatError("transform hierarchy deeper than %d", deepest)
		}
	}
	s.ScalingListEnabled = r.Flag()
	if s.ScalingListEnabled {
		s.ScalingListDataPresent = r.Flag()
		if s.ScalingListDataPresent {
			s.ScalingLists = new(ScalingLists)
			s.ScalingLists.parse(&r)
		}
	}
	s.AMPEnabled = r.Flag()
	s.SampleAdaptiveOffsetEnabled = r.Flag()
	s.PCMEnabled = r.Flag()
	if s.PCMEnabled {
		s.PCMSampleBitDepthLumaMinus1 = int(r.U(4))
		s.PCMSampleBitDepthChromaMinus1 = int(r.U(4))
		s.Log2MinPCMLumaCodingBlockSizeMinus3 = int(r.UEMax(2))
		s.Log2DiffMaxMinPCMLumaCodingBlockSize = int(r.UEMax(2))
		s.PCMLoopFilterDisabled = r.Flag()
		if r.Err() == nil {
			if err := s.checkPCM(); err != nil {
				return nil, err
			}
		}
	}
	n := int(r.UEMax(64))
	for i := 0; i < n && r.Err() == nil; i++ {
		var set ShortTermRefPicSet
		set.parse(&r, s.ShortTermRefPicSets, i, n)
		s.ShortTermRefPicSets = append(s.ShortTermRefPicSets, set)
	}
	s.LongTermRefPicsPresent = r.Flag()
	if s.LongTermRefPicsPresent {
		n := int(r.UEMax(32))
		for i := 0; i < n && r.Err() == nil; i++ {
			s.LongTermRefPics = append(s.LongTermRefPics, LongTermRefPic{r.U(s.Log2MaxPicOrderCntLsbMinus4 + 4), r.Flag()})
		}
	}
	s.TemporalMVPEnabled = r.Flag()
	s.StrongIntraSmoothingEnabled = r.Flag()
	s.VUIParametersPresent = r.Flag()
	if r.Err() != nil {
		return nil, r.Err()
	}
	if s.VUIParametersPresent {
		s.VUI.parse(&r, s.MaxSubLayersMinus1)
		if err := r.Err(); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return s, nil
			}
			return nil, err
		}
	}
	s.parseExtensions(&r)
	if r.Err() != nil {
		return nil, r.Err()
	}
	return s, nil
}

// checkPCM applies the ranges clause 7.4.3.2.1 gives the PCM elements.
func (s *SPS) checkPCM() error {
	if s.PCMSampleBitDepthLumaMinus1+1 > s.BitDepthLuma() ||
		s.ChromaArrayType() != 0 && s.PCMSampleBitDepthChromaMinus1+1 > s.BitDepthChroma() {
		return formatError("PCM samples deeper than the picture's")
	}
	lo := s.Log2MinPCMLumaCodingBlockSizeMinus3 + 3
	hi := lo + s.Log2DiffMaxMinPCMLumaCodingBlockSize
	if lo < min(s.MinCbLog2SizeY(), 5) || hi > min(s.CtbLog2SizeY(), 5) {
		return formatError("PCM coding blocks of 1<<%d to 1<<%d", lo, hi)
	}
	return nil
}

func (s *SPS) parseExtensions(r *bits.Reader) {
	s.ExtensionPresent = r.Flag()
	if !s.ExtensionPresent {
		return
	}
	s.RangeExtensionFlag = r.Flag()
	s.MultilayerExtension = r.Flag()
	s.ThreeDExtension = r.Flag()
	s.SCCExtensionFlag = r.Flag()
	s.Extension4Bits = uint8(r.U(4))
	if s.RangeExtensionFlag {
		e := &s.RangeExtension
		for _, f := range []*bool{&e.TransformSkipRotationEnabled, &e.TransformSkipContextEnabled,
			&e.ImplicitRdpcmEnabled, &e.ExplicitRdpcmEnabled, &e.ExtendedPrecisionProcessing,
			&e.IntraSmoothingDisabled, &e.HighPrecisionOffsetsEnabled,
			&e.PersistentRiceAdaptationEnabled, &e.CabacBypassAlignmentEnabled} {
			*f = r.Flag()
		}
	}
	if s.MultilayerExtension {
		s.InterViewMVVertConstraint = r.Flag()
	}
	if s.ThreeDExtension || !s.SCCExtensionFlag {
		return // nothing later affects layer 0
	}
	e := &s.SCCExtension
	e.CurrPicRefEnabled = r.Flag()
	e.PaletteModeEnabled = r.Flag()
	if e.PaletteModeEnabled {
		e.PaletteMaxSize = int(r.UEMax(64))
		e.DeltaPaletteMaxPredictorSize = int(r.UEMax(128))
		e.PalettePredictorInitializersPresent = r.Flag()
		if e.PalettePredictorInitializersPresent {
			n := int(r.UEMax(191)) + 1
			comps := 3
			if s.ChromaFormatIDC == 0 {
				comps = 1
			}
			e.PalettePredictorInitializers = make([][]uint16, comps)
			for c := range e.PalettePredictorInitializers {
				depth := s.BitDepthLuma()
				if c > 0 {
					depth = s.BitDepthChroma()
				}
				for i := 0; i < n && r.Err() == nil; i++ {
					e.PalettePredictorInitializers[c] = append(e.PalettePredictorInitializers[c], uint16(r.U(depth)))
				}
			}
		}
	}
	e.MotionVectorResolutionControlIDC = uint8(r.U(2))
	e.IntraBoundaryFilteringDisabled = r.Flag()
}

// ChromaArrayType is 0 for separate colour planes, else chroma_format_idc.
func (s *SPS) ChromaArrayType() int {
	if s.SeparateColourPlane {
		return 0
	}
	return s.ChromaFormatIDC
}

// SubWidthC is the horizontal chroma subsampling of Table 6-1.
func (s *SPS) SubWidthC() int {
	if s.ChromaFormatIDC == 1 || s.ChromaFormatIDC == 2 {
		return 2
	}
	return 1
}

// SubHeightC is the vertical chroma subsampling of Table 6-1.
func (s *SPS) SubHeightC() int {
	if s.ChromaFormatIDC == 1 {
		return 2
	}
	return 1
}

// BitDepthLuma is BitDepthY.
func (s *SPS) BitDepthLuma() int { return s.BitDepthLumaMinus8 + 8 }

// BitDepthChroma is BitDepthC.
func (s *SPS) BitDepthChroma() int { return s.BitDepthChromaMinus8 + 8 }

// MaxPicOrderCntLsb is MaxPicOrderCntLsb (equation 7-8).
func (s *SPS) MaxPicOrderCntLsb() int32 { return 1 << (s.Log2MaxPicOrderCntLsbMinus4 + 4) }

// MinCbLog2SizeY is the base 2 logarithm of the smallest coding block.
func (s *SPS) MinCbLog2SizeY() int { return s.Log2MinLumaCodingBlockSizeMinus3 + 3 }

// CtbLog2SizeY is the base 2 logarithm of the coding tree block size.
func (s *SPS) CtbLog2SizeY() int { return s.MinCbLog2SizeY() + s.Log2DiffMaxMinLumaCodingBlockSize }

// PicWidthInCtbsY is the picture width in coding tree blocks.
func (s *SPS) PicWidthInCtbsY() int {
	return (s.PicWidthInLumaSamples + 1<<s.CtbLog2SizeY() - 1) >> s.CtbLog2SizeY()
}

// PicHeightInCtbsY is the picture height in coding tree blocks.
func (s *SPS) PicHeightInCtbsY() int {
	return (s.PicHeightInLumaSamples + 1<<s.CtbLog2SizeY() - 1) >> s.CtbLog2SizeY()
}

// PicSizeInCtbsY is the number of coding tree blocks in a picture.
func (s *SPS) PicSizeInCtbsY() int { return s.PicWidthInCtbsY() * s.PicHeightInCtbsY() }

// Width is the coded width in luma samples, before cropping:
// pic_width_in_luma_samples.
func (s *SPS) Width() int { return s.PicWidthInLumaSamples }

// Height is the coded height in luma samples, before cropping:
// pic_height_in_luma_samples.
func (s *SPS) Height() int { return s.PicHeightInLumaSamples }

// Crop is the part of the picture to show, the conformance cropping window, in
// luma samples.
func (s *SPS) Crop() (left, top, width, height int) {
	x, y := s.SubWidthC(), s.SubHeightC()
	left, top = x*s.ConfWinLeftOffset, y*s.ConfWinTopOffset
	width = s.PicWidthInLumaSamples - left - x*s.ConfWinRightOffset
	height = s.PicHeightInLumaSamples - top - y*s.ConfWinBottomOffset
	return left, top, width, height
}

// DPBSize is the decoded picture buffer the stream needs with all temporal
// sub-layers decoded, in pictures: sps_max_dec_pic_buffering_minus1 of the
// highest, plus 1.
func (s *SPS) DPBSize() int {
	return s.SubLayerOrdering[s.MaxSubLayersMinus1].MaxDecPicBufferingMinus1 + 1
}

// ReorderPics is sps_max_num_reorder_pics of the highest sub-layer.
func (s *SPS) ReorderPics() int { return s.SubLayerOrdering[s.MaxSubLayersMinus1].MaxNumReorderPics }

// Supported returns nil for streams within 4:2:0 at 8 to 10 bits with the
// coding tools of the Main and Main 10 profiles, and otherwise an error that
// wraps errors.ErrUnsupported and says why. Parsing and tracking work either
// way.
func (s *SPS) Supported() error {
	switch {
	case s.ChromaFormatIDC != 1:
		return fmt.Errorf("h265: chroma_format_idc %d: %w", s.ChromaFormatIDC, errors.ErrUnsupported)
	case s.BitDepthLuma() > 10 || s.BitDepthChroma() > 10:
		return fmt.Errorf("h265: %d-bit video: %w", max(s.BitDepthLuma(), s.BitDepthChroma()), errors.ErrUnsupported)
	case s.RangeExtension != SPSRangeExtension{}:
		return fmt.Errorf("h265: range extension coding tools: %w", errors.ErrUnsupported)
	case s.SCCExtensionFlag:
		return fmt.Errorf("h265: screen content coding: %w", errors.ErrUnsupported)
	}
	return nil
}
