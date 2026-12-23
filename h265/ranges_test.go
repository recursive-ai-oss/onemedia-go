package h265

import (
	"errors"
	"testing"
)

// hrdCommon writes the common part of hrd_parameters() (clause E.2.2) with
// NAL parameters, sub-picture ones included, or with none at all.
func hrdCommon(w *writer, present bool) {
	w.flag(present, false) // nal, vcl
	if !present {
		return
	}
	w.flag(true).u(8, 3).u(5, 4).flag(true).u(5, 6) // sub-picture parameters
	w.u(4, 1).u(4, 2).u(4, 3).u(5, 7).u(5, 8).u(5, 9)
}

func TestHRDStructuresDoNotCarryOver(t *testing.T) {
	w := &writer{}
	hrdCommon(w, true)
	w.flag(true).ue(0, 0).ue(1, 2, 3, 4).flag(true) // one sub-layer, one schedule
	hrdCommon(w, false)
	w.flag(true).ue(0, 0)
	r := newReader(w.unit(NALVPS)[2:])
	var h HRDParameters
	h.parse(&r, true, 0)
	if !h.SubPicHRDParamsPresent || h.SubLayers[0].NAL[0].BitRateDuValueMinus1 != 4 {
		t.Fatalf("first structure: %+v", h)
	}
	h.parse(&r, true, 0)
	if r.Err() != nil || h.SubPicHRDParamsPresent || h.TickDivisorMinus2 != 0 || h.BitRateScale != 0 ||
		h.CPBSizeDuScale != 0 || h.DPBOutputDelayLengthMinus1 != 23 {
		t.Errorf("second structure: %v %+v", r.Err(), h)
	}
}

// Clause 7.4.4: an absent sub_layer_tier_flag is 0 whatever the general one.
func TestSubLayerTierInferred(t *testing.T) {
	w := &writer{}
	w.u(2, 0).flag(true).u(5, 1).u(32, 0x60000000).u(4, 9).u(43, 0).u(1, 0).u(8, 93)
	w.flag(false, true).u(14, 0).u(8, 60) // one sub-layer: level only
	r := newReader(w.unit(NALVPS)[2:])
	var p ProfileTierLevel
	p.parse(&r, true, 1)
	if s := p.SubLayer[0]; r.Err() != nil || !p.General.TierFlag || s.Profile.TierFlag || s.Profile.ProfileIDC != 1 {
		t.Errorf("%v %+v", r.Err(), p)
	}
}

// rangeSPS is a 64x64 set with 16x16 coding tree blocks, 8x8 minimum coding
// blocks and transform blocks of 4 to 16.
func rangeSPS(depthIntra uint32, pcm []uint32) []byte {
	w := &writer{}
	w.u(4, 0).u(3, 0).flag(true).profileTierLevel()
	w.ue(0, 1, 64, 64).flag(false).ue(0, 0, 4).flag(true).ue(4, 2, 0)
	w.ue(0, 1, 0, 2, 0, depthIntra)
	w.flag(false, false, false)
	w.flag(pcm != nil)
	if pcm != nil {
		w.u(4, uint64(pcm[0])).u(4, uint64(pcm[1])).ue(pcm[2], pcm[3]).flag(false)
	}
	w.ue(0).flag(false, false, false, false, false)
	return w.unit(NALSPS)
}

func TestSPSRanges(t *testing.T) {
	for _, c := range []struct {
		name  string
		depth uint32
		pcm   []uint32 // depth luma and chroma minus 1, block size, difference
		ok    bool
	}{
		{"deepest hierarchy", 2, nil, true},
		{"hierarchy too deep", 3, nil, false},
		{"PCM", 0, []uint32{7, 7, 0, 1}, true},
		{"PCM luma too deep", 0, []uint32{8, 7, 0, 1}, false},
		{"PCM chroma too deep", 0, []uint32{7, 8, 0, 1}, false},
		{"PCM block past the coding tree block", 0, []uint32{7, 7, 1, 1}, false},
	} {
		_, err := ParseSPS(rangeSPS(c.depth, c.pcm))
		if (err == nil) != c.ok || err != nil && !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// Clause 7.4.3.3: what a picture parameter set may say depends on the sequence
// parameter set it is used with.
func TestPPSRanges(t *testing.T) {
	s, err := ParseSPS(rangeSPS(0, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		pps  PPS
		ok   bool
	}{
		{"largest", PPS{Log2ParallelMergeLevelMinus2: 2,
			RangeExtension: PPSRangeExtension{Log2MaxTransformSkipBlockSizeMinus2: 2, DiffCUChromaQPOffsetDepth: 1}}, true},
		{"merge level", PPS{Log2ParallelMergeLevelMinus2: 3}, false},
		{"transform skip", PPS{RangeExtension: PPSRangeExtension{Log2MaxTransformSkipBlockSizeMinus2: 3}}, false},
		{"chroma offset depth", PPS{RangeExtension: PPSRangeExtension{DiffCUChromaQPOffsetDepth: 2}}, false},
		{"luma SAO scale", PPS{RangeExtension: PPSRangeExtension{Log2SAOOffsetScaleLuma: 1}}, false},
		{"chroma SAO scale", PPS{RangeExtension: PPSRangeExtension{Log2SAOOffsetScaleChroma: 1}}, false},
	} {
		if err := c.pps.check(s); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// Clause 7.4.7.1: the slice_act offsets are -12 to 12.
func TestSliceActQPOffsetRange(t *testing.T) {
	sps, err := ParseSPS(rangeSPS(0, nil))
	if err != nil {
		t.Fatal(err)
	}
	for offset, ok := range map[int32]bool{-12: true, 12: true, -13: false, 13: false} {
		p := &Parser{}
		p.sps[0] = sps
		p.pps[0] = &PPS{SCCExtension: PPSSCCExtension{SliceActQPOffsetsPresent: true}}
		w := &writer{}
		w.flag(true, false).ue(0, 2).se(0).se(offset, 0, 0) // an IDR I slice
		var h SliceHeader
		err := p.ParseSlice(mustNAL(t, w.unit(NALIDRWRADL)), &h)
		if (err == nil) != ok || ok && h.SliceActYQPOffset != int(offset) {
			t.Errorf("%d: %v", offset, err)
		}
	}
}
