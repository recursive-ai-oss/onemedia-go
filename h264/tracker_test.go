package h264

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The tests here drive a Tracker with slice headers written as struct values.
// The expected lists, order counts and markings are worked by hand from
// ITU-T H.264 clauses 8.2.1, 8.2.4 and 8.2.5.

type sim struct {
	t      *testing.T
	sps    SPS
	pps    PPS
	tr     Tracker
	pic    Picture
	done   Done
	lists  RefLists
	name   [MaxSlots]string
	out    []string
	broken []string
}

// newSim is a 16x16 stream with MaxFrameNum 16, MaxPicOrderCntLsb 256 and
// room for 16 frames, none output before it is forced out.
func newSim(t *testing.T, refs int) *sim {
	return &sim{t: t, sps: SPS{
		ProfileIDC: 77, LevelIDC: 30, ChromaFormatIDC: 1,
		Log2MaxPicOrderCntLsbMinus4: 4, MaxNumRefFrames: refs,
	}}
}

// frame numbers, order counts and marking of one picture; one slice.
type ps struct {
	name   string
	fn     uint32
	lsb    uint32
	dBot   int32
	delta  [2]int32
	f      Fields // 0 is a frame
	typ    SliceType
	idr    bool
	long   bool // long_term_reference_flag
	nonref bool
	mmco   []MemoryManagement
	n0, n1 int // active references; 0 is 4
	mod0   []RefPicListModification
	mod1   []RefPicListModification
}

func (s *sim) header(p ps) *SliceHeader {
	h := &SliceHeader{
		NALRefIDC: 1, NALType: NALSlice, SPS: &s.sps, PPS: &s.pps, Type: p.typ, FrameNum: p.fn,
		PicOrderCntLsb: p.lsb, DeltaPicOrderCntBottom: p.dBot, DeltaPicOrderCnt: p.delta,
		FieldPic: p.f != 0 && p.f != BothFields, BottomField: p.f == BottomField,
		AdaptiveRefPicMarkingMode: p.mmco != nil, MemoryManagement: p.mmco, LongTermReference: p.long,
		ModificationL0: p.mod0, ModificationL1: p.mod1,
		RefPicListModificationFlagL0: p.mod0 != nil, RefPicListModificationFlagL1: p.mod1 != nil,
	}
	if p.idr {
		h.NALType = NALIDRSlice
	}
	if p.nonref {
		h.NALRefIDC = 0
	}
	if !p.typ.Intra() {
		h.NumRefIdxL0ActiveMinus1 = 3
		if p.n0 != 0 {
			h.NumRefIdxL0ActiveMinus1 = p.n0 - 1
		}
	}
	if p.typ == SliceB {
		h.NumRefIdxL1ActiveMinus1 = 3
		if p.n1 != 0 {
			h.NumRefIdxL1ActiveMinus1 = p.n1 - 1
		}
	}
	return h
}

func (s *sim) take(out []Output) {
	for _, o := range out {
		s.out = append(s.out, s.name[o.Slot])
		if o.Broken {
			s.broken = append(s.broken, s.name[o.Slot])
		}
	}
}

