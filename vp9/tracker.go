package vp9

// MaxSlots is the number of slots a [Tracker] uses: a picture for each of the
// eight reference entries and one being decoded.
const MaxSlots = NumRefFrames + 1

// Slot is what one slot holds. The zero value is a slot that holds nothing.
type Slot struct {
	Occupied  bool
	FrameType FrameType // as the picture was decoded
	IntraOnly bool

	FrameWidth, FrameHeight   int
	RenderWidth, RenderHeight int
	// ColorConfig is the picture's: its bit depth and subsampling.
	ColorConfig ColorConfig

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
	Slot int
	// ShowExisting marks a picture shown by a frame header of its own, after
	// it was decoded.
	ShowExisting bool
	// Width and Height are the size of the decoded picture, RenderWidth and
	// RenderHeight the size asked for on screen.
	Width, Height             int
	RenderWidth, RenderHeight int
	ColorConfig               ColorConfig
	Broken                    bool // see [Slot.Broken]
}

// Ref is a picture held for reference.
type Ref struct {
	Slot int
	Info Slot
}

// Picture is what [Tracker.Begin] says about a frame. Its slices are reused by
// the next call with the same Picture.
type Picture struct {
	// Skip reports that there is nothing to decode: the frame header only shows
	// a picture already decoded, which is Output[0], or names one that is
	// missing, and Output is empty. Call End as for any frame.
	Skip bool
	// Slot is where to decode to, -1 with Skip.
	Slot int
	// NumSlots is how many slots the stream uses, numbered from 0: always
	// [MaxSlots].
	NumSlots int
	// NewSequence is set on the first frame and whenever the stream format
	// differs from that of the picture before: the profile, bit depth or
	// subsampling, as the key or intra-only frame that gives them has it, or
	// the coded size of a key frame. Every reference held before has been
	// dropped (and listed in Freed), so everything made for the stream,
	// buffers and decoder alike, may be made anew once Output is taken.
	//
	// A change of coded size sets it only on a key frame, which replaces every
	// reference. VP9 predicts across sizes, so other frames of a new size may
	// still need the pictures held:
	//
	//	frame of a new size   NewSequence  NewSize
	//	key frame             set          set
	//	intra-only frame      -            set
	//	inter frame           -            set
	//	shown existing frame  -            -
	NewSequence bool
	// NewSize is set on the first frame and when the coded size, FrameWidth by
	// FrameHeight, differs from that of the frame decoded before. It promises
	// nothing about the pictures held.
	NewSize bool
	// RefSlots gives, before this frame is stored, the slot behind each of the
	// eight reference entries, -1 for an empty one.
	RefSlots [NumRefFrames]int
	// NameSlots gives the slot of Last, Golden and Altref, indexed by name
	// minus LastFrame: RefSlots[Header.RefFrameIdx[i]]. All are -1 for an
	// intra frame.
	NameSlots [RefsPerFrame]int
	// References are the pictures the entries hold, each once, in the order of
	// their first entry.
	References []Ref
	// Scaled reports that a reference of this frame is of another size than
	// the frame, so that predicting from it needs reference scaling.
	Scaled bool
	// BadScale has bit i set when the reference NameSlots[i] is more than
	// twice as large as the frame in a direction, or less than a sixteenth of
	// it (clause 8.5.2.3). No block of a conforming stream uses it.
	BadScale uint8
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
	// Slot is the slot of the frame, -1 if it was skipped, and Held whether a
	// reference entry holds it now.
	Slot int
	Held bool
}

