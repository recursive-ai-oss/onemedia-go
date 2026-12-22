package h264

import "testing"

// Table 7-2: a picture set's lists that are not sent fall back to the default
// lists when the sequence set has none (rule A), and to the sequence's
// otherwise (rule B).
func TestScalingFallBackOfPictureSetAlone(t *testing.T) {
	p := PPS{Transform8x8Mode: true, PicScalingMatrixPresent: true}
	m := p.ScalingMatrix(&SPS{})
	for i := range 6 {
		if m.List4x4[i] != default4x4[i/3] {
			t.Errorf("4x4 list %d: %v", i, m.List4x4[i])
		}
		if m.List8x8[i] != default8x8[i&1] {
			t.Errorf("8x8 list %d: %v", i, m.List8x8[i])
		}
	}
}

// Payload type 128 is the same byte as rbsp_trailing_bits().
func TestRecoveryPointAfterPayloadType128(t *testing.T) {
	var p Parser
	// A message of type 128 with one byte, then recovery_frame_cnt 0.
	n, err := ParseNAL([]byte{0x06, 128, 1, 0xaa, 6, 1, 0xc4, 0x80})
	if err != nil {
		t.Fatal(err)
	}
	rp, ok, err := p.RecoveryPoint(n)
	if err != nil || !ok || !rp.ExactMatch {
		t.Errorf("%+v %v %v", rp, ok, err)
	}
}

func TestStartsPictureWithoutAPrevious(t *testing.T) {
	h := SliceHeader{SPS: &SPS{}}
	if !h.StartsPicture(&SliceHeader{}) {
		t.Error("the first slice starts no picture")
	}
}

// Clause 8.2.4.2.4: a frame with one field left marked is ordered by that
// field's order count.
func TestFieldListsBWithOneFieldUnmarked(t *testing.T) {
	s := newSim(t, 4)
	s.decode(ps{name: "A", typ: SliceI, idr: true, f: TopField})
	s.decode(ps{name: "A", typ: SliceP, f: BottomField, lsb: 1})
	s.decode(ps{name: "B", typ: SliceP, f: TopField, fn: 1, lsb: 20})
	s.decode(ps{name: "B", typ: SliceP, f: BottomField, fn: 1, lsb: 4})
	// CurrPicNum is 5 and the PicNum of B's bottom field 2.
	s.decode(ps{name: "C", typ: SliceP, f: TopField, fn: 2, lsb: 40, mmco: mmco(unmarkShort(2))})
	s.want(ps{name: "C", typ: SliceB, f: BottomField, fn: 2, lsb: 8, nonref: true}, "Ab At Bt Ct | Ab Bt Ct At")
}
