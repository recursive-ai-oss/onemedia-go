package vp9_test

import (
	"testing"

	"recursiveai.org/go/onemedia/vp9"
)

// seedPackets reach every part of the parser and the tracker.
func seedPackets() [][]byte {
	k := keyFrame(1024, 64)
	k.tiles = [2]int{2, 1}
	k.refDeltas = map[int]int{0: 3}
	k.segments = func(w *bitWriter) {
		w.put(1, 1)
		for range 7 {
			w.put(1, 1)
			w.put(8, 128)
		}
		w.put(1, 1)
		for range 3 {
			w.put(1, 0)
		}
		w.put(2, 3)
		for range 32 {
			w.put(1, 0)
		}
	}
	hidden := interFrame(0b110)
	hidden.hidden = true
	intra := testFrame{profile: 2, hidden: true, intraOnly: true, width: 32, height: 32, refresh: 0x81, reset: 3}
	lost := interFrame(8, 5, 6, 7)
	return [][]byte{
		k.bytes(),
		superframe(hidden.bytes(), interFrame(1, 1, 2).bytes()),
		showExisting(2),
		intra.bytes(),
		lost.bytes(),
		keyFrame(8, 8).bytes(),
	}
}

// run feeds a packet through a parser and tracker, ignoring errors, and checks
// what they report.
func run(t *testing.T, p *vp9.Parser, tr *vp9.Tracker, f *vp9.Frame, pic *vp9.Picture, done *vp9.Done, packet []byte) {
	frames, err := vp9.AppendFrames(nil, packet)
	if err != nil && len(frames) != 0 || len(frames) > vp9.MaxFramesPerPacket {
		t.Fatal(len(frames), err)
	}
	for _, c := range frames {
		if p.Parse(c, f) != nil {
			continue
		}
		h := &f.Header
		for _, tile := range f.Tiles {
			if tile.Offset < c.Offset || tile.Size <= 0 || tile.Offset+tile.Size > c.Offset+len(c.Data) {
				t.Fatalf("tile %+v of %d bytes", tile, len(c.Data))
			}
		}
		for i := range vp9.MaxSegments {
			h.Quantizers(i)
			h.FilterLevels(i)
		}
		if err := tr.Begin(f, pic); err != nil {
			t.Fatal(err)
		}
		if pic.Slot < -1 || pic.Slot >= vp9.MaxSlots || (pic.Slot < 0) != h.ShowExistingFrame || pic.Skip != h.ShowExistingFrame {
			t.Fatalf("slot %d", pic.Slot)
		}
		if !h.ShowExistingFrame {
			for _, s := range pic.NameSlots {
				if !h.IsIntra() && (s < 0 || s == pic.Slot) {
					t.Fatalf("reference slot %d, current %d", s, pic.Slot)
				}
			}
			for _, s := range pic.RefSlots {
				if s == pic.Slot {
					t.Fatalf("current slot %d is referenced", s)
				}
			}
		}
		if err := tr.End(done); err != nil {
			t.Fatal(err)
		}
	}
}

// FuzzParser reads one packet from a fresh state and after a key frame.
func FuzzParser(f *testing.F) {
	for _, b := range seedPackets() {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, packet []byte) {
		for _, first := range [][]byte{nil, keyFrame(64, 64).bytes()} {
			var p vp9.Parser
			var tr vp9.Tracker
			var frame vp9.Frame
			var pic vp9.Picture
			var done vp9.Done
			if first != nil {
				run(t, &p, &tr, &frame, &pic, &done, first)
			}
			run(t, &p, &tr, &frame, &pic, &done, packet)
		}
	})
}

// FuzzTracker runs a stream of packets, each preceded by its length.
func FuzzTracker(f *testing.F) {
	var all []byte
	for _, b := range seedPackets() {
		all = append(append(all, byte(len(b)>>8), byte(len(b))), b...)
	}
	f.Add(all)
	f.Fuzz(func(t *testing.T, data []byte) {
		var p vp9.Parser
		var tr vp9.Tracker
		var frame vp9.Frame
		var pic vp9.Picture
		var done vp9.Done
		for len(data) >= 2 {
			n := min(int(data[0])<<8|int(data[1]), len(data)-2)
			run(t, &p, &tr, &frame, &pic, &done, data[2:2+n])
			data = data[2+n:]
		}
	})
}

func FuzzParseConfig(f *testing.F) {
	f.Add([]byte{0, 31, 0x82, 1, 1, 1, 0, 0})
	f.Add([]byte{2, 10, 0xa2, 9, 16, 9, 0, 1, 7})
	f.Fuzz(func(t *testing.T, rec []byte) {
		c, err := vp9.ParseConfig(rec)
		if err != nil {
			return
		}
		var p vp9.Parser
		p.AddConfig(c)
		var frame vp9.Frame
		_ = p.Parse(vp9.CodedFrame{Data: seedPackets()[4]}, &frame)
	})
}
