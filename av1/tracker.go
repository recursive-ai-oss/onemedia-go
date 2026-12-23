package av1

// MaxSlots is the number of slots a [Tracker] uses: a picture for each of the
// eight reference entries and one being decoded.
const MaxSlots = NumRefFrames + 1

// Slot describes the picture in a slot, with what decoding interfaces ask of a
// reference. The zero value is an empty slot.
type Slot struct {
	// Occupied reports that the slot holds a picture: one in a reference
	// entry, or the one being decoded.
	Occupied  bool
	FrameType FrameType // as the picture was decoded
	OrderHint uint8
	// SavedOrderHints are the order hints of the picture's own references, by
	// reference name, and RefFrameSignBias its sign bias bits.
	SavedOrderHints          [NumRefFrames]uint8
	RefFrameSignBias         uint8
	DisableFrameEndUpdateCdf bool
	SegmentationEnabled      bool

	FrameWidth, UpscaledWidth, FrameHeight int
	RenderWidth, RenderHeight              int
	CurrentFrameID                         uint32

	// TemporalID and SpatialID are the layer the picture belongs to.
	TemporalID, SpatialID uint8
	// Showable is showable_frame: the picture may be shown by a later
	// header.
	Showable bool
	// FilmGrain are the grain parameters of the picture, for a renderer:
	// grain is not part of the decoded picture that references use.
	FilmGrain FilmGrain
	// NonExisting marks a slot standing for a missing reference: nothing was
	// decoded into it.
	NonExisting bool
	// Broken reports that the picture was decoded with a missing or broken
	// reference.
	Broken bool
}

// Output is a picture to show. The caller takes it from its slot before the
// slot is decoded into again.
type Output struct {
	Slot      int
	OrderHint uint8
	// ShowExisting marks a picture shown by a frame header of its own, after
	// it was decoded.
	ShowExisting bool
	// TemporalID and SpatialID are the layer of the header that shows the
	// picture. A player shows one picture per temporal unit: the last of it,
	// which is of the highest spatial layer (clause 7.18.1).
	TemporalID, SpatialID uint8
	// Width and Height are the size of the decoded picture (UpscaledWidth by
	// FrameHeight), RenderWidth and RenderHeight the size asked for on
	// screen.
	Width, Height             int
	RenderWidth, RenderHeight int
	// FilmGrain is the grain to add to the picture when showing it, if
	// ApplyGrain is set.
	FilmGrain FilmGrain
	Broken    bool // see [Slot.Broken]
}

// Ref is a picture held for reference.
type Ref struct {
	Slot int
	Info Slot
}

// Picture is what [Tracker.Begin] says about a frame. Its slices are reused by
// the next call with the same Picture.
type Picture struct {
	// Slot is where to decode to, or -1 when Skip is set.
	Slot int
	// Skip reports that there is nothing to decode: the frame header shows an
	// existing frame, whose slot is in Output unless it is missing.
	Skip bool
	// NumSlots is how many slots the stream uses, numbered from 0: always
	// [MaxSlots].
	NumSlots int
	// NewSequence is set on the first frame and when the format of the stream
	// differs from that of the frame before: the profile, the level or tier of
	// operating point 0, the bit depth, monochrome, the chroma subsampling or
	// the largest frame size. Every picture held before has been output or
	// dropped, so everything may be made anew once Output is taken.
	//
	// NewSize is set when the coded size of a decoded frame (FrameWidth,
	// UpscaledWidth or FrameHeight) differs from that of the frame decoded
	// before, and on the first one. It promises nothing about earlier
	// pictures, which a frame may predict from across sizes:
	//
	//	frame that changes size  NewSequence                 NewSize
	//	key frame                only if the format changed  set
	//	intra only frame         no                          set
	//	inter or switch frame    no                          set
	//	shown existing frame     no                          no
	NewSequence bool
	NewSize     bool
	// RefSlots gives, before this frame is stored, the slot behind each of the
	// eight reference entries, -1 for an empty one (ref_frame_map).
	RefSlots [NumRefFrames]int
	// NameSlots gives the slot of each of LastFrame to AltrefFrame, indexed by name
	// minus LastFrame: RefSlots[Header.RefFrameIdx[i]]. All are -1 for an intra
	// frame.
	NameSlots [RefsPerFrame]int
	// References are the pictures the entries hold, each once, in the order of
	// their first entry.
	References []Ref
	// Scaled reports that a reference of this frame is of another size than
	// the frame, so that predicting from it needs reference scaling.
	Scaled bool
	// MissingRefs is the number of the frame's references that are missing;
	// for a shown existing frame, 1 if it is missing.
	MissingRefs int
	// NonExisting lists a slot filled by this call with a picture that stands
	// for missing references. Nothing is decoded into it; fill it before
	// decoding, with mid grey.
	NonExisting []int
	// Broken is [Slot.Broken] as it will be for this picture.
	Broken bool
	// Output are pictures to take before anything is decoded: the one a shown
	// existing frame names.
	Output []Output
	// Freed lists the slots this call emptied.
	Freed []int
}