// names writes a list: the picture's name, t or b for a field, * for long
// term and - for no picture.
func (s *sim) names(l []Ref) string {
	var out []string
	for _, r := range l {
		if r.Slot < 0 {
			out = append(out, "-")
			continue
		}
		n := s.name[r.Slot]
		switch r.Fields {
		case TopField:
			n += "t"
		case BottomField:
			n += "b"
		}
		if r.LongTerm {
			n += "*"
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// decode runs one picture and returns "L0" or "L0 | L1".
func (s *sim) decode(p ps) string {
	s.t.Helper()
	h := s.header(p)
	if err := s.tr.Begin(h, &s.pic); err != nil {
		s.t.Fatal(err)
	}
	s.take(s.pic.Output)
	if err := s.tr.RefLists(h, &s.lists); err != nil {
		s.t.Fatal(err)
	}
	for _, i := range s.pic.NonExisting {
		s.name[i] = fmt.Sprintf("n%d", s.tr.Slot(i).FrameNum)
	}
	got := s.names(s.lists.L0)
	if p.typ == SliceB {
		got += " | " + s.names(s.lists.L1)
	}
	if !s.pic.SecondField {
		s.name[s.pic.Slot] = p.name
	}
	if err := s.tr.End(&s.done); err != nil {
		s.t.Fatal(err)
	}
	s.take(s.done.Output)
	return got
}

func (s *sim) want(p ps, want string) {
	s.t.Helper()
	if got := s.decode(p); got != want {
		s.t.Errorf("%s: lists %q, want %q", p.name, got, want)
	}
}

// peek checks the lists of a picture and takes the tracker back to before it.
func (s *sim) peek(p ps, want string) {
	s.t.Helper()
	tr, name, out, broken := s.tr, s.name, s.out, s.broken
	s.want(p, want)
	s.tr, s.name, s.out, s.broken = tr, name, out, broken
}

func (s *sim) poc(p ps, top, bottom int32) {
	s.t.Helper()
	s.decode(p)
	if s.pic.TopOrderCnt != top || s.pic.BottomOrderCnt != bottom {
		s.t.Errorf("%s: order counts %d/%d, want %d/%d", p.name, s.pic.TopOrderCnt, s.pic.BottomOrderCnt, top, bottom)
	}
}

// fourFrames decodes reference frames A to D with frame_num 0 to 3 and order
// counts 0, 8, 16 and 24.
func (s *sim) fourFrames() {
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	for i, n := range []string{"B", "C", "D"} {
		s.decode(ps{name: n, typ: SliceP, fn: uint32(i + 1), lsb: uint32(8 * (i + 1))})
	}
}

func mmco(ops ...MemoryManagement) []MemoryManagement { return ops }
func unmarkShort(diffMinus1 uint32) MemoryManagement {
	return MemoryManagement{Operation: 1, DifferenceOfPicNumsMinus1: diffMinus1}
}
func unmarkLong(num uint32) MemoryManagement {
	return MemoryManagement{Operation: 2, LongTermPicNum: num}
}
func toLong(diffMinus1, idx uint32) MemoryManagement {
	return MemoryManagement{Operation: 3, DifferenceOfPicNumsMinus1: diffMinus1, LongTermFrameIdx: idx}
}
func maxLong(plus1 uint32) MemoryManagement {
	return MemoryManagement{Operation: 4, MaxLongTermFrameIdxPlus1: plus1}
}
func restart() MemoryManagement { return MemoryManagement{Operation: 5} }
func currentLong(idx uint32) MemoryManagement {
	return MemoryManagement{Operation: 6, LongTermFrameIdx: idx}
}

func sub(diffMinus1 uint32) RefPicListModification {
	return RefPicListModification{IDC: 0, AbsDiffPicNumMinus1: diffMinus1}
}
func add(diffMinus1 uint32) RefPicListModification {
	return RefPicListModification{IDC: 1, AbsDiffPicNumMinus1: diffMinus1}
}
func longPic(num uint32) RefPicListModification {
	return RefPicListModification{IDC: 2, LongTermPicNum: num}
}

type mods = []RefPicListModification

func TestFrameListsSlidingWindow(t *testing.T) {
	s := newSim(t, 4)
	s.fourFrames()
	s.want(ps{name: "E", typ: SliceP, fn: 4, lsb: 32}, "D C B A")
	s.want(ps{name: "F", typ: SliceP, fn: 5, lsb: 40}, "E D C B")
	// Entries that nothing fills are legal and do not mark pictures broken.
	s.want(ps{name: "G", typ: SliceP, fn: 6, lsb: 48, n0: 6}, "F E D C - -")
	if !s.lists.Missing || s.done.MissingRefs != 0 {
		t.Errorf("missing %v, done %v", s.lists.Missing, s.done.MissingRefs)
	}
	s.take(nil)
	for _, o := range s.tr.Flush(nil) {
		if o.Broken {
			t.Errorf("broken output %+v", o)
		}
	}
}

func TestFrameNumWrapAndModification(t *testing.T) {
	s := newSim(t, 4)
	s.decode(ps{name: "0", typ: SliceI, idr: true})
	for i := 1; i < 18; i++ {
		s.decode(ps{name: fmt.Sprint(i % 16), typ: SliceP, fn: uint32(i % 16), lsb: uint32(2 * i)})
	}
	// frame_num 14, 15, 0 and 1 are held; FrameNumWrap -2, -1, 0 and 1.
	s.peek(ps{name: "cur", typ: SliceP, fn: 2, lsb: 36, nonref: true}, "1 0 15 14")
	// picNumLXNoWrap 2-4+16=14, then 15, then 17-16=1 (equations 8-34 to 8-36).
	s.peek(ps{name: "cur", typ: SliceP, fn: 2, lsb: 36, nonref: true, mod0: mods{sub(3), add(0), add(1)}}, "14 15 1 0")
}

func TestLongTermFrameListsAndModification(t *testing.T) {
	s := newSim(t, 4)
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	s.decode(ps{name: "B", typ: SliceP, fn: 1, lsb: 8})
	s.decode(ps{name: "C", typ: SliceP, fn: 2, lsb: 16, mmco: mmco(maxLong(2), toLong(1, 1))})
	s.decode(ps{name: "D", typ: SliceP, fn: 3, lsb: 24, mmco: mmco(toLong(1, 0))})
	// Short term by PicNum down, then long term by LongTermPicNum up.
	s.peek(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, nonref: true}, "D C B* A*")
	s.peek(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, nonref: true, mod0: mods{longPic(1), sub(1), add(0)}}, "A* C D B*")
	// A short list keeps its length through a modification.
	s.peek(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, nonref: true, n0: 2, mod0: mods{longPic(0)}}, "B* D")
	// A modification naming a picture that is not there.
	s.peek(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, nonref: true, n0: 2, mod0: mods{longPic(5)}}, "- D")
	if s.done.MissingRefs == 0 {
		t.Error("MissingRefs is 0")
	}
}

