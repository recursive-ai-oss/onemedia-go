package h264

import (
	"errors"
	"fmt"
	mathbits "math/bits"

	"recursiveai.org/go/onemedia/internal/bits"
)

// SliceType is slice_type modulo 5 (Table 7-6).
type SliceType uint8

// The slice types of Table 7-6.
const (
	SliceP  SliceType = 0
	SliceB  SliceType = 1
	SliceI  SliceType = 2
	SliceSP SliceType = 3
	SliceSI SliceType = 4
)

// String returns the name of Table 7-6.
func (t SliceType) String() string {
	switch t {
	case SliceP:
		return "P"
	case SliceB:
		return "B"
	case SliceI:
		return "I"
	case SliceSP:
		return "SP"
	case SliceSI:
		return "SI"
	}
	return "invalid"
}

// Intra reports whether the slice refers to no other picture: I and SI.
func (t SliceType) Intra() bool { return t == SliceI || t == SliceSI }

// RefPicListModification is one operation of ref_pic_list_modification()
// (clause 7.3.3.1), the closing operation left out.
type RefPicListModification struct {
	IDC                 uint8  // modification_of_pic_nums_idc: 0, 1 or 2
	AbsDiffPicNumMinus1 uint32 // abs_diff_pic_num_minus1, with IDC 0 or 1
	LongTermPicNum      uint32 // long_term_pic_num, with IDC 2
}

// MemoryManagement is one memory management control operation of
// dec_ref_pic_marking() (clause 7.3.3.3), the closing operation left out.
type MemoryManagement struct {
	Operation                 uint8  // memory_management_control_operation: 1 to 6
	DifferenceOfPicNumsMinus1 uint32 // difference_of_pic_nums_minus1, with 1 and 3
	LongTermPicNum            uint32 // long_term_pic_num, with 2
	LongTermFrameIdx          uint32 // long_term_frame_idx, with 3 and 6
	MaxLongTermFrameIdxPlus1  uint32 // max_long_term_frame_idx_plus1, with 4
}

// PredWeight is the entry of pred_weight_table() (clause 7.3.3.2) for one
// reference index. With a flag unset the weight and offset are the inferred
// ones, 1 shifted by the denominator and 0. Chroma index 0 is Cb, 1 is Cr.
type PredWeight struct {
	LumaWeightFlag   bool     // luma_weight_lX_flag
	LumaWeight       int16    // luma_weight_lX
	LumaOffset       int16    // luma_offset_lX
	ChromaWeightFlag bool     // chroma_weight_lX_flag
	ChromaWeight     [2]int16 // chroma_weight_lX
	ChromaOffset     [2]int16 // chroma_offset_lX
}