// Done is what [Tracker.End] says once a frame has been decoded. Its slices are
// reused by the next call with the same Done.
type Done struct {
	// Output are pictures to take, in order: the frame just decoded, if it is
	// to be shown.
	Output []Output
	// Freed lists the slots this call emptied. A slot both in Output and in
	// Freed is free once its picture is taken.
	Freed []int
	// Slot is the slot of the frame decoded, and Held whether a reference
	// entry holds it now. For a shown existing frame they are -1 and false.
	Slot int
	Held bool
}

// Tracker keeps the reference entries of a stream as a map onto slots, over its
// frames in decoding order (clauses 7.20 and 7.21). It holds slot numbers,
// never pixels. The zero value is ready to use.
//
// For each frame a [Parser] reports, call Begin, decode it unless Picture.Skip
// is set, and call End. A slot number names a position, not a piece of
// memory: a caller may bind other memory to a slot each time Begin picks it, so
// that pictures still on screen stay untouched.
//
// No frame makes the tracker fail: losses, contradictions and new sequences are
// reported in [Picture].
type Tracker struct {
	entries [NumRefFrames]uint8 // slot plus one, 0 when empty
	slots   [MaxSlots]Slot

	sequence sequenceShape
	size     [3]int // of the frame decoded last
	open     bool
	cur      struct {
		slot         int
		showExisting bool
		show         bool
		refresh      uint8
		output       Output
	}
}

type sequenceShape struct {
	profile    uint8
	depth      int
	mono       bool
	subX, subY uint8
	level      uint8 // of operating point 0
	tier       uint8
	width      int
	height     int
}

// Reset drops every picture and forgets the stream, as before a seek. Nothing
// is output.
func (t *Tracker) Reset() { *t = Tracker{} }

// NumSlots is how many slots the stream uses, numbered from 0: 0 before the
// first frame, else [MaxSlots].
func (t *Tracker) NumSlots() int {
	if t.sequence == (sequenceShape{}) {
		return 0
	}
	return MaxSlots
}

// Flush ends the stream: it ends the frame in progress, if any, appends its
// output to dst and resets the tracker. No other picture waits for output.
func (t *Tracker) Flush(dst []Output) []Output {
	if t.open {
		var d Done
		_ = t.End(&d)
		dst = append(dst, d.Output...)
	}
	t.Reset()
	return dst
}

// Slot returns what slot i holds. It is empty (not Occupied) unless a
// reference entry holds it or it is being decoded into.
func (t *Tracker) Slot(i int) Slot {
	if i < 0 || i >= MaxSlots ||
		t.held()>>i&1 == 0 && !(t.open && !t.cur.showExisting && t.cur.slot == i) {
		return Slot{}
	}
	return t.slots[i]
}

// held is the set of slots the entries refer to, one bit each.
func (t *Tracker) held() uint16 {
	var m uint16
	for _, e := range t.entries {
		if e != 0 {
			m |= 1 << (e - 1)
		}
	}
	return m
}

