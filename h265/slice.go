package h265

import (
	"errors"
	"fmt"
	"io"

	"recursiveai.org/go/onemedia/internal/bits"
)

// SliceType is slice_type (Table 7-7).
type SliceType uint8

// The slice types of Table 7-7.
const (
	SliceB SliceType = 0
	SliceP SliceType = 1
	SliceI SliceType = 2
)

// String returns the name of Table 7-7.
func (t SliceType) String() string {
	switch t {
	case SliceB:
		return "B"
	case SliceP:
		return "P"
	case SliceI:
		return "I"
	}
	return "invalid"
}

const (
	// MaxRefIdx is the largest number of active entries of a reference
	// picture list.
	MaxRefIdx = 15
	// MaxLongTermPics is the largest number of long-term entries of a slice
	// header's reference picture set here.
	MaxLongTermPics = maxDpbSize
)

// LongTermPic is one long-term entry of a slice segment header.
type LongTermPic struct {
	LtIdxSps              int    // lt_idx_sps, for the entries taken from the sequence parameter set
	PocLsbLt              uint32 // PocLsbLt: poc_lsb_lt, or the set's lt_ref_pic_poc_lsb_sps
	UsedByCurrPicLt       bool   // UsedByCurrPicLt
	DeltaPocMsbPresent    bool   // delta_poc_msb_present_flag
	DeltaPocMsbCycleLt    uint32 // delta_poc_msb_cycle_lt as coded
	DeltaPocMsbCycleTotal uint32 // DeltaPocMsbCycleLt, accumulated by equation 7-52
}

// PredWeight is the part of pred_weight_table() (clause 7.3.6.3) for one
// reference index. With a flag unset its values are 0.
type PredWeight struct {
	LumaWeightFlag    bool     // luma_weight_lX_flag
	ChromaWeightFlag  bool     // chroma_weight_lX_flag
	DeltaLumaWeight   int16    // delta_luma_weight_lX
	DeltaChromaWeight [2]int16 // delta_chroma_weight_lX, Cb then Cr
	LumaOffset        int32    // luma_offset_lX
	DeltaChromaOffset [2]int32 // delta_chroma_offset_lX
	ChromaOffset      [2]int32 // ChromaOffsetLX (equation 7-58)
}

