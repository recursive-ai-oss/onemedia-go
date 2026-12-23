package h265

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/bits"
	"slices"
	"testing"

	ibits "recursiveai.org/go/onemedia/internal/bits"
)

// writer builds NAL units bit by bit.
type writer struct {
	b []byte
	n int
}

func (w *writer) u(n int, v uint64) *writer {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
	return w
}

func (w *writer) flag(f ...bool) *writer {
	for _, f := range f {
		v := uint64(0)
		if f {
			v = 1
		}
		w.u(1, v)
	}
	return w
}

func (w *writer) ue(v ...uint32) *writer {
	for _, v := range v {
		n := bits.Len64(uint64(v) + 1)
		w.u(n-1, 0).u(n, uint64(v)+1)
	}
	return w
}

func (w *writer) se(v ...int32) *writer {
	for _, v := range v {
		if v > 0 {
			w.ue(uint32(2*v - 1))
		} else {
			w.ue(uint32(-2 * v))
		}
	}
	return w
}

// unit ends the payload and returns the NAL unit with its header and
// emulation prevention.
func (w *writer) unit(t NALType) []byte {
	w.u(1, 1)
	w.u((8-w.n%8)%8, 0)
	out := []byte{byte(t) << 1, 1}
	zeros := 0
	for _, b := range w.b {
		if zeros >= 2 && b <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, b)
	}
	return out
}

func (w *writer) profileTierLevel() *writer {
	w.u(3, 0).u(5, 1).u(32, 0x60000000).u(4, 9).u(43, 0).u(1, 0)
	return w.u(8, 93)
}

// testSPS is a 416x240 set with 8 bit order count, a buffer of 5 and one
// reference picture set {-1}.
func testSPS(width, height uint32) []byte {
	w := &writer{}
	w.u(4, 0).u(3, 0).flag(true).profileTierLevel()
	w.ue(0, 1, width, height).flag(false).ue(0, 0, 4).flag(true).ue(4, 2, 0)
	w.ue(0, 3, 0, 3, 0, 0) // block sizes
	w.flag(false)          // scaling_list_enabled_flag
	w.flag(true, true)     // amp, sao
	w.flag(false)          // pcm
	w.ue(1).ue(1, 0, 0).flag(true)
	w.flag(false, true, true, false, false)
	return w.unit(NALSPS)
}

// testPPS has tiles, list modification, weighted prediction and dependent
// slice segments.
func testPPS() []byte {
	w := &writer{}
	w.ue(0, 0).flag(true, false).u(3, 0).flag(false, false).ue(0, 0).se(0).flag(false, false, false)
	w.se(0, 0).flag(false, true, true, false, true, false) // tiles
	w.ue(1, 1).flag(false).ue(2, 1).flag(true)
	w.flag(true, false, false).flag(true).ue(0).flag(false, false)
	return w.unit(NALPPS)
}

// testSlice is a P slice of the second segment of a picture, with its own
// reference picture set of two pictures.
func testSlice() []byte {
	w := &writer{}
	w.flag(false).ue(0).flag(false).u(5, 8) // address 8 of 28
	w.ue(1).u(8, 6).flag(false, false)      // P, order count 6, a set of its own
	w.ue(2, 0).ue(0).flag(true).ue(2).flag(true)
	w.flag(false, true, true) // temporal prediction, sao
	w.flag(true).ue(2)        // three active entries
	w.flag(true).u(1, 1).u(1, 0).u(1, 1)
	w.ue(6).se(-1) // weight denominators
	w.flag(true, false, false).flag(false, true, false)
	w.se(3, -5)                // luma of entry 0
	w.se(1, 10, -2, -20)       // chroma of entry 1
	w.ue(1).se(-3).flag(false) // merge candidates, qp, loop filter across slices
	w.ue(2).ue(7).u(8, 4).u(8, 6)
	return append(w.unit(NALTrailR), 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13)
}