func (t *Tracker) emptySlot() int {
	held := t.held()
	for i := range MaxSlots {
		if held>>i&1 == 0 {
			return i
		}
	}
	return 0 // unreachable: eight entries cannot hold nine slots
}

func appendFreed(dst []int, before, after uint16) []int {
	for i := range MaxSlots {
		if before>>i&1 != 0 && after>>i&1 == 0 {
			dst = append(dst, i)
		}
	}
	return dst
}

func (t *Tracker) output(slot int) Output {
	s := &t.slots[slot]
	return Output{
		Slot:         slot,
		OrderHint:    s.OrderHint,
		Width:        s.UpscaledWidth,
		Height:       s.FrameHeight,
		RenderWidth:  s.RenderWidth,
		RenderHeight: s.RenderHeight,
		FilmGrain:    s.FilmGrain,
		Broken:       s.Broken,
	}
}

// Begin takes a frame a [Parser] has completed and says where to decode it and
// what it refers to. It returns an error only for a Frame without a sequence
// header, and when the last frame has not been ended.
func (t *Tracker) Begin(f *Frame, p *Picture) error {
	if t.open {
		return formatError("Begin without an End")
	}
	if f.Sequence == nil {
		return formatError("Begin of an empty Frame")
	}
	s, h := f.Sequence, &f.Header
	*p = Picture{
		Slot: -1, NumSlots: MaxSlots,
		References: p.References[:0], NonExisting: p.NonExisting[:0],
		Output: p.Output[:0], Freed: p.Freed[:0],
	}
	before := t.held()
	shape := sequenceShape{
		profile: s.SeqProfile, depth: s.BitDepth(), mono: s.ColorConfig.MonoChrome,
		subX: s.ColorConfig.SubsamplingX, subY: s.ColorConfig.SubsamplingY,
		width: s.MaxFrameWidth(), height: s.MaxFrameHeight(),
		level: s.OperatingPoints[0].SeqLevelIdx, tier: s.OperatingPoints[0].SeqTier,
	}
	if shape != t.sequence {
		t.sequence = shape
		t.entries = [NumRefFrames]uint8{}
		p.NewSequence = true
	}
	t.cur.showExisting = h.ShowExistingFrame
	t.cur.show = h.ShowFrame
	t.cur.refresh = h.RefreshFrameFlags
	for i := range p.NameSlots {
		p.NameSlots[i] = -1
	}

	if h.ShowExistingFrame {
		p.Skip = true
		i := h.FrameToShowMapIdx & 7
		e := t.entries[i]
		if e == 0 || h.ValidRefs>>i&1 == 0 || t.slots[e-1].NonExisting {
			p.MissingRefs = 1
			p.Broken = true
			t.cur.slot, t.cur.refresh = -1, 0
		} else {
			slot := int(e - 1)
			o := t.output(slot)
			o.ShowExisting = true
			o.TemporalID, o.SpatialID = f.TemporalID, f.SpatialID
			// The header carries the grain that load_grain_params() loaded.
			o.FilmGrain = h.FilmGrain
			p.Broken = o.Broken
			p.Output = append(p.Output, o)
			t.cur.slot = slot
		}
		t.references(p)
		p.Freed = appendFreed(p.Freed, before, t.held())
		t.open = true
		return nil
	}

	var missing uint8 // entries a reference needs and lacks
	if !h.IsIntra() {
		for _, i := range h.RefFrameIdx {
			i &= 7
			e := t.entries[i]
			lost := e == 0 || h.ValidRefs>>i&1 == 0
			if lost || t.slots[e-1].NonExisting {
				p.MissingRefs++
			}
			if lost && !(e != 0 && t.slots[e-1].NonExisting) {
				missing |= 1 << i
			}
		}
	}
	if missing != 0 {
		// One picture stands for all of them.
		for i := range t.entries {
			if missing>>i&1 != 0 {
				t.entries[i] = 0
			}
		}
		slot := t.emptySlot()
		// The order hint expected of the lowest missing entry.
		first, hint := NumRefFrames, uint8(0)
		for name, i := range h.RefFrameIdx {
			if i := int(i & 7); missing>>i&1 != 0 && i < first {
				first, hint = i, h.OrderHints[LastFrame+name]
			}
		}
		t.slots[slot] = Slot{
			Occupied:  true,
			FrameType: InterFrame, OrderHint: hint,
			FrameWidth: h.FrameWidth, UpscaledWidth: h.UpscaledWidth, FrameHeight: h.FrameHeight,
			RenderWidth: h.RenderWidth, RenderHeight: h.RenderHeight,
			NonExisting: true, Broken: true,
		}
		for i := range t.entries {
			if missing>>i&1 != 0 {
				t.entries[i] = uint8(slot + 1)
			}
		}
		p.NonExisting = append(p.NonExisting, slot)
	}

	broken := false
	if !h.IsIntra() {
		for name, i := range h.RefFrameIdx {
			slot := int(t.entries[i&7]) - 1
			p.NameSlots[name] = slot
			r := &t.slots[slot]
			broken = broken || r.Broken
			if !r.NonExisting && (r.UpscaledWidth != h.FrameWidth || r.FrameHeight != h.FrameHeight) {
				p.Scaled = true
			}
		}
	}
	t.references(p)
	p.Freed = appendFreed(p.Freed, before, t.held())

	slot := t.emptySlot()
	t.slots[slot] = Slot{
		Occupied:                 true,
		FrameType:                h.FrameType,
		OrderHint:                h.OrderHint,
		SavedOrderHints:          h.OrderHints,
		RefFrameSignBias:         h.RefFrameSignBias,
		DisableFrameEndUpdateCdf: h.DisableFrameEndUpdateCdf,
		SegmentationEnabled:      h.Segmentation.Enabled,
		FrameWidth:               h.FrameWidth,
		UpscaledWidth:            h.UpscaledWidth,
		FrameHeight:              h.FrameHeight,
		RenderWidth:              h.RenderWidth,
		RenderHeight:             h.RenderHeight,
		CurrentFrameID:           h.CurrentFrameID,
		TemporalID:               f.TemporalID,
		SpatialID:                f.SpatialID,
		Showable:                 h.ShowableFrame,
		FilmGrain:                h.FilmGrain,
		Broken:                   broken,
	}
	p.Slot, p.Broken = slot, broken
	size := [3]int{h.FrameWidth, h.UpscaledWidth, h.FrameHeight}
	p.NewSize, t.size = size != t.size, size
	t.cur.slot = slot
	t.open = true
	return nil
}

