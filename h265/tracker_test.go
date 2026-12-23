package h265

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// stream drives a Tracker with hand-made headers: a buffer of size pictures,
// reorder of them held back, and a 4 bit order count LSB.
type stream struct {
	t     *testing.T
	tr    Tracker
	sps   *SPS
	pps   *PPS
	pic   Picture
	done  Done
	shown []string
}

func newStream(t *testing.T, size, reorder int) *stream {
	sps := &SPS{ChromaFormatIDC: 1, PicWidthInLumaSamples: 64, PicHeightInLumaSamples: 64}
	sps.SubLayerOrdering[0] = SubLayerOrdering{MaxDecPicBufferingMinus1: size - 1, MaxNumReorderPics: reorder}
	return &stream{t: t, sps: sps, pps: &PPS{}}
}

// header makes a P slice referring to the pictures at the order count
// distances given; a distance in unused is kept but not referred to.
func (s *stream) header(t NALType, lsb int, refs []int, unused ...int) *SliceHeader {
	h := &SliceHeader{NALType: t, SPS: s.sps, PPS: s.pps, Type: SliceP, PicOutput: true, PicOrderCntLsb: uint32(lsb)}
	r := &h.ShortTermRefPicSet
	add := func(d int, used bool) {
		if d < 0 {
			r.DeltaPocS0[r.NumNegativePics], r.UsedByCurrPicS0[r.NumNegativePics] = int32(d), used
			r.NumNegativePics++
		} else {
			r.DeltaPocS1[r.NumPositivePics], r.UsedByCurrPicS1[r.NumPositivePics] = int32(d), used
			r.NumPositivePics++
		}
	}
	for _, d := range refs {
		add(d, true)
	}
	for _, d := range unused {
		add(d, false)
	}
	h.NumRefIdxL0ActiveMinus1 = max(len(refs)-1, 0)
	return h
}

func (s *stream) show(o []Output) {
	for _, p := range o {
		mark := ""
		if p.Broken {
			mark = "!"
		}
		s.shown = append(s.shown, fmt.Sprint(p.PicOrderCnt, mark))
	}
}

func (s *stream) decode(h *SliceHeader) *Picture {
	s.t.Helper()
	if err := s.tr.Begin(h, &s.pic); err != nil {
		s.t.Fatal(err)
	}
	s.show(s.pic.Output)
	if err := s.tr.End(&s.done); err != nil {
		s.t.Fatal(err)
	}
	s.show(s.done.Output)
	return &s.pic
}

func (s *stream) output(want string) {
	s.t.Helper()
	s.show(s.tr.Flush(nil))
	if got := strings.Join(s.shown, " "); got != want {
		s.t.Errorf("output %q, want %q", got, want)
	}
}

func pocs(refs []Ref) []int {
	var out []int
	for _, r := range refs {
		out = append(out, int(r.PicOrderCnt))
	}
	return out
}

func TestOrderAndWrap(t *testing.T) {
	s := newStream(t, 4, 1)
	s.decode(s.header(NALIDRNLP, 0, nil))
	for poc := 2; poc <= 20; poc += 2 {
		s.decode(s.header(NALTrailR, poc%16, []int{-2}))
		if int(s.pic.PicOrderCnt) != poc || !slices.Equal(pocs(s.pic.StCurrBefore), []int{poc - 2}) {
			t.Fatalf("picture %d: %+v", poc, s.pic)
		}
	}
	s.output("0 2 4 6 8 10 12 14 16 18 20")
}

// The lists of clause 8.3.4, with the temporary list repeating and with
// modification.
func TestRefLists(t *testing.T) {
	s := newStream(t, 6, 5)
	s.decode(s.header(NALIDRNLP, 0, nil))
	s.decode(s.header(NALTrailR, 8, []int{-8}))
	s.decode(s.header(NALTrailR, 4, []int{-4, 4}))
	h := s.header(NALTrailR, 6, []int{-2, -6, 2})
	h.Type, h.NumRefIdxL0ActiveMinus1, h.NumRefIdxL1ActiveMinus1 = SliceB, 4, 1
	if err := s.tr.Begin(h, &s.pic); err != nil {
		t.Fatal(err)
	}
	var l RefLists
	if err := s.tr.RefLists(h, &l); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pocs(l.L0), []int{4, 0, 8, 4, 0}) || !slices.Equal(pocs(l.L1), []int{8, 4}) {
		t.Errorf("lists %v %v", pocs(l.L0), pocs(l.L1))
	}
	h.RefPicListModificationFlagL0, h.ListEntryL0 = true, [MaxRefIdx]uint8{2, 2, 1, 0, 0}
	_ = s.tr.RefLists(h, &l)
	if !slices.Equal(pocs(l.L0), []int{8, 8, 0, 4, 4}) {
		t.Errorf("modified list %v", pocs(l.L0))
	}
}