func TestBFrameLists(t *testing.T) {
	s := newSim(t, 4)
	s.fourFrames()
	b := ps{name: "b", typ: SliceB, fn: 4, lsb: 12, nonref: true}
	s.peek(b, "B A C D | C D B A")
	b.mod1 = mods{sub(2)} // PicNum 4-3=1 is B
	b.n1 = 2
	s.peek(b, "B A C D | B C")
	// All precede: list 1 equals list 0, so its first two entries change
	// places, before it is cut to the active length.
	s.peek(ps{name: "b", typ: SliceB, fn: 4, lsb: 30, nonref: true}, "D C B A | C D B A")
	s.peek(ps{name: "b", typ: SliceB, fn: 4, lsb: 30, nonref: true, n1: 1}, "D C B A | C")
}

func TestBFrameListsLongTerm(t *testing.T) {
	s := newSim(t, 4)
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	s.decode(ps{name: "B", typ: SliceP, fn: 1, lsb: 8})
	s.decode(ps{name: "C", typ: SliceP, fn: 2, lsb: 16})
	s.decode(ps{name: "D", typ: SliceP, fn: 3, lsb: 24, mmco: mmco(maxLong(1), toLong(2, 0))})
	s.peek(ps{name: "b", typ: SliceB, fn: 4, lsb: 12, nonref: true}, "B C D A* | C D B A*")
}

