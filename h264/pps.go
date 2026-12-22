package h264

import (
	"errors"
	"fmt"
	mathbits "math/bits"

	"recursiveai.org/go/onemedia/internal/bits"
)

// PPS is a picture parameter set (clause 7.3.2.2, semantics 7.4.2.2).
type PPS struct {
	ID    int // pic_parameter_set_id, 0 to 255
	SPSID int // seq_parameter_set_id, 0 to 31

	EntropyCodingMode                 bool         // entropy_coding_mode_flag: CABAC
	BottomFieldPicOrderInFramePresent bool         // bottom_field_pic_order_in_frame_present_flag
	NumSliceGroupsMinus1              int          // num_slice_groups_minus1, 0 to 7
	SliceGroupMapType                 int          // slice_group_map_type, 0 to 6
	RunLengthMinus1                   []uint32     // run_length_minus1
	TopLeft                           []uint32     // top_left
	BottomRight                       []uint32     // bottom_right
	SliceGroupChangeDirection         bool         // slice_group_change_direction_flag
	SliceGroupChangeRateMinus1        uint32       // slice_group_change_rate_minus1
	PicSizeInMapUnitsMinus1           int          // pic_size_in_map_units_minus1
	SliceGroupID                      []uint8      // slice_group_id
	NumRefIdxL0DefaultActiveMinus1    int          // num_ref_idx_l0_default_active_minus1
	NumRefIdxL1DefaultActiveMinus1    int          // num_ref_idx_l1_default_active_minus1
	WeightedPred                      bool         // weighted_pred_flag
	WeightedBipredIDC                 int          // weighted_bipred_idc, 0 to 2
	PicInitQPMinus26                  int          // pic_init_qp_minus26
	PicInitQSMinus26                  int          // pic_init_qs_minus26
	ChromaQPIndexOffset               int          // chroma_qp_index_offset
	DeblockingFilterControlPresent    bool         // deblocking_filter_control_present_flag
	ConstrainedIntraPred              bool         // constrained_intra_pred_flag
	RedundantPicCntPresent            bool         // redundant_pic_cnt_present_flag
	Transform8x8Mode                  bool         // transform_8x8_mode_flag
	PicScalingMatrixPresent           bool         // pic_scaling_matrix_present_flag
	ScalingLists                      ScalingLists // the lists as signalled; see [PPS.ScalingMatrix]
	// SecondChromaQPIndexOffset is second_chroma_qp_index_offset, which equals
	// ChromaQPIndexOffset when absent.
	SecondChromaQPIndexOffset int
}

// Supported reports whether pictures using p and s are ones the package is
// meant for: s must be (see [SPS.Supported]) and there must be one slice
// group, as hardware decoders do not take flexible macroblock ordering.
func (p *PPS) Supported(s *SPS) error {
	if err := s.Supported(); err != nil {
		return err
	}
	if p.NumSliceGroupsMinus1 != 0 {
		return fmt.Errorf("h264: slice groups: %w", errors.ErrUnsupported)
	}
	return nil
}

func (p *Parser) parsePPS(nal []byte) (*PPS, error) {
	if len(nal) < 1 || NALType(nal[0]&0x1f) != NALPPS {
		return nil, formatError("not a picture parameter set")
	}
	rbsp, _ := p.unescape(nal, len(nal))
	r := bits.NewReader(rbsp)
	q := &PPS{ID: int(r.UEMax(255)), SPSID: int(r.UEMax(31))}
	if r.Err() != nil {
		return nil, fmt.Errorf("h264: picture parameter set: %w", r.Err())
	}
	s := p.sps[q.SPSID]
	if s == nil {
		return nil, formatError("picture parameter set %d names a missing sequence parameter set %d", q.ID, q.SPSID)
	}
	mapUnits := uint32(s.PicWidthInMbs() * s.PicHeightInMapUnits())
	q.EntropyCodingMode = r.Flag()
	q.BottomFieldPicOrderInFramePresent = r.Flag()
	q.NumSliceGroupsMinus1 = int(r.UEMax(7))
	if q.NumSliceGroupsMinus1 > 0 {
		q.SliceGroupMapType = int(r.UEMax(6))
		switch q.SliceGroupMapType {
		case 0:
			for i := 0; i <= q.NumSliceGroupsMinus1; i++ {
				q.RunLengthMinus1 = append(q.RunLengthMinus1, r.UEMax(mapUnits-1))
			}
		case 2:
			for i := 0; i < q.NumSliceGroupsMinus1; i++ {
				q.TopLeft = append(q.TopLeft, r.UEMax(mapUnits-1))
				q.BottomRight = append(q.BottomRight, r.UEMax(mapUnits-1))
			}
		case 3, 4, 5:
			q.SliceGroupChangeDirection = r.Flag()
			q.SliceGroupChangeRateMinus1 = r.UEMax(mapUnits - 1)
		case 6:
			q.PicSizeInMapUnitsMinus1 = int(r.UEMax(mapUnits - 1))
			width := mathbits.Len(uint(q.NumSliceGroupsMinus1))
			n := q.PicSizeInMapUnitsMinus1 + 1
			if r.Err() == nil && n <= r.Left()/width {
				q.SliceGroupID = make([]uint8, n)
				for i := range q.SliceGroupID {
					q.SliceGroupID[i] = uint8(r.U(width))
				}
			} else {
				r.Fail(formatError("slice group map ends early"))
			}
		}
	}
	q.NumRefIdxL0DefaultActiveMinus1 = int(r.UEMax(31))
	q.NumRefIdxL1DefaultActiveMinus1 = int(r.UEMax(31))
	q.WeightedPred = r.Flag()
	q.WeightedBipredIDC = int(r.U(2))
	if q.WeightedBipredIDC == 3 {
		r.Fail(formatError("weighted_bipred_idc 3"))
	}
	q.PicInitQPMinus26 = int(r.SERange(-26-int32(6*s.BitDepthLumaMinus8), 25))
	q.PicInitQSMinus26 = int(r.SERange(-26, 25))
	q.ChromaQPIndexOffset = int(r.SERange(-12, 12))
	q.DeblockingFilterControlPresent = r.Flag()
	q.ConstrainedIntraPred = r.Flag()
	q.RedundantPicCntPresent = r.Flag()
	q.SecondChromaQPIndexOffset = q.ChromaQPIndexOffset
	if r.MoreRBSPData() {
		q.Transform8x8Mode = r.Flag()
		q.PicScalingMatrixPresent = r.Flag()
		if q.PicScalingMatrixPresent {
			n := 6
			if q.Transform8x8Mode {
				if s.ChromaFormatIDC == 3 {
					n += 6
				} else {
					n += 2
				}
			}
			q.ScalingLists.parse(&r, n)
		}
		q.SecondChromaQPIndexOffset = int(r.SERange(-12, 12))
	}
	if err := r.Err(); err != nil {
		return nil, fmt.Errorf("h264: picture parameter set: %w", err)
	}
	return q, nil
}