// A start at a CRA picture skips its RASL pictures and decodes its RADL ones;
// the same pictures are all decoded when the CRA is in the middle.
func TestCRA(t *testing.T) {
	s := newStream(t, 5, 2)
	s.decode(s.header(NALCRA, 8, nil))
	if p := s.decode(s.header(NALRASLR, 4, []int{-4, 4})); !p.Skip || p.Slot != -1 || s.done.Held {
		t.Errorf("RASL %+v", p)
	}
	if p := s.decode(s.header(NALRADLR, 6, []int{2})); p.Skip || p.MissingRefs != 0 {
		t.Errorf("RADL %+v", p)
	}
	s.decode(s.header(NALTrailR, 10, []int{-2}))
	s.output("6 8 10")

	s = newStream(t, 5, 2)
	s.decode(s.header(NALIDRNLP, 0, nil))
	s.decode(s.header(NALCRA, 8, nil, -8))
	if p := s.decode(s.header(NALRASLR, 4, []int{-4, 4})); p.Skip || p.MissingRefs != 0 || p.NoRaslOutput {
		t.Errorf("RASL %+v", p)
	}
	s.output("0 4 8")
}

func TestMissingReferences(t *testing.T) {
	s := newStream(t, 4, 0)
	p := s.decode(s.header(NALTrailR, 6, []int{-2}, -4))
	if p.MissingRefs != 1 || len(p.NonExisting) != 1 || !p.Broken || len(p.StCurrBefore) != 1 {
		t.Fatalf("%+v", p)
	}
	if r := p.StCurrBefore[0]; r.Slot != p.NonExisting[0] || r.Slot == p.Slot || !r.NonExisting || r.PicOrderCnt != 4 {
		t.Errorf("%+v", r)
	}
	// What depends on it is broken too; an intra picture is not.
	if p := s.decode(s.header(NALTrailR, 8, []int{-2})); !p.Broken || p.MissingRefs != 0 {
		t.Errorf("%+v", p)
	}
	if p := s.decode(s.header(NALTrailR, 10, nil)); p.Broken {
		t.Errorf("%+v", p)
	}
	s.output("6! 8! 10")
}

func TestRecoveryPoint(t *testing.T) {
	s := newStream(t, 4, 0)
	s.tr.RecoveryPoint(RecoveryPoint{RecoveryPocCnt: 4})
	for lsb := 2; lsb <= 10; lsb += 2 {
		var refs []int
		if lsb > 2 {
			refs = []int{-2}
		}
		s.decode(s.header(NALTrailR, lsb, refs))
	}
	s.output("2! 4! 6 8 10")

	// The order count at the start is that of clause 8.3.1 after a 0.
	s = newStream(t, 4, 0)
	if p := s.decode(s.header(NALTrailR, 14, nil)); p.PicOrderCnt != -2 {
		t.Errorf("order count %d", p.PicOrderCnt)
	}
}

// A picture that precedes the recovery point in output order stays Broken when
// it is still waiting for output as decoding recovers.
func TestRecoveryPointReordered(t *testing.T) {
	s := newStream(t, 6, 2)
	s.tr.RecoveryPoint(RecoveryPoint{RecoveryPocCnt: 4})
	for lsb := 2; lsb <= 10; lsb += 2 {
		var refs []int
		if lsb > 2 {
			refs = []int{-2}
		}
		s.decode(s.header(NALTrailR, lsb, refs))
	}
	s.show(s.tr.Flush(nil))
	s.output("2! 4! 6 8 10")
}

