package h265

import "recursiveai.org/go/onemedia/internal/bits"

// VUI is vui_parameters() (clause E.2.1). Absent values are the inferred ones.
type VUI struct {
	AspectRatioInfoPresent bool  // aspect_ratio_info_present_flag
	AspectRatioIDC         uint8 // aspect_ratio_idc; 255 is EXTENDED_SAR
	SARWidth               uint16
	SARHeight              uint16

	OverscanInfoPresent bool // overscan_info_present_flag
	OverscanAppropriate bool // overscan_appropriate_flag

	VideoSignalTypePresent   bool  // video_signal_type_present_flag
	VideoFormat              uint8 // video_format; 5, unspecified, when absent
	VideoFullRange           bool  // video_full_range_flag
	ColourDescriptionPresent bool  // colour_description_present_flag
	ColourPrimaries          uint8 // colour_primaries; 2, unspecified, when absent
	TransferCharacteristics  uint8 // transfer_characteristics; 2 when absent
	MatrixCoeffs             uint8 // matrix_coeffs; 2 when absent

	ChromaLocInfoPresent           bool // chroma_loc_info_present_flag
	ChromaSampleLocTypeTopField    int  // chroma_sample_loc_type_top_field
	ChromaSampleLocTypeBottomField int  // chroma_sample_loc_type_bottom_field

	NeutralChromaIndication bool // neutral_chroma_indication_flag
	FieldSeq                bool // field_seq_flag: the pictures are fields
	FrameFieldInfoPresent   bool // frame_field_info_present_flag: see [PicTiming]

	DefaultDisplayWindow   bool   // default_display_window_flag
	DefDispWinLeftOffset   uint32 // def_disp_win_left_offset
	DefDispWinRightOffset  uint32 // def_disp_win_right_offset
	DefDispWinTopOffset    uint32 // def_disp_win_top_offset
	DefDispWinBottomOffset uint32 // def_disp_win_bottom_offset

	TimingInfoPresent        bool   // vui_timing_info_present_flag
	NumUnitsInTick           uint32 // vui_num_units_in_tick
	TimeScale                uint32 // vui_time_scale
	PocProportionalToTiming  bool   // vui_poc_proportional_to_timing_flag
	NumTicksPocDiffOneMinus1 uint32 // vui_num_ticks_poc_diff_one_minus1
	HRDParametersPresent     bool   // vui_hrd_parameters_present_flag
	HRD                      HRDParameters

	BitstreamRestriction           bool // bitstream_restriction_flag
	TilesFixedStructure            bool // tiles_fixed_structure_flag
	MotionVectorsOverPicBoundaries bool // motion_vectors_over_pic_boundaries_flag
	RestrictedRefPicLists          bool // restricted_ref_pic_lists_flag
	MinSpatialSegmentationIDC      int  // min_spatial_segmentation_idc
	MaxBytesPerPicDenom            int  // max_bytes_per_pic_denom
	MaxBitsPerMinCUDenom           int  // max_bits_per_min_cu_denom
	Log2MaxMVLengthHorizontal      int  // log2_max_mv_length_horizontal
	Log2MaxMVLengthVertical        int  // log2_max_mv_length_vertical
}

func defaultVUI() VUI {
	return VUI{
		VideoFormat: 5, ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoeffs: 2,
		MotionVectorsOverPicBoundaries: true, MaxBytesPerPicDenom: 2, MaxBitsPerMinCUDenom: 1,
		Log2MaxMVLengthHorizontal: 15, Log2MaxMVLengthVertical: 15,
	}
}

func (v *VUI) parse(r *bits.Reader, maxSub int) {
	v.AspectRatioInfoPresent = r.Flag()
	if v.AspectRatioInfoPresent {
		v.AspectRatioIDC = uint8(r.U(8))
		if v.AspectRatioIDC == 255 {
			v.SARWidth = uint16(r.U(16))
			v.SARHeight = uint16(r.U(16))
		}
	}
	v.OverscanInfoPresent = r.Flag()
	if v.OverscanInfoPresent {
		v.OverscanAppropriate = r.Flag()
	}
	v.VideoSignalTypePresent = r.Flag()
	if v.VideoSignalTypePresent {
		v.VideoFormat = uint8(r.U(3))
		v.VideoFullRange = r.Flag()
		v.ColourDescriptionPresent = r.Flag()
		if v.ColourDescriptionPresent {
			v.ColourPrimaries = uint8(r.U(8))
			v.TransferCharacteristics = uint8(r.U(8))
			v.MatrixCoeffs = uint8(r.U(8))
		}
	}
	v.ChromaLocInfoPresent = r.Flag()
	if v.ChromaLocInfoPresent {
		v.ChromaSampleLocTypeTopField = int(r.UEMax(5))
		v.ChromaSampleLocTypeBottomField = int(r.UEMax(5))
	}
	v.NeutralChromaIndication = r.Flag()
	v.FieldSeq = r.Flag()
	v.FrameFieldInfoPresent = r.Flag()
	v.DefaultDisplayWindow = r.Flag()
	if v.DefaultDisplayWindow {
		v.DefDispWinLeftOffset = r.UE()
		v.DefDispWinRightOffset = r.UE()
		v.DefDispWinTopOffset = r.UE()
		v.DefDispWinBottomOffset = r.UE()
	}
	v.TimingInfoPresent = r.Flag()
	if v.TimingInfoPresent {
		v.NumUnitsInTick = r.U(32)
		v.TimeScale = r.U(32)
		v.PocProportionalToTiming = r.Flag()
		if v.PocProportionalToTiming {
			v.NumTicksPocDiffOneMinus1 = r.UE()
		}
		v.HRDParametersPresent = r.Flag()
		if v.HRDParametersPresent {
			v.HRD.parse(r, true, maxSub)
		}
	}
	v.BitstreamRestriction = r.Flag()
	if v.BitstreamRestriction {
		v.TilesFixedStructure = r.Flag()
		v.MotionVectorsOverPicBoundaries = r.Flag()
		v.RestrictedRefPicLists = r.Flag()
		v.MinSpatialSegmentationIDC = int(r.UEMax(4095))
		v.MaxBytesPerPicDenom = int(r.UEMax(16))
		v.MaxBitsPerMinCUDenom = int(r.UEMax(16))
		v.Log2MaxMVLengthHorizontal = int(r.UEMax(16))
		v.Log2MaxMVLengthVertical = int(r.UEMax(16))
	}
}
