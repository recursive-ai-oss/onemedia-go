package h265

import "testing"

func TestNewSequence(t *testing.T) {
	s := newStream(t, 3, 1)
	for _, c := range []struct {
		name           string
		change         func(*SPS)
		sequence, size bool
	}{
		{"first", func(*SPS) {}, true, true},
		{"same", func(*SPS) {}, false, false},
		{"level", func(s *SPS) { s.ProfileTierLevel.LevelIDC = 150 }, true, false},
		{"tier", func(s *SPS) { s.ProfileTierLevel.General.TierFlag = true }, true, false},
		{"profile", func(s *SPS) { s.ProfileTierLevel.General.ProfileIDC = 2 }, true, false},
		{"depth", func(s *SPS) { s.BitDepthLumaMinus8 = 2 }, true, false},
		{"size", func(s *SPS) { s.PicWidthInLumaSamples = 128 }, true, true},
	} {
		c.change(s.sps)
		p := s.decode(s.header(NALIDRNLP, 0, nil))
		if p.NewSequence != c.sequence || p.NewSize != c.size {
			t.Errorf("%s: NewSequence %v, NewSize %v", c.name, p.NewSequence, p.NewSize)
		}
	}
}

func TestFlushResets(t *testing.T) {
	s := newStream(t, 3, 1)
	s.decode(s.header(NALIDRNLP, 0, nil))
	if got := s.tr.Flush(nil); len(got) != 1 || s.tr.NumSlots() != 0 {
		t.Fatalf("flushed %v, %d slots left", got, s.tr.NumSlots())
	}
	if p := s.decode(s.header(NALIDRNLP, 0, nil)); !p.NewSequence || !p.NewSize {
		t.Errorf("after Flush: %+v", p)
	}
}

func TestSequenceScalingMatrix(t *testing.T) {
	s := &SPS{}
	if m := s.ScalingMatrix(); m != flatMatrix() {
		t.Error("disabled: not flat")
	}
	s.ScalingListEnabled = true
	if m := s.ScalingMatrix(); m == flatMatrix() || m != (&PPS{}).ScalingMatrix(s) {
		t.Error("enabled: not the default lists")
	}
}
