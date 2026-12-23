package h265

import "recursiveai.org/go/onemedia/internal/bits"

// MaxDeltaPocs is the largest number of pictures a short-term reference
// picture set holds here: the largest decoded picture buffer.
const MaxDeltaPocs = maxDpbSize

// ShortTermRefPicSet is st_ref_pic_set() (clause 7.3.7) with the variables
// clause 7.4.8 derives from it.
type ShortTermRefPicSet struct {
	InterRefPicSetPrediction bool   // inter_ref_pic_set_prediction_flag
	DeltaIdxMinus1           int    // delta_idx_minus1
	DeltaRpsSign             bool   // delta_rps_sign
	AbsDeltaRpsMinus1        uint32 // abs_delta_rps_minus1
	// UsedByCurrPicFlag and UseDeltaFlag are used_by_curr_pic_flag and
	// use_delta_flag, by picture of the source set, with prediction.
	UsedByCurrPicFlag [MaxDeltaPocs + 1]bool
	UseDeltaFlag      [MaxDeltaPocs + 1]bool
	// RefNumDeltaPocs is NumDeltaPocs of the source set, with prediction.
	RefNumDeltaPocs int

	// The set itself, whether coded directly or predicted. S0 are the
	// pictures before the current one in output order, nearest first, and S1
	// those after it.
	NumNegativePics int // NumNegativePics
	NumPositivePics int // NumPositivePics
	DeltaPocS0      [MaxDeltaPocs]int32
	DeltaPocS1      [MaxDeltaPocs]int32
	UsedByCurrPicS0 [MaxDeltaPocs]bool
	UsedByCurrPicS1 [MaxDeltaPocs]bool
}

// NumDeltaPocs is the number of pictures in the set (clause 7.4.8).
func (s *ShortTermRefPicSet) NumDeltaPocs() int { return s.NumNegativePics + s.NumPositivePics }

// DeltaPocS0Minus1 is delta_poc_s0_minus1[i] as a set coded without
// prediction would give entry i, below NumNegativePics. used_by_curr_pic_s0_flag
// is UsedByCurrPicS0.
func (s *ShortTermRefPicSet) DeltaPocS0Minus1(i int) uint32 {
	var prev int32
	if i > 0 {
		prev = s.DeltaPocS0[i-1]
	}
	return uint32(prev - s.DeltaPocS0[i] - 1)
}

// DeltaPocS1Minus1 is delta_poc_s1_minus1[i], likewise, below NumPositivePics.
func (s *ShortTermRefPicSet) DeltaPocS1Minus1(i int) uint32 {
	var prev int32
	if i > 0 {
		prev = s.DeltaPocS1[i-1]
	}
	return uint32(s.DeltaPocS1[i] - prev - 1)
}

func (s *ShortTermRefPicSet) numUsed() int {
	n := 0
	for _, u := range s.UsedByCurrPicS0[:s.NumNegativePics] {
		if u {
			n++
		}
	}
	for _, u := range s.UsedByCurrPicS1[:s.NumPositivePics] {
		if u {
			n++
		}
	}
	return n
}

// maxDeltaPoc bounds the picture order count differences a set may reach
// through prediction, far above what clause 8.3.1 allows.
const maxDeltaPoc = 1 << 24

// parse reads st_ref_pic_set(idx). sets are those before it: all of the
// sequence parameter set's when idx is num_short_term_ref_pic_sets, in a
// slice header.
func (s *ShortTermRefPicSet) parse(r *bits.Reader, sets []ShortTermRefPicSet, idx, num int) {
	*s = ShortTermRefPicSet{}
	if idx != 0 {
		s.InterRefPicSetPrediction = r.Flag()
	}
	if !s.InterRefPicSetPrediction {
		neg := int(r.UEMax(MaxDeltaPocs))
		pos := int(r.UEMax(MaxDeltaPocs))
		if neg+pos > MaxDeltaPocs {
			r.Fail(formatError("%d pictures in a reference picture set", neg+pos))
			return
		}
		var poc int32
		for i := range neg {
			poc -= int32(r.UEMax(1<<15-1)) + 1
			s.DeltaPocS0[i], s.UsedByCurrPicS0[i] = poc, r.Flag()
		}
		poc = 0
		for i := range pos {
			poc += int32(r.UEMax(1<<15-1)) + 1
			s.DeltaPocS1[i], s.UsedByCurrPicS1[i] = poc, r.Flag()
		}
		s.NumNegativePics, s.NumPositivePics = neg, pos
		return
	}
	if idx == num {
		s.DeltaIdxMinus1 = int(r.UEMax(uint32(max(idx-1, 0))))
	}
	s.DeltaRpsSign = r.Flag()
	s.AbsDeltaRpsMinus1 = r.UEMax(1<<15 - 1)
	if r.Err() != nil {
		return
	}
	ref := idx - (s.DeltaIdxMinus1 + 1)
	if ref < 0 || ref >= len(sets) {
		r.Fail(formatError("reference picture set %d predicted from %d", idx, ref))
		return
	}
	src := &sets[ref]
	n := src.NumDeltaPocs()
	s.RefNumDeltaPocs = n
	for j := 0; j <= n; j++ {
		s.UsedByCurrPicFlag[j] = r.Flag()
		s.UseDeltaFlag[j] = true
		if !s.UsedByCurrPicFlag[j] {
			s.UseDeltaFlag[j] = r.Flag()
		}
	}
	s.predict(r, src)
}

// predict is equations 7-61 and 7-62.
func (s *ShortTermRefPicSet) predict(r *bits.Reader, src *ShortTermRefPicSet) {
	delta := int32(s.AbsDeltaRpsMinus1) + 1
	if s.DeltaRpsSign {
		delta = -delta
	}
	neg, n := src.NumNegativePics, src.NumDeltaPocs()
	var i0, i1 int
	// add puts the picture at distance d, taken from entry j of the flags, in
	// the list for its side.
	add := func(d int32, j int, before bool) {
		if before != (d < 0) || d == 0 || !s.UseDeltaFlag[j] {
			return
		}
		if i0+i1 >= MaxDeltaPocs || d > maxDeltaPoc || d < -maxDeltaPoc {
			r.Fail(formatError("predicted reference picture set too large"))
			return
		}
		if before {
			s.DeltaPocS0[i0], s.UsedByCurrPicS0[i0] = d, s.UsedByCurrPicFlag[j]
			i0++
		} else {
			s.DeltaPocS1[i1], s.UsedByCurrPicS1[i1] = d, s.UsedByCurrPicFlag[j]
			i1++
		}
	}
	for j := src.NumPositivePics - 1; j >= 0; j-- {
		add(src.DeltaPocS1[j]+delta, neg+j, true)
	}
	add(delta, n, true)
	for j := range neg {
		add(src.DeltaPocS0[j]+delta, j, true)
	}
	for j := neg - 1; j >= 0; j-- {
		add(src.DeltaPocS0[j]+delta, j, false)
	}
	add(delta, n, false)
	for j := range src.NumPositivePics {
		add(src.DeltaPocS1[j]+delta, neg+j, false)
	}
	s.NumNegativePics, s.NumPositivePics = i0, i1
}
