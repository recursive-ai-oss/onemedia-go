package av1

// MaxSlots is the number of slots a [Tracker] uses: a picture for each of the
// eight reference entries and one being decoded.
const MaxSlots = NumRefFrames + 1

// SlotInfo describes the picture in a slot, with what decoding interfaces ask
// of a reference.
type SlotInfo struct {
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
	Broken    bool // see [SlotInfo.Broken]
}

// Reference is a picture held for reference.
type Reference struct {
	Slot int
	Info SlotInfo
}

// Picture is what [Tracker.Begin] says about a frame. Its slices are reused by
// the next call with the same Picture.
type Picture struct {
	// Slot is where to decode to. For a shown existing frame there is nothing
	// to decode and Slot is the slot shown, or -1 if it is missing.
	Slot int
	// NumSlots is how many slots the stream uses, numbered from 0: always
	// [MaxSlots].
	NumSlots int
	// NewSequence is set on the first frame and when the profile, bit depth,
	// format or largest frame size changed. Every reference held before has
	// been dropped.
	NewSequence bool
	// RefSlots gives, before this frame is stored, the slot behind each of the
	// eight reference entries, -1 for an empty one (ref_frame_map).
	RefSlots [NumRefFrames]int
	// NameSlots gives the slot of each of Last to Altref, indexed by name
	// minus Last: RefSlots[Header.RefFrameIdx[i]]. All are -1 for an intra
	// frame.
	NameSlots [RefsPerFrame]int
	// References are the pictures the entries hold, each once, in the order of
	// their first entry.
	References []Reference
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
	// Broken is [SlotInfo.Broken] as it will be for this picture.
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
	// Slot is the slot of the frame, and Held whether a reference entry holds
	// it now.
	Slot int
	Held bool
}

// Tracker keeps the reference entries of a stream as a map onto slots, over its
// frames in decoding order (clauses 7.20 and 7.21). It holds slot numbers,
// never pixels. The zero value is ready to use.
//
// For each frame a [Parser] reports, call Begin, decode it unless it shows an
// existing frame, and call End. A slot number names a position, not a piece of
// memory: a caller may bind other memory to a slot each time Begin picks it, so
// that pictures still on screen stay untouched.
//
// No frame makes the tracker fail: losses, contradictions and new sequences are
// reported in [Picture].
type Tracker struct {
	entries [NumRefFrames]uint8 // slot plus one, 0 when empty
	slots   [MaxSlots]SlotInfo

	sequence sequenceShape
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
	width      int
	height     int
}

// Reset drops every picture and forgets the stream, as before a seek. Nothing
// is output.
func (t *Tracker) Reset() { *t = Tracker{} }

// Slot returns what slot i holds, and whether it holds anything: a picture in a
// reference entry, or the one being decoded.
func (t *Tracker) Slot(i int) (SlotInfo, bool) {
	if i < 0 || i >= MaxSlots {
		return SlotInfo{}, false
	}
	if t.held()>>i&1 == 0 && !(t.open && !t.cur.showExisting && t.cur.slot == i) {
		return SlotInfo{}, false
	}
	return t.slots[i], true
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
			p.Slot, p.Broken = slot, o.Broken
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
		first := 0
		for missing>>first&1 == 0 {
			first++
		}
		t.slots[slot] = SlotInfo{
			FrameType: InterFrame, OrderHint: h.RefOrderHint[first],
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
	t.slots[slot] = SlotInfo{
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
			p.References = append(p.References, Reference{Slot: int(e - 1), Info: t.slots[e-1]})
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
	*d = Done{Output: d.Output[:0], Freed: d.Freed[:0], Slot: slot}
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
	d.Held = slot >= 0 && after>>slot&1 != 0
	if !t.cur.showExisting && t.cur.show {
		o := t.output(slot)
		o.TemporalID, o.SpatialID = t.slots[slot].TemporalID, t.slots[slot].SpatialID
		d.Output = append(d.Output, o)
	}
	return nil
}