func parserWith(t testing.TB, units ...[]byte) *Parser {
	t.Helper()
	p := &Parser{}
	for _, u := range units {
		if err := p.Add(mustNAL(t, u)); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func mustNAL(t testing.TB, b []byte) NAL {
	t.Helper()
	n, err := ParseNAL(b)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestParseBuiltUnits(t *testing.T) {
	p := parserWith(t, testSPS(416, 240), testPPS())
	s, q := p.SPS(0), p.PPS(0)
	if s.PicWidthInLumaSamples != 416 || s.CtbLog2SizeY() != 6 || s.PicSizeInCtbsY() != 28 || s.DPBSize() != 5 ||
		s.ReorderPics() != 2 || len(s.ShortTermRefPicSets) != 1 || s.ShortTermRefPicSets[0].DeltaPocS0[0] != -1 ||
		s.ProfileTierLevel.LevelIDC != 93 || s.Supported() != nil {
		t.Fatalf("SPS %+v", s)
	}
	if got := q.ColumnWidths(nil, s); !slices.Equal(got, []int{3, 4}) {
		t.Errorf("column widths %v", got)
	}
	if got := q.RowHeights(nil, s); !slices.Equal(got, []int{2, 2}) {
		t.Errorf("row heights %v", got)
	}

	unit := mustNAL(t, testSlice())
	var h SliceHeader
	if err := p.ParseSlice(unit, &h); err != nil {
		t.Fatal(err)
	}
	rps := &h.ShortTermRefPicSet
	if h.Type != SliceP || h.SegmentAddress != 8 || h.PicOrderCntLsb != 6 || rps.NumNegativePics != 2 ||
		rps.DeltaPocS0 != [MaxDeltaPocs]int32{-1, -4} || h.NumPicTotalCurr() != 2 || h.ShortTermRefPicSetBits != 11 {
		t.Fatalf("header %+v", h)
	}
	if h.NumRefIdxL0ActiveMinus1 != 2 || h.ListEntryL0 != [MaxRefIdx]uint8{1, 0, 1} || h.SliceQPDelta != -3 {
		t.Errorf("lists %v %v qp %d", h.NumRefIdxL0ActiveMinus1, h.ListEntryL0, h.SliceQPDelta)
	}
	// Equation 7-58 with a denominator of 32 and a half range of 128:
	// 128 + 10 - (128*33 >> 5) and 128 - 20 - (128*30 >> 5).
	if w := h.WeightL0[0]; w.DeltaLumaWeight != 3 || w.LumaOffset != -5 {
		t.Errorf("weight 0 %+v", w)
	}
	if w := h.WeightL0[1]; w.DeltaChromaWeight != [2]int16{1, -2} || w.ChromaOffset != [2]int32{6, -12} {
		t.Errorf("weight 1 %+v", w)
	}
	if !slices.Equal(h.EntryPointOffsetMinus1, []uint32{4, 6}) {
		t.Errorf("entry points %v", h.EntryPointOffsetMinus1)
	}
	points, err := h.EntryPoints(nil, unit)
	at := len(unit.Data) - 13
	if err != nil || !slices.Equal(points, []int{at, at + 5, at + 12}) {
		t.Errorf("entry points %v, %v, want from %d", points, err, at)
	}

	// A dependent segment takes the values of the slice it continues.
	w := &writer{}
	w.flag(false).ue(0).flag(true).u(5, 16).ue(0)
	var d SliceHeader
	if err := p.ParseSlice(mustNAL(t, w.unit(NALTrailR)), &d); err != nil {
		t.Fatal(err)
	}
	if !d.DependentSliceSegment || d.SegmentAddress != 16 || d.SliceAddr != 8 || d.Type != SliceP ||
		d.PicOrderCntLsb != 6 || d.WeightL0 != h.WeightL0 || len(d.EntryPointOffsetMinus1) != 0 {
		t.Errorf("dependent header %+v", d)
	}
	if err := parserWith(t, testSPS(416, 240), testPPS()).ParseSlice(mustNAL(t, w.unit(NALTrailR)), &d); !errors.Is(err, ErrFormat) {
		t.Errorf("dependent segment alone: %v", err)
	}
}

// A predicted reference picture set (equations 7-61 and 7-62): {-1, -3, +2}
// moved by +2 gives {-1, +1, +2, +4}.
func TestPredictedRefPicSet(t *testing.T) {
	w := &writer{}
	w.ue(2, 1).ue(0).flag(true).ue(1).flag(true).ue(1).flag(true)
	w.flag(true).flag(false).ue(1) // predicted, delta +2
	w.flag(true, true).flag(false, true).flag(true, true)
	sets := make([]ShortTermRefPicSet, 0, 2)
	r := newReader(w.b)
	for i := range 2 {
		var s ShortTermRefPicSet
		s.parse(&r, sets, i, 2)
		sets = append(sets, s)
	}
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	s := sets[1]
	if a := sets[0]; a.DeltaPocS0Minus1(0) != 0 || a.DeltaPocS0Minus1(1) != 1 || a.DeltaPocS1Minus1(0) != 1 {
		t.Errorf("coded deltas of %+v", a)
	}
	// Source entries in order: -1, -3, +2, then the source picture itself.
	if s.NumNegativePics != 1 || s.NumPositivePics != 3 || s.DeltaPocS0[0] != -1 ||
		[3]int32(s.DeltaPocS1[:3]) != [3]int32{1, 2, 4} {
		t.Fatalf("%+v", s)
	}
	if !s.UsedByCurrPicS0[0] || !s.UsedByCurrPicS1[0] || !s.UsedByCurrPicS1[1] || s.UsedByCurrPicS1[2] {
		t.Errorf("used %v %v", s.UsedByCurrPicS0, s.UsedByCurrPicS1)
	}
}

func TestScalingLists(t *testing.T) {
	w := &writer{}
	for size := range 4 {
		for m := 0; m < 6; m++ {
			if size == 3 && m%3 != 0 {
				continue
			}
			switch {
			case size == 2 && m == 0: // coded: DC 20, then all 24
				w.flag(true).se(12).se(4)
				for range 63 {
					w.se(0)
				}
			case size == 2 && m == 1:
				w.flag(false).ue(1)
			default:
				w.flag(false).ue(0)
			}
		}
	}
	r := newReader(w.b)
	var d ScalingListData
	d.parse(&r)
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	m := d.matrices()
	if m.List16x16[0][63] != 24 || m.DC16x16[1] != 20 || m.List16x16[1] != m.List16x16[0] || m.DC16x16[2] != 16 {
		t.Errorf("16x16 %v %v", m.DC16x16, m.List16x16[1])
	}
	if m.List4x4[5][15] != 16 || m.List8x8[0][63] != 115 || m.List8x8[3][63] != 91 || m.List32x32[1][63] != 91 {
		t.Error("defaults")
	}
	// The default matrices are symmetric about the diagonal.
	raster := m.Raster()
	for id := range 6 {
		for y := range 8 {
			for x := range 8 {
				if raster.List8x8[id][y*8+x] != raster.List8x8[id][x*8+y] {
					t.Fatalf("matrix %d not symmetric at %d,%d", id, x, y)
				}
			}
		}
	}
}

func TestLimits(t *testing.T) {
	for _, size := range [][2]uint32{{16896, 8}, {8192, 8192}, {1 << 31, 8}} {
		if _, err := ParseSPS(testSPS(size[0], size[1])); !errors.Is(err, ErrLimit) {
			t.Errorf("size %v: %v", size, err)
		}
	}
	// Every truncation of every unit is an error or a smaller unit, never a
	// panic.
	p := parserWith(t, testSPS(416, 240), testPPS())
	var h SliceHeader
	for _, u := range [][]byte{testSPS(416, 240), testPPS(), testSlice()} {
		for i := range len(u) {
			_, _ = ParseSPS(u[:i])
			_, _ = ParsePPS(u[:i])
			if n, err := ParseNAL(u[:i]); err == nil && n.IsSlice() {
				if err := p.ParseSlice(n, &h); err != nil && h.SPS != nil && i > 2 {
					t.Fatal("header usable after an error")
				}
			}
		}
	}
	// Counts far past the data: predicted sets, long-term sets, tiles.
	w := &writer{}
	w.ue(0, 0).flag(false, false).u(3, 0).flag(false, false).ue(0, 0).se(0).flag(false, false, false)
	w.se(0, 0).flag(false, false, false, false, true, false).ue(1<<30, 1<<30)
	if _, err := ParsePPS(w.unit(NALPPS)); !errors.Is(err, ErrFormat) {
		t.Errorf("tiles: %v", err)
	}
}

func TestNAL(t *testing.T) {
	for _, b := range [][]byte{nil, {0x40}, {0xc0, 1}, {0x40, 0}} {
		if _, err := ParseNAL(b); !errors.Is(err, ErrFormat) {
			t.Errorf("%x: %v", b, err)
		}
	}
	n := mustNAL(t, []byte{0x03, 0x0a, 0xff})
	if n.Type != NALTrailR || n.LayerID != 33 || n.TemporalID != 1 || n.IsSlice() {
		t.Errorf("%+v", n)
	}
	nals, err := AppendNALsAnnexB(nil, []byte{0, 0, 0, 1, 0x40, 1, 9, 0, 0, 1, 0x26, 1, 7, 0, 0})
	if err != nil || len(nals) != 2 || nals[1].Offset != 10 || nals[1].Type != NALIDRWRADL {
		t.Fatal(nals, err)
	}
	out, offsets := AppendAnnexB(nil, nil, nals)
	if !bytes.Equal(out, []byte{0, 0, 1, 0x40, 1, 9, 0, 0, 1, 0x26, 1, 7}) || !slices.Equal(offsets, []int{6}) {
		t.Errorf("%x %v", out, offsets)
	}
	if _, err := AppendNALs(nil, []byte{0, 0, 0, 9, 0x40, 1}, 4); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

// Position of the data with emulation prevention bytes in the header.
func TestDataOffsetPastEmulationPrevention(t *testing.T) {
	h := SliceHeader{DataOffset: 4}
	h.locateData([]byte{2, 1, 0, 0, 3, 1, 0x80, 0xaa})
	if h.DataOffset != 7 || h.EmulationPreventionBytes != 1 {
		t.Errorf("%d %d", h.DataOffset, h.EmulationPreventionBytes)
	}
}

func TestParseConfig(t *testing.T) {
	rec, _ := hex.DecodeString("0101600000009000000000001ef000fcfdf8f800000f01a1000100034001ff")
	c, err := ParseConfig(rec)
	if err != nil || c.LengthSize != 4 || c.ProfileIDC != 1 || c.LevelIDC != 30 || c.ChromaFormatIDC != 1 ||
		len(c.Arrays) != 1 || !c.Arrays[0].Complete || c.Arrays[0].Type != NALSPS || len(c.Arrays[0].Units[0]) != 3 {
		t.Fatalf("%+v, %v", c, err)
	}
	for i := range len(rec) {
		if _, err := ParseConfig(rec[:i]); !errors.Is(err, ErrFormat) {
			t.Errorf("%d bytes: %v", i, err)
		}
	}
}

func TestSEI(t *testing.T) {
	var p Parser
	// A recovery point after a message of another type.
	unit := []byte{0x4e, 1, 5, 2, 0xaa, 0xbb, 6, 1, 0x33, 0x80}
	rp, ok, err := p.RecoveryPoint(mustNAL(t, unit))
	if !ok || err != nil || rp.RecoveryPocCnt != 3 || rp.ExactMatch || !rp.BrokenLink {
		t.Errorf("%+v %v %v", rp, ok, err)
	}
	s := &SPS{VUI: VUI{FrameFieldInfoPresent: true}}
	pt, ok, err := p.PicTiming(mustNAL(t, []byte{0x4e, 1, 1, 1, 0x37, 0x80}), s)
	if !ok || err != nil || pt != (PicTiming{PicStruct: 3, SourceScanType: 1, Duplicate: true}) {
		t.Errorf("%+v %v %v", pt, ok, err)
	}
	if _, ok, err := p.RecoveryPoint(mustNAL(t, []byte{0x4e, 1, 6, 9, 0x33})); ok || !errors.Is(err, ErrFormat) {
		t.Error(ok, err)
	}
}

// Nothing is allocated per packet once warm.
func TestNoAllocations(t *testing.T) {
	p := parserWith(t, testSPS(416, 240), testPPS())
	idr := &writer{}
	idr.flag(true, false).ue(0).ue(2).flag(true, true).se(0).flag(true).ue(0)
	trail := &writer{}
	trail.flag(true).ue(0).ue(1).u(8, 1).flag(true, true, true, true, false).ue(0).se(0).flag(false, false).ue(0).se(0).flag(true).ue(0)
	var packet []byte
	var units [][]byte
	for _, u := range [][]byte{idr.unit(NALIDRNLP), trail.unit(NALTrailR)} {
		units = append(units, append([]byte{0, 0, 0, byte(len(u))}, u...))
	}
	var (
		tr     Tracker
		h      SliceHeader
		pic    Picture
		done   Done
		lists  RefLists
		nals   []NAL
		sps    = testSPS(416, 240)
		offset []int
	)
	setNAL := mustNAL(t, sps)
	run := func() {
		for _, u := range units {
			var err error
			nals, err = AppendNALs(nals[:0], u, 4)
			if err != nil {
				t.Fatal(err)
			}
			packet, offset = AppendAnnexB(packet[:0], offset[:0], nals)
			if err := errors.Join(p.Add(setNAL), p.ParseSlice(nals[0], &h), tr.Begin(&h, &pic), tr.RefLists(&h, &lists), tr.End(&done)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 8 {
		run()
	}
	if n := testing.AllocsPerRun(50, run); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

func newReader(b []byte) ibits.Reader { return ibits.NewReader(b) }