// SliceHeader is slice_header() (clause 7.3.3, semantics 7.4.3), with the NAL
// header it came in. [Parser.ParseSlice] fills it; the slices it holds are
// reused by the next call with the same SliceHeader, so a copy of the struct
// shares them.
type SliceHeader struct {
	NALRefIDC uint8   // nal_ref_idc
	NALType   NALType // nal_unit_type: NALSlice or NALIDRSlice
	SPS       *SPS    // the sequence parameter set in use
	PPS       *PPS    // the picture parameter set named by PPSID

	FirstMbInSlice int // first_mb_in_slice
	// RawSliceType is slice_type as coded, 0 to 9: from 5 up, every slice of
	// the picture has the same type.
	RawSliceType            uint8
	Type                    SliceType // slice_type modulo 5
	PPSID                   int       // pic_parameter_set_id
	ColourPlaneID           uint8     // colour_plane_id
	FrameNum                uint32    // frame_num
	FieldPic                bool      // field_pic_flag
	BottomField             bool      // bottom_field_flag
	IDRPicID                uint32    // idr_pic_id
	PicOrderCntLsb          uint32    // pic_order_cnt_lsb
	DeltaPicOrderCntBottom  int32     // delta_pic_order_cnt_bottom
	DeltaPicOrderCnt        [2]int32  // delta_pic_order_cnt
	RedundantPicCnt         int       // redundant_pic_cnt; above 0 marks a redundant slice, which may be dropped
	DirectSpatialMvPred     bool      // direct_spatial_mv_pred_flag
	NumRefIdxActiveOverride bool      // num_ref_idx_active_override_flag
	// NumRefIdxL0ActiveMinus1 and NumRefIdxL1ActiveMinus1 are
	// num_ref_idx_l0_active_minus1 and num_ref_idx_l1_active_minus1, from the
	// picture parameter set unless overridden. Each is 0 for a list the slice
	// type does not use.
	NumRefIdxL0ActiveMinus1 int
	NumRefIdxL1ActiveMinus1 int

	RefPicListModificationFlagL0 bool                     // ref_pic_list_modification_flag_l0
	RefPicListModificationFlagL1 bool                     // ref_pic_list_modification_flag_l1
	ModificationL0               []RefPicListModification // the operations for list 0
	ModificationL1               []RefPicListModification // the operations for list 1

	// PredWeightTable reports that pred_weight_table() was present. The
	// entries of WeightL0 and WeightL1 beyond the active reference indices are
	// zero.
	PredWeightTable       bool
	LumaLog2WeightDenom   int            // luma_log2_weight_denom
	ChromaLog2WeightDenom int            // chroma_log2_weight_denom
	WeightL0              [32]PredWeight // by reference index into list 0
	WeightL1              [32]PredWeight // by reference index into list 1

	NoOutputOfPriorPics       bool               // no_output_of_prior_pics_flag
	LongTermReference         bool               // long_term_reference_flag
	AdaptiveRefPicMarkingMode bool               // adaptive_ref_pic_marking_mode_flag
	MemoryManagement          []MemoryManagement // the memory management control operations, in order

	CabacInitIDC               int    // cabac_init_idc
	SliceQPDelta               int    // slice_qp_delta
	SPForSwitch                bool   // sp_for_switch_flag
	SliceQSDelta               int    // slice_qs_delta
	DisableDeblockingFilterIDC int    // disable_deblocking_filter_idc
	SliceAlphaC0OffsetDiv2     int    // slice_alpha_c0_offset_div2
	SliceBetaOffsetDiv2        int    // slice_beta_offset_div2
	SliceGroupChangeCycle      uint32 // slice_group_change_cycle

	// HeaderBits is the length of slice_header() in bits, counted after the
	// NAL header byte, with emulation prevention bytes removed.
	HeaderBits int
	// DataBitOffset is where slice_data() begins, in bits from the first bit
	// of the NAL header byte: 8 plus HeaderBits. Emulation prevention bytes are
	// not counted. With CABAC, slice_data() opens with the one bits that align
	// to a byte, which this offset precedes.
	DataBitOffset int
	// EmulationPreventionBytes is the number of emulation prevention bytes
	// stored within the header. In the unit as stored, slice_data() therefore
	// begins DataBitOffset + 8*EmulationPreventionBytes bits after its start.
	EmulationPreventionBytes int
}

// IDR reports IdrPicFlag: a slice of an IDR picture.
func (h *SliceHeader) IDR() bool { return h.NALType == NALIDRSlice }

// Reference reports that nal_ref_idc is not 0: the picture is a reference.
func (h *SliceHeader) Reference() bool { return h.NALRefIDC != 0 }

// MBAFF is MbaffFrameFlag: a frame whose macroblock pairs may be coded as
// fields.
func (h *SliceHeader) MBAFF() bool {
	return h.SPS != nil && h.SPS.MbAdaptiveFrameField && !h.FieldPic
}

// SliceQP is SliceQPY, the initial luma quantiser of the slice.
func (h *SliceHeader) SliceQP() int { return 26 + h.PPS.PicInitQPMinus26 + h.SliceQPDelta }

// HasMMCO5 reports a memory management control operation 5, which empties the
// reference buffer and restarts the order counts.
func (h *SliceHeader) HasMMCO5() bool {
	for _, m := range h.MemoryManagement {
		if m.Operation == 5 {
			return true
		}
	}
	return false
}

