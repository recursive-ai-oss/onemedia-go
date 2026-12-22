package h264

import (
	"errors"
	"fmt"
	"io"

	"recursiveai.org/go/onemedia/internal/bits"
)

// SPS is a sequence parameter set (clause 7.3.2.1, semantics 7.4.2.1).
type SPS struct {
	ProfileIDC uint8 // profile_idc
	// ConstraintSet holds constraint_set0_flag to constraint_set5_flag.
	ConstraintSet    [6]bool
	ReservedZero2Bit uint8 // reserved_zero_2bits
	LevelIDC         uint8 // level_idc
	ID               int   // seq_parameter_set_id, 0 to 31

	ChromaFormatIDC             int          // chroma_format_idc; 1, that is 4:2:0, when absent
	SeparateColourPlane         bool         // separate_colour_plane_flag
	BitDepthLumaMinus8          int          // bit_depth_luma_minus8
	BitDepthChromaMinus8        int          // bit_depth_chroma_minus8
	QPPrimeYZeroTransformBypass bool         // qpprime_y_zero_transform_bypass_flag
	SeqScalingMatrixPresent     bool         // seq_scaling_matrix_present_flag
	ScalingLists                ScalingLists // the lists as signalled; see [PPS.ScalingMatrix]
	Log2MaxFrameNumMinus4       int          // log2_max_frame_num_minus4
	PicOrderCntType             int          // pic_order_cnt_type, 0 to 2
	Log2MaxPicOrderCntLsbMinus4 int          // log2_max_pic_order_cnt_lsb_minus4
	DeltaPicOrderAlwaysZero     bool         // delta_pic_order_always_zero_flag
	OffsetForNonRefPic          int32        // offset_for_non_ref_pic
	OffsetForTopToBottomField   int32        // offset_for_top_to_bottom_field
	OffsetForRefFrame           []int32      // offset_for_ref_frame; its length is num_ref_frames_in_pic_order_cnt_cycle
	MaxNumRefFrames             int          // max_num_ref_frames, 0 to 16
	GapsInFrameNumValueAllowed  bool         // gaps_in_frame_num_value_allowed_flag
	PicWidthInMbsMinus1         int          // pic_width_in_mbs_minus1
	PicHeightInMapUnitsMinus1   int          // pic_height_in_map_units_minus1
	FrameMbsOnly                bool         // frame_mbs_only_flag
	MbAdaptiveFrameField        bool         // mb_adaptive_frame_field_flag
	Direct8x8Inference          bool         // direct_8x8_inference_flag
	FrameCropping               bool         // frame_cropping_flag
	FrameCropLeftOffset         int          // frame_crop_left_offset
	FrameCropRightOffset        int          // frame_crop_right_offset
	FrameCropTopOffset          int          // frame_crop_top_offset
	FrameCropBottomOffset       int          // frame_crop_bottom_offset
	VUIParametersPresent        bool         // vui_parameters_present_flag
	VUI                         VUI          // vui_parameters(), with inferred values where absent
}

// Picture size limit: the largest MaxFS of Table A-1, and the width and height
// that clause A.3.1 f) and g) allow with it.
const (
	maxFrameMbs = 139264
	maxSideMbs  = 1055
)

// hasChromaInfo lists the profiles whose sets carry chroma_format_idc and what
// follows it (clause 7.3.2.1.1).
func hasChromaInfo(profile uint8) bool {
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		return true
	}
	return false
}

