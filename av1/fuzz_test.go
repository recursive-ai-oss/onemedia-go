package av1

import (
	"testing"

	"recursiveai.org/go/onemedia/internal/bits"
)

func newReader(b []byte) bits.Reader { return bits.NewReader(b) }

// seedPackets are temporal units that reach every part of the tracker.
func seedPackets() [][]byte {
	hidden := testFrame{typ: KeyFrame, primary: PrimaryRefNone, hint: 9, refresh: 0b10}
	lost := testFrame{typ: InterFrame, show: 1, hint: 9, resilient: 1, idx: [7]int{0, 3, 3, 3, 3, 3, 3}}
	lost.hints[3] = 8
	following := inter(12, 0, 0x5A, 1, 2, 3)
	following.primary = 0
	return [][]byte{
		cat(delimiter, testSequence(), key(0).obu()),
		cat(delimiter, inter(4, 0, 0b110, 0).obu(), inter(2, 1, 0, 0, 1).obu()),
		cat(delimiter, showExisting(2), hidden.obu()),
		cat(delimiter, showExisting(1), lost.obu(), following.obu()),
		cat(testSequence(), inter(3, 1, 1, 0, 1).obu()),
	}
}

// run feeds data through a parser and tracker, ignoring errors, and checks
// what they report.
func run(t *testing.T, p *Parser, tr *Tracker, data []byte) {
	var f Frame
	var pic Picture
	var done Done
	obus, _ := AppendOBUs(nil, data)
	for _, o := range obus {
		if o.Type == OBUMetadata {
			_, _ = ParseMetadata(o.Data)
		}
		complete, err := p.Parse(o, &f)
		if !complete || err != nil {
			continue
		}
		for _, tile := range f.Tiles {
			if tile.Offset < 0 || tile.Size <= 0 || tile.Offset+tile.Size > len(data) {
				t.Fatalf("tile %+v of %d bytes", tile, len(data))
			}
		}
		for i := range AltrefFrame + 1 {
			f.Header.ShearValid(i)
		}
		f.Header.CodedLossless()
		if err := tr.Begin(&f, &pic); err != nil {
			t.Fatal(err)
		}
		if pic.Slot < -1 || pic.Slot >= MaxSlots || pic.Slot < 0 && !f.Header.ShowExistingFrame {
			t.Fatalf("slot %d", pic.Slot)
		}
		for _, s := range pic.NameSlots {
			if !f.Header.IsIntra() && !f.Header.ShowExistingFrame && (s < 0 || s == pic.Slot) {
				t.Fatalf("reference slot %d, current %d", s, pic.Slot)
			}
		}
		for _, s := range pic.RefSlots {
			if s >= 0 && s == pic.Slot && !f.Header.ShowExistingFrame {
				t.Fatalf("current slot %d is referenced", s)
			}
		}
		if err := tr.End(&done); err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzStream(f *testing.F) {
	s := seedPackets()
	for _, b := range s {
		f.Add(s[0], b)
	}
	f.Add(cat(s...), s[4])
	f.Fuzz(func(t *testing.T, a, b []byte) {
		var p Parser
		var tr Tracker
		run(t, &p, &tr, a)
		run(t, &p, &tr, b)
	})
}

// FuzzFrame reads a frame OBU, and a second after it, against a fixed sequence
// header and filled reference entries.
func FuzzFrame(f *testing.F) {
	s := seedPackets()
	for _, b := range s[1:] {
		obus, _ := AppendOBUs(nil, b)
		for _, o := range obus {
			if o.Type == OBUFrame {
				f.Add(o.Data, o.Data)
			}
		}
	}
	f.Fuzz(func(t *testing.T, a, b []byte) {
		var p Parser
		var tr Tracker
		run(t, &p, &tr, s[0])
		run(t, &p, &tr, cat(unit(OBUFrame, a), unit(OBUFrame, b)))
		run(t, &p, &tr, cat(unit(OBUFrameHeader, a), unit(OBUTileGroup, b)))
	})
}

func FuzzSequenceHeader(f *testing.F) {
	f.Add(testSequence()[2:], key(0).header().b)
	f.Add([]byte{0x18, 0x22, 0x26, 0xBF, 0x80}, []byte{0x10, 0, 0, 0}) // reduced still picture
	f.Fuzz(func(t *testing.T, seq, frame []byte) {
		if s, err := ParseSequenceHeader(seq); err == nil {
			s.Supported()
			var p Parser
			var tr Tracker
			run(t, &p, &tr, cat(unit(OBUSequenceHeader, seq), unit(OBUFrame, frame)))
		}
	})
}

func FuzzMetadata(f *testing.F) {
	f.Add([]byte{MetadataHDRCLL, 1, 2, 3, 4, 0x80})
	f.Add([]byte{MetadataHDRMDCV, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 0x80})
	f.Add([]byte{MetadataScalability, 14, 0xF8, 0, 1, 0, 1, 0, 1, 0, 1, 2, 3, 4, 5, 6, 0x80})
	f.Add([]byte{MetadataITUTT35, 0xFF, 1, 2, 0x80})
	f.Add([]byte{MetadataTimecode, 0x0F, 0xFF, 0xFF, 0xFF, 0x80})
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = ParseMetadata(b) })
}

func FuzzConfig(f *testing.F) {
	f.Add(append([]byte{0x81, 0x08, 0x0C, 0}, testSequence()...))
	f.Fuzz(func(t *testing.T, b []byte) {
		if c, err := ParseConfig(b); err == nil {
			var p Parser
			_ = p.AddConfig(c)
		}
	})
}