// StartsPicture reports whether h, following prev in decoding order, is the
// first slice of another primary picture (clause 7.4.1.2.4). Redundant slices
// never start one. The two fields of a frame are two pictures. With a prev that
// no Parser filled, h starts a picture.
func (h *SliceHeader) StartsPicture(prev *SliceHeader) bool {
	if h.RedundantPicCnt > 0 {
		return false
	}
	if prev.SPS == nil || h.SPS == nil || h.FrameNum != prev.FrameNum || h.PPSID != prev.PPSID || h.FieldPic != prev.FieldPic ||
		h.FieldPic && h.BottomField != prev.BottomField ||
		(h.NALRefIDC == 0) != (prev.NALRefIDC == 0) || h.IDR() != prev.IDR() ||
		h.IDR() && h.IDRPicID != prev.IDRPicID {
		return true
	}
	type0 := h.SPS.PicOrderCntType == 0 && prev.SPS.PicOrderCntType == 0
	type1 := h.SPS.PicOrderCntType == 1 && prev.SPS.PicOrderCntType == 1
	return type0 && (h.PicOrderCntLsb != prev.PicOrderCntLsb || h.DeltaPicOrderCntBottom != prev.DeltaPicOrderCntBottom) ||
		type1 && h.DeltaPicOrderCnt != prev.DeltaPicOrderCnt
}

// ParseSlice parses the header of a slice NAL unit into h, using the parameter
// sets added before. A unit of another type, or a data partition, is an error
// that wraps errors.ErrUnsupported; a slice that names a missing parameter set
// is an ErrFormat error. After an error the contents of h are undefined.
func (p *Parser) ParseSlice(n NAL, h *SliceHeader) error {
	if !n.Type.IsSlice() || len(n.Data) == 0 {
		return fmt.Errorf("h264: NAL unit type %d is not a slice: %w", n.Type, errors.ErrUnsupported)
	}
	// The header is at the front of a long unit: unescape only as much as it
	// turns out to need.
	for limit := 128; ; limit *= 8 {
		rbsp, all := p.unescape(n.Data, limit)
		err := p.parseSlice(n, rbsp, h)
		if err == nil {
			h.countEPB(n.Data)
			return nil
		}
		if all || !pastEnd(err) {
			return err
		}
	}
}

func (h *SliceHeader) countEPB(data []byte) {
	left := (h.HeaderBits + 7) / 8
	zeros, count := 0, 0
	for _, b := range data[1:] {
		if left == 0 {
			break
		}
		if zeros >= 2 && b == 3 {
			count, zeros = count+1, 0
			continue
		}
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
		left--
	}
	h.EmulationPreventionBytes = count
}

