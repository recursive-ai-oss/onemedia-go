package h264

import "recursiveai.org/go/onemedia/internal/bits"

// VUI is the video usability information of Annex E (vui_parameters()).
type VUI struct {
	AspectRatioInfoPresent         bool   // aspect_ratio_info_present_flag
	AspectRatioIDC                 uint8  // aspect_ratio_idc; 255 is Extended_SAR
	SARWidth                       int    // sar_width
	SARHeight                      int    // sar_height
	OverscanInfoPresent            bool   // overscan_info_present_flag
	OverscanAppropriate            bool   // overscan_appropriate_flag
	VideoSignalTypePresent         bool   // video_signal_type_present_flag
	VideoFormat                    uint8  // video_format; 5 when absent
	VideoFullRange                 bool   // video_full_range_flag
	ColourDescriptionPresent       bool   // colour_description_present_flag
	ColourPrimaries                uint8  // colour_primaries; 2 when absent
	TransferCharacteristics        uint8  // transfer_characteristics; 2 when absent
	MatrixCoefficients             uint8  // matrix_coefficients; 2 when absent
	ChromaLocInfoPresent           bool   // chroma_loc_info_present_flag
	ChromaSampleLocTypeTopField    int    // chroma_sample_loc_type_top_field
	ChromaSampleLocTypeBottomField int    // chroma_sample_loc_type_bottom_field
	TimingInfoPresent              bool   // timing_info_present_flag
	NumUnitsInTick                 uint32 // num_units_in_tick
	TimeScale                      uint32 // time_scale
	FixedFrameRate                 bool   // fixed_frame_rate_flag
	NALHRDParametersPresent        bool   // nal_hrd_parameters_present_flag
	NALHRD                         HRD    // hrd_parameters() after nal_hrd_parameters_present_flag
	VCLHRDParametersPresent        bool   // vcl_hrd_parameters_present_flag
	VCLHRD                         HRD    // hrd_parameters() after vcl_hrd_parameters_present_flag
	LowDelayHRD                    bool   // low_delay_hrd_flag
	PicStructPresent               bool   // pic_struct_present_flag
	BitstreamRestriction           bool   // bitstream_restriction_flag
	// The elements below follow bitstream_restriction_flag. When it is unset
	// they are zero, apart from the inferences noted; see [SPS.DPBSize] and
	// [SPS.ReorderFrames] for the two that depend on the level.
	MotionVectorsOverPicBoundaries bool // motion_vectors_over_pic_boundaries_flag; true when absent
	MaxBytesPerPicDenom            int  // max_bytes_per_pic_denom; 2 when absent
	MaxBitsPerMbDenom              int  // max_bits_per_mb_denom; 1 when absent
	Log2MaxMvLengthHorizontal      int  // log2_max_mv_length_horizontal; 15 when absent
	Log2MaxMvLengthVertical        int  // log2_max_mv_length_vertical; 15 when absent
	MaxNumReorderFrames            int  // max_num_reorder_frames
	MaxDecFrameBuffering           int  // max_dec_frame_buffering
}

// HRD is hrd_parameters() (clause E.1.2). Its schedules beyond CPBCntMinus1 are
// zero.
type HRD struct {
	CPBCntMinus1                       int        // cpb_cnt_minus1, 0 to 31
	BitRateScale                       uint8      // bit_rate_scale
	CPBSizeScale                       uint8      // cpb_size_scale
	BitRateValueMinus1                 [32]uint32 // bit_rate_value_minus1
	CPBSizeValueMinus1                 [32]uint32 // cpb_size_value_minus1
	CBR                                [32]bool   // cbr_flag
	InitialCPBRemovalDelayLengthMinus1 uint8      // initial_cpb_removal_delay_length_minus1
	CPBRemovalDelayLengthMinus1        uint8      // cpb_removal_delay_length_minus1
	DPBOutputDelayLengthMinus1         uint8      // dpb_output_delay_length_minus1
	TimeOffsetLength                   uint8      // time_offset_length
}

// sampleAspect is Table E-1.
var sampleAspect = [17][2]int{{0, 0}, {1, 1}, {12, 11}, {10, 11}, {16, 11}, {40, 33}, {24, 11}, {20, 11},
	{32, 11}, {80, 33}, {18, 11}, {15, 11}, {64, 33}, {160, 99}, {4, 3}, {3, 2}, {2, 1}}

// SampleAspect returns the width and height of a sample's shape, or 0, 0 when
// it is not given.
func (v *VUI) SampleAspect() (width, height int) {
	if v.AspectRatioIDC == 255 {
		if v.SARWidth == 0 || v.SARHeight == 0 {
			return 0, 0
		}
		return v.SARWidth, v.SARHeight
	}
	if int(v.AspectRatioIDC) < len(sampleAspect) {
		a := sampleAspect[v.AspectRatioIDC]
		return a[0], a[1]
	}
	return 0, 0
}