// fieldPairs decodes reference field pairs A (IDR, frame_num 0) and B.
func (s *sim) fieldPairs() {
	s.decode(ps{name: "A", typ: SliceI, idr: true, f: TopField})
	s.want(ps{name: "A", typ: SliceP, f: BottomField, lsb: 1}, "At - - -")
	s.want(ps{name: "B", typ: SliceP, f: TopField, fn: 1, lsb: 16}, "At Ab - -")
	// The first field of the frame is in the list of the second.
	s.want(ps{name: "B", typ: SliceP, f: BottomField, fn: 1, lsb: 17}, "Ab Bt At -")
}

func TestFieldListsP(t *testing.T) {
	s := newSim(t, 4)
	s.fieldPairs()
	c := ps{name: "C", typ: SliceP, f: TopField, fn: 2, lsb: 32, nonref: true}
	s.peek(c, "Bt Bb At Ab")
	// CurrPicNum 5; PicNum of Ab is 0, of At 1.
	c.mod0 = mods{sub(4), add(0)}
	s.peek(c, "Ab At Bt Bb")
}

func TestFieldListsLongTerm(t *testing.T) {
	s := newSim(t, 4)
	s.fieldPairs()
	// The two fields of A become long term with one index.
	s.decode(ps{name: "C", typ: SliceP, f: TopField, fn: 2, lsb: 32, mmco: mmco(maxLong(1), toLong(3, 0), toLong(4, 0))})
	c := ps{name: "C", typ: SliceP, f: BottomField, fn: 2, lsb: 33, nonref: true, n0: 5}
	s.peek(c, "Bb Ct Bt Ab* At*")
	c.mod0 = mods{longPic(0)} // opposite parity: LongTermPicNum 2*0
	s.peek(c, "At* Bb Ct Bt Ab*")
	// For a bottom field LongTermPicNum 1 is the bottom field of index 0.
	s.decode(ps{name: "C", typ: SliceP, f: BottomField, fn: 2, lsb: 33, mmco: mmco(unmarkLong(1))})
	s.peek(ps{name: "D", typ: SliceP, f: TopField, fn: 3, lsb: 48, nonref: true, n0: 8}, "Ct Cb Bt Bb At* - - -")
	// A frame needs both fields of a reference.
	s.peek(ps{name: "E", typ: SliceP, fn: 3, lsb: 48, nonref: true}, "C B - -")
}

func TestFieldListsB(t *testing.T) {
	s := newSim(t, 4)
	s.fieldPairs()
	s.want(ps{name: "C", typ: SliceB, f: TopField, fn: 2, lsb: 8}, "At Ab Bt Bb | Bt Bb At Ab")
	s.want(ps{name: "C", typ: SliceB, f: BottomField, fn: 2, lsb: 9, n0: 5, n1: 5},
		"Ab Ct Bb At Bt | Bb Bt Ab Ct At")
}

// Clauses 3.36 and 3.37 pair fields of one kind only: a reference field after a
// non-reference one is not its second field.
func TestReferenceFieldAfterNonReferenceField(t *testing.T) {
	s := newSim(t, 4)
	s.fieldPairs()
	s.decode(ps{name: "c", typ: SliceP, f: TopField, fn: 2, lsb: 32, nonref: true})
	first := s.pic.Slot
	s.decode(ps{name: "D", typ: SliceP, f: BottomField, fn: 2, lsb: 33})
	if s.pic.SecondField || s.pic.Slot == first {
		t.Errorf("second field %v, slot %d after %d", s.pic.SecondField, s.pic.Slot, first)
	}
}

func TestFieldListsBSwap(t *testing.T) {
	s := newSim(t, 4)
	s.fieldPairs()
	s.peek(ps{name: "C", typ: SliceB, f: TopField, fn: 2, lsb: 40, nonref: true}, "Bt Bb At Ab | Bb Bt At Ab")
}

