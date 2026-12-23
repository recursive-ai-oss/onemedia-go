package av1

import "testing"

// An entry that a ref_order_hint shows to be lost stays unusable until it is
// refreshed (clause 5.9.2), and keeps the order hint sent for it.
func TestLostReferenceStaysLost(t *testing.T) {
	d := &player{t: t}
	d.decode(cat(delimiter, testSequence(), key(0).obu()))
	// An error resilient frame that refers to entry 0 only, but says that
	// entry 3 should hold a frame of order hint 5.
	tells := testFrame{typ: InterFrame, show: 1, hint: 6, resilient: 1}
	tells.hints[3] = 5
	d.decode(cat(delimiter, tells.obu()))
	if d.pic.MissingRefs != 0 || d.pic.Broken {
		t.Fatalf("%+v", d.pic)
	}
	// An ordinary frame then refers to entry 3 as LAST2.
	d.decode(cat(delimiter, inter(7, 1, 0, 0, 3, 0).obu()))
	h := &d.f.Header
	if h.ValidRefs != 0b11110111 || h.OrderHints[Last2Frame] != 5 {
		t.Errorf("valid %08b, hints %v", h.ValidRefs, h.OrderHints)
	}
	if d.pic.MissingRefs != 1 || !d.pic.Broken || len(d.pic.NonExisting) != 1 {
		t.Fatalf("%+v", d.pic)
	}
	if info := d.tr.Slot(d.pic.NameSlots[1]); !info.NonExisting || info.OrderHint != 5 {
		t.Errorf("stand-in %+v", info)
	}
}