// SliceHeader is slice_segment_header() (clause 7.3.6, semantics 7.4.7), with
// the NAL header it came in. [Parser.ParseSlice] fills it; a dependent slice
// segment holds the values of the slice it continues. The slices it holds are
// reused by the next call with the same SliceHeader, so a copy of the struct
// shares them.
type SliceHeader struct {
	NALType    NALType // nal_unit_type
	TemporalID uint8   // TemporalId
	SPS        *SPS    // the sequence parameter set in use
	PPS        *PPS    // the picture parameter set named by PPSID

	FirstSliceSegmentInPic bool // first_slice_segment_in_pic_flag
	NoOutputOfPriorPics    bool // no_output_of_prior_pics_flag
	PPSID                  int  // slice_pic_parameter_set_id
	DependentSliceSegment  bool // dependent_slice_segment_flag
	SegmentAddress         int  // slice_segment_address
	// SliceAddr is SliceAddrRs, the address of the independent slice segment
	// that begins this slice.
	SliceAddr int

	SliceReservedFlag [7]bool   // slice_reserved_flag
	Type              SliceType // slice_type
	PicOutput         bool      // pic_output_flag; true when absent
	ColourPlaneID     uint8     // colour_plane_id
	PicOrderCntLsb    uint32    // slice_pic_order_cnt_lsb

	ShortTermRefPicSetSPSFlag bool // short_term_ref_pic_set_sps_flag
	ShortTermRefPicSetIdx     int  // short_term_ref_pic_set_idx
	// ShortTermRefPicSet is the set in use, coded in the header or taken from
	// the sequence parameter set. It is empty in an IDR picture.
	ShortTermRefPicSet ShortTermRefPicSet
	// ShortTermRefPicSetBits is the number of bits st_ref_pic_set() takes in
	// the header, 0 when the set is the sequence parameter set's. Hardware
	// decoders ask for it.
	ShortTermRefPicSetBits int

	NumLongTermSps  int                          // num_long_term_sps
	NumLongTermPics int                          // num_long_term_pics
	LongTerm        [MaxLongTermPics]LongTermPic // NumLongTermSps + NumLongTermPics entries

	SliceTemporalMVPEnabled bool // slice_temporal_mvp_enabled_flag
	SaoLuma                 bool // slice_sao_luma_flag
	SaoChroma               bool // slice_sao_chroma_flag

	NumRefIdxActiveOverride bool // num_ref_idx_active_override_flag
	// NumRefIdxL0ActiveMinus1 and NumRefIdxL1ActiveMinus1 are
	// num_ref_idx_l0_active_minus1 and num_ref_idx_l1_active_minus1, from the
	// picture parameter set unless overridden. Each is 0 for a list the slice
	// type does not use.
	NumRefIdxL0ActiveMinus1      int
	NumRefIdxL1ActiveMinus1      int
	RefPicListModificationFlagL0 bool             // ref_pic_list_modification_flag_l0
	RefPicListModificationFlagL1 bool             // ref_pic_list_modification_flag_l1
	ListEntryL0                  [MaxRefIdx]uint8 // list_entry_l0
	ListEntryL1                  [MaxRefIdx]uint8 // list_entry_l1
	MvdL1Zero                    bool             // mvd_l1_zero_flag
	CabacInit                    bool             // cabac_init_flag
	CollocatedFromL0             bool             // collocated_from_l0_flag; true when absent
	CollocatedRefIdx             int              // collocated_ref_idx

	// PredWeightTable reports that pred_weight_table() was present.
	PredWeightTable            bool
	LumaLog2WeightDenom        int                   // luma_log2_weight_denom
	DeltaChromaLog2WeightDenom int                   // delta_chroma_log2_weight_denom
	WeightL0                   [MaxRefIdx]PredWeight // by reference index into list 0
	WeightL1                   [MaxRefIdx]PredWeight // by reference index into list 1

	FiveMinusMaxNumMergeCand int  // five_minus_max_num_merge_cand
	UseIntegerMV             bool // use_integer_mv_flag
	SliceQPDelta             int  // slice_qp_delta
	SliceCbQPOffset          int  // slice_cb_qp_offset
	SliceCrQPOffset          int  // slice_cr_qp_offset
	SliceActYQPOffset        int  // slice_act_y_qp_offset
	SliceActCbQPOffset       int  // slice_act_cb_qp_offset
	SliceActCrQPOffset       int  // slice_act_cr_qp_offset
	CUChromaQPOffsetEnabled  bool // cu_chroma_qp_offset_enabled_flag

	DeblockingFilterOverride      bool // deblocking_filter_override_flag
	DeblockingFilterDisabled      bool // slice_deblocking_filter_disabled_flag
	BetaOffsetDiv2                int  // slice_beta_offset_div2
	TcOffsetDiv2                  int  // slice_tc_offset_div2
	LoopFilterAcrossSlicesEnabled bool // slice_loop_filter_across_slices_enabled_flag

	OffsetLenMinus1        int      // offset_len_minus1
	EntryPointOffsetMinus1 []uint32 // entry_point_offset_minus1; see [SliceHeader.EntryPoints]
	ExtensionData          []byte   // slice_segment_header_extension_data_byte

	// DataOffset is where slice_segment_data() begins in the NAL unit as
	// stored, counted from its first header byte.
	DataOffset int
	// EmulationPreventionBytes is the number of emulation prevention bytes
	// before DataOffset: DataOffset less this is where the data begins once
	// they are removed.
	EmulationPreventionBytes int
}

// IDR reports whether the picture is an IDR picture.
func (h *SliceHeader) IDR() bool { return h.NALType.IsIDR() }