func TestMBAFFListsAreFrames(t *testing.T) {
	s := newSim(t, 4)
	s.sps.MbAdaptiveFrameField = true
	s.sps.PicHeightInMapUnitsMinus1 = 0
	s.fieldPairs()
	s.peek(ps{name: "b", typ: SliceB, fn: 2, lsb: 8, nonref: true}, "A B - - | B A - -")
	if !s.pic.MBAFF {
		t.Error("not MBAFF")
	}
	for _, r := range s.lists.L0[:2] {
		if r.Fields != BothFields {
			t.Errorf("field entry %+v", r)
		}
	}
}

func TestMemoryManagement(t *testing.T) {
	next := func(s *sim, fn uint32, want string) {
		t.Helper()
		s.peek(ps{name: "p", typ: SliceP, fn: fn, lsb: 100, nonref: true, n0: 5}, want)
	}
	t.Run("1", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(unmarkShort(2))})
		next(s, 5, "E D C A -")
	})
	t.Run("2", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(maxLong(3), toLong(3, 2), toLong(1, 1))})
		next(s, 5, "E D B C* A*")
		s.decode(ps{name: "F", typ: SliceP, fn: 5, lsb: 40, mmco: mmco(unmarkLong(1))})
		next(s, 6, "F E D B A*")
	})
	t.Run("3 takes an index over", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(maxLong(1), toLong(3, 0))})
		next(s, 5, "E D C B A*")
		s.decode(ps{name: "F", typ: SliceP, fn: 5, lsb: 40, mmco: mmco(toLong(3, 0))})
		next(s, 6, "F E D C B*")
	})
	t.Run("4", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(maxLong(2), toLong(3, 0), toLong(2, 1))})
		next(s, 5, "E D C A* B*")
		s.decode(ps{name: "F", typ: SliceP, fn: 5, lsb: 40, mmco: mmco(maxLong(1))})
		next(s, 6, "F E D C A*")
		s.decode(ps{name: "G", typ: SliceP, fn: 6, lsb: 48, mmco: mmco(maxLong(0))})
		next(s, 7, "G F E D C")
	})
	t.Run("5", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(restart())})
		// Everything before E is output when E is stored, E waits.
		if got := strings.Join(s.out, ""); got != "ABCD" {
			t.Errorf("output %q", got)
		}
		if s.done.TopOrderCnt != 0 || s.done.BottomOrderCnt != 0 {
			t.Errorf("counts after operation 5: %d/%d", s.done.TopOrderCnt, s.done.BottomOrderCnt)
		}
		// E counts as frame_num 0.
		next(s, 1, "E - - - -")
		if s.pic.MissingFrames != 0 {
			t.Error("gap after operation 5")
		}
	})
	t.Run("6", func(t *testing.T) {
		s := newSim(t, 5)
		s.fourFrames()
		s.decode(ps{name: "E", typ: SliceP, fn: 4, lsb: 32, mmco: mmco(maxLong(2), currentLong(1))})
		if !s.pic.LongTerm || s.pic.LongTermFrameIdx != 1 {
			t.Errorf("current: %v %d", s.pic.LongTerm, s.pic.LongTermFrameIdx)
		}
		next(s, 5, "D C B A E*")
		s.decode(ps{name: "F", typ: SliceP, fn: 5, lsb: 40, mmco: mmco(currentLong(1))})
		next(s, 6, "D C B A F*")
	})
	t.Run("6 on both fields", func(t *testing.T) {
		s := newSim(t, 4)
		s.decode(ps{name: "A", typ: SliceI, idr: true, f: TopField, long: true})
		s.decode(ps{name: "A", typ: SliceP, f: BottomField, lsb: 1, mmco: mmco(currentLong(0))})
		s.peek(ps{name: "p", typ: SliceP, fn: 1, lsb: 8, nonref: true, n0: 2}, "A* -")
		s.decode(ps{name: "B", typ: SliceP, f: TopField, fn: 1, lsb: 16, mmco: mmco(maxLong(2), currentLong(1))})
		s.decode(ps{name: "B", typ: SliceP, f: BottomField, fn: 1, lsb: 17, mmco: mmco(currentLong(1))})
		s.peek(ps{name: "p", typ: SliceP, fn: 2, lsb: 32, nonref: true, n0: 2}, "A* B*")
	})
	t.Run("sliding window keeps long term", func(t *testing.T) {
		s := newSim(t, 3)
		s.decode(ps{name: "A", typ: SliceI, idr: true, long: true})
		for i, n := range []string{"B", "C", "D", "E"} {
			s.decode(ps{name: n, typ: SliceP, fn: uint32(i + 1), lsb: uint32(8 * (i + 1))})
		}
		next(s, 5, "E D A* - -")
	})
	t.Run("sliding window with fields", func(t *testing.T) {
		s := newSim(t, 2)
		s.fieldPairs()
		// The first field of C takes A out; the second takes nothing.
		s.decode(ps{name: "C", typ: SliceP, f: TopField, fn: 2, lsb: 32})
		s.decode(ps{name: "C", typ: SliceP, f: BottomField, fn: 2, lsb: 33})
		s.peek(ps{name: "p", typ: SliceP, f: TopField, fn: 3, lsb: 48, nonref: true, n0: 6}, "Ct Cb Bt Bb - -")
	})
}

