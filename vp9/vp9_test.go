package vp9_test

import (
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onemedia/vp9"
)

type stream struct {
	t    *testing.T
	p    vp9.Parser
	tr   vp9.Tracker
	f    vp9.Frame
	pic  vp9.Picture
	done vp9.Done
}

func (s *stream) decode(data []byte) {
	s.t.Helper()
	if err := s.p.Parse(vp9.CodedFrame{Data: data}, &s.f); err != nil {
		s.t.Fatal(err)
	}
	if err := s.tr.Begin(&s.f, &s.pic); err != nil {
		s.t.Fatal(err)
	}
	if err := s.tr.End(&s.done); err != nil {
		s.t.Fatal(err)
	}
}

func TestAppendFrames(t *testing.T) {
	a, b := []byte{1, 2, 3}, []byte{4, 5}
	for name, c := range map[string]struct {
		packet []byte
		want   []int // offset and size of each frame, nil for an error
	}{
		"single":          {[]byte{1, 2, 3}, []int{0, 3}},
		"two":             {superframe(a, b), []int{0, 3, 3, 2}},
		"marker unpaired": {[]byte{1, 2, 3, 4, 0xc0}, []int{0, 5}},
		"index too long":  {[]byte{0xdf}, []int{0, 1}},
		"zero size":       {[]byte{1, 0xc0, 0, 0xc0}, nil},
		"size too large":  {[]byte{1, 0xc0, 2, 0xc0}, nil},
		"4-byte size":     {[]byte{1, 0xd8, 0xff, 0xff, 0xff, 0xff, 0xd8}, nil},
		"empty":           {nil, nil},
	} {
		frames, err := vp9.AppendFrames(nil, c.packet)
		var got []int
		for _, f := range frames {
			got = append(got, f.Offset, len(f.Data))
		}
		if !slices.Equal(got, c.want) || (c.want == nil) != errors.Is(err, vp9.ErrFormat) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestTiles(t *testing.T) {
	k := keyFrame(1024, 128)
	k.tiles = [2]int{2, 1}
	k.tileData = []int{3, 1, 2, 4, 5, 1, 1, 7}
	data := k.bytes()
	s := stream{t: t}
	if err := s.p.Parse(vp9.CodedFrame{Data: data, Offset: 100}, &s.f); err != nil {
		t.Fatal(err)
	}
	start := s.f.UncompressedHeaderSize + int(s.f.Header.HeaderSizeInBytes)
	if s.f.TileDataOffset != 100+start || len(s.f.Tiles) != 8 {
		t.Fatalf("%+v", s.f)
	}
	pos := 100 + start
	for i, tile := range s.f.Tiles {
		if i < 7 {
			pos += 4
		}
		if tile != (vp9.Tile{Offset: pos, Size: k.tileData[i], Row: i / 4, Col: i % 4}) {
			t.Errorf("tile %d: %+v", i, tile)
		}
		pos += tile.Size
	}
	// Every truncation but of the last tile's last bytes is an error.
	for n := range len(data) - 7 {
		var p vp9.Parser
		if err := p.Parse(vp9.CodedFrame{Data: data[:n]}, &s.f); !errors.Is(err, vp9.ErrFormat) {
			t.Fatalf("%d bytes: %v", n, err)
		}
	}
}

func TestCarriedState(t *testing.T) {
	s := stream{t: t}
	k := keyFrame(64, 64)
	k.refDeltas = map[int]int{1: -5}
	k.segments = func(w *bitWriter) {
		w.put(1, 0) // no map
		w.put(1, 1) // update_data
		w.put(1, 0) // deltas
		for i := range 8 {
			for j := range 4 {
				on := i == 2 && j == vp9.SegLvlAltQ
				w.flag(on)
				if on {
					w.signed(8, -30)
				}
			}
		}
	}
	s.decode(k.bytes())
	h := &s.f.Header
	if h.LoopFilter.RefDeltas != [4]int8{1, -5, -1, -1} || h.QIndex(2) != 10 || h.QIndex(1) != 40 {
		t.Fatalf("%+v", h)
	}

	inter := interFrame(1)
	inter.width, inter.height = 64, 64
	inter.segments = func(w *bitWriter) { w.put(2, 0) }
	s.decode(inter.bytes())
	if h.LoopFilter.RefDeltas != [4]int8{1, -5, -1, -1} || h.QIndex(2) != 10 || h.InterpolationFilter != vp9.EighttapSharp ||
		h.ColorConfig.ColorSpace != vp9.CSBT709 || !h.UsePrevFrameMVs || h.RefFrameSignBias != 1<<vp9.AltrefFrame {
		t.Fatalf("carried: %+v", h)
	}

	// A frame that fails leaves no trace.
	bad := keyFrame(64, 64)
	bad.refDeltas = map[int]int{1: 9}
	if err := s.p.Parse(vp9.CodedFrame{Data: bad.header()}, &s.f); err == nil {
		t.Fatal("no compressed header, no error")
	}
	if err := s.tr.Begin(&s.f, &s.pic); !errors.Is(err, vp9.ErrFormat) {
		t.Fatal("Begin took a frame that Parse refused:", err)
	}
	s.decode(inter.bytes())
	if h.LoopFilter.RefDeltas[1] != -5 {
		t.Fatalf("deltas %v after a bad frame", h.LoopFilter.RefDeltas)
	}

	inter.resilient = true
	inter.context = 3
	s.decode(inter.bytes())
	if h.LoopFilter.RefDeltas != [4]int8{1, 0, -1, -1} || h.QIndex(2) != 40 || h.UsePrevFrameMVs ||
		h.FrameContextIdx != 3 || h.LoadContextIdx() != 0 || !h.FrameParallelDecodingMode {
		t.Fatalf("reset: %+v", h)
	}
}

func TestSlots(t *testing.T) {
	s := stream{t: t}
	s.decode(keyFrame(64, 64).bytes())
	if !s.pic.NewSequence || s.pic.Slot != 0 || len(s.done.Output) != 1 || !s.done.Held {
		t.Fatalf("%+v %+v", s.pic, s.done)
	}
	hidden := interFrame(1 << 1)
	hidden.hidden = true
	s.decode(hidden.bytes())
	if s.pic.Slot != 1 || len(s.done.Output) != 0 || s.pic.NameSlots != [3]int{0, 0, 0} {
		t.Fatalf("%+v %+v", s.pic, s.done)
	}
	s.decode(showExisting(1))
	if !s.pic.Skip || s.pic.Slot != -1 || s.done.Slot != -1 || s.done.Held || len(s.pic.Output) != 1 || s.pic.Output[0].Slot != 1 || !s.pic.Output[0].ShowExisting || len(s.done.Output) != 0 {
		t.Fatalf("%+v", s.pic)
	}
	// The last user of slot 0 goes.
	next := interFrame(0xfd, 1, 1, 1)
	s.decode(next.bytes())
	if s.pic.Slot != 2 || !slices.Equal(s.done.Freed, []int{0}) {
		t.Fatalf("%+v %+v", s.pic, s.done)
	}
	// A frame no entry keeps is freed once output.
	s.decode(interFrame(0).bytes())
	if s.done.Held || !slices.Equal(s.done.Freed, []int{s.done.Slot}) || len(s.done.Output) != 1 {
		t.Fatalf("%+v", s.done)
	}
}

func TestMissingReferences(t *testing.T) {
	s := stream{t: t}
	s.decode(showExisting(3))
	if s.pic.MissingRefs != 1 || s.pic.Slot != -1 || len(s.pic.Output) != 0 {
		t.Fatalf("%+v", s.pic)
	}
	// A size taken from a reference never seen cannot be known.
	taken := interFrame(1)
	if err := s.p.Parse(vp9.CodedFrame{Data: taken.bytes()}, &s.f); !errors.Is(err, vp9.ErrFormat) {
		t.Fatal(err)
	}
	intra := testFrame{hidden: true, intraOnly: true, width: 64, height: 64, refresh: 1}
	s.decode(intra.bytes())
	if s.pic.Broken || s.pic.MissingRefs != 0 {
		t.Fatalf("%+v", s.pic)
	}
	s.decode(interFrame(1<<1, 0, 2, 5).bytes())
	if s.pic.MissingRefs != 2 || !s.pic.Broken || len(s.pic.NonExisting) != 1 || s.pic.NameSlots != [3]int{0, 1, 1} || s.pic.Slot != 2 {
		t.Fatalf("%+v", s.pic)
	}
	if info := s.tr.Slot(1); !info.Occupied || !info.NonExisting || info.FrameWidth != 64 {
		t.Fatalf("%+v", info)
	}
	taken.idx = [3]int{1, 1, 1}
	s.decode(taken.bytes())
	if !s.pic.Broken || s.pic.MissingRefs != 0 || s.f.Header.FrameWidth != 64 {
		t.Fatalf("%+v", s.pic)
	}
	s.decode(keyFrame(64, 64).bytes())
	if s.pic.Broken || s.pic.NewSequence {
		t.Fatalf("%+v", s.pic)
	}
}

func TestScaledReferences(t *testing.T) {
	for _, c := range []struct {
		width  int
		scaled bool
		bad    uint8
	}{{64, false, 0}, {32, true, 0}, {31, true, 7}, {1024, true, 0}, {1025, true, 7}} {
		s := stream{t: t}
		s.decode(keyFrame(64, 64).bytes())
		f := interFrame(1)
		f.width, f.height = c.width, 64
		s.decode(f.bytes())
		if s.pic.Scaled != c.scaled || s.pic.BadScale != c.bad || s.pic.NewSequence {
			t.Errorf("width %d: %+v", c.width, s.pic)
		}
	}
}

func TestSupported(t *testing.T) {
	s := stream{t: t}
	k := keyFrame(64, 64)
	k.profile = 2
	s.decode(k.bytes())
	if err := s.f.Header.Supported(); err != nil || s.f.Header.ColorConfig.BitDepth != 10 {
		t.Fatal(err)
	}
	for _, profile := range []uint8{1, 3} {
		c := vp9.Config{Profile: profile, BitDepth: 8}
		if err := c.Supported(); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("profile %d: %v", profile, err)
		}
	}
}

func TestParseConfig(t *testing.T) {
	c, err := vp9.ParseConfig([]byte{2, 31, 0xa3, 9, 16, 9, 0, 0})
	if err != nil || c.Profile != 2 || c.Level != 31 || c.BitDepth != 10 || c.ChromaSubsampling != 1 ||
		!c.VideoFullRange || c.ColourPrimaries != 9 || c.TransferCharacteristics != 16 || c.MatrixCoefficients != 9 {
		t.Fatal(c, err)
	}
	for _, bad := range [][]byte{nil, {0, 0, 0, 0, 0, 0, 0}, {0, 0, 0, 0, 0, 0, 0, 1}} {
		if _, err := vp9.ParseConfig(bad); !errors.Is(err, vp9.ErrFormat) {
			t.Error(bad, err)
		}
	}
}

func TestNoAllocations(t *testing.T) {
	packet := superframe(keyFrame(64, 64).bytes(), interFrame(2).bytes(), showExisting(1))
	s := stream{t: t}
	var frames []vp9.CodedFrame
	run := func() {
		frames, _ = vp9.AppendFrames(frames[:0], packet)
		for _, c := range frames {
			s.decode(c.Data)
		}
	}
	run()
	if n := testing.AllocsPerRun(100, run); n != 0 {
		t.Fatal(n, "allocations")
	}
}

func TestNewSizeAndSequence(t *testing.T) {
	resized := func(f testFrame, width int) testFrame {
		f.width, f.height = width, 64
		return f
	}
	s := stream{t: t}
	for i, c := range []struct {
		frame          []byte
		sequence, size bool
	}{
		{keyFrame(64, 64).bytes(), true, true},
		{keyFrame(64, 64).bytes(), false, false},
		{resized(interFrame(2), 96).bytes(), false, true},
		{testFrame{hidden: true, intraOnly: true, width: 128, height: 64, refresh: 4}.bytes(), false, true},
		{showExisting(0), false, false},
		{keyFrame(96, 64).bytes(), true, true},
	} {
		s.decode(c.frame)
		if s.pic.NewSequence != c.sequence || s.pic.NewSize != c.size {
			t.Errorf("frame %d: NewSequence %v, NewSize %v", i, s.pic.NewSequence, s.pic.NewSize)
		}
	}
}

func TestResetAndFlush(t *testing.T) {
	var p vp9.Parser
	if err := p.AddConfig(vp9.Config{Profile: 2, BitDepth: 10, ChromaSubsampling: 1}); err != nil {
		t.Fatal(err)
	}
	p.Reset()
	var f vp9.Frame
	// An inter frame codes no colour configuration: it has the record's.
	if err := p.Parse(vp9.CodedFrame{Data: resizedInter().bytes()}, &f); err != nil {
		t.Fatal(err)
	}
	if f.Header.ColorConfig.BitDepth != 10 {
		t.Errorf("bit depth %d after Reset, want the record's 10", f.Header.ColorConfig.BitDepth)
	}
	s := stream{t: t}
	s.decode(keyFrame(64, 64).bytes())
	if out := s.tr.Flush(nil); len(out) != 0 || s.tr.NumSlots() != 0 || s.tr.Slot(0).Occupied {
		t.Fatal("Flush left pictures")
	}
}

func resizedInter() testFrame {
	f := interFrame(1)
	f.profile, f.width, f.height = 2, 64, 64
	return f
}
