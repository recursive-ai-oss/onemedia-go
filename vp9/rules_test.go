package vp9_test

import (
	"testing"

	"recursiveai.org/go/onemedia/vp9"
)

// lfSegment codes segmentation that gives segment 0 an absolute loop filter
// level.
func lfSegment(level int) func(*bitWriter) {
	return func(w *bitWriter) {
		w.put(1, 0) // no map
		w.put(1, 1) // update_data
		w.put(1, 1) // absolute values
		for i := range vp9.MaxSegments {
			for j := range vp9.SegLvlMax {
				on := i == 0 && j == vp9.SegLvlAltL
				w.flag(on)
				if on {
					w.signed(6, level)
				}
			}
		}
	}
}

// Clause 8.8.1: nShift is loop_filter_level >> 5, of the frame, so a segment's
// own level does not change how far the deltas are scaled.
func TestFilterLevelShift(t *testing.T) {
	for _, c := range []struct {
		frame, segment  int
		intra0, golden0 uint8 // segment 0
		intra1          uint8 // segment 1, at the frame's level
	}{
		{frame: 10, segment: 40, intra0: 48, golden0: 39, intra1: 18},
		{frame: 40, segment: 10, intra0: 26, golden0: 8, intra1: 56},
	} {
		s := stream{t: t}
		k := keyFrame(64, 64)
		k.level = c.frame
		k.refDeltas = map[int]int{vp9.IntraFrame: 8}
		k.segments = lfSegment(c.segment)
		s.decode(k.bytes())
		l0, l1 := s.f.Header.FilterLevels(0), s.f.Header.FilterLevels(1)
		if l0[vp9.IntraFrame][0] != c.intra0 || l0[vp9.GoldenFrame][0] != c.golden0 || l1[vp9.IntraFrame][0] != c.intra1 {
			t.Errorf("levels %d and %d: %v %v", c.frame, c.segment, l0, l1)
		}
	}
}

// Clause 7.2: setup_past_independence() clears the sign biases an error
// resilient inter frame has just coded.
func TestSignBias(t *testing.T) {
	s := stream{t: t}
	s.decode(keyFrame(64, 64).bytes())
	if s.f.Header.SignBias() != 0 {
		t.Fatal("key frame biased")
	}
	inter := interFrame(1)
	inter.width, inter.height = 64, 64
	for _, resilient := range []bool{false, true} {
		inter.resilient = resilient
		s.decode(inter.bytes())
		h := &s.f.Header
		want := uint8(1 << vp9.AltrefFrame)
		if resilient {
			want = 0
		}
		if h.SignBias() != want || h.RefFrameSignBias != 1<<vp9.AltrefFrame {
			t.Errorf("resilient %v: %#x, coded %#x", resilient, h.SignBias(), h.RefFrameSignBias)
		}
	}
}

// A header that shows an existing frame has the sizes of that frame, the render
// size included.
func TestShownRenderSize(t *testing.T) {
	s := stream{t: t}
	k := keyFrame(64, 64)
	k.render = [2]int{80, 48}
	s.decode(k.bytes())
	s.decode(showExisting(0))
	h := &s.f.Header
	if h.FrameWidth != 64 || h.RenderWidth != 80 || h.RenderHeight != 48 {
		t.Fatalf("%dx%d shown at %dx%d", h.FrameWidth, h.FrameHeight, h.RenderWidth, h.RenderHeight)
	}
}
