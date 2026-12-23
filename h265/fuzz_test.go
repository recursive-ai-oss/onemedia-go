package h265

import (
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// seedUnits are the parameter sets and slices of the example's stream.
func seedUnits() (sets, slices [][]byte) {
	for _, s := range []string{
		"40010c01ffff01600000030090000003000003001e913024",
		"42010101600000030090000003000003001ea02081059644e4930bc05a020000030002000003003210",
		"4401c172b02240",
	} {
		b, _ := hex.DecodeString(s)
		sets = append(sets, b)
	}
	for _, s := range []string{"2801ac1860bde2e39f27b331", "0201d0115660c1f16a", "0001e024be1832c08680", "0201d019f59830408780"} {
		b, _ := hex.DecodeString(s)
		slices = append(slices, b)
	}
	return sets, slices
}

func annexB(units ...[]byte) []byte {
	var out []byte
	for _, u := range units {
		out = append(append(out, 0, 0, 1), u...)
	}
	return out
}

func FuzzParameterSets(f *testing.F) {
	sets, _ := seedUnits()
	for _, b := range append(sets, testSPS(416, 240), testPPS()) {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = ParseVPS(b)
		s, errS := ParseSPS(b)
		q, errQ := ParsePPS(b)
		if errS == nil {
			var p PPS
			p.ColumnWidths(nil, s)
			p.ScalingMatrices(s)
			s.Crop()
		}
		if errQ == nil {
			_ = q.check(&SPS{PicWidthInLumaSamples: 64, PicHeightInLumaSamples: 64})
		}
	})
}

func FuzzConfig(f *testing.F) {
	rec, _ := hex.DecodeString("0101600000009000000000001ef000fcfdf8f800000f01a1000100034001ff")
	f.Add(rec)
	f.Fuzz(func(t *testing.T, b []byte) {
		if c, err := ParseConfig(b); err == nil {
			var p Parser
			_ = p.AddConfig(c)
		}
	})
}