func TestGapsInFrameNum(t *testing.T) {
	start := func(refs int, allowed bool) *sim {
		s := newSim(t, refs)
		s.sps.GapsInFrameNumValueAllowed = allowed
		s.decode(ps{name: "A", typ: SliceI, idr: true})
		s.decode(ps{name: "B", typ: SliceP, fn: 1, lsb: 8})
		return s
	}
	s := start(4, true)
	s.want(ps{name: "E", typ: SliceP, fn: 4, lsb: 32}, "n3 n2 B A")
	if len(s.pic.NonExisting) != 2 || s.pic.MissingFrames != 0 || !s.lists.L0[0].NonExisting {
		t.Errorf("non-existing %v, missing %d", s.pic.NonExisting, s.pic.MissingFrames)
	}
	s.want(ps{name: "F", typ: SliceP, fn: 5, lsb: 40}, "E n3 n2 B")
	// With order count type 0 non-existing frames are in no B list.
	s.peek(ps{name: "b", typ: SliceB, fn: 6, lsb: 36, nonref: true}, "E F - - | F E - -")
	// A gap longer than the window leaves only the last frames, across the
	// wrap of frame_num: 6 to 15 and 0 to 2.
	s.want(ps{name: "G", typ: SliceP, fn: 3, lsb: 48}, "n2 n1 n0 n15")

	s = start(4, false)
	s.want(ps{name: "E", typ: SliceP, fn: 4, lsb: 32}, "B A - -")
	if s.pic.MissingFrames != 2 || len(s.pic.NonExisting) != 0 {
		t.Errorf("missing %d, non-existing %v", s.pic.MissingFrames, s.pic.NonExisting)
	}
	s.out, s.broken = nil, nil
	s.take(s.tr.Flush(nil))
	if !slices.Equal(s.broken, []string{"E"}) {
		t.Errorf("broken %q", s.broken)
	}

	// Order count type 2 gives non-existing frames counts, and B lists them.
	s = newSim(t, 4)
	s.sps.PicOrderCntType, s.sps.GapsInFrameNumValueAllowed = 2, true
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	s.peek(ps{name: "b", typ: SliceB, fn: 3, nonref: true}, "n2 n1 A - | n1 n2 A -")
	if r := s.lists.L0[0]; r.TopOrderCnt != 4 {
		t.Errorf("non-existing frame 2 has order count %d", r.TopOrderCnt)
	}
}