// IRAP reports whether the picture is an intra random access point.
func (h *SliceHeader) IRAP() bool { return h.NALType.IsIRAP() }

// SliceQP is SliceQpY (equation 7-54).
func (h *SliceHeader) SliceQP() int { return 26 + h.PPS.InitQPMinus26 + h.SliceQPDelta }

// MaxNumMergeCand is MaxNumMergeCand (equation 7-53).
func (h *SliceHeader) MaxNumMergeCand() int { return 5 - h.FiveMinusMaxNumMergeCand }

// ChromaLog2WeightDenom is ChromaLog2WeightDenom (clause 7.4.7.3).
func (h *SliceHeader) ChromaLog2WeightDenom() int {
	return h.LumaLog2WeightDenom + h.DeltaChromaLog2WeightDenom
}

// NumPicTotalCurr is the number of pictures the current one may refer to
// (equation 7-57).
func (h *SliceHeader) NumPicTotalCurr() int {
	n := h.ShortTermRefPicSet.numUsed()
	for _, l := range h.LongTerm[:h.NumLongTermSps+h.NumLongTermPics] {
		if l.UsedByCurrPicLt {
			n++
		}
	}
	if h.PPS != nil && h.PPS.SCCExtension.CurrPicRefEnabled {
		n++
	}
	return n
}

// StartsPicture reports whether h begins another picture than the slice
// segment prev of the same stream. It holds when the first segment of a picture
// has been lost as well.
func (h *SliceHeader) StartsPicture(prev *SliceHeader) bool {
	return h.FirstSliceSegmentInPic || prev.PPS == nil || h.PPSID != prev.PPSID ||
		h.NALType != prev.NALType || h.PicOrderCntLsb != prev.PicOrderCntLsb
}

// EntryPoints appends to dst the position in n.Data, the unit h was parsed
// from, of each subset of the slice segment data: that of each tile or coding
// tree block row, the first at DataOffset. Positions count the unit's bytes as
// stored, emulation prevention bytes included (clause 7.4.7.1). An offset that
// passes the end of the unit is an ErrFormat error.
func (h *SliceHeader) EntryPoints(dst []int, n NAL) ([]int, error) {
	pos := uint64(h.DataOffset)
	dst = append(dst, h.DataOffset)
	for _, o := range h.EntryPointOffsetMinus1 {
		pos += uint64(o) + 1
		if pos >= uint64(len(n.Data)) {
			return dst, formatError("entry point passes the end of the slice segment")
		}
		dst = append(dst, int(pos))
	}
	return dst, nil
}

// headerPrefix is how much of a unit is unescaped before trying all of it: more
// than a header without many entry points needs.
const headerPrefix = 512

// ParseSlice parses the header of a slice segment into h. It needs the
// parameter sets the header names. A dependent slice segment also needs the
// slice it continues: p must have parsed its independent segment, and every
// segment given to p since must have parsed and come before this one in the
// picture. Otherwise the error is [ErrMissingSlice]; see [Parser.StartPacket].
// A unit of a layer above 0 is an errors.ErrUnsupported error. When a slice
// segment of layer 0 does not parse, h holds no usable header and no later
// dependent segment can continue the slice before.
func (p *Parser) ParseSlice(n NAL, h *SliceHeader) error {
	if !n.Type.IsSlice() {
		return formatError("not a slice segment")
	}
	if n.LayerID != 0 {
		return fmt.Errorf("h265: slice of layer %d: %w", n.LayerID, errors.ErrUnsupported)
	}
	if len(n.Data) < 3 {
		h.SPS, h.PPS, p.haveIndep = nil, nil, false
		return formatError("slice segment of %d bytes", len(n.Data))
	}
	src := n.Data[2:]
	limit := min(len(src), headerPrefix)
	for {
		p.buf = bits.Unescape(p.buf[:0], src[:limit])
		err := p.parseSlice(n, p.buf, h)
		if err != nil && limit < len(src) && errors.Is(err, io.ErrUnexpectedEOF) {
			limit = len(src)
			continue
		}
		if err != nil {
			h.SPS, h.PPS = nil, nil
			p.haveIndep = false
			return err
		}
		break
	}
	h.locateData(n.Data)
	if !h.DependentSliceSegment {
		p.indep, p.haveIndep = *h, true
		p.indep.EntryPointOffsetMinus1, p.indep.ExtensionData = nil, nil
	}
	p.lastAddr = h.PPS.tileScanAddress(h.SPS, h.SegmentAddress)
	return nil
}