// FrameRate returns the frame rate the timing elements give, as a fraction:
// time_scale over twice num_units_in_tick. It is 0, 0 when they are absent or
// zero. It is the true rate only when FixedFrameRate is set.
func (v *VUI) FrameRate() (num, den uint64) {
	if !v.TimingInfoPresent || v.TimeScale == 0 || v.NumUnitsInTick == 0 {
		return 0, 0
	}
	return uint64(v.TimeScale), 2 * uint64(v.NumUnitsInTick)
}

func (v *VUI) setDefaults() {
	*v = VUI{VideoFormat: 5, ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2,
		MotionVectorsOverPicBoundaries: true, MaxBytesPerPicDenom: 2, MaxBitsPerMbDenom: 1,
		Log2MaxMvLengthHorizontal: 15, Log2MaxMvLengthVertical: 15}
}

// parse reads vui_parameters(). When the data ends inside it, v holds the
// groups of elements that were complete and the inferred values of the rest.
func (v *VUI) parse(r *bits.Reader) {
	kept := *v
	defer func() {
		if r.Err() != nil {
			*v = kept
		}
	}()
	keep := func() {
		if r.Err() == nil {
			kept = *v
		}
	}
	if v.AspectRatioInfoPresent = r.Flag(); v.AspectRatioInfoPresent {
		v.AspectRatioIDC = uint8(r.U(8))
		if v.AspectRatioIDC == 255 {
			v.SARWidth = int(r.U(16))
			v.SARHeight = int(r.U(16))
		}
	}
	keep()
	if v.OverscanInfoPresent = r.Flag(); v.OverscanInfoPresent {
		v.OverscanAppropriate = r.Flag()
	}
	keep()
	if v.VideoSignalTypePresent = r.Flag(); v.VideoSignalTypePresent {
		v.VideoFormat = uint8(r.U(3))
		v.VideoFullRange = r.Flag()
		if v.ColourDescriptionPresent = r.Flag(); v.ColourDescriptionPresent {
			v.ColourPrimaries = uint8(r.U(8))
			v.TransferCharacteristics = uint8(r.U(8))
			v.MatrixCoefficients = uint8(r.U(8))
		}
	}
	keep()
	if v.ChromaLocInfoPresent = r.Flag(); v.ChromaLocInfoPresent {
		v.ChromaSampleLocTypeTopField = int(r.UEMax(5))
		v.ChromaSampleLocTypeBottomField = int(r.UEMax(5))
	}
	keep()
	if v.TimingInfoPresent = r.Flag(); v.TimingInfoPresent {
		v.NumUnitsInTick = r.U(32)
		v.TimeScale = r.U(32)
		v.FixedFrameRate = r.Flag()
	}
	keep()
	if v.NALHRDParametersPresent = r.Flag(); v.NALHRDParametersPresent {
		v.NALHRD.parse(r)
	}
	keep()
	if v.VCLHRDParametersPresent = r.Flag(); v.VCLHRDParametersPresent {
		v.VCLHRD.parse(r)
	}
	keep()
	if v.NALHRDParametersPresent || v.VCLHRDParametersPresent {
		v.LowDelayHRD = r.Flag()
	}
	keep()
	v.PicStructPresent = r.Flag()
	keep()
	if v.BitstreamRestriction = r.Flag(); v.BitstreamRestriction {
		v.MotionVectorsOverPicBoundaries = r.Flag()
		v.MaxBytesPerPicDenom = int(r.UEMax(16))
		v.MaxBitsPerMbDenom = int(r.UEMax(16))
		v.Log2MaxMvLengthHorizontal = int(r.UEMax(16))
		v.Log2MaxMvLengthVertical = int(r.UEMax(16))
		v.MaxNumReorderFrames = int(r.UEMax(16))
		v.MaxDecFrameBuffering = int(r.UEMax(16))
	}
}

func (h *HRD) parse(r *bits.Reader) {
	h.CPBCntMinus1 = int(r.UEMax(31))
	h.BitRateScale = uint8(r.U(4))
	h.CPBSizeScale = uint8(r.U(4))
	for i := 0; i <= h.CPBCntMinus1; i++ {
		h.BitRateValueMinus1[i] = r.UE()
		h.CPBSizeValueMinus1[i] = r.UE()
		h.CBR[i] = r.Flag()
	}
	h.InitialCPBRemovalDelayLengthMinus1 = uint8(r.U(5))
	h.CPBRemovalDelayLengthMinus1 = uint8(r.U(5))
	h.DPBOutputDelayLengthMinus1 = uint8(r.U(5))
	h.TimeOffsetLength = uint8(r.U(5))
}