func (t *Tracker) references(p *Picture) {
	var seen uint16
	for i, e := range t.entries {
		p.RefSlots[i] = int(e) - 1
		if e != 0 && seen>>(e-1)&1 == 0 {
			seen |= 1 << (e - 1)
			p.References = append(p.References, Ref{Slot: int(e - 1), Info: t.slots[e-1]})
		}
	}
}

// End finishes the frame: the entries it refreshes now hold its slot, and it is
// output if it is to be shown.
func (t *Tracker) End(d *Done) error {
	if !t.open {
		return formatError("End without a Begin")
	}
	t.open = false
	slot := t.cur.slot
	*d = Done{Output: d.Output[:0], Freed: d.Freed[:0], Slot: -1}
	before := t.held()
	if !t.cur.showExisting {
		before |= 1 << slot
	}
	if slot >= 0 {
		for i := range t.entries {
			if t.cur.refresh>>i&1 != 0 {
				t.entries[i] = uint8(slot + 1)
			}
		}
	}
	after := t.held()
	d.Freed = appendFreed(d.Freed, before, after)
	if !t.cur.showExisting {
		d.Slot, d.Held = slot, after>>slot&1 != 0
	}
	if !t.cur.showExisting && t.cur.show {
		o := t.output(slot)
		o.TemporalID, o.SpatialID = t.slots[slot].TemporalID, t.slots[slot].SpatialID
		d.Output = append(d.Output, o)
	}
	return nil
}
