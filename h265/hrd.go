package h265

import "recursiveai.org/go/onemedia/internal/bits"

// HRDParameters is hrd_parameters() (clause E.2.2), the hypothetical reference
// decoder. Nothing in it changes how pictures decode.
type HRDParameters struct {
	NALHRDParametersPresent            bool          // nal_hrd_parameters_present_flag
	VCLHRDParametersPresent            bool          // vcl_hrd_parameters_present_flag
	SubPicHRDParamsPresent             bool          // sub_pic_hrd_params_present_flag
	TickDivisorMinus2                  uint8         // tick_divisor_minus2
	DuCPBRemovalDelayIncrementLengthM1 uint8         // du_cpb_removal_delay_increment_length_minus1
	SubPicCPBParamsInPicTimingSEI      bool          // sub_pic_cpb_params_in_pic_timing_sei_flag
	DPBOutputDelayDuLengthMinus1       uint8         // dpb_output_delay_du_length_minus1
	BitRateScale                       uint8         // bit_rate_scale
	CPBSizeScale                       uint8         // cpb_size_scale
	CPBSizeDuScale                     uint8         // cpb_size_du_scale
	InitialCPBRemovalDelayLengthMinus1 uint8         // initial_cpb_removal_delay_length_minus1
	AuCPBRemovalDelayLengthMinus1      uint8         // au_cpb_removal_delay_length_minus1
	DPBOutputDelayLengthMinus1         uint8         // dpb_output_delay_length_minus1
	SubLayers                          []HRDSubLayer // by temporal sub-layer
}

// HRDSubLayer is the part of hrd_parameters() for one temporal sub-layer.
type HRDSubLayer struct {
	FixedPicRateGeneral         bool     // fixed_pic_rate_general_flag
	FixedPicRateWithinCVS       bool     // fixed_pic_rate_within_cvs_flag
	ElementalDurationInTcMinus1 uint32   // elemental_duration_in_tc_minus1
	LowDelayHRD                 bool     // low_delay_hrd_flag
	CPBCntMinus1                uint8    // cpb_cnt_minus1
	NAL                         []HRDCPB // sub_layer_hrd_parameters() for NAL units
	VCL                         []HRDCPB // sub_layer_hrd_parameters() for VCL NAL units
}

// HRDCPB is one delivery schedule of sub_layer_hrd_parameters() (clause
// E.2.3).
type HRDCPB struct {
	BitRateValueMinus1   uint32 // bit_rate_value_minus1
	CPBSizeValueMinus1   uint32 // cpb_size_value_minus1
	CPBSizeDuValueMinus1 uint32 // cpb_size_du_value_minus1
	BitRateDuValueMinus1 uint32 // bit_rate_du_value_minus1
	CBR                  bool   // cbr_flag
}

// parse reads hrd_parameters(commonInfPresentFlag, maxNumSubLayersMinus1).
// Without the common part, h holds that of the structure before.
func (h *HRDParameters) parse(r *bits.Reader, common bool, maxSub int) {
	if common {
		// Nothing of the structure before carries over: clause E.3.2 infers
		// what is absent here.
		*h = HRDParameters{}
		h.NALHRDParametersPresent = r.Flag()
		h.VCLHRDParametersPresent = r.Flag()
		// Clause E.3.2: the lengths are 24 bits when absent.
		h.InitialCPBRemovalDelayLengthMinus1 = 23
		h.AuCPBRemovalDelayLengthMinus1 = 23
		h.DPBOutputDelayLengthMinus1 = 23
		if h.NALHRDParametersPresent || h.VCLHRDParametersPresent {
			h.SubPicHRDParamsPresent = r.Flag()
			if h.SubPicHRDParamsPresent {
				h.TickDivisorMinus2 = uint8(r.U(8))
				h.DuCPBRemovalDelayIncrementLengthM1 = uint8(r.U(5))
				h.SubPicCPBParamsInPicTimingSEI = r.Flag()
				h.DPBOutputDelayDuLengthMinus1 = uint8(r.U(5))
			}
			h.BitRateScale = uint8(r.U(4))
			h.CPBSizeScale = uint8(r.U(4))
			if h.SubPicHRDParamsPresent {
				h.CPBSizeDuScale = uint8(r.U(4))
			}
			h.InitialCPBRemovalDelayLengthMinus1 = uint8(r.U(5))
			h.AuCPBRemovalDelayLengthMinus1 = uint8(r.U(5))
			h.DPBOutputDelayLengthMinus1 = uint8(r.U(5))
		}
	}
	h.SubLayers = make([]HRDSubLayer, maxSub+1)
	for i := range h.SubLayers {
		s := &h.SubLayers[i]
		s.FixedPicRateGeneral = r.Flag()
		s.FixedPicRateWithinCVS = s.FixedPicRateGeneral || r.Flag()
		if s.FixedPicRateWithinCVS {
			s.ElementalDurationInTcMinus1 = r.UEMax(2047)
		} else {
			s.LowDelayHRD = r.Flag()
		}
		if !s.LowDelayHRD {
			s.CPBCntMinus1 = uint8(r.UEMax(31))
		}
		if r.Err() != nil {
			return
		}
		if h.NALHRDParametersPresent {
			s.NAL = h.parseCPBs(r, int(s.CPBCntMinus1)+1)
		}
		if h.VCLHRDParametersPresent {
			s.VCL = h.parseCPBs(r, int(s.CPBCntMinus1)+1)
		}
	}
}

func (h *HRDParameters) parseCPBs(r *bits.Reader, n int) []HRDCPB {
	c := make([]HRDCPB, n)
	for i := range c {
		c[i].BitRateValueMinus1 = r.UE()
		c[i].CPBSizeValueMinus1 = r.UE()
		if h.SubPicHRDParamsPresent {
			c[i].CPBSizeDuValueMinus1 = r.UE()
			c[i].BitRateDuValueMinus1 = r.UE()
		}
		c[i].CBR = r.Flag()
	}
	return c
}
