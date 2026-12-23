package h265

import "recursiveai.org/go/onemedia/internal/bits"

// SubLayerOrdering is the decoded picture buffer need of one temporal
// sub-layer, as video and sequence parameter sets give it.
type SubLayerOrdering struct {
	MaxDecPicBufferingMinus1 int    // max_dec_pic_buffering_minus1
	MaxNumReorderPics        int    // max_num_reorder_pics
	MaxLatencyIncreasePlus1  uint32 // max_latency_increase_plus1; 0 means no limit
}

// maxDpbSize is the largest MaxDpbSize of clause A.4.2.
const maxDpbSize = 16

// parseOrdering reads the three elements for each sub-layer; without
// present, one set stands for all.
func parseOrdering(r *bits.Reader, o *[7]SubLayerOrdering, present bool, maxSub int) {
	first := maxSub
	if present {
		first = 0
	}
	for i := first; i <= maxSub; i++ {
		o[i].MaxDecPicBufferingMinus1 = int(r.UEMax(maxDpbSize - 1))
		o[i].MaxNumReorderPics = int(r.UEMax(maxDpbSize - 1))
		o[i].MaxLatencyIncreasePlus1 = r.UE()
	}
	for i := range first {
		o[i] = o[maxSub]
	}
}

// HRDEntry is one hrd_parameters() structure of a video parameter set.
type HRDEntry struct {
	LayerSetIdx  int  // hrd_layer_set_idx
	CprmsPresent bool // cprms_present_flag
	HRD          HRDParameters
}

// VPS is a video parameter set (clause 7.3.2.1). Decoding needs nothing from
// it; its extension data is not read.
type VPS struct {
	ID                          int  // vps_video_parameter_set_id
	BaseLayerInternal           bool // vps_base_layer_internal_flag
	BaseLayerAvailable          bool // vps_base_layer_available_flag
	MaxLayersMinus1             int  // vps_max_layers_minus1
	MaxSubLayersMinus1          int  // vps_max_sub_layers_minus1
	TemporalIDNesting           bool // vps_temporal_id_nesting_flag
	ProfileTierLevel            ProfileTierLevel
	SubLayerOrderingInfoPresent bool                // vps_sub_layer_ordering_info_present_flag
	SubLayerOrdering            [7]SubLayerOrdering // by sub-layer, inferred values filled in
	MaxLayerID                  int                 // vps_max_layer_id
	NumLayerSetsMinus1          int                 // vps_num_layer_sets_minus1
	// LayerIDIncluded holds layer_id_included_flag for the layer sets from 1
	// on: bit j of LayerIDIncluded[i-1] is the flag of layer j in set i.
	LayerIDIncluded          []uint64
	TimingInfoPresent        bool       // vps_timing_info_present_flag
	NumUnitsInTick           uint32     // vps_num_units_in_tick
	TimeScale                uint32     // vps_time_scale
	PocProportionalToTiming  bool       // vps_poc_proportional_to_timing_flag
	NumTicksPocDiffOneMinus1 uint32     // vps_num_ticks_poc_diff_one_minus1
	HRD                      []HRDEntry // the hrd_parameters() structures
	Extension                bool       // vps_extension_flag
}

// ParseVPS parses a video parameter set NAL unit, header included.
func ParseVPS(nal []byte) (*VPS, error) {
	r, err := rbspReader(nal, NALVPS, "video parameter set")
	if err != nil {
		return nil, err
	}
	v := &VPS{ID: int(r.U(4)), BaseLayerInternal: r.Flag(), BaseLayerAvailable: r.Flag()}
	v.MaxLayersMinus1 = int(r.U(6))
	v.MaxSubLayersMinus1 = int(r.U(3))
	if v.MaxSubLayersMinus1 > 6 {
		return nil, formatError("vps_max_sub_layers_minus1 of 7")
	}
	v.TemporalIDNesting = r.Flag()
	r.Skip(16) // vps_reserved_0xffff_16bits
	v.ProfileTierLevel.parse(&r, true, v.MaxSubLayersMinus1)
	v.SubLayerOrderingInfoPresent = r.Flag()
	parseOrdering(&r, &v.SubLayerOrdering, v.SubLayerOrderingInfoPresent, v.MaxSubLayersMinus1)
	v.MaxLayerID = int(r.U(6))
	v.NumLayerSetsMinus1 = int(r.UEMax(1023))
	for i := 0; i < v.NumLayerSetsMinus1 && r.Err() == nil; i++ {
		var set uint64
		for j := 0; j <= v.MaxLayerID; j++ {
			if r.Flag() {
				set |= 1 << j
			}
		}
		v.LayerIDIncluded = append(v.LayerIDIncluded, set)
	}
	v.TimingInfoPresent = r.Flag()
	if v.TimingInfoPresent {
		v.NumUnitsInTick = r.U(32)
		v.TimeScale = r.U(32)
		v.PocProportionalToTiming = r.Flag()
		if v.PocProportionalToTiming {
			v.NumTicksPocDiffOneMinus1 = r.UE()
		}
		n := int(r.UEMax(1024))
		if n > v.NumLayerSetsMinus1+1 {
			return nil, formatError("vps_num_hrd_parameters of %d", n)
		}
		var h HRDParameters
		for i := 0; i < n && r.Err() == nil; i++ {
			e := HRDEntry{LayerSetIdx: int(r.UEMax(1023)), CprmsPresent: true}
			if i > 0 {
				e.CprmsPresent = r.Flag()
			}
			h.parse(&r, e.CprmsPresent, v.MaxSubLayersMinus1)
			e.HRD = h
			v.HRD = append(v.HRD, e)
		}
	}
	v.Extension = r.Flag()
	if r.Err() != nil {
		return nil, r.Err()
	}
	return v, nil
}

// rbspReader checks a parameter set unit and returns a reader over its
// payload.
func rbspReader(nal []byte, t NALType, name string) (bits.Reader, error) {
	if len(nal) < 2 || NALType(nal[0]>>1&63) != t {
		return bits.Reader{}, formatError("not a %s", name)
	}
	return bits.NewReader(bits.Unescape(make([]byte, 0, len(nal)-2), nal[2:])), nil
}
