package h264

import (
	"testing"
)

// writer builds NAL units for tests.
type writer struct {
	b []byte
	n int
}

func (w *writer) u(n int, v uint32) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *writer) ue(v uint32) {
	n := 0
	for (v+1)>>(n+1) != 0 {
		n++
	}
	w.u(n, 0)
	w.u(n+1, v+1)
}

// nal closes the payload with trailing bits and adds the header byte and the
// emulation prevention bytes.
func (w *writer) nal(header byte) []byte {
	w.u(1, 1)
	out := []byte{header}
	zeros := 0
	for _, c := range w.b {
		if zeros >= 2 && c <= 3 {
			out, zeros = append(out, 3), 0
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

// tinyStream is a 16x16 Main profile stream of an IDR picture and two P
// pictures, in the format of Annex B.
func tinyStream() []byte {
	var sps writer
	sps.u(8, 77)
	sps.u(8, 0)
	sps.u(8, 30)
	for _, v := range []uint32{0, 0, 0, 0, 2} { // id, frame_num bits, type 0, lsb bits, references
		sps.ue(v)
	}
	sps.u(1, 0) // gaps
	sps.ue(0)
	sps.ue(0)
	sps.u(4, 0b1100) // frames only, 8x8 inference, no cropping, no VUI
	var pps writer
	pps.ue(0)
	pps.ue(0)
	pps.u(2, 0)
	for range 3 {
		pps.ue(0)
	}
	pps.u(3, 0)
	for range 3 {
		pps.ue(0)
	}
	pps.u(3, 0)
	out := []byte{}
	add := func(n []byte) { out = append(append(out, 0, 0, 1), n...) }
	add(sps.nal(0x67))
	add(pps.nal(0x68))
	for i := range uint32(3) {
		var s writer
		s.ue(0) // first_mb_in_slice
		if i == 0 {
			s.ue(7)
		} else {
			s.ue(5)
		}
		s.ue(0)
		s.u(4, i) // frame_num
		if i == 0 {
			s.ue(0) // idr_pic_id
		}
		s.u(4, 2*i) // pic_order_cnt_lsb
		if i != 0 {
			s.u(2, 0) // no override, no modification
		}
		if i == 0 {
			s.u(2, 0)
		} else {
			s.u(1, 0)
		}
		s.ue(0) // slice_qp_delta
		header := byte(0x41)
		if i == 0 {
			header = 0x65
		}
		add(s.nal(header))
	}
	return out
}

// fieldStream is tinyStream's picture coded as fields: an IDR field pair, a
// pair of P fields of which the second reorders its list and unmarks a field,
// and a pair of non-reference B fields.
func fieldStream() []byte {
	var sps writer
	sps.u(8, 77)
	sps.u(8, 0)
	sps.u(8, 30)
	for _, v := range []uint32{0, 0, 0, 0, 3} { // id, frame_num bits, type 0, lsb bits, references
		sps.ue(v)
	}
	sps.u(1, 0) // gaps
	sps.ue(0)
	sps.ue(0)
	sps.u(5, 0b00100) // fields, no MBAFF, 8x8 inference, no cropping, no VUI
	var pps writer
	pps.ue(0)
	pps.ue(0)
	pps.u(2, 0)
	for range 3 {
		pps.ue(0)
	}
	pps.u(3, 0)
	for range 3 {
		pps.ue(0)
	}
	pps.u(3, 0)
	out := []byte{}
	add := func(n []byte) { out = append(append(out, 0, 0, 1), n...) }
	add(sps.nal(0x67))
	add(pps.nal(0x68))
	const p, b, i = 0, 1, 2
	for k, q := range []struct{ kind, frameNum, lsb uint32 }{
		{i, 0, 0}, {p, 0, 1}, {p, 1, 8}, {p, 1, 9}, {b, 2, 4}, {b, 2, 5},
	} {
		idr, reference := k == 0, q.kind != b
		var s writer
		s.ue(0) // first_mb_in_slice
		s.ue(q.kind)
		s.ue(0)
		s.u(4, q.frameNum)
		s.u(1, 1)           // field_pic_flag
		s.u(1, uint32(k%2)) // bottom_field_flag
		if idr {
			s.ue(0) // idr_pic_id
		}
		s.u(4, q.lsb)
		if q.kind == b {
			s.u(1, 1) // direct_spatial_mv_pred_flag
		}
		if q.kind != i {
			s.u(1, 1) // num_ref_idx_active_override_flag
			s.ue(3)
			if q.kind == b {
				s.ue(3)
			}
			if k == 3 {
				s.u(1, 1) // ref_pic_list_modification_flag_l0
				s.ue(0)
				s.ue(1) // two back: the other parity of the frame before
				s.ue(3)
			} else {
				s.u(1, 0)
			}
			if q.kind == b {
				s.u(1, 0)
			}
		}
		switch {
		case idr:
			s.u(2, 0)
		case k == 3:
			s.u(1, 1) // adaptive_ref_pic_marking_mode_flag
			s.ue(1)
			s.ue(1) // difference_of_pic_nums_minus1
			s.ue(0)
		case reference:
			s.u(1, 0)
		}
		s.ue(0) // slice_qp_delta
		header := byte(0x01)
		switch {
		case idr:
			header = 0x65
		case reference:
			header = 0x41
		}
		add(s.nal(header))
	}
	return out
}

type player struct {
	parser   Parser
	tracker  Tracker
	h, prev  SliceHeader
	pic      Picture
	done     Done
	lists    RefLists
	nals     []NAL
	output   []Output
	open     bool
	pictures int
}

func (p *player) end() {
	if p.open {
		_ = p.tracker.End(&p.done)
		p.output = append(p.output, p.done.Output...)
		p.open = false
	}
}

// play runs a byte stream through the parser and the tracker, stepping over
// whatever they refuse.
func (p *player) play(t testing.TB, data []byte) {
	p.nals, _ = AppendNALsAnnexB(p.nals[:0], data)
	for _, n := range p.nals {
		if n.Type == NALSPS || n.Type == NALPPS {
			_ = p.parser.Add(n)
		}
		if n.Type == NALSEI {
			if rp, ok, _ := p.parser.RecoveryPoint(n); ok {
				p.tracker.RecoveryPoint(rp)
			}
		}
		if !n.Type.IsSlice() || p.parser.ParseSlice(n, &p.h) != nil {
			continue
		}
		if p.open && p.h.StartsPicture(&p.prev) {
			p.end()
		}
		if !p.open {
			if err := p.tracker.Begin(&p.h, &p.pic); err != nil {
				t.Fatalf("Begin: %v", err)
			}
			if p.pic.Slot < 0 || p.pic.Slot >= MaxSlots {
				t.Fatalf("slot %d", p.pic.Slot)
			}
			p.output = append(p.output, p.pic.Output...)
			p.open = true
			p.pictures++
		}
		if err := p.tracker.RefLists(&p.h, &p.lists); err != nil {
			t.Fatalf("RefLists: %v", err)
		}
		p.prev = p.h
	}
	p.end()
}

func TestPlayTinyStream(t *testing.T) {
	var p player
	p.play(t, tinyStream())
	p.output = p.tracker.Flush(p.output)
	if p.pictures != 3 || len(p.output) != 3 {
		t.Fatalf("%d pictures, %d output", p.pictures, len(p.output))
	}
	for i, o := range p.output {
		if o.TopOrderCnt != int32(2*i) || o.Broken {
			t.Errorf("output %d: %+v", i, o)
		}
	}
	// The third picture predicts from the second.
	if len(p.lists.L0) != 1 || p.lists.L0[0].FrameNum != 1 || p.lists.Missing {
		t.Errorf("list 0: %+v", p.lists.L0)
	}
}

func TestPlayFieldStream(t *testing.T) {
	var p player
	p.play(t, fieldStream())
	p.output = p.tracker.Flush(p.output)
	if p.pictures != 6 || len(p.output) != 3 {
		t.Fatalf("%d pictures, %d output", p.pictures, len(p.output))
	}
	for i, want := range []int32{0, 4, 8} {
		if o := p.output[i]; o.TopOrderCnt != want || o.Fields != BothFields || o.Broken {
			t.Errorf("output %d: %+v", i, o)
		}
	}
	// Three fields are left for a list of four.
	if l := p.lists.L0; len(l) != 4 || l[2].Slot < 0 || l[3].Slot != -1 {
		t.Errorf("list 0: %+v", l)
	}
}

func TestNoAllocationsOnceWarm(t *testing.T) {
	for _, data := range [][]byte{tinyStream(), fieldStream()} {
		var p player
		p.play(t, data)
		p.play(t, data)
		if n := testing.AllocsPerRun(50, func() {
			p.output = p.output[:0]
			p.play(t, data)
		}); n != 0 {
			t.Errorf("%v allocations per pass", n)
		}
	}
}

// FuzzStream covers the splitters, every header parser and the tracker.
func FuzzStream(f *testing.F) {
	f.Add(tinyStream())
	f.Add(fieldStream())
	f.Fuzz(func(t *testing.T, data []byte) {
		var p player
		p.play(t, data)
		_ = p.tracker.Flush(nil)
		nals, _ := AppendNALs(nil, data, 2)
		AppendAnnexB(nil, nil, nals)
		if c, err := ParseConfig(data); err == nil {
			_ = p.parser.AddConfig(c)
		}
	})
}

// A set that stops inside vui_parameters() keeps the elements read in full and
// the inferred values of the rest.
func TestSPSCutInsideVUI(t *testing.T) {
	var w writer
	w.u(8, 77)
	w.u(8, 0)
	w.u(8, 30)
	for _, v := range []uint32{0, 0, 2, 1} { // id, frame_num bits, type 2, references
		w.ue(v)
	}
	w.u(1, 0)
	w.ue(0)
	w.ue(0)
	w.u(4, 0b1101)  // frames only, 8x8 inference, no cropping, VUI
	w.u(1, 1)       // aspect_ratio_info_present_flag
	w.u(8, 1)       // square
	w.u(3, 0)       // no overscan, signal type or chroma location
	w.u(1, 1)       // timing_info_present_flag
	w.u(16, 0x1234) // half of num_units_in_tick, then nothing
	s, err := ParseSPS(w.nal(0x67))
	if err != nil {
		t.Fatal(err)
	}
	v := s.VUI
	if !s.VUIParametersPresent || v.AspectRatioIDC != 1 || v.TimingInfoPresent || v.NumUnitsInTick != 0 ||
		v.BitstreamRestriction || v.ColourPrimaries != 2 {
		t.Errorf("VUI: %+v", v)
	}
}