// ParseSPS parses a sequence parameter set NAL unit, header byte included. A
// picture larger than any level of Table A-1 allows is an ErrLimit error.
func ParseSPS(nal []byte) (*SPS, error) {
	if len(nal) < 1 || NALType(nal[0]&0x1f) != NALSPS {
		return nil, formatError("not a sequence parameter set")
	}
	r := bits.NewReader(bits.Unescape(make([]byte, 0, len(nal)-1), nal[1:]))
	s := &SPS{ProfileIDC: uint8(r.U(8)), ChromaFormatIDC: 1}
	for i := range s.ConstraintSet {
		s.ConstraintSet[i] = r.Flag()
	}
	s.ReservedZero2Bit = uint8(r.U(2))
	s.LevelIDC = uint8(r.U(8))
	s.ID = int(r.UEMax(31))
	if hasChromaInfo(s.ProfileIDC) {
		s.ChromaFormatIDC = int(r.UEMax(3))
		if s.ChromaFormatIDC == 3 {
			s.SeparateColourPlane = r.Flag()
		}
		s.BitDepthLumaMinus8 = int(r.UEMax(6))
		s.BitDepthChromaMinus8 = int(r.UEMax(6))
		s.QPPrimeYZeroTransformBypass = r.Flag()
		s.SeqScalingMatrixPresent = r.Flag()
		if s.SeqScalingMatrixPresent {
			n := 8
			if s.ChromaFormatIDC == 3 {
				n = 12
			}
			s.ScalingLists.parse(&r, n)
		}
	}
	s.Log2MaxFrameNumMinus4 = int(r.UEMax(12))
	s.PicOrderCntType = int(r.UEMax(2))
	switch s.PicOrderCntType {
	case 0:
		s.Log2MaxPicOrderCntLsbMinus4 = int(r.UEMax(12))
	case 1:
		s.DeltaPicOrderAlwaysZero = r.Flag()
		s.OffsetForNonRefPic = r.SE()
		s.OffsetForTopToBottomField = r.SE()
		if n := r.UEMax(255); n > 0 {
			s.OffsetForRefFrame = make([]int32, n)
			for i := range s.OffsetForRefFrame {
				s.OffsetForRefFrame[i] = r.SE()
			}
		}
	}
	s.MaxNumRefFrames = int(r.UEMax(16))
	s.GapsInFrameNumValueAllowed = r.Flag()
	s.PicWidthInMbsMinus1 = int(r.UE())
	s.PicHeightInMapUnitsMinus1 = int(r.UE())
	s.FrameMbsOnly = r.Flag()
	if !s.FrameMbsOnly {
		s.MbAdaptiveFrameField = r.Flag()
	}
	if r.Err() == nil {
		w, h := uint64(s.PicWidthInMbsMinus1)+1, uint64(s.PicHeightInMapUnitsMinus1)+1
		if !s.FrameMbsOnly {
			h *= 2
		}
		if w > maxSideMbs || h > maxSideMbs || w*h > maxFrameMbs {
			return nil, fmt.Errorf("%w: h264: picture of %d by %d macroblocks", ErrLimit, w, h)
		}
	}
	s.Direct8x8Inference = r.Flag()
	s.FrameCropping = r.Flag()
	if s.FrameCropping {
		left, right, top, bottom := r.UE(), r.UE(), r.UE(), r.UE()
		if r.Err() == nil {
			x, y := s.cropUnit()
			if (uint64(left)+uint64(right))*uint64(x) >= uint64(s.Width()) ||
				(uint64(top)+uint64(bottom))*uint64(y) >= uint64(s.Height()) {
				return nil, formatError("cropping leaves no picture")
			}
			s.FrameCropLeftOffset, s.FrameCropRightOffset = int(left), int(right)
			s.FrameCropTopOffset, s.FrameCropBottomOffset = int(top), int(bottom)
		}
	}
	s.VUIParametersPresent = r.Flag()
	s.VUI.setDefaults()
	if err := r.Err(); err == nil && s.VUIParametersPresent {
		s.VUI.parse(&r)
		// Streams in the wild have sets that stop inside vui_parameters(),
		// which only describes the video: keep what was read in full.
		if errors.Is(r.Err(), io.ErrUnexpectedEOF) {
			return s, nil
		}
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("h264: sequence parameter set: %w", err)
	}
	return s, nil
}

// ChromaArrayType is 0 for monochrome and for separately coded colour planes,
// and chroma_format_idc otherwise.
func (s *SPS) ChromaArrayType() int {
	if s.SeparateColourPlane {
		return 0
	}
	return s.ChromaFormatIDC
}

// BitDepthLuma is the number of bits of a luma sample.
func (s *SPS) BitDepthLuma() int { return s.BitDepthLumaMinus8 + 8 }

// BitDepthChroma is the number of bits of a chroma sample.
func (s *SPS) BitDepthChroma() int { return s.BitDepthChromaMinus8 + 8 }

// MaxFrameNum is the modulus of frame_num.
func (s *SPS) MaxFrameNum() uint32 { return 1 << (s.Log2MaxFrameNumMinus4 + 4) }

// MaxPicOrderCntLsb is the modulus of pic_order_cnt_lsb.
func (s *SPS) MaxPicOrderCntLsb() uint32 { return 1 << (s.Log2MaxPicOrderCntLsbMinus4 + 4) }

// PicWidthInMbs is the coded width in macroblocks.
func (s *SPS) PicWidthInMbs() int { return s.PicWidthInMbsMinus1 + 1 }

// PicHeightInMapUnits is pic_height_in_map_units_minus1 plus 1.
func (s *SPS) PicHeightInMapUnits() int { return s.PicHeightInMapUnitsMinus1 + 1 }

// FrameHeightInMbs is the coded height of a frame in macroblocks.
func (s *SPS) FrameHeightInMbs() int {
	if s.FrameMbsOnly {
		return s.PicHeightInMapUnits()
	}
	return 2 * s.PicHeightInMapUnits()
}

// Width is the coded width of a frame in luma samples, before cropping.
func (s *SPS) Width() int { return 16 * s.PicWidthInMbs() }

// Height is the coded height of a frame in luma samples, before cropping.
func (s *SPS) Height() int { return 16 * s.FrameHeightInMbs() }

