package h264

import "testing"

func TestNewSequence(t *testing.T) {
	s := newSim(t, 2)
	idr := ps{name: "A", typ: SliceI, idr: true}
	for _, c := range []struct {
		name           string
		change         func(*SPS)
		sequence, size bool
	}{
		{"first", func(*SPS) {}, true, true},
		{"same", func(*SPS) {}, false, false},
		{"level", func(s *SPS) { s.LevelIDC = 41 }, true, false},
		{"profile", func(s *SPS) { s.ProfileIDC = 100 }, true, false},
		{"depth", func(s *SPS) { s.BitDepthLumaMinus8 = 2 }, true, false},
		{"chroma", func(s *SPS) { s.ChromaFormatIDC = 0 }, true, false},
		{"size", func(s *SPS) { s.PicWidthInMbsMinus1++ }, true, true},
	} {
		c.change(&s.sps)
		s.decode(idr)
		if s.pic.NewSequence != c.sequence || s.pic.NewSize != c.size {
			t.Errorf("%s: NewSequence %v, NewSize %v", c.name, s.pic.NewSequence, s.pic.NewSize)
		}
	}
}
