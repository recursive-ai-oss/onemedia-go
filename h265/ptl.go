package h265

import "recursiveai.org/go/onemedia/internal/bits"

// Profile is the profile part of profile_tier_level() (clause 7.3.3), for the
// whole stream or for one temporal sub-layer. A constraint flag that the
// profile does not carry is false.
type Profile struct {
	ProfileSpace             uint8    // profile_space
	TierFlag                 bool     // tier_flag
	ProfileIDC               uint8    // profile_idc
	Compatibility            [32]bool // profile_compatibility_flag
	ProgressiveSource        bool     // progressive_source_flag
	InterlacedSource         bool     // interlaced_source_flag
	NonPackedConstraint      bool     // non_packed_constraint_flag
	FrameOnlyConstraint      bool     // frame_only_constraint_flag
	Max12BitConstraint       bool     // max_12bit_constraint_flag
	Max10BitConstraint       bool     // max_10bit_constraint_flag
	Max8BitConstraint        bool     // max_8bit_constraint_flag
	Max422ChromaConstraint   bool     // max_422chroma_constraint_flag
	Max420ChromaConstraint   bool     // max_420chroma_constraint_flag
	MaxMonochromeConstraint  bool     // max_monochrome_constraint_flag
	IntraConstraint          bool     // intra_constraint_flag
	OnePictureOnlyConstraint bool     // one_picture_only_constraint_flag
	LowerBitRateConstraint   bool     // lower_bit_rate_constraint_flag
	Max14BitConstraint       bool     // max_14bit_constraint_flag
	Inbld                    bool     // inbld_flag
}

// SubLayer is the part of profile_tier_level() for one temporal sub-layer
// below the highest. Absent values are those inferred from the sub-layer above.
type SubLayer struct {
	ProfilePresent bool // sub_layer_profile_present_flag
	LevelPresent   bool // sub_layer_level_present_flag
	Profile        Profile
	LevelIDC       uint8 // sub_layer_level_idc
}

// ProfileTierLevel is profile_tier_level() (clause 7.3.3).
type ProfileTierLevel struct {
	General  Profile     // the general_ elements
	LevelIDC uint8       // general_level_idc: 30 times the level number
	SubLayer [6]SubLayer // by sub-layer; only those below the highest are used
}

// has reports whether any of the profiles listed is the profile or one it is
// compatible with.
func (p *Profile) has(idc ...int) bool {
	for _, i := range idc {
		if int(p.ProfileIDC) == i || p.Compatibility[i] {
			return true
		}
	}
	return false
}

func (p *Profile) parse(r *bits.Reader) {
	p.ProfileSpace = uint8(r.U(2))
	p.TierFlag = r.Flag()
	p.ProfileIDC = uint8(r.U(5))
	for j := range p.Compatibility {
		p.Compatibility[j] = r.Flag()
	}
	p.ProgressiveSource = r.Flag()
	p.InterlacedSource = r.Flag()
	p.NonPackedConstraint = r.Flag()
	p.FrameOnlyConstraint = r.Flag()
	// The next 43 bits depend on the profile; their number does not.
	switch {
	case p.has(4, 5, 6, 7, 8, 9, 10, 11):
		p.Max12BitConstraint = r.Flag()
		p.Max10BitConstraint = r.Flag()
		p.Max8BitConstraint = r.Flag()
		p.Max422ChromaConstraint = r.Flag()
		p.Max420ChromaConstraint = r.Flag()
		p.MaxMonochromeConstraint = r.Flag()
		p.IntraConstraint = r.Flag()
		p.OnePictureOnlyConstraint = r.Flag()
		p.LowerBitRateConstraint = r.Flag()
		if p.has(5, 9, 10, 11) {
			p.Max14BitConstraint = r.Flag()
			r.Skip(33)
		} else {
			r.Skip(34)
		}
	case p.has(2):
		r.Skip(7)
		p.OnePictureOnlyConstraint = r.Flag()
		r.Skip(35)
	default:
		r.Skip(43)
	}
	if p.has(1, 2, 3, 4, 5, 9, 11) {
		p.Inbld = r.Flag()
	} else {
		r.Skip(1)
	}
}

// parse reads the structure; maxSub is maxNumSubLayersMinus1, 0 to 6.
func (t *ProfileTierLevel) parse(r *bits.Reader, profilePresent bool, maxSub int) {
	if profilePresent {
		t.General.parse(r)
	}
	t.LevelIDC = uint8(r.U(8))
	for i := range maxSub {
		t.SubLayer[i].ProfilePresent = r.Flag()
		t.SubLayer[i].LevelPresent = r.Flag()
	}
	if maxSub > 0 {
		r.Skip(2 * (8 - maxSub))
	}
	for i := range maxSub {
		s := &t.SubLayer[i]
		if s.ProfilePresent {
			s.Profile.parse(r)
		}
		if s.LevelPresent {
			s.LevelIDC = uint8(r.U(8))
		}
	}
	// Clause 7.4.4: absent values come from the sub-layer above.
	profile, level := t.General, t.LevelIDC
	for i := maxSub - 1; i >= 0; i-- {
		s := &t.SubLayer[i]
		if !s.ProfilePresent {
			s.Profile = profile
			s.Profile.TierFlag = false // inferred to be 0, not from above
		}
		if !s.LevelPresent {
			s.LevelIDC = level
		}
		profile, level = s.Profile, s.LevelIDC
	}
}
