package h264

import "recursiveai.org/go/onemedia/internal/bits"

// The scaling lists are numbered as in Table 7-2: 0 to 5 are the 4x4 lists
// Intra Y, Cb, Cr and Inter Y, Cb, Cr; 6 to 11 are the 8x8 lists Intra Y,
// Inter Y, Intra Cb, Inter Cb, Intra Cr, Inter Cr. List4x4[i] is list i and
// List8x8[i] is list 6+i.

// ScalingLists is what a parameter set signals about its scaling lists. Its
// entries are in the order the bitstream codes them, the zig-zag scan of
// Table 8-13 (frame scan).
type ScalingLists struct {
	// Present is seq_scaling_list_present_flag or pic_scaling_list_present_flag.
	Present [12]bool
	// UseDefault is UseDefaultScalingMatrix4x4Flag (0 to 5) and
	// UseDefaultScalingMatrix8x8Flag (6 to 11): a present list that asks for
	// the default of Table 7-3 or 7-4. Its entries here are zero.
	UseDefault [12]bool
	List4x4    [6][16]uint8 // ScalingList4x4, zero where not sent
	List8x8    [6][64]uint8 // ScalingList8x8, zero where not sent
}

// ScalingMatrix is the twelve scaling lists in effect for a picture, after the
// fall-back rules of Table 7-2.
type ScalingMatrix struct {
	List4x4 [6][16]uint8
	List8x8 [6][64]uint8
}

func (l *ScalingLists) parse(r *bits.Reader, n int) {
	for i := 0; i < n; i++ {
		if l.Present[i] = r.Flag(); !l.Present[i] {
			continue
		}
		if i < 6 {
			l.UseDefault[i] = parseScalingList(r, l.List4x4[i][:])
		} else {
			l.UseDefault[i] = parseScalingList(r, l.List8x8[i-6][:])
		}
	}
}

// parseScalingList is scaling_list() of clause 7.3.2.1.1.1.
func parseScalingList(r *bits.Reader, list []uint8) (useDefault bool) {
	last, next := int32(8), int32(8)
	for j := range list {
		if next != 0 {
			delta := r.SERange(-128, 127)
			next = (last + delta + 256) % 256
			if j == 0 && next == 0 && r.Err() == nil {
				useDefault = true
			}
		}
		if next != 0 {
			last = next
		}
		if !useDefault {
			list[j] = uint8(last)
		}
	}
	return useDefault
}

// Tables 7-3 and 7-4.
var (
	default4x4 = [2][16]uint8{
		{6, 13, 13, 20, 20, 20, 28, 28, 28, 28, 32, 32, 32, 37, 37, 42},
		{10, 14, 14, 20, 20, 20, 24, 24, 24, 24, 27, 27, 27, 30, 30, 34},
	}
	default8x8 = [2][64]uint8{
		{6, 10, 10, 13, 11, 13, 16, 16, 16, 16, 18, 18, 18, 18, 18, 23,
			23, 23, 23, 23, 23, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27,
			27, 27, 27, 27, 29, 29, 29, 29, 29, 29, 29, 31, 31, 31, 31, 31,
			31, 33, 33, 33, 33, 33, 36, 36, 36, 36, 38, 38, 38, 40, 40, 42},
		{9, 13, 13, 15, 13, 15, 17, 17, 17, 17, 19, 19, 19, 19, 19, 21,
			21, 21, 21, 21, 21, 22, 22, 22, 22, 22, 22, 22, 24, 24, 24, 24,
			24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27, 27,
			27, 28, 28, 28, 28, 28, 30, 30, 30, 30, 32, 32, 32, 33, 33, 35},
	}
)

// apply turns signalled lists into lists in effect. m holds on entry the lists
// that the heads of the four chains fall back to: the defaults for a sequence
// set (fall-back rule A), the sequence's lists for a picture set (rule B).
func (l *ScalingLists) apply(m *ScalingMatrix) {
	for i := range 6 {
		switch {
		case l.Present[i] && l.UseDefault[i]:
			m.List4x4[i] = default4x4[i/3]
		case l.Present[i]:
			m.List4x4[i] = l.List4x4[i]
		case i != 0 && i != 3:
			m.List4x4[i] = m.List4x4[i-1]
		}
	}
	for i := range 6 {
		switch {
		case l.Present[6+i] && l.UseDefault[6+i]:
			m.List8x8[i] = default8x8[i&1]
		case l.Present[6+i]:
			m.List8x8[i] = l.List8x8[i]
		case i >= 2:
			m.List8x8[i] = m.List8x8[i-2]
		}
	}
}

// ScalingMatrix returns the sequence set's scaling lists in effect, after the
// fall-back rules of Table 7-2 (rule A). Entries are in zig-zag scan order, as
// the bitstream codes them; see [ScalingMatrix.Raster] for raster order. With
// no lists signalled every entry is 16.
func (s *SPS) ScalingMatrix() ScalingMatrix {
	var m ScalingMatrix
	if s.SeqScalingMatrixPresent {
		m.defaultHeads()
		s.ScalingLists.apply(&m)
		return m
	}
	for i := range m.List4x4 {
		for j := range m.List4x4[i] {
			m.List4x4[i][j] = 16
		}
	}
	for i := range m.List8x8 {
		for j := range m.List8x8[i] {
			m.List8x8[i][j] = 16
		}
	}
	return m
}

// ScalingMatrix returns the scaling lists in effect for pictures that use p
// with its sequence parameter set s, in the same order as [SPS.ScalingMatrix],
// which it equals when p signals no lists.
func (p *PPS) ScalingMatrix(s *SPS) ScalingMatrix {
	m := s.ScalingMatrix()
	if p.PicScalingMatrixPresent {
		// Table 7-2: without lists in the sequence set, a head that is not
		// sent falls back to the default list (rule A), not to the flat one.
		// With them it keeps the sequence's list (rule B).
		if !s.SeqScalingMatrixPresent {
			m.defaultHeads()
		}
		p.ScalingLists.apply(&m)
	}
	return m
}

// defaultHeads sets the first list of each fall-back chain to its default.
func (m *ScalingMatrix) defaultHeads() {
	m.List4x4[0], m.List4x4[3] = default4x4[0], default4x4[1]
	m.List8x8[0], m.List8x8[1] = default8x8[0], default8x8[1]
}

// zigzag returns the raster index, row times n plus column, of each position of
// the n by n zig-zag scan of Table 8-13.
func zigzag(n int, out []uint8) {
	i := 0
	for d := 0; d <= 2*(n-1); d++ {
		for k := 0; k <= d; k++ {
			// Odd diagonals run down and to the left, even ones up and right.
			x, y := d-k, k
			if d&1 == 0 {
				x, y = k, d-k
			}
			if x < n && y < n {
				out[i] = uint8(y*n + x)
				i++
			}
		}
	}
}

var scan4x4, scan8x8 = func() (a [16]uint8, b [64]uint8) {
	zigzag(4, a[:])
	zigzag(8, b[:])
	return a, b
}()

// Raster returns the lists with each in raster order: entry y*n+x is the weight
// of the coefficient in column x and row y.
func (m *ScalingMatrix) Raster() ScalingMatrix {
	var r ScalingMatrix
	for i := range m.List4x4 {
		for j, at := range scan4x4 {
			r.List4x4[i][at] = m.List4x4[i][j]
		}
	}
	for i := range m.List8x8 {
		for j, at := range scan8x8 {
			r.List8x8[i][at] = m.List8x8[i][j]
		}
	}
	return r
}