// locateData turns DataOffset, a count of payload bytes with emulation
// prevention bytes removed, into the position in the unit as stored.
func (h *SliceHeader) locateData(data []byte) {
	left, zeros, i, removed := h.DataOffset, 0, 2, 0
	for ; left > 0 && i < len(data); i++ {
		if zeros >= 2 && data[i] == 3 {
			zeros = 0
			removed++
			continue
		}
		if data[i] == 0 {
			zeros++
		} else {
			zeros = 0
		}
		left--
	}
	h.DataOffset, h.EmulationPreventionBytes = i, removed
}

func (p *Parser) parseSlice(n NAL, rbsp []byte, h *SliceHeader) error {
	r := bits.NewReader(rbsp)
	first := r.Flag()
	noOutput := false
	if n.Type.IsIRAP() {
		noOutput = r.Flag()
	}
	ppsID := int(r.UEMax(63))
	if r.Err() != nil {
		return r.Err()
	}
	pps := p.pps[ppsID]
	if pps == nil {
		return formatError("no picture parameter set %d", ppsID)
	}
	sps := p.sps[pps.SPSID]
	if sps == nil {
		return formatError("no sequence parameter set %d", pps.SPSID)
	}
	if err := pps.check(sps); err != nil {
		return err
	}
	dependent, address := false, 0
	if !first {
		if pps.DependentSliceSegmentsEnabled {
			dependent = r.Flag()
		}
		address = int(r.U(ceilLog2(sps.PicSizeInCtbsY())))
		if address >= sps.PicSizeInCtbsY() {
			return formatError("slice_segment_address %d outside the picture", address)
		}
	}
	if r.Err() != nil {
		return r.Err()
	}
	entries, ext := h.EntryPointOffsetMinus1[:0], h.ExtensionData[:0]
	if dependent {
		i := &p.indep
		// Segments are sent in increasing tile scan order (clause
		// 7.4.2.4.5), so one at or before the last read continues another
		// slice, one not seen.
		if !p.haveIndep || i.PPS != pps || i.SPS != sps || i.NALType != n.Type || i.TemporalID != n.TemporalID ||
			pps.tileScanAddress(sps, address) <= p.lastAddr {
			return ErrMissingSlice
		}
		*h = *i
	} else {
		*h = SliceHeader{SPS: sps, PPS: pps, NALType: n.Type, SliceAddr: address, PicOutput: true, CollocatedFromL0: true}
	}
	h.TemporalID = n.TemporalID
	h.FirstSliceSegmentInPic, h.NoOutputOfPriorPics, h.PPSID = first, noOutput, ppsID
	h.DependentSliceSegment, h.SegmentAddress = dependent, address
	h.EntryPointOffsetMinus1, h.ExtensionData = entries, ext
	if !dependent {
		if err := h.parseIndependent(&r); err != nil {
			return err
		}
	}

	if pps.TilesEnabled || pps.EntropyCodingSyncEnabled {
		// Clause 7.4.7.1: at most one per tile, per row, or per row of a tile.
		most := uint32(sps.PicHeightInCtbsY() - 1)
		if pps.TilesEnabled {
			cols := pps.NumTileColumnsMinus1 + 1
			if pps.EntropyCodingSyncEnabled {
				most = uint32(cols*sps.PicHeightInCtbsY() - 1)
			} else {
				most = uint32(cols*(pps.NumTileRowsMinus1+1) - 1)
			}
		}
		if num := int(r.UEMax(most)); num > 0 {
			h.OffsetLenMinus1 = int(r.UEMax(31))
			for i := 0; i < num && r.Err() == nil; i++ {
				h.EntryPointOffsetMinus1 = append(h.EntryPointOffsetMinus1, r.U(h.OffsetLenMinus1+1))
			}
		} else {
			h.OffsetLenMinus1 = 0
		}
	}
	if pps.SliceSegmentHeaderExtensionPresent {
		for i := int(r.UEMax(256)); i > 0 && r.Err() == nil; i-- {
			h.ExtensionData = append(h.ExtensionData, byte(r.U(8)))
		}
	}
	// byte_alignment().
	if !r.Flag() {
		r.Fail(formatError("slice segment header does not end in alignment_bit_equal_to_one"))
	}
	r.Align()
	h.DataOffset = r.Pos() / 8
	return r.Err()
}

