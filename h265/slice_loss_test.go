package h265

import (
	"errors"
	"testing"
)

// lossStream is a parser for a 64x64 picture of 4x4 coding tree blocks with
// dependent slice segments, in two tile columns when tiles is set, and a
// function building one of its segments.
func lossStream(t *testing.T, tiles bool) (*Parser, func(address int, dependent bool) NAL) {
	sps, err := ParseSPS(rangeSPS(0, nil))
	if err != nil {
		t.Fatal(err)
	}
	p := &Parser{}
	p.sps[0] = sps
	pps := &PPS{DependentSliceSegmentsEnabled: true, TilesEnabled: tiles, UniformSpacing: true}
	if tiles {
		pps.NumTileColumnsMinus1 = 1
	}
	p.pps[0] = pps
	return p, func(address int, dependent bool) NAL {
		w := &writer{}
		w.flag(address == 0, false).ue(0) // an IDR picture
		if address != 0 {
			w.flag(dependent).u(4, uint64(address))
		}
		if !dependent {
			w.ue(2).se(0) // I slice
		}
		if tiles {
			w.ue(0) // num_entry_point_offsets
		}
		return mustNAL(t, w.unit(NALIDRWRADL))
	}
}

func TestDependentSegmentLoss(t *testing.T) {
	const (
		ok      = iota
		missing // ErrMissingSlice
		bad     // damaged
	)
	type step struct {
		address   int
		dependent bool
		want      int
		packet    bool // StartPacket first
		cut       int  // bytes kept of a damaged unit
	}
	for _, c := range []struct {
		name  string
		tiles bool
		steps []step
	}{
		{"whole", false, []step{{0, false, ok, true, 0}, {4, true, ok, false, 0}, {8, false, ok, false, 0}, {12, true, ok, false, 0}}},
		{"first slice lost, lower address", false, []step{{0, false, ok, false, 0}, {8, true, ok, false, 0}, {4, true, missing, false, 0}}},
		{"first slice lost, same address", false, []step{{0, false, ok, false, 0}, {8, true, ok, false, 0}, {8, true, missing, false, 0}}},
		{"first slice lost, higher address", false, []step{{0, false, ok, true, 0}, {4, true, ok, false, 0}, {8, true, missing, true, 0}}},
		{"never told of packets", false, []step{{0, false, ok, false, 0}, {4, true, ok, false, 0}, {8, true, ok, false, 0}}},
		{"damaged header", false, []step{{0, false, ok, true, 0}, {4, false, bad, false, 3}, {8, true, missing, false, 0}}},
		{"header of two bytes", false, []step{{0, false, ok, true, 0}, {4, false, bad, false, 2}, {8, true, missing, false, 0}}},
		{"damaged dependent header", false, []step{{0, false, ok, true, 0}, {4, true, bad, false, 2}, {8, true, missing, false, 0}}},
		// Tile scan order: raster 8 is in the first column, raster 2 begins
		// the second.
		{"tiles", true, []step{{0, false, ok, true, 0}, {8, true, ok, false, 0}, {2, true, ok, false, 0}, {12, true, missing, false, 0}}},
	} {
		p, unit := lossStream(t, c.tiles)
		var h SliceHeader
		for i, s := range c.steps {
			if s.packet {
				p.StartPacket()
			}
			n := unit(s.address, s.dependent)
			if s.cut != 0 {
				n.Data = n.Data[:s.cut]
			}
			err := p.ParseSlice(n, &h)
			got := ok
			switch {
			case errors.Is(err, ErrMissingSlice):
				got = missing
			case err != nil:
				got = bad
			}
			if got != s.want || err != nil && !errors.Is(err, ErrFormat) {
				t.Errorf("%s: segment %d: %v", c.name, i, err)
			}
		}
	}
}

func TestTileScanAddress(t *testing.T) {
	sps, err := ParseSPS(testSPS(416, 240))
	if err != nil {
		t.Fatal(err)
	}
	w, h := sps.PicWidthInCtbsY(), sps.PicHeightInCtbsY()
	for _, p := range []*PPS{
		{TilesEnabled: true, UniformSpacing: true, NumTileColumnsMinus1: 2, NumTileRowsMinus1: 1},
		{TilesEnabled: true, NumTileColumnsMinus1: 2, NumTileRowsMinus1: 2,
			ColumnWidthMinus1: []uint32{0, 3}, RowHeightMinus1: []uint32{1, 0}},
	} {
		// Decoding order visits the tiles row by row, and in each its blocks.
		next, top := 0, 0
		for _, rows := range p.RowHeights(nil, sps) {
			left := 0
			for _, columns := range p.ColumnWidths(nil, sps) {
				for y := top; y < top+rows; y++ {
					for x := left; x < left+columns; x++ {
						if got := p.tileScanAddress(sps, y*w+x); got != next {
							t.Fatalf("block %d,%d: %d, want %d", x, y, got, next)
						}
						next++
					}
				}
				left += columns
			}
			top += rows
		}
		if next != w*h {
			t.Fatalf("%d blocks of %d", next, w*h)
		}
	}
}