func TestOrderCountType0(t *testing.T) {
	s := newSim(t, 4)
	s.poc(ps{name: "A", typ: SliceI, idr: true, dBot: 1}, 0, 1)
	s.poc(ps{name: "B", typ: SliceP, fn: 1, lsb: 100}, 100, 100)
	s.poc(ps{name: "C", typ: SliceP, fn: 2, lsb: 200, dBot: -3}, 200, 197)
	s.poc(ps{name: "D", typ: SliceP, fn: 3, lsb: 10}, 266, 266)
	// A non-reference picture is not prevRefPic.
	s.poc(ps{name: "b", typ: SliceB, fn: 4, lsb: 250, nonref: true}, 250, 250)
	s.poc(ps{name: "E", typ: SliceP, fn: 4, lsb: 138}, 394, 394)
	// lsb 10 is exactly half the range below 138: the counts move up.
	s.poc(ps{name: "F", typ: SliceP, fn: 5, lsb: 10}, 522, 522)
}

// After operation 5, prevPicOrderCntMsb is 0 and prevPicOrderCntLsb is the
// reset TopFieldOrderCnt of that frame, not its pic_order_cnt_lsb (clause
// 8.2.1.1).
func TestOrderCountType0AfterRestart(t *testing.T) {
	s := newSim(t, 4)
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	s.poc(ps{name: "B", typ: SliceP, fn: 1, lsb: 120}, 120, 120)
	s.poc(ps{name: "C", typ: SliceP, fn: 2, lsb: 200, dBot: -2, mmco: mmco(restart())}, 200, 198)
	if s.done.TopOrderCnt != 2 || s.done.BottomOrderCnt != 0 {
		t.Fatalf("after: %d/%d", s.done.TopOrderCnt, s.done.BottomOrderCnt)
	}
	// From prevLsb 2: 131 is more than half the range above, so it is below 0.
	s.poc(ps{name: "D", typ: SliceP, fn: 1, lsb: 131, nonref: true}, -125, -125)
	s.poc(ps{name: "E", typ: SliceP, fn: 1, lsb: 4}, 4, 4)

	// After a bottom field with operation 5 both are 0.
	s = newSim(t, 4)
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	s.decode(ps{name: "B", typ: SliceP, f: BottomField, fn: 1, lsb: 100, mmco: mmco(restart())})
	s.poc(ps{name: "C", typ: SliceP, fn: 1, lsb: 130}, -126, -126)
}

func TestOrderCountType1(t *testing.T) {
	s := newSim(t, 4)
	s.sps.PicOrderCntType = 1
	s.sps.OffsetForRefFrame = []int32{2, 4}
	s.sps.OffsetForNonRefPic, s.sps.OffsetForTopToBottomField = -3, 1
	s.poc(ps{name: "A", typ: SliceI, idr: true}, 0, 1)
	s.poc(ps{name: "B", typ: SliceP, fn: 1}, 2, 3)
	s.poc(ps{name: "C", typ: SliceP, fn: 2}, 6, 7)
	s.poc(ps{name: "b", typ: SliceB, fn: 3, nonref: true}, 3, 4)
	s.poc(ps{name: "D", typ: SliceP, fn: 3}, 8, 9)
	s.poc(ps{name: "E", typ: SliceP, fn: 4, delta: [2]int32{1, -2}}, 13, 12)
	s.poc(ps{name: "F", typ: SliceP, f: TopField, fn: 5, delta: [2]int32{1}}, 15, 0)
	s.poc(ps{name: "F", typ: SliceP, f: BottomField, fn: 5, delta: [2]int32{-1}}, 15, 14)
	for fn := 6; fn < 16; fn++ {
		s.decode(ps{name: "x", typ: SliceP, fn: uint32(fn)})
	}
	// absFrameNum 16: 7 cycles of 6 and then 2+4.
	s.poc(ps{name: "G", typ: SliceP, fn: 0}, 48, 49)
	// Operation 5: the next frame counts from FrameNumOffset 0 again.
	s.decode(ps{name: "H", typ: SliceP, fn: 1, mmco: mmco(restart())})
	s.poc(ps{name: "I", typ: SliceP, fn: 1}, 2, 3)
}