// parseIndependent reads what a dependent slice segment leaves out.
func (h *SliceHeader) parseIndependent(r *bits.Reader) error {
	sps, pps := h.SPS, h.PPS
	for i := range pps.NumExtraSliceHeaderBits {
		h.SliceReservedFlag[i] = r.Flag()
	}
	h.Type = SliceType(r.UEMax(2))
	if pps.OutputFlagPresent {
		h.PicOutput = r.Flag()
	}
	if sps.SeparateColourPlane {
		h.ColourPlaneID = uint8(r.U(2))
	}
	if !h.NALType.IsIDR() {
		if err := h.parseRefPicSets(r); err != nil {
			return err
		}
	}
	if sps.SampleAdaptiveOffsetEnabled {
		h.SaoLuma = r.Flag()
		if sps.ChromaArrayType() != 0 {
			h.SaoChroma = r.Flag()
		}
	}
	if h.Type != SliceI {
		h.NumRefIdxL0ActiveMinus1 = pps.NumRefIdxL0DefaultActiveMinus1
		if h.Type == SliceB {
			h.NumRefIdxL1ActiveMinus1 = pps.NumRefIdxL1DefaultActiveMinus1
		}
		h.NumRefIdxActiveOverride = r.Flag()
		if h.NumRefIdxActiveOverride {
			h.NumRefIdxL0ActiveMinus1 = int(r.UEMax(MaxRefIdx - 1))
			if h.Type == SliceB {
				h.NumRefIdxL1ActiveMinus1 = int(r.UEMax(MaxRefIdx - 1))
			}
		}
		if total := h.NumPicTotalCurr(); pps.ListsModificationPresent && total > 1 {
			n := ceilLog2(total)
			h.RefPicListModificationFlagL0 = r.Flag()
			if h.RefPicListModificationFlagL0 {
				for i := 0; i <= h.NumRefIdxL0ActiveMinus1; i++ {
					h.ListEntryL0[i] = listEntry(r, n, total)
				}
			}
			if h.Type == SliceB {
				h.RefPicListModificationFlagL1 = r.Flag()
				if h.RefPicListModificationFlagL1 {
					for i := 0; i <= h.NumRefIdxL1ActiveMinus1; i++ {
						h.ListEntryL1[i] = listEntry(r, n, total)
					}
				}
			}
		}
		if h.Type == SliceB {
			h.MvdL1Zero = r.Flag()
		}
		if pps.CabacInitPresent {
			h.CabacInit = r.Flag()
		}
		if h.SliceTemporalMVPEnabled {
			if h.Type == SliceB {
				h.CollocatedFromL0 = r.Flag()
			}
			last := h.NumRefIdxL0ActiveMinus1
			if !h.CollocatedFromL0 {
				last = h.NumRefIdxL1ActiveMinus1
			}
			if last > 0 {
				h.CollocatedRefIdx = int(r.UEMax(uint32(last)))
			}
		}
		if pps.WeightedPred && h.Type == SliceP || pps.WeightedBipred && h.Type == SliceB {
			if pps.SCCExtension.CurrPicRefEnabled {
				// Which flags are coded depends on the reference lists.
				return fmt.Errorf("h265: weighted prediction with current picture referencing: %w", errors.ErrUnsupported)
			}
			h.parseWeights(r)
		}
		h.FiveMinusMaxNumMergeCand = int(r.UEMax(4))
		h.UseIntegerMV = sps.SCCExtension.MotionVectorResolutionControlIDC != 0
		if sps.SCCExtension.MotionVectorResolutionControlIDC == 2 {
			h.UseIntegerMV = r.Flag()
		}
	}
	qpBdOffset := int32(6 * sps.BitDepthLumaMinus8)
	base := int32(26 + pps.InitQPMinus26)
	h.SliceQPDelta = int(r.SERange(-qpBdOffset-base, 51-base))
	if pps.SliceChromaQPOffsetsPresent {
		h.SliceCbQPOffset = int(r.SERange(-12, 12))
		h.SliceCrQPOffset = int(r.SERange(-12, 12))
	}
	if pps.SCCExtension.SliceActQPOffsetsPresent {
		h.SliceActYQPOffset = int(r.SERange(-12, 12))
		h.SliceActCbQPOffset = int(r.SERange(-12, 12))
		h.SliceActCrQPOffset = int(r.SERange(-12, 12))
	}
	if pps.RangeExtension.ChromaQPOffsetListEnabled {
		h.CUChromaQPOffsetEnabled = r.Flag()
	}
	h.DeblockingFilterDisabled = pps.DeblockingFilterDisabled
	h.BetaOffsetDiv2, h.TcOffsetDiv2 = pps.BetaOffsetDiv2, pps.TcOffsetDiv2
	if pps.DeblockingFilterOverrideEnabled {
		h.DeblockingFilterOverride = r.Flag()
	}
	if h.DeblockingFilterOverride {
		h.DeblockingFilterDisabled = r.Flag()
		if !h.DeblockingFilterDisabled {
			h.BetaOffsetDiv2 = int(r.SERange(-6, 6))
			h.TcOffsetDiv2 = int(r.SERange(-6, 6))
		}
	}
	h.LoopFilterAcrossSlicesEnabled = pps.LoopFilterAcrossSlicesEnabled
	if pps.LoopFilterAcrossSlicesEnabled && (h.SaoLuma || h.SaoChroma || !h.DeblockingFilterDisabled) {
		h.LoopFilterAcrossSlicesEnabled = r.Flag()
	}
	return r.Err()
}