// Tracker keeps the reference entries of a stream as a map onto slots, over its
// frames in decoding order (clause 8.10). It holds slot numbers, never pixels.
// The zero value is ready to use.
//
// For each frame a [Parser] accepts, call Begin, decode it unless Picture.Skip
// is set, and call End. A slot number names a position, not a piece of
// memory: a caller may bind other memory to a slot each time Begin picks it, so
// that pictures still on screen stay untouched.
//
// Frames are output as they are shown: VP9 has no reordering beyond its hidden
// frames. A packet with several shown frames, as spatial layers give, outputs
// each; a player shows the last.
//
// No frame makes the tracker fail: missing references and new sequences are
// reported in [Picture].
type Tracker struct {
	entries [NumRefFrames]uint8 // slot plus one, 0 when empty
	slots   [MaxSlots]Slot

	format        ColorConfig // BitDepth 0 before the first decoded frame
	profile       uint8
	width, height int // of the last frame decoded
	open          bool
	cur           struct {
		slot         int
		showExisting bool
		show         bool
		refresh      uint8
	}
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

// NumSlots is how many slots the stream uses: [MaxSlots], or 0 before the first
// decoded frame.
func (t *Tracker) NumSlots() int {
	if t.format.BitDepth == 0 {
		return 0
	}
	return MaxSlots
}

// Reset drops every picture and forgets the stream, as before a seek. Nothing
// is output.
func (t *Tracker) Reset() { *t = Tracker{} }

// Slot returns what slot i holds: a picture in a reference entry, or the one
// being decoded. It is the zero value for a slot that holds neither and when i
// is out of range.
func (t *Tracker) Slot(i int) Slot {
	if i < 0 || i >= MaxSlots {
		return Slot{}
	}
	if t.held()>>i&1 == 0 && !(t.open && !t.cur.showExisting && t.cur.slot == i) {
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
		Width:        s.FrameWidth,
		Height:       s.FrameHeight,
		RenderWidth:  s.RenderWidth,
		RenderHeight: s.RenderHeight,
		ColorConfig:  s.ColorConfig,
		Broken:       s.Broken,
	}
}

// Begin takes a frame a [Parser] has read and says where to decode it and what
// it refers to. It returns an error only when the last frame has not been
// ended, and for a Frame that Parse did not fill.
func (t *Tracker) Begin(f *Frame, p *Picture) error {
	if t.open {
		return formatError("Begin without an End")
	}
	h := &f.Header
	if f.UncompressedHeaderSize == 0 {
		return formatError("Begin of an empty Frame")
	}
	*p = Picture{
		Slot: -1, NumSlots: MaxSlots,
		References: p.References[:0], NonExisting: p.NonExisting[:0],
		Output: p.Output[:0], Freed: p.Freed[:0],
	}
	for i := range p.NameSlots {
		p.NameSlots[i] = -1
	}
	before := t.held()
	t.cur.showExisting = h.ShowExistingFrame
	t.cur.show = h.ShowFrame
	t.cur.refresh = h.RefreshFrameFlags

	if h.ShowExistingFrame {
		p.Skip = true
		e := t.entries[h.FrameToShowMapIdx&7]
		if e == 0 || t.slots[e-1].NonExisting {
			p.MissingRefs, p.Broken = 1, true
			t.cur.slot = -1
		} else {
			slot := int(e - 1)
			o := t.output(slot)
			o.ShowExisting = true
			p.Broken = o.Broken
			p.Output = append(p.Output, o)
			t.cur.slot = slot
		}
		t.references(p)
		t.open = true
		return nil
	}

	color := h.ColorConfig
	first := t.format.BitDepth == 0
	p.NewSize = first || h.FrameWidth != t.width || h.FrameHeight != t.height
	// An inter frame carries the colour configuration over, and its profile
	// bits alone do not start a sequence.
	if first || differentFormat(t.format, color) || h.IsIntra() && h.Profile != t.profile ||
		h.FrameType == KeyFrame && p.NewSize {
		t.format, t.profile = color, h.Profile
		t.entries = [NumRefFrames]uint8{}
		p.NewSequence = true
	}
	t.width, t.height = h.FrameWidth, h.FrameHeight

	var missing uint8 // entries a reference needs and lacks
	if !h.IsIntra() {
		for _, i := range h.RefFrameIdx {
			if t.entries[i&7] == 0 {
				missing |= 1 << (i & 7)
				p.MissingRefs++
			}
		}
	}
	if missing != 0 {
		// One picture stands for all of them.
		slot := t.emptySlot()
		t.slots[slot] = Slot{
			Occupied:  true,
			FrameType: NonKeyFrame, ColorConfig: color,
			FrameWidth: h.FrameWidth, FrameHeight: h.FrameHeight,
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
			if r.FrameWidth != h.FrameWidth || r.FrameHeight != h.FrameHeight {
				p.Scaled = true
				if 2*h.FrameWidth < r.FrameWidth || 2*h.FrameHeight < r.FrameHeight ||
					h.FrameWidth > 16*r.FrameWidth || h.FrameHeight > 16*r.FrameHeight {
					p.BadScale |= 1 << name
				}
			}
		}
	}
	t.references(p)
	p.Freed = appendFreed(p.Freed, before, t.held())

	slot := t.emptySlot()
	t.slots[slot] = Slot{
		Occupied:     true,
		FrameType:    h.FrameType,
		IntraOnly:    h.IntraOnly,
		FrameWidth:   h.FrameWidth,
		FrameHeight:  h.FrameHeight,
		RenderWidth:  h.RenderWidth,
		RenderHeight: h.RenderHeight,
		ColorConfig:  color,
		Broken:       broken,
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
	if t.cur.showExisting {
		*d = Done{Output: d.Output[:0], Freed: d.Freed[:0], Slot: -1}
		return nil
	}
	slot := t.cur.slot
	*d = Done{Output: d.Output[:0], Freed: d.Freed[:0], Slot: slot}
	before := t.held() | 1<<slot
	for i := range t.entries {
		if t.cur.refresh>>i&1 != 0 {
			t.entries[i] = uint8(slot + 1)
		}
	}
	after := t.held()
	d.Freed = appendFreed(d.Freed, before, after)
	d.Held = after>>slot&1 != 0
	if t.cur.show {
		d.Output = append(d.Output, t.output(slot))
	}
	return nil
}