func TestOrderCountType2(t *testing.T) {
	s := newSim(t, 4)
	s.sps.PicOrderCntType = 2
	s.poc(ps{name: "A", typ: SliceI, idr: true}, 0, 0)
	s.poc(ps{name: "B", typ: SliceP, fn: 1}, 2, 2)
	s.poc(ps{name: "b", typ: SliceB, fn: 2, nonref: true}, 3, 3)
	s.poc(ps{name: "C", typ: SliceP, fn: 2}, 4, 4)
	for fn := 3; fn < 16; fn++ {
		s.decode(ps{name: "x", typ: SliceP, fn: uint32(fn)})
	}
	s.poc(ps{name: "D", typ: SliceP, fn: 0}, 32, 32)
	s.poc(ps{name: "E", typ: SliceP, fn: 1, mmco: mmco(restart())}, 34, 34)
	s.poc(ps{name: "F", typ: SliceP, fn: 1}, 2, 2)
}

// Order count type 1 with a long cycle, through gaps in frame_num: every frame
// made up has the count of clause 8.2.1.2, worked here by walking the cycle.
func TestOrderCountType1LongCycleGaps(t *testing.T) {
	s := newSim(t, 4)
	s.sps.PicOrderCntType, s.sps.GapsInFrameNumValueAllowed = 1, true
	s.sps.OffsetForRefFrame = make([]int32, 255)
	for i := range s.sps.OffsetForRefFrame {
		s.sps.OffsetForRefFrame[i] = int32(i%7 - 2)
	}
	count := func(absFrameNum int) (sum int32) {
		for i := range absFrameNum {
			sum += s.sps.OffsetForRefFrame[i%255]
		}
		return sum
	}
	s.decode(ps{name: "A", typ: SliceI, idr: true})
	made := 0
	// MaxFrameNum is 16: each picture skips nine values, so absFrameNum passes
	// the length of the cycle more than once.
	for abs := 10; abs < 700; abs += 10 {
		p := ps{name: "P", typ: SliceP, fn: uint32(abs % 16)}
		s.poc(p, count(abs), count(abs))
		for _, i := range s.pic.NonExisting {
			q := s.tr.Slot(i)
			if !q.Occupied {
				continue // the picture itself has pushed it out
			}
			n := abs - int((p.fn-q.FrameNum)&15)
			if q.TopOrderCnt != count(n) || q.BottomOrderCnt != count(n) {
				t.Fatalf("frame %d: order counts %d/%d, want %d", n, q.TopOrderCnt, q.BottomOrderCnt, count(n))
			}
			made++
		}
	}
	if made < 150 {
		t.Errorf("%d frames made up", made)
	}

	h := s.header(ps{typ: SliceP, fn: 5})
	if n := testing.AllocsPerRun(20, func() {
		h.FrameNum = (h.FrameNum + 10) % 16
		if s.tr.Begin(h, &s.pic) != nil || s.tr.End(&s.done) != nil {
			t.Fatal("picture refused")
		}
	}); n != 0 {
		t.Errorf("%v allocations for a picture after a gap", n)
	}
}

// The cycle is summed once for a picture: the frames of a gap take their counts
// from those sums and do not walk offset_for_ref_frame again.
func TestGapDoesNotWalkTheCycle(t *testing.T) {
	sps := &SPS{PicOrderCntType: 1, GapsInFrameNumValueAllowed: true, MaxNumRefFrames: 4}
	tr := Tracker{dpbSize: 4}
	var p Picture
	// The set has no cycle of its own here, so only the sums can give one.
	tr.gap(sps, 3, cycleSums(nil, []int32{2, 4}), &p)
	var got []int32
	for _, i := range p.NonExisting {
		got = append(got, tr.Slot(i).TopOrderCnt)
	}
	if slices.Sort(got); !slices.Equal(got, []int32{2, 6}) {
		t.Errorf("order counts %v, want [2 6]", got)
	}
}