func (p *Parser) parseSlice(n NAL, rbsp []byte, h *SliceHeader) error {
	*h = SliceHeader{NALRefIDC: n.RefIDC, NALType: n.Type, ModificationL0: h.ModificationL0[:0],
		ModificationL1: h.ModificationL1[:0], MemoryManagement: h.MemoryManagement[:0]}
	r := bits.NewReader(rbsp)
	firstMb := r.UE()
	h.RawSliceType = uint8(r.UEMax(9))
	h.Type = SliceType(h.RawSliceType % 5)
	h.PPSID = int(r.UEMax(255))
	if err := r.Err(); err != nil {
		return fmt.Errorf("h264: slice header: %w", err)
	}
	pps := p.pps[h.PPSID]
	if pps == nil {
		return formatError("slice names missing picture parameter set %d", h.PPSID)
	}
	sps := p.sps[pps.SPSID]
	if sps == nil {
		return formatError("slice names missing sequence parameter set %d", pps.SPSID)
	}
	h.PPS, h.SPS = pps, sps
	if h.IDR() && h.NALRefIDC == 0 {
		return formatError("IDR slice with nal_ref_idc 0")
	}
	if sps.SeparateColourPlane {
		h.ColourPlaneID = uint8(r.U(2))
	}
	h.FrameNum = r.U(sps.Log2MaxFrameNumMinus4 + 4)
	if !sps.FrameMbsOnly {
		h.FieldPic = r.Flag()
		if h.FieldPic {
			h.BottomField = r.Flag()
		}
	}
	if h.IDR() {
		h.IDRPicID = r.UEMax(1<<16 - 1)
	}
	// Clause 7.4.3: first_mb_in_slice addresses a macroblock of the picture,
	// or a macroblock pair of an MBAFF frame.
	mbs := sps.PicWidthInMbs() * sps.FrameHeightInMbs()
	if h.FieldPic || h.MBAFF() {
		mbs /= 2
	}
	if uint64(firstMb) >= uint64(mbs) {
		return formatError("first_mb_in_slice %d of %d", firstMb, mbs)
	}
	h.FirstMbInSlice = int(firstMb)
	switch sps.PicOrderCntType {
	case 0:
		h.PicOrderCntLsb = r.U(sps.Log2MaxPicOrderCntLsbMinus4 + 4)
		if pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
			h.DeltaPicOrderCntBottom = r.SE()
		}
	case 1:
		if !sps.DeltaPicOrderAlwaysZero {
			h.DeltaPicOrderCnt[0] = r.SE()
			if pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
				h.DeltaPicOrderCnt[1] = r.SE()
			}
		}
	}
	if pps.RedundantPicCntPresent {
		h.RedundantPicCnt = int(r.UEMax(127))
	}
	if h.Type == SliceB {
		h.DirectSpatialMvPred = r.Flag()
	}
	if !h.Type.Intra() {
		h.NumRefIdxL0ActiveMinus1 = pps.NumRefIdxL0DefaultActiveMinus1
		if h.Type == SliceB {
			h.NumRefIdxL1ActiveMinus1 = pps.NumRefIdxL1DefaultActiveMinus1
		}
		h.NumRefIdxActiveOverride = r.Flag()
		if h.NumRefIdxActiveOverride {
			h.NumRefIdxL0ActiveMinus1 = int(r.UEMax(31))
			if h.Type == SliceB {
				h.NumRefIdxL1ActiveMinus1 = int(r.UEMax(31))
			}
		}
		limit := 15
		if h.FieldPic {
			limit = 31
		}
		if h.NumRefIdxL0ActiveMinus1 > limit || h.NumRefIdxL1ActiveMinus1 > limit {
			return formatError("more reference indices than a picture may use")
		}
		h.RefPicListModificationFlagL0 = r.Flag()
		if h.RefPicListModificationFlagL0 {
			h.ModificationL0 = parseModification(&r, h.ModificationL0, h.NumRefIdxL0ActiveMinus1+1)
		}
		if h.Type == SliceB {
			h.RefPicListModificationFlagL1 = r.Flag()
			if h.RefPicListModificationFlagL1 {
				h.ModificationL1 = parseModification(&r, h.ModificationL1, h.NumRefIdxL1ActiveMinus1+1)
			}
		}
	}
	if pps.WeightedPred && (h.Type == SliceP || h.Type == SliceSP) || pps.WeightedBipredIDC == 1 && h.Type == SliceB {
		h.parseWeights(&r)
	}
	if h.NALRefIDC != 0 {
		h.parseMarking(&r)
	}
	if pps.EntropyCodingMode && !h.Type.Intra() {
		h.CabacInitIDC = int(r.UEMax(2))
	}
	qp := int32(26 + pps.PicInitQPMinus26)
	h.SliceQPDelta = int(r.SERange(-int32(6*sps.BitDepthLumaMinus8)-qp, 51-qp))
	if h.Type == SliceSP || h.Type == SliceSI {
		if h.Type == SliceSP {
			h.SPForSwitch = r.Flag()
		}
		h.SliceQSDelta = int(r.SERange(-51, 51))
	}
	if pps.DeblockingFilterControlPresent {
		h.DisableDeblockingFilterIDC = int(r.UEMax(2))
		if h.DisableDeblockingFilterIDC != 1 {
			h.SliceAlphaC0OffsetDiv2 = int(r.SERange(-6, 6))
			h.SliceBetaOffsetDiv2 = int(r.SERange(-6, 6))
		}
	}
	if pps.NumSliceGroupsMinus1 > 0 && pps.SliceGroupMapType >= 3 && pps.SliceGroupMapType <= 5 {
		// Ceil(Log2(PicSizeInMapUnits / SliceGroupChangeRate + 1)) bits.
		units := uint64(sps.PicWidthInMbs() * sps.PicHeightInMapUnits())
		rate := uint64(pps.SliceGroupChangeRateMinus1) + 1
		h.SliceGroupChangeCycle = r.U(mathbits.Len64((units + rate - 1) / rate))
	}
	if err := r.Err(); err != nil {
		return fmt.Errorf("h264: slice header: %w", err)
	}
	h.HeaderBits = r.Pos()
	h.DataBitOffset = 8 + r.Pos()
	return nil
}