// cropUnit is CropUnitX and CropUnitY of clause 7.4.2.1.1.
func (s *SPS) cropUnit() (x, y int) {
	x, y = 1, 1
	if t := s.ChromaArrayType(); t == 1 || t == 2 {
		x = 2
		if t == 1 {
			y = 2
		}
	}
	if !s.FrameMbsOnly {
		y *= 2
	}
	return x, y
}

// Crop returns the output rectangle of a frame in luma samples: its left and
// top edges and its size.
func (s *SPS) Crop() (left, top, width, height int) {
	x, y := s.cropUnit()
	left, top = x*s.FrameCropLeftOffset, y*s.FrameCropTopOffset
	return left, top, s.Width() - left - x*s.FrameCropRightOffset, s.Height() - top - y*s.FrameCropBottomOffset
}

// MinLumaBiPredSize8x8 reports whether the level restricts bi-prediction to
// blocks of 8x8 luma samples and larger (clause A.3.3.2): level 3.1 and up.
func (s *SPS) MinLumaBiPredSize8x8() bool { return s.LevelIDC >= 31 }

// maxDpbMbs is MaxDpbMbs of Table A-1, or 0 for a level it does not list.
func (s *SPS) maxDpbMbs() int {
	// Level 1b is level_idc 9, or 11 with constraint_set3_flag in the
	// Baseline, Main and Extended profiles (clause A.3).
	if s.LevelIDC == 9 || s.LevelIDC == 11 && s.ConstraintSet[3] && (s.ProfileIDC == 66 || s.ProfileIDC == 77 || s.ProfileIDC == 88) {
		return 396
	}
	switch s.LevelIDC {
	case 10:
		return 396
	case 11:
		return 900
	case 12, 13, 20:
		return 2376
	case 21:
		return 4752
	case 22, 30:
		return 8100
	case 31:
		return 18000
	case 32:
		return 20480
	case 40, 41:
		return 32768
	case 42:
		return 34816
	case 50:
		return 110400
	case 51, 52:
		return 184320
	case 60, 61, 62:
		return 696320
	}
	return 0
}

// MaxDpbFrames is the number of frames the level allows the decoded picture
// buffer for this picture size (clause A.3.1 h), at most 16. A level outside
// Table A-1 gives 16.
func (s *SPS) MaxDpbFrames() int {
	if m := s.maxDpbMbs(); m > 0 {
		return min(m/(s.PicWidthInMbs()*s.FrameHeightInMbs()), 16)
	}
	return 16
}

// intraOnly reports the case in which clause E.2.1 infers that no picture is
// held for later output.
func (s *SPS) intraOnly() bool {
	switch s.ProfileIDC {
	case 44, 86, 100, 110, 122, 244:
		return s.ConstraintSet[3]
	}
	return false
}

// DPBSize is the number of frames the decoded picture buffer holds:
// max_dec_frame_buffering, or what clause E.2.1 infers, but at least
// max_num_ref_frames and 1, and at most 16. A [Tracker] uses one slot more,
// for the picture being decoded.
func (s *SPS) DPBSize() int {
	n := s.MaxDpbFrames()
	switch {
	case s.VUIParametersPresent && s.VUI.BitstreamRestriction:
		n = s.VUI.MaxDecFrameBuffering
	case s.intraOnly():
		n = 0
	}
	return min(max(n, s.MaxNumRefFrames, 1), 16)
}

// ReorderFrames is max_num_reorder_frames, or what clause E.2.1 infers, and 0
// with picture order count type 2, where output order is decoding order. It
// bounds how many frames wait for output.
func (s *SPS) ReorderFrames() int {
	switch {
	case s.PicOrderCntType == 2:
		return 0
	case s.VUIParametersPresent && s.VUI.BitstreamRestriction:
		return min(s.VUI.MaxNumReorderFrames, s.DPBSize())
	case s.intraOnly():
		return 0
	}
	return s.DPBSize()
}

// Supported reports whether the stream is one the package is meant for: the
// Baseline, Main or High profile with 8-bit 4:2:0 video, field pictures and
// macroblock-adaptive frames included. Otherwise it returns an error that
// wraps errors.ErrUnsupported and says why. Parsing and tracking work either
// way.
func (s *SPS) Supported() error {
	switch {
	case s.ProfileIDC != 66 && s.ProfileIDC != 77 && s.ProfileIDC != 100:
		return fmt.Errorf("h264: profile_idc %d: %w", s.ProfileIDC, errors.ErrUnsupported)
	case s.ChromaFormatIDC != 1:
		return fmt.Errorf("h264: chroma_format_idc %d: %w", s.ChromaFormatIDC, errors.ErrUnsupported)
	case s.BitDepthLumaMinus8 != 0 || s.BitDepthChromaMinus8 != 0:
		return fmt.Errorf("h264: %d-bit video: %w", max(s.BitDepthLuma(), s.BitDepthChroma()), errors.ErrUnsupported)
	}
	return nil
}