// FuzzSlice parses a slice segment, and a second after it, against fixed
// parameter sets with every optional part of a header.
func FuzzSlice(f *testing.F) {
	w := &writer{}
	w.flag(false).ue(0).flag(true).u(5, 16).ue(0)
	f.Add(testSlice(), w.unit(NALTrailR))
	sets := [][]byte{testSPS(416, 240), testPPS()}
	f.Fuzz(func(t *testing.T, a, b []byte) {
		p := parserWith(t, sets...)
		var tr Tracker
		var h SliceHeader
		var pic Picture
		var lists RefLists
		var done Done
		for _, u := range [][]byte{a, b} {
			n, err := ParseNAL(u)
			if err != nil || p.ParseSlice(n, &h) != nil {
				continue
			}
			if h.DataOffset > len(u) {
				t.Fatalf("data at %d of %d", h.DataOffset, len(u))
			}
			_, _ = h.EntryPoints(nil, n)
			if err := tr.Begin(&h, &pic); err != nil {
				t.Fatal(err)
			}
			if err := tr.RefLists(&h, &lists); err != nil {
				t.Fatal(err)
			}
			if err := tr.End(&done); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// FuzzStream runs a byte stream through the parser and the tracker.
func FuzzStream(f *testing.F) {
	sets, slices := seedUnits()
	f.Add(annexB(append(sets, slices...)...))
	f.Add(annexB(testSPS(416, 240), testPPS(), []byte{0x4e, 1, 6, 1, 0x33, 0x80}, testSlice(), []byte{0x48, 1}, testSlice()))
	f.Fuzz(func(t *testing.T, b []byte) {
		var p Parser
		var tr Tracker
		var h, prev SliceHeader
		var pic Picture
		var lists RefLists
		var done Done
		var points []int
		open := false
		nals, _ := AppendNALsAnnexB(nil, b)
		for _, n := range nals {
			switch {
			case n.Type == NALEOS:
				tr.EndOfSequence()
			case n.Type == NALPrefixSEI:
				if rp, ok, _ := p.RecoveryPoint(n); ok {
					tr.RecoveryPoint(rp)
				}
				_, _, _ = p.PicTiming(n, p.SPS(0))
			case !n.IsSlice():
				_ = p.Add(n)
			default:
				if p.ParseSlice(n, &h) != nil {
					continue
				}
				points, _ = h.EntryPoints(points[:0], n)
				if open && h.StartsPicture(&prev) {
					if err := tr.End(&done); err != nil {
						t.Fatal(err)
					}
					open = false
				}
				if !open {
					if err := tr.Begin(&h, &pic); err != nil {
						t.Fatal(err)
					}
					open = true
					checkPicture(t, &tr, &pic)
				}
				if err := tr.RefLists(&h, &lists); err != nil {
					t.Fatal(err)
				}
				prev = h
			}
		}
		tr.Flush(nil)
	})
}

// checkPicture holds for every input: slots are in range, and no reference is
// held where the picture is decoded.
func checkPicture(t *testing.T, tr *Tracker, p *Picture) {
	if p.Skip {
		return
	}
	if p.Slot < 0 || p.Slot >= p.NumSlots || p.NumSlots > MaxSlots {
		t.Fatalf("slot %d of %d", p.Slot, p.NumSlots)
	}
	for _, set := range [][]Ref{p.StCurrBefore, p.StCurrAfter, p.LtCurr, p.References} {
		for _, r := range set {
			if r.Slot >= 0 && (r.Slot == p.Slot || r.Slot >= p.NumSlots || !tr.Slot(r.Slot).Occupied) {
				t.Fatalf("reference to slot %d, current %d of %d", r.Slot, p.Slot, p.NumSlots)
			}
		}
	}
}

// FuzzTracker makes headers from bytes, to reach states no short stream does.
func FuzzTracker(f *testing.F) {
	f.Add([]byte{19, 0, 3, 2, 0, 1, 2, 0xff, 1, 1, 0, 3, 2, 8, 4, 0xfc, 0x87})
	f.Fuzz(func(t *testing.T, b []byte) {
		var tr Tracker
		var pic Picture
		var lists RefLists
		var done Done
		next := func() int {
			if len(b) == 0 {
				return 0
			}
			v := int(b[0])
			b = b[1:]
			return v
		}
		for len(b) > 0 {
			sps := &SPS{ChromaFormatIDC: 1, PicWidthInLumaSamples: 64}
			v := next()
			sps.PicWidthInLumaSamples += v & 64
			sps.SubLayerOrdering[0] = SubLayerOrdering{v & 15, v >> 4 & 3, uint32(v >> 7)}
			h := &SliceHeader{SPS: sps, PPS: &PPS{}, NALType: NALType(next() % 22), Type: SliceType(next() % 3)}
			flags := next()
			h.PicOutput, h.NoOutputOfPriorPics, h.TemporalID = flags&1 == 0, flags&2 != 0, uint8(flags>>2&1)
			h.PicOrderCntLsb = uint32(next() % 16)
			if flags&8 != 0 {
				tr.EndOfSequence()
			}
			if flags&16 != 0 {
				tr.RecoveryPoint(RecoveryPoint{RecoveryPocCnt: int32(next() % 8)})
			}
			r := &h.ShortTermRefPicSet
			for range next() % 17 {
				v := next()
				if d := int32(int8(v)) >> 1; d < 0 && r.NumNegativePics < MaxDeltaPocs {
					r.DeltaPocS0[r.NumNegativePics], r.UsedByCurrPicS0[r.NumNegativePics] = d, v&1 != 0
					r.NumNegativePics++
				} else if d > 0 && r.NumPositivePics < MaxDeltaPocs {
					r.DeltaPocS1[r.NumPositivePics], r.UsedByCurrPicS1[r.NumPositivePics] = d, v&1 != 0
					r.NumPositivePics++
				}
			}
			h.NumLongTermPics = next() % (MaxLongTermPics + 1)
			for i := range h.NumLongTermPics {
				v := next()
				h.LongTerm[i] = LongTermPic{PocLsbLt: uint32(v % 16), UsedByCurrPicLt: v&16 != 0,
					DeltaPocMsbPresent: v&32 != 0, DeltaPocMsbCycleTotal: uint32(v >> 6)}
			}
			var extra [4]byte
			binary.BigEndian.PutUint32(extra[:], uint32(next()*0x01010101))
			h.NumRefIdxL0ActiveMinus1, h.NumRefIdxL1ActiveMinus1 = int(extra[0]%15), int(extra[1]>>4)
			h.RefPicListModificationFlagL0 = extra[0]&128 != 0
			h.ListEntryL0[0] = extra[2]
			if err := tr.Begin(h, &pic); err != nil {
				t.Fatal(err)
			}
			checkPicture(t, &tr, &pic)
			if err := tr.RefLists(h, &lists); err != nil {
				t.Fatal(err)
			}
			for _, ref := range append(lists.L0, lists.L1...) {
				if !pic.Skip && (ref.Slot == pic.Slot || ref.Slot >= pic.NumSlots) {
					t.Fatalf("list refers to slot %d", ref.Slot)
				}
			}
			if err := tr.End(&done); err != nil {
				t.Fatal(err)
			}
		}
		tr.Flush(nil)
	})
}
