package av1

import (
	"errors"
	"testing"
)

// writer writes the fields of headers, most significant bit first.
type writer struct {
	b []byte
	n int
}

func (w *writer) u(bits int, v uint64) *writer {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
	return w
}

func (w *writer) f(flags ...int) *writer {
	for _, v := range flags {
		w.u(1, uint64(v))
	}
	return w
}

// unit wraps a payload in an OBU with a size field.
func unit(typ OBUType, payload []byte) []byte {
	out := []byte{byte(typ)<<3 | 2}
	n := len(payload)
	for n >= 0x80 {
		out = append(out, byte(n)|0x80)
		n >>= 7
	}
	return append(append(out, byte(n)), payload...)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var delimiter = unit(OBUTemporalDelimiter, nil)

// testSequence is a Main profile sequence header for 352x288 with order hints
// of 7 bits, CDEF, loop restoration and film grain.
func testSequence() []byte { return testSequenceLevel(8) }

func testSequenceLevel(level uint64) []byte {
	w := &writer{}
	w.u(3, 0).f(0, 0)  // profile, still, reduced
	w.f(0, 0)          // timing info, initial display delay
	w.u(5, 0).u(12, 0) // one operating point
	w.u(5, level)      // level
	if level > 7 {
		w.f(0) // tier
	}
	w.u(4, 8).u(4, 8) // width and height bits
	w.u(9, 351).u(9, 287)
	w.f(0)          // frame ids
	w.f(0, 1, 1)    // 128x128, filter intra, edge filter
	w.f(0, 0, 1, 0) // interintra, masked, warped, dual filter
	w.f(1, 0, 0)    // order hint, jnt comp, ref frame mvs
	w.f(0, 0)       // screen content tools not chosen, forced off
	w.u(3, 6)       // order_hint_bits_minus_1
	w.f(0, 1, 1)    // superres, cdef, restoration
	w.f(0, 0, 0, 0) // high bitdepth, mono, description, range
	w.u(2, 0).f(0)  // chroma position, separate uv delta q
	w.f(1)          // film grain
	w.f(1)          // trailing bit
	return unit(OBUSequenceHeader, w.b)
}

type testFrame struct {
	typ       FrameType
	show      int
	hint      int
	primary   int // PrimaryRefNone for none
	refresh   int
	idx       [7]int
	resilient int
	hints     [8]int // with resilient
	size      [2]int // of the frame, when not the sequence's
}

// header is the frame header of t, without trailing bits.
func (t testFrame) header() *writer {
	w := &writer{}
	w.f(0).u(2, uint64(t.typ)).f(t.show)
	if t.show == 0 {
		w.f(1) // showable
	}
	resilient := t.resilient != 0 || t.typ == KeyFrame && t.show != 0
	if !(t.typ == KeyFrame && t.show != 0) {
		w.f(t.resilient)
	}
	override := 0
	if t.size != [2]int{} {
		override = 1
	}
	w.f(0, override) // disable_cdf_update, frame_size_override_flag
	w.u(7, uint64(t.hint))
	intra := t.typ == KeyFrame || t.typ == IntraOnlyFrame
	if !intra && !resilient {
		w.u(3, uint64(t.primary))
	}
	refresh := 0xFF
	if !(t.typ == KeyFrame && t.show != 0) {
		refresh = t.refresh
		w.u(8, uint64(refresh))
	}
	if (!intra || refresh != 0xFF) && resilient {
		for _, h := range t.hints {
			w.u(7, uint64(h))
		}
	}
	if !intra {
		w.f(0) // short signaling
		for _, i := range t.idx {
			w.u(3, uint64(i))
		}
	}
	if override != 0 {
		if !intra && !resilient {
			w.f(0, 0, 0, 0, 0, 0, 0) // found_ref
		}
		w.u(9, uint64(t.size[0]-1)).u(9, uint64(t.size[1]-1))
	}
	w.f(0) // render size different
	if !intra {
		w.f(0, 1, 0) // high precision mv, filter switchable, motion mode
	}
	w.f(0)                         // disable_frame_end_update_cdf
	w.f(1)                         // uniform tiles; 6x5 superblocks give no increments
	w.f(0, 0)                      // tile increments
	w.u(8, 100).f(0, 0, 0, 0)      // base_q_idx, delta q, qmatrix
	w.f(0, 0)                      // segmentation, delta q present
	w.u(6, 10).u(6, 10)            // loop filter levels
	w.u(6, 5).u(6, 5).u(3, 0)      // chroma levels, sharpness
	w.f(1, 0)                      // deltas enabled, no update
	w.u(2, 0).u(2, 0).u(12, 0x111) // cdef damping, bits, strengths
	w.u(2, 0).u(2, 0).u(2, 0)      // no restoration
	w.f(1)                         // tx_mode_select
	if !intra {
		w.f(0) // reference_select
	}
	if !intra && !resilient {
		w.f(0) // allow_warped_motion
	}
	w.f(0) // reduced_tx_set
	if !intra {
		w.f(0, 0, 0, 0, 0, 0, 0) // is_global
	}
	w.f(0) // apply_grain
	return w
}

// obu is t as an OBU_FRAME with the tile data.
func (t testFrame) obu(tile ...byte) []byte {
	if len(tile) == 0 {
		tile = []byte{0xAB, 0xCD}
	}
	return unit(OBUFrame, append(t.header().b, tile...))
}

func key(refresh int) testFrame {
	return testFrame{typ: KeyFrame, show: 1, primary: PrimaryRefNone, refresh: refresh}
}

func inter(hint, show, refresh int, idx ...int) testFrame {
	t := testFrame{typ: InterFrame, show: show, hint: hint, primary: PrimaryRefNone, refresh: refresh}
	for i := range t.idx {
		if len(idx) > 0 {
			t.idx[i] = idx[min(i, len(idx)-1)]
		}
	}
	return t
}

func showExisting(entry int) []byte {
	w := &writer{}
	w.f(1).u(3, uint64(entry)).f(1)
	return unit(OBUFrameHeader, w.b)
}

type player struct {
	t     testing.TB
	p     Parser
	tr    Tracker
	f     Frame
	pic   Picture
	done  Done
	obus  []OBU
	count int
}

// decode runs a packet through the parser and tracker and returns the last
// frame's output slot, or -1.
func (d *player) decode(packet []byte) int {
	d.t.Helper()
	out := -1
	var err error
	d.obus, err = AppendOBUs(d.obus[:0], packet)
	if err != nil {
		d.t.Fatal(err)
	}
	for _, o := range d.obus {
		complete, err := d.p.Parse(o, &d.f)
		if err != nil {
			d.t.Fatal(err)
		}
		if !complete {
			continue
		}
		d.count++
		if err := d.tr.Begin(&d.f, &d.pic); err != nil {
			d.t.Fatal(err)
		}
		for _, o := range d.pic.Output {
			out = o.Slot
		}
		if err := d.tr.End(&d.done); err != nil {
			d.t.Fatal(err)
		}
		for _, o := range d.done.Output {
			out = o.Slot
		}
	}
	return out
}

func TestKeyFrameHeader(t *testing.T) {
	d := &player{t: t}
	packet := cat(delimiter, testSequence(), key(0).obu(1, 2, 3))
	d.decode(packet)
	s, h := d.f.Sequence, &d.f.Header
	if s.MaxFrameWidth() != 352 || s.MaxFrameHeight() != 288 || s.OrderHintBits() != 7 || s.BitDepth() != 8 || s.Supported() != nil {
		t.Errorf("sequence %+v", s)
	}
	if h.FrameType != KeyFrame || !h.ShowFrame || h.RefreshFrameFlags != 0xFF || h.FrameWidth != 352 || h.FrameHeight != 288 ||
		h.Quantization.BaseQIdx != 100 || h.LoopFilter.Level != [4]uint8{10, 10, 5, 5} || h.TxMode != TxModeSelect ||
		h.CDEF.YPriStrength[0] != 1 || h.CDEF.YSecStrength[0] != 0 || h.CDEF.UVPriStrength[0] != 4 || h.CDEF.UVSecStrength[0] != 1 ||
		h.LoopFilter.RefDeltas != [8]int8{1, 0, 0, 0, -1, 0, -1, -1} {
		t.Errorf("header %+v", h)
	}
	ti := &h.TileInfo
	if ti.TileCols != 1 || ti.TileRows != 1 || ti.WidthInSbsMinus1[0] != 5 || ti.HeightInSbsMinus1[0] != 4 || ti.MiColStarts[1] != 88 {
		t.Errorf("tiles %+v", ti)
	}
	if len(d.f.Tiles) != 1 {
		t.Fatalf("%d tiles", len(d.f.Tiles))
	}
	tile := d.f.Tiles[0]
	if got := packet[tile.Offset : tile.Offset+tile.Size]; string(got) != "\x01\x02\x03" {
		t.Errorf("tile data %x", got)
	}
	if d.f.HeaderOffset != len(packet)-len(key(0).obu(1, 2, 3)) || d.f.HeaderOffset+d.f.HeaderSize != tile.Offset {
		t.Errorf("header at %d of %d bytes", d.f.HeaderOffset, d.f.HeaderSize)
	}
}

// The slots are a picture each, whatever the entries holding them: refresh
// flags and show_existing_frame worked by hand from clauses 7.20 and 7.21.
func TestSlots(t *testing.T) {
	d := &player{t: t}
	k := d.decode(cat(delimiter, testSequence(), key(0).obu()))
	if d.pic.Slot != k || !d.pic.NewSequence || d.done.Held != true || len(d.pic.References) != 0 {
		t.Fatalf("key: %+v %+v", d.pic, d.done)
	}

	// A hidden frame into entries 1 and 2: another slot, both entries.
	if out := d.decode(cat(delimiter, inter(4, 0, 0b110, 0).obu())); out != -1 {
		t.Errorf("hidden frame output %d", out)
	}
	hidden := d.done.Slot
	if hidden == k || d.pic.RefSlots != [8]int{k, k, k, k, k, k, k, k} || d.pic.NameSlots != [7]int{k, k, k, k, k, k, k} || d.pic.MissingRefs != 0 {
		t.Fatalf("hidden: %+v", d.pic)
	}

	// A shown frame stored nowhere: output and freed at once.
	out := d.decode(cat(delimiter, inter(2, 1, 0, 0, 1).obu()))
	if out != d.done.Slot || d.done.Held || len(d.done.Freed) != 1 || d.done.Freed[0] != out {
		t.Errorf("unstored: out %d, %+v", out, d.done)
	}
	if d.pic.NameSlots != [7]int{k, hidden, hidden, hidden, hidden, hidden, hidden} || len(d.pic.References) != 2 {
		t.Errorf("unstored references: %+v", d.pic)
	}
	if d.f.Header.OrderHints != [8]uint8{0, 0, 4, 4, 4, 4, 4, 4} || d.f.Header.RefFrameSignBias != 0b11111100 {
		t.Errorf("order hints %v, bias %08b", d.f.Header.OrderHints, d.f.Header.RefFrameSignBias)
	}

	// Showing the hidden frame decodes nothing.
	if out := d.decode(cat(delimiter, showExisting(2))); out != hidden || d.pic.Slot != -1 || !d.pic.Skip || d.done.Slot != -1 || d.done.Held {
		t.Errorf("show existing: %d, %+v", out, d.pic)
	}
	if o := d.pic.Output[0]; !o.ShowExisting || o.OrderHint != 4 || o.Width != 352 {
		t.Errorf("shown %+v", o)
	}

	// Overwriting every entry that held a picture frees its slot.
	d.decode(cat(delimiter, inter(5, 1, 0b11111001, 1).obu()))
	if len(d.done.Freed) != 1 || d.done.Freed[0] != k {
		t.Errorf("freed %v, want the key frame's %d", d.done.Freed, k)
	}
}

// The size table of Picture.NewSequence: a change of size alone is not a new
// sequence, a change of level is.
func TestNewSequenceAndSize(t *testing.T) {
	d := &player{t: t}
	if d.tr.NumSlots() != 0 {
		t.Errorf("%d slots before the first frame", d.tr.NumSlots())
	}
	small := [2]int{176, 144}
	smallKey, smallIntra, smallInter := key(0), testFrame{typ: IntraOnlyFrame, show: 1, refresh: 2}, inter(1, 1, 4, 0)
	smallKey.size, smallIntra.size, smallInter.size = small, small, small
	for i, c := range []struct {
		packet            []byte
		sequence, newSize bool
	}{
		{cat(testSequence(), key(0).obu()), true, true},
		{smallKey.obu(), false, true},
		{smallKey.obu(), false, false},
		{key(0).obu(), false, true},
		{smallIntra.obu(), false, true},
		{inter(1, 1, 4, 0).obu(), false, true},
		{smallInter.obu(), false, true},
		{showExisting(0), false, false},
		{cat(testSequenceLevel(9), key(0).obu()), true, true},
		{cat(testSequenceLevel(5), inter(1, 1, 0, 0).obu()), true, false},
	} {
		d.decode(cat(delimiter, c.packet))
		if d.pic.NewSequence != c.sequence || d.pic.NewSize != c.newSize {
			t.Errorf("frame %d: NewSequence %v, NewSize %v", i, d.pic.NewSequence, d.pic.NewSize)
		}
	}
	// The last frame referred to pictures of the old format.
	if d.pic.MissingRefs != 7 || d.tr.NumSlots() != MaxSlots {
		t.Errorf("missing %d, %d slots", d.pic.MissingRefs, d.tr.NumSlots())
	}
	if out := d.tr.Flush(nil); len(out) != 0 || d.tr.NumSlots() != 0 || d.tr.Slot(0).Occupied {
		t.Errorf("after Flush: %v, %d slots", out, d.tr.NumSlots())
	}
}

// Flush ends a frame that was begun and not ended, and appends its output.
func TestFlushInFrame(t *testing.T) {
	d := &player{t: t}
	d.decode(cat(delimiter, testSequence(), key(0).obu()))
	for _, show := range []int{1, 0} {
		obus, err := AppendOBUs(nil, inter(1, show, 2, 0).obu())
		if err != nil {
			t.Fatal(err)
		}
		if complete, err := d.p.Parse(obus[0], &d.f); !complete || err != nil {
			t.Fatal(complete, err)
		}
		if err := d.tr.Begin(&d.f, &d.pic); err != nil {
			t.Fatal(err)
		}
		slot := d.pic.Slot
		out := d.tr.Flush([]Output{{Slot: -1}})
		if len(out) != 1+show || show == 1 && out[1].Slot != slot || d.tr.NumSlots() != 0 {
			t.Errorf("show_frame %d: %+v, %d slots", show, out, d.tr.NumSlots())
		}
	}
}

// A hidden key frame that is shown later refreshes every entry then.
func TestShownKeyFrame(t *testing.T) {
	d := &player{t: t}
	d.decode(cat(delimiter, testSequence(), key(0).obu()))
	first := d.done.Slot
	hidden := testFrame{typ: KeyFrame, primary: PrimaryRefNone, hint: 9, refresh: 0b10}
	d.decode(cat(delimiter, hidden.obu()))
	second := d.done.Slot
	if d.decode(cat(delimiter, showExisting(1))) != second {
		t.Fatal("not shown")
	}
	if len(d.done.Freed) != 1 || d.done.Freed[0] != first || d.f.Header.RefreshFrameFlags != 0xFF {
		t.Errorf("freed %v, flags %#x", d.done.Freed, d.f.Header.RefreshFrameFlags)
	}
	d.decode(cat(delimiter, inter(10, 1, 0, 7).obu()))
	if d.pic.NameSlots[0] != second || d.f.Header.OrderHints[LastFrame] != 9 {
		t.Errorf("after: %+v", d.pic)
	}
}

// Decoding that starts at an inter frame carries on: one slot nothing was
// decoded into stands for every missing reference.
func TestMissingReferences(t *testing.T) {
	d := &player{t: t}
	d.decode(cat(delimiter, testSequence(), inter(3, 1, 0b1, 0, 1).obu()))
	p := &d.pic
	if p.MissingRefs != 7 || len(p.NonExisting) != 1 || !p.Broken {
		t.Fatalf("%+v", p)
	}
	grey := p.NonExisting[0]
	if p.Slot == grey || p.NameSlots != [7]int{grey, grey, grey, grey, grey, grey, grey} {
		t.Errorf("%+v", p)
	}
	if info := d.tr.Slot(grey); !info.Occupied || !info.NonExisting {
		t.Errorf("grey %+v", info)
	}
	// The next frame refers to the decoded one and to a still missing one.
	d.decode(cat(delimiter, inter(4, 1, 0, 0, 1).obu()))
	if p.MissingRefs != 6 || len(p.NonExisting) != 0 || !p.Broken || p.NameSlots[1] != grey {
		t.Errorf("%+v", p)
	}
	// An empty entry cannot be shown.
	if out := d.decode(cat(delimiter, showExisting(5))); out != -1 || p.MissingRefs != 1 || p.Slot != -1 || !p.Skip {
		t.Errorf("show missing: %d %+v", out, p)
	}
	// A key frame mends.
	d.decode(cat(delimiter, key(0).obu()))
	d.decode(cat(delimiter, inter(1, 1, 0, 0).obu()))
	if p.MissingRefs != 0 || p.Broken {
		t.Errorf("after key: %+v", p)
	}
}

// ref_order_hint of an error resilient frame tells of lost frames (clause
// 6.8.2).
func TestLostFrame(t *testing.T) {
	d := &player{t: t}
	d.decode(cat(delimiter, testSequence(), key(0).obu()))
	lost := testFrame{typ: InterFrame, show: 1, hint: 9, resilient: 1, refresh: 0, idx: [7]int{0, 3, 3, 3, 3, 3, 3}}
	lost.hints[3] = 8 // entry 3 should hold a frame that never arrived
	d.decode(cat(delimiter, lost.obu()))
	if d.pic.MissingRefs != 6 || len(d.pic.NonExisting) != 1 || d.f.Header.ValidRefs != 0b11110111 || d.f.Header.OrderHints[Last2Frame] != 8 {
		t.Errorf("%+v valid %08b", d.pic, d.f.Header.ValidRefs)
	}
	if info := d.tr.Slot(d.pic.NameSlots[1]); !info.NonExisting || info.OrderHint != 8 {
		t.Errorf("%+v", info)
	}
}

// The set frame refs process of clause 7.8, worked by hand: the current frame
// is at 10, last_frame_idx holds 9 and gold_frame_idx 4.
func TestSetFrameRefs(t *testing.T) {
	s := &SequenceHeader{EnableOrderHint: true, OrderHintBitsMinus1: 6}
	h := &FrameHeader{OrderHint: 10, LastFrameIdx: 1, GoldFrameIdx: 2}
	setFrameRefs(s, h, &[8]uint8{8, 9, 4, 12, 14, 16, 6, 2})
	// Backward: ALTREF 16, BWDREF 12, ALTREF2 14. Forward: LAST2 8, LAST3 6.
	if want := [7]uint8{1, 0, 6, 2, 3, 4, 5}; h.RefFrameIdx != want {
		t.Errorf("%v, want %v", h.RefFrameIdx, want)
	}
	// With every entry at one time, the references left over take the first
	// entry of the earliest order.
	setFrameRefs(s, h, &[8]uint8{9, 9, 9, 9, 9, 9, 9, 9})
	if want := [7]uint8{1, 7, 6, 2, 5, 4, 3}; h.RefFrameIdx != want {
		t.Errorf("%v, want %v", h.RefFrameIdx, want)
	}
}

func TestShearValid(t *testing.T) {
	h := &FrameHeader{GlobalMotion: identityMotion()}
	if !h.ShearValid(LastFrame) {
		t.Error("identity")
	}
	h.GlobalMotion.GmParams[LastFrame][3] = 1 << 14 // 7*|beta| reaches 1<<16
	if h.ShearValid(LastFrame) {
		t.Error("shear")
	}
	h.GlobalMotion.GmParams[LastFrame] = [6]int32{}
	if h.ShearValid(LastFrame) || h.ShearValid(IntraFrame) || h.ShearValid(8) {
		t.Error("zero, intra or out of range")
	}
}

// Every declared size and count is checked.
func TestHostile(t *testing.T) {
	seq := testSequence()
	bad := map[string][]byte{
		"obu past the data":        {0x0A, 0x7F, 0},
		"endless size":             {0x0A, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
		"forbidden bit":            {0x80, 0},
		"reserved profile":         unit(OBUSequenceHeader, []byte{0xE0, 0, 0, 0}),
		"short sequence":           unit(OBUSequenceHeader, []byte{0}),
		"no sequence header":       key(0).obu(),
		"tiles without a frame":    cat(seq, unit(OBUTileGroup, []byte{1})),
		"frame with no tile data":  cat(seq, unit(OBUFrame, key(0).header().b)),
		"truncated frame header":   cat(seq, unit(OBUFrame, key(0).header().b[:4])),
		"intra only refreshes all": cat(seq, testFrame{typ: IntraOnlyFrame, show: 1, refresh: 0xFF}.obu()),
	}
	for name, data := range bad {
		var p Parser
		var f Frame
		obus, err := AppendOBUs(nil, data)
		for _, o := range obus {
			if err == nil {
				var done bool
				done, err = p.Parse(o, &f)
				if done {
					t.Errorf("%s: a frame", name)
				}
			}
		}
		if !errors.Is(err, ErrFormat) {
			t.Errorf("%s: error %v", name, err)
		}
	}
	var tr Tracker
	var pic Picture
	var done Done
	if tr.Begin(&Frame{}, &pic) == nil || tr.End(&done) == nil {
		t.Error("tracker took an empty frame")
	}
}

// A frame too wide for 64 tile columns of one superblock each is refused.
func TestTooManyTiles(t *testing.T) {
	s := &SequenceHeader{FrameWidthBitsMinus1: 15, FrameHeightBitsMinus1: 15}
	h := &FrameHeader{FrameWidth: 65536, FrameHeight: 64}
	w := &writer{}
	w.f(0) // not uniform
	for range 200 {
		w.u(6, 0) // width_in_sbs_minus_1 of 0
	}
	r := newReader(w.b)
	tileInfo(&r, s, h)
	if !errors.Is(r.Err(), ErrFormat) || h.TileInfo.TileCols != MaxTileCols {
		t.Errorf("%d columns, %v", h.TileInfo.TileCols, r.Err())
	}
}

func TestNoAllocations(t *testing.T) {
	d := &player{t: t}
	first := cat(delimiter, testSequence(), key(0).obu())
	next := cat(delimiter, testSequence(), inter(4, 0, 0b110, 0).obu(), inter(2, 1, 0b1, 0, 1).obu(), showExisting(2))
	d.decode(first)
	d.decode(next)
	d.decode(next)
	if n := testing.AllocsPerRun(100, func() { d.decode(next) }); n != 0 {
		t.Errorf("%v allocations per packet", n)
	}
}

func TestConfigSupported(t *testing.T) {
	for _, c := range []struct {
		c  Config
		ok bool
	}{
		{Config{}, true},
		{Config{HighBitdepth: true}, true},
		{Config{SeqProfile: 1}, false},
		{Config{SeqProfile: 2, HighBitdepth: true, TwelveBit: true}, false},
	} {
		if err := c.c.Supported(); (err == nil) != c.ok || err != nil && !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%+v: %v", c.c, err)
		}
	}
}

func TestConfig(t *testing.T) {
	rec := append([]byte{0x81, 0x28, 0x4E, 0x13}, testSequence()...)
	c, err := ParseConfig(rec)
	if err != nil {
		t.Fatal(err)
	}
	if c.SeqProfile != 1 || c.SeqLevelIdx0 != 8 || c.SeqTier0 != 0 || !c.HighBitdepth || c.TwelveBit || c.Monochrome ||
		c.ChromaSubsamplingX != 1 || c.ChromaSubsamplingY != 1 || c.ChromaSamplePosition != 2 ||
		!c.InitialPresentationDelayPresent || c.InitialPresentationDelayMinusOne != 3 {
		t.Errorf("%+v", c)
	}
	var p Parser
	if err := p.AddConfig(c); err != nil || p.Sequence().MaxFrameWidth() != 352 {
		t.Errorf("%v %+v", err, p.Sequence())
	}
	for _, b := range [][]byte{nil, {0x81, 0, 0}, {0x01, 0, 0, 0}, {0x82, 0, 0, 0}} {
		if _, err := ParseConfig(b); !errors.Is(err, ErrFormat) {
			t.Errorf("%x: %v", b, err)
		}
	}
}

func TestMetadata(t *testing.T) {
	m, err := ParseMetadata([]byte{MetadataHDRCLL, 0x03, 0xE8, 0x01, 0x90, 0x80})
	if err != nil || m.HDRContentLight != (HDRContentLight{1000, 400}) {
		t.Errorf("%+v %v", m, err)
	}
	m, err = ParseMetadata([]byte{MetadataITUTT35, 0xB5, 0x00, 0x3C, 0x80, 0x00, 0x00})
	if err != nil || m.ITUTT35.CountryCode != 0xB5 || string(m.ITUTT35.Payload) != "\x00\x3c" {
		t.Errorf("%+v %v", m, err)
	}
	w := &writer{}
	w.u(8, MetadataScalability).u(8, scalabilitySS)
	w.u(2, 1).f(1, 0, 1).u(3, 0)
	w.u(16, 176).u(16, 144).u(16, 352).u(16, 288)
	w.u(8, 1).u(3, 2).f(1, 0).u(3, 1).u(8, 4)
	m, err = ParseMetadata(w.b)
	s := m.Scalability
	if err != nil || s == nil || s.SpatialLayerMaxWidth[1] != 352 || len(s.TemporalGroup) != 1 || s.TemporalGroup[0].RefPicDiff[0] != 4 {
		t.Errorf("%+v %v", s, err)
	}
	if _, err := ParseMetadata([]byte{MetadataHDRMDCV, 1, 2}); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

// Units of layers outside the operating point are dropped (clause 5.3.1).
func TestOperatingPoint(t *testing.T) {
	seq := testSequence()
	w := &writer{}
	w.u(3, 0).f(0, 0).f(0, 0)
	w.u(5, 1)                   // two operating points
	w.u(12, 0x101).u(5, 8).f(0) // the base layer
	w.u(12, 0x103).u(5, 8).f(0) // two temporal layers
	rest := &writer{}           // the rest of testSequence's payload
	body := seq[2:]
	for i := 30; i < len(body)*8; i++ {
		rest.u(1, uint64(body[i/8]>>(7-i%8)&1))
	}
	for i := range rest.n {
		w.u(1, uint64(rest.b[i/8]>>(7-i%8)&1))
	}
	upper := inter(2, 1, 0, 0).obu()
	upper = append([]byte{upper[0] | 4, 1 << 5}, upper[1:]...) // temporal_id 1
	packet := cat(unit(OBUSequenceHeader, w.b), key(0).obu(), upper)
	for op, want := range map[int]int{0: 1, 1: 2, 7: 1} {
		d := &player{t: t, p: Parser{OperatingPoint: op}}
		d.decode(packet)
		if d.count != want {
			t.Errorf("operating point %d: %d frames, want %d", op, d.count, want)
		}
	}
}