func listEntry(r *bits.Reader, n, total int) uint8 {
	v := int(r.U(n))
	if v >= total {
		r.Fail(formatError("list_entry %d of %d pictures", v, total))
		return 0
	}
	return uint8(v)
}

func (h *SliceHeader) parseRefPicSets(r *bits.Reader) error {
	sps := h.SPS
	h.PicOrderCntLsb = r.U(sps.Log2MaxPicOrderCntLsbMinus4 + 4)
	h.ShortTermRefPicSetSPSFlag = r.Flag()
	num := len(sps.ShortTermRefPicSets)
	if !h.ShortTermRefPicSetSPSFlag {
		from := r.Pos()
		h.ShortTermRefPicSet.parse(r, sps.ShortTermRefPicSets, num, num)
		h.ShortTermRefPicSetBits = r.Pos() - from
	} else {
		if num > 1 {
			h.ShortTermRefPicSetIdx = int(r.U(ceilLog2(num)))
		}
		if h.ShortTermRefPicSetIdx >= num {
			return formatError("short_term_ref_pic_set_idx %d of %d", h.ShortTermRefPicSetIdx, num)
		}
		h.ShortTermRefPicSet = sps.ShortTermRefPicSets[h.ShortTermRefPicSetIdx]
	}
	if sps.LongTermRefPicsPresent {
		lsbBits := sps.Log2MaxPicOrderCntLsbMinus4 + 4
		cand := len(sps.LongTermRefPics)
		if cand > 0 {
			h.NumLongTermSps = int(r.UEMax(uint32(min(cand, MaxLongTermPics))))
		}
		h.NumLongTermPics = int(r.UEMax(uint32(MaxLongTermPics - h.NumLongTermSps)))
		var cycle uint64
		for i := 0; i < h.NumLongTermSps+h.NumLongTermPics && r.Err() == nil; i++ {
			l := &h.LongTerm[i]
			if i < h.NumLongTermSps {
				if cand > 1 {
					l.LtIdxSps = int(r.U(ceilLog2(cand)))
				}
				if l.LtIdxSps >= cand {
					return formatError("lt_idx_sps %d of %d", l.LtIdxSps, cand)
				}
				l.PocLsbLt, l.UsedByCurrPicLt = sps.LongTermRefPics[l.LtIdxSps].PocLsb, sps.LongTermRefPics[l.LtIdxSps].UsedByCurrPic
			} else {
				l.PocLsbLt = r.U(lsbBits)
				l.UsedByCurrPicLt = r.Flag()
			}
			l.DeltaPocMsbPresent = r.Flag()
			if l.DeltaPocMsbPresent {
				l.DeltaPocMsbCycleLt = r.UE()
			}
			if i == 0 || i == h.NumLongTermSps {
				cycle = 0
			}
			cycle += uint64(l.DeltaPocMsbCycleLt)
			// The range clause 7.4.7.1 gives keeps the difference within
			// 32 bits.
			if cycle > 1<<(32-lsbBits) {
				return formatError("delta_poc_msb_cycle_lt out of range")
			}
			l.DeltaPocMsbCycleTotal = uint32(cycle)
		}
	}
	if sps.TemporalMVPEnabled {
		h.SliceTemporalMVPEnabled = r.Flag()
	}
	return r.Err()
}

