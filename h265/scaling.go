package h265

import "recursiveai.org/go/onemedia/internal/bits"

// ScalingLists is scaling_list_data() (clause 7.3.4) with prediction
// resolved. The first index is sizeId (4x4, 8x8, 16x16, 32x32) and the second
// matrixId (intra Y, Cb, Cr, then inter); for 32x32 only matrices 0 and 3 are
// coded.
type ScalingLists struct {
	PredModeFlag      [4][6]bool  // scaling_list_pred_mode_flag
	PredMatrixIDDelta [4][6]uint8 // scaling_list_pred_matrix_id_delta
	DCCoefMinus8      [2][6]int16 // scaling_list_dc_coef_minus8, inferred values filled in
	// List is ScalingList in coded order, the up-right diagonal scan; 4x4
	// lists use its first 16 entries.
	List [4][6][64]uint8
}

// ScalingMatrix is the scaling lists in effect for a picture, in the
// layout decoding interfaces take.
type ScalingMatrix struct {
	List4x4   [6][16]uint8
	List8x8   [6][64]uint8
	List16x16 [6][64]uint8
	List32x32 [2][64]uint8 // matrixId 0 and 3
	DC16x16   [6]uint8     // the DC values of the 16x16 matrices
	DC32x32   [2]uint8     // the DC values of the 32x32 matrices
}

// Tables 7-5 and 7-6: the default lists of 8x8 and larger, in coded order.
var (
	defaultIntra = [64]uint8{
		16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 16, 17, 16, 17, 18,
		17, 18, 18, 17, 18, 21, 19, 20, 21, 20, 19, 21, 24, 22, 22, 24,
		24, 22, 22, 24, 25, 25, 27, 30, 27, 25, 25, 29, 31, 35, 35, 31,
		29, 36, 41, 44, 41, 36, 47, 54, 54, 47, 65, 70, 65, 88, 88, 115,
	}
	defaultInter = [64]uint8{
		16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 17, 17, 17, 17, 18,
		18, 18, 18, 18, 18, 20, 20, 20, 20, 20, 20, 20, 24, 24, 24, 24,
		24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 28, 28, 28, 28, 28,
		28, 33, 33, 33, 33, 33, 41, 41, 41, 41, 54, 54, 54, 71, 71, 91,
	}
)

func defaultList(sizeID, matrixID int) (l [64]uint8) {
	switch {
	case sizeID == 0:
		for i := range 16 {
			l[i] = 16
		}
		return l
	case matrixID < 3:
		return defaultIntra
	}
	return defaultInter
}

// defaults sets the lists of Tables 7-5 and 7-6.
func (s *ScalingLists) defaults() {
	*s = ScalingLists{}
	for size := range 4 {
		for m := range 6 {
			s.List[size][m] = defaultList(size, m)
		}
	}
	for i := range s.DCCoefMinus8 {
		for m := range 6 {
			s.DCCoefMinus8[i][m] = 8
		}
	}
}

func (s *ScalingLists) parse(r *bits.Reader) {
	s.defaults()
	for size := 0; size < 4; size++ {
		step := 1
		if size == 3 {
			step = 3
		}
		for m := 0; m < 6; m += step {
			s.PredModeFlag[size][m] = r.Flag()
			if !s.PredModeFlag[size][m] {
				delta := int(r.UEMax(uint32(m / step)))
				s.PredMatrixIDDelta[size][m] = uint8(delta)
				if delta != 0 { // otherwise the default, set above
					ref := m - delta*step
					s.List[size][m] = s.List[size][ref]
					if size > 1 {
						s.DCCoefMinus8[size-2][m] = s.DCCoefMinus8[size-2][ref]
					}
				}
				continue
			}
			next := int32(8)
			if size > 1 {
				dc := r.SERange(-7, 247)
				s.DCCoefMinus8[size-2][m] = int16(dc)
				next = dc + 8
			}
			for i := range min(64, 1<<(4+size<<1)) {
				next = (next + r.SERange(-128, 127) + 256) % 256
				if next == 0 {
					r.Fail(formatError("scaling list value of 0"))
				}
				s.List[size][m][i] = uint8(next)
			}
		}
	}
}

func flatMatrix() (m ScalingMatrix) {
	for i := range 6 {
		for j := range m.List4x4[i] {
			m.List4x4[i][j] = 16
		}
		for j := range m.List8x8[i] {
			m.List8x8[i][j], m.List16x16[i][j] = 16, 16
		}
		m.DC16x16[i] = 16
	}
	for i := range 2 {
		for j := range m.List32x32[i] {
			m.List32x32[i][j] = 16
		}
		m.DC32x32[i] = 16
	}
	return m
}

func (s *ScalingLists) matrix() ScalingMatrix {
	var out ScalingMatrix
	for m := range 6 {
		copy(out.List4x4[m][:], s.List[0][m][:16])
		out.List8x8[m] = s.List[1][m]
		out.List16x16[m] = s.List[2][m]
		out.DC16x16[m] = uint8(s.DCCoefMinus8[0][m] + 8)
	}
	for i := range 2 {
		out.List32x32[i] = s.List[3][3*i]
		out.DC32x32[i] = uint8(s.DCCoefMinus8[1][3*i] + 8)
	}
	return out
}

// diag4 and diag8 give the raster position of each step of the up-right
// diagonal scan (clause 6.5.3).
var diag4, diag8 = diagonal(4), diagonal(8)

func diagonal(n int) []int {
	out := make([]int, 0, n*n)
	for d := 0; d < 2*n-1; d++ {
		for x, y := 0, d; y >= 0; x, y = x+1, y-1 {
			if x < n && y < n {
				out = append(out, y*n+x)
			}
		}
	}
	return out
}

// Raster returns the lists with each list in raster order, row by row,
// instead of the coded order.
func (m *ScalingMatrix) Raster() ScalingMatrix {
	out := *m
	for id := range 6 {
		for i, p := range diag4 {
			out.List4x4[id][p] = m.List4x4[id][i]
		}
		for i, p := range diag8 {
			out.List8x8[id][p] = m.List8x8[id][i]
			out.List16x16[id][p] = m.List16x16[id][i]
		}
	}
	for id := range 2 {
		for i, p := range diag8 {
			out.List32x32[id][p] = m.List32x32[id][i]
		}
	}
	return out
}