// parseModification reads the operations of one list. Clause 7.4.3.1 allows as
// many as the list has entries.
func parseModification(r *bits.Reader, ops []RefPicListModification, limit int) []RefPicListModification {
	for {
		idc := r.UEMax(3)
		if idc == 3 || r.Err() != nil {
			return ops
		}
		if len(ops) == limit {
			r.Fail(formatError("more list modifications than list entries"))
			return ops
		}
		op := RefPicListModification{IDC: uint8(idc)}
		if idc == 2 {
			op.LongTermPicNum = r.UEMax(31)
		} else {
			op.AbsDiffPicNumMinus1 = r.UEMax(1<<17 - 1)
		}
		ops = append(ops, op)
	}
}

func (h *SliceHeader) parseWeights(r *bits.Reader) {
	h.PredWeightTable = true
	chroma := h.SPS.ChromaArrayType() != 0
	h.LumaLog2WeightDenom = int(r.UEMax(7))
	if chroma {
		h.ChromaLog2WeightDenom = int(r.UEMax(7))
	}
	lists := 1
	if h.Type == SliceB {
		lists = 2
	}
	// Offsets of high bit depth streams may be coded at the sample's depth.
	lumaLimit := int32(1) << (7 + h.SPS.BitDepthLumaMinus8)
	chromaLimit := int32(1) << (7 + h.SPS.BitDepthChromaMinus8)
	for x := range lists {
		weights, n := &h.WeightL0, h.NumRefIdxL0ActiveMinus1
		if x == 1 {
			weights, n = &h.WeightL1, h.NumRefIdxL1ActiveMinus1
		}
		for i := 0; i <= n; i++ {
			w := &weights[i]
			w.LumaWeight = 1 << h.LumaLog2WeightDenom
			if w.LumaWeightFlag = r.Flag(); w.LumaWeightFlag {
				w.LumaWeight = int16(r.SERange(-128, 127))
				w.LumaOffset = int16(r.SERange(-lumaLimit, lumaLimit-1))
			}
			if !chroma {
				continue
			}
			w.ChromaWeight = [2]int16{1 << h.ChromaLog2WeightDenom, 1 << h.ChromaLog2WeightDenom}
			if w.ChromaWeightFlag = r.Flag(); w.ChromaWeightFlag {
				for j := range 2 {
					w.ChromaWeight[j] = int16(r.SERange(-128, 127))
					w.ChromaOffset[j] = int16(r.SERange(-chromaLimit, chromaLimit-1))
				}
			}
		}
	}
}

// maxMemoryManagement bounds the operations of one picture: each of the at most
// 32 reference fields can be unmarked and reassigned once, and the three
// operations on the whole buffer come once.
const maxMemoryManagement = 67

func (h *SliceHeader) parseMarking(r *bits.Reader) {
	if h.IDR() {
		h.NoOutputOfPriorPics = r.Flag()
		h.LongTermReference = r.Flag()
		return
	}
	if h.AdaptiveRefPicMarkingMode = r.Flag(); !h.AdaptiveRefPicMarkingMode {
		return
	}
	for {
		op := r.UEMax(6)
		if op == 0 || r.Err() != nil {
			return
		}
		if len(h.MemoryManagement) == maxMemoryManagement {
			r.Fail(formatError("too many memory management operations"))
			return
		}
		m := MemoryManagement{Operation: uint8(op)}
		if op == 1 || op == 3 {
			m.DifferenceOfPicNumsMinus1 = r.UEMax(1<<17 - 1)
		}
		if op == 2 {
			m.LongTermPicNum = r.UEMax(31)
		}
		if op == 3 || op == 6 {
			m.LongTermFrameIdx = r.UEMax(15)
		}
		if op == 4 {
			m.MaxLongTermFrameIdxPlus1 = r.UEMax(16)
		}
		h.MemoryManagement = append(h.MemoryManagement, m)
	}
}