func (h *SliceHeader) parseWeights(r *bits.Reader) {
	h.PredWeightTable = true
	h.LumaLog2WeightDenom = int(r.UEMax(7))
	chroma := h.SPS.ChromaArrayType() != 0
	if chroma {
		denom := int32(h.LumaLog2WeightDenom)
		h.DeltaChromaLog2WeightDenom = int(r.SERange(-denom, 7-denom))
	}
	// The half ranges of equations 7-33 and 7-34.
	halfY, halfC := int32(1<<7), int32(1<<7)
	if h.SPS.RangeExtension.HighPrecisionOffsetsEnabled {
		halfY, halfC = 1<<(h.SPS.BitDepthLuma()-1), 1<<(h.SPS.BitDepthChroma()-1)
	}
	denom := h.ChromaLog2WeightDenom()
	list := func(w []PredWeight) {
		for i := range w {
			w[i].LumaWeightFlag = r.Flag()
		}
		if chroma {
			for i := range w {
				w[i].ChromaWeightFlag = r.Flag()
			}
		}
		for i := range w {
			e := &w[i]
			if e.LumaWeightFlag {
				e.DeltaLumaWeight = int16(r.SERange(-128, 127))
				e.LumaOffset = r.SERange(-halfY, halfY-1)
			}
			if e.ChromaWeightFlag {
				for j := range 2 {
					e.DeltaChromaWeight[j] = int16(r.SERange(-128, 127))
					e.DeltaChromaOffset[j] = r.SERange(-4*halfC, 4*halfC-1)
					weight := int32(1)<<denom + int32(e.DeltaChromaWeight[j])
					e.ChromaOffset[j] = min(max(halfC+e.DeltaChromaOffset[j]-(halfC*weight)>>denom, -halfC), halfC-1)
				}
			}
		}
	}
	list(h.WeightL0[:h.NumRefIdxL0ActiveMinus1+1])
	if h.Type == SliceB {
		list(h.WeightL1[:h.NumRefIdxL1ActiveMinus1+1])
	}
}