func TestLongTerm(t *testing.T) {
	s := newStream(t, 4, 0)
	s.decode(s.header(NALIDRNLP, 0, nil))
	s.decode(s.header(NALTrailR, 2, []int{-2}))
	// Picture 0 becomes long-term, found by its LSB.
	h := s.header(NALTrailR, 4, []int{-2})
	h.NumLongTermPics, h.LongTerm[0] = 1, LongTermPic{PocLsbLt: 0, UsedByCurrPicLt: true}
	h.NumRefIdxL0ActiveMinus1 = 1
	p := s.decode(h)
	if !slices.Equal(pocs(p.LtCurr), []int{0}) || !p.LtCurr[0].LongTerm || p.MissingRefs != 0 {
		t.Fatalf("%+v", p)
	}
	// 16 pictures on, the same LSB is told apart by its MSB cycle.
	for poc := 6; poc <= 18; poc += 2 {
		h := s.header(NALTrailR, poc%16, []int{-2})
		h.NumLongTermPics, h.LongTerm[0] = 1, LongTermPic{PocLsbLt: 0, DeltaPocMsbPresent: true, DeltaPocMsbCycleTotal: uint32(poc / 16)}
		if p := s.decode(h); p.MissingRefs != 0 || len(p.References) != 2 {
			t.Fatalf("%d: %+v", poc, p)
		}
	}
	if st := s.tr.Slot(0); !st.LongTerm || st.ShortTerm || st.PicOrderCnt != 0 {
		t.Errorf("slot 0 %+v", st)
	}
}

// An IRAP picture that begins a sequence outputs what was waiting, unless it
// says not to; a CRA picture after an end of sequence drops it.
func TestSequenceEnd(t *testing.T) {
	for _, c := range []struct {
		nal  NALType
		drop bool
		want string
	}{{NALIDRWRADL, false, "0 2 0"}, {NALIDRWRADL, true, "0"}, {NALCRA, false, "6"}} {
		s := newStream(t, 4, 3)
		s.decode(s.header(NALIDRNLP, 0, nil))
		s.decode(s.header(NALTrailR, 2, []int{-2}))
		s.tr.EndOfSequence()
		lsb := 0
		if c.nal == NALCRA {
			lsb = 6
		}
		h := s.header(c.nal, lsb, nil)
		h.NoOutputOfPriorPics = c.drop
		if p := s.decode(h); !p.NoRaslOutput || len(p.References) != 0 {
			t.Errorf("%+v", p)
		}
		s.output(c.want)
	}
}

func TestNewFormat(t *testing.T) {
	s := newStream(t, 4, 3)
	s.decode(s.header(NALIDRNLP, 0, nil))
	s.decode(s.header(NALTrailR, 2, []int{-2}))
	bigger := *s.sps
	bigger.PicWidthInLumaSamples = 128
	bigger.SubLayerOrdering[0].MaxDecPicBufferingMinus1 = 5
	s.sps = &bigger
	// Without an IRAP picture: a damaged stream.
	p := s.decode(s.header(NALTrailR, 4, []int{-2}))
	if !p.NewSequence || p.NumSlots != 7 || p.MissingRefs != 1 || len(p.Output) != 2 {
		t.Fatalf("%+v", p)
	}
	s.output("0 2 4!")
}

func TestLatencyAndOutputFlag(t *testing.T) {
	s := newStream(t, 6, 5)
	s.sps.SubLayerOrdering[0].MaxNumReorderPics = 2
	s.sps.SubLayerOrdering[0].MaxLatencyIncreasePlus1 = 1 // at most 2 pictures
	s.decode(s.header(NALIDRNLP, 0, nil))
	s.decode(s.header(NALTrailR, 8, nil, -8))
	h := s.header(NALTrailR, 2, nil, -2, 6)
	h.PicOutput = false
	s.decode(h)
	if len(s.shown) != 0 {
		t.Fatal(s.shown)
	}
	s.decode(s.header(NALTrailR, 4, nil, -4, 4))
	s.decode(s.header(NALTrailR, 6, nil, -6, 2))
	// Picture 8 has waited for two pictures that precede it.
	if got := strings.Join(s.shown, " "); got != "0 4 6 8" {
		t.Errorf("output %q", got)
	}
}

// A stream naming more references than its buffer holds gets no slot for them.
func TestTooManyReferences(t *testing.T) {
	s := newStream(t, 1, 0)
	p := s.decode(s.header(NALTrailR, 0, []int{-1, -2, -3, -4}))
	if p.MissingRefs != 4 || len(p.NonExisting) != 1 || p.NumSlots != 2 || p.StCurrBefore[3].Slot != -1 {
		t.Errorf("%+v", p)
	}
	s.decode(s.header(NALTrailR, 1, []int{-1}))
}
