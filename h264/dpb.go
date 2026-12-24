package h264

// MaxSlots is the largest number of slots a [Tracker] uses: 16 frames of
// decoded picture buffer and the picture being decoded.
const MaxSlots = 17

// Fields says which fields of a frame something concerns.
type Fields uint8

// The fields of a frame. A frame picture has both.
const (
	TopField    Fields = 1
	BottomField Fields = 2
	BothFields  Fields = TopField | BottomField
)

// Slot is the state of one position of the decoded picture buffer.
type Slot struct {
	Occupied bool
	// Fields are the fields the slot holds.
	Fields Fields
	// ShortTerm and LongTerm are the fields marked as used for short-term and
	// for long-term reference. Neither has a field that is only waiting for
	// output.
	ShortTerm, LongTerm Fields
	NeedOutput          bool
	// NonExisting marks a frame made up for a gap in frame_num (clause
	// 8.2.5.2): nothing was decoded into it.
	NonExisting      bool
	FrameNum         uint32 // FrameNum, 0 after a memory management operation 5
	LongTermFrameIdx int    // LongTermFrameIdx, with LongTerm set
	TopOrderCnt      int32  // TopFieldOrderCnt
	BottomOrderCnt   int32  // BottomFieldOrderCnt
}

type slot struct {
	Slot
	broken bool
	age    uint64 // decoding order
}

// Ref is one reference picture, as it stands relative to the current picture.
type Ref struct {
	// Slot is where the picture is held, or -1 for "no reference picture": an
	// entry of a list that nothing fills, as when a reference is missing.
	Slot int
	// Fields is, in a reference list, BothFields for a frame and one field for
	// a field; in [Picture.References], the fields marked as reference.
	Fields           Fields
	LongTerm         bool   // used for long-term reference
	NonExisting      bool   // see [Slot.NonExisting]
	FrameNum         uint32 // FrameNum of the picture
	LongTermFrameIdx int    // LongTermFrameIdx, with LongTerm
	// PicNum is PicNum, or LongTermPicNum with LongTerm (clause 8.2.4.1). In
	// [Picture.References] it is as for a frame: FrameNumWrap or
	// LongTermFrameIdx.
	PicNum         int32
	TopOrderCnt    int32 // TopFieldOrderCnt
	BottomOrderCnt int32 // BottomFieldOrderCnt
}

// FrameIdx is LongTermFrameIdx for a long-term reference and FrameNum
// otherwise.
func (r Ref) FrameIdx() uint32 {
	if r.LongTerm {
		return uint32(r.LongTermFrameIdx)
	}
	return r.FrameNum
}

// Output is a picture to show: the next in output order. The caller takes it
// from its slot before the slot is decoded into again.
type Output struct {
	Slot int
	// Fields are those the slot holds: BothFields for a frame or a field pair,
	// one field when the other was lost or never coded.
	Fields         Fields
	TopOrderCnt    int32
	BottomOrderCnt int32
	// Broken reports that the picture was decoded with a missing reference, or
	// precedes in output the point where decoding recovers after starting
	// elsewhere than at an IDR picture. A player may choose not to show it.
	Broken bool
}

// Picture is what [Tracker.Begin] says about the picture to decode. Its slices
// are reused by the next call with the same Picture.
type Picture struct {
	// Slot is where to decode to. The second field of a frame has the slot of
	// the first.
	Slot        int
	Fields      Fields // BothFields for a frame picture
	SecondField bool   // the second field of a frame, after its first
	IDR         bool   // IdrPicFlag
	Reference   bool   // nal_ref_idc is not 0
	MBAFF       bool   // MbaffFrameFlag
	// LongTerm reports that the picture is marked as a long-term reference once
	// decoded, with index LongTermFrameIdx.
	LongTerm         bool
	LongTermFrameIdx int
	FrameNum         uint32 // frame_num
	// TopOrderCnt and BottomOrderCnt are TopFieldOrderCnt and
	// BottomFieldOrderCnt. A first field has one of them and 0 for the other; a
	// second field has both. Before a memory management operation 5 takes
	// effect; see [Done].
	TopOrderCnt    int32
	BottomOrderCnt int32
	// NumSlots is how many slots the stream uses, numbered from 0: the size of
	// the decoded picture buffer and one for the current picture. It changes
	// only when NewSequence is set.
	NumSlots int
	// NewSequence is set on the first picture and whenever the stream format
	// differs from that of the picture before: profile_idc, level_idc,
	// chroma_format_idc, separate_colour_plane_flag, either bit depth, the
	// coded size, frame_mbs_only_flag or NumSlots. Every picture held before
	// has been put in Output or dropped (and listed in Freed), so everything
	// made for the stream, buffers and decoder alike, may be made anew once
	// Output is taken. The pictures in that Output belong to the old format:
	// their size and cropping are those of the sequence parameter set they
	// were decoded with.
	NewSequence bool
	// NewSize is set on the first picture and when the coded size differs from
	// that of the picture before. In H.264 it comes only with NewSequence.
	NewSize bool
	// Broken reports what is known at Begin of [Output.Broken]: decoding has
	// not recovered, or reference frames were lost before this picture. A
	// reference found missing later, by RefLists or End, shows in
	// [Done.MissingRefs] and in the picture's Output.
	Broken bool
	// References are the frames, field pairs and fields marked as reference
	// before this picture is decoded, by slot. For a second field they include
	// the first.
	References []Ref
	// NonExisting lists slots filled by this call with frames that stand for a
	// gap in frame_num. Nothing is decoded into them; a caller may clear them,
	// after taking Output.
	NonExisting []int
	// MissingFrames is the number of reference frames lost before this picture:
	// a gap in frame_num that the stream does not allow. Nothing is made up for
	// them, so reference lists use the older pictures at hand.
	MissingFrames int
	// Unrecovered reports that decoding started elsewhere than at an IDR
	// picture and has not yet recovered; see [Tracker.RecoveryPoint].
	Unrecovered bool
	// Output are pictures to take, in order, before decoding this one.
	Output []Output
	// Freed lists the slots this call emptied.
	Freed []int
}

// Done is what [Tracker.End] says once a picture has been decoded. Its slices
// are reused by the next call with the same Done.
type Done struct {
	// Output are pictures to take, in order. They may include the one just
	// decoded.
	Output []Output
	// Freed lists the slots this call emptied. A slot in Output and Freed is
	// free once its picture is taken.
	Freed []int
	// Slot is the slot of the picture, and Held whether the buffer still holds
	// it, as a reference or waiting for output.
	Slot int
	Held bool
	// TopOrderCnt and BottomOrderCnt are the order counts the picture keeps:
	// those of Begin, reduced after a memory management operation 5.
	TopOrderCnt    int32
	BottomOrderCnt int32
	// MissingRefs is the number of references the picture named that are not
	// there: by its list modifications, in the slice that had most, a slice
	// with no reference at all counting every entry of its lists; and by its
	// memory management operations. It is no less than
	// [Picture.MissingFrames]. Entries left empty because a list is longer
	// than the references there are do not count.
	MissingRefs int
}

// Tracker runs the reference picture logic of H.264 over the pictures of a
// stream in decoding order: order counts (clause 8.2.1), reference lists
// (8.2.4), reference marking (8.2.5) and output order (C.4). It holds slot
// numbers, never pixels. The zero value is ready to use.
//
// For each picture call Begin with the header of its first slice, RefLists for
// each slice, and End. A slot number names a position of the buffer, not a
// piece of memory: a caller may bind other memory to a slot each time Begin
// picks it for a new frame, so that pictures still on screen stay untouched.
//
// Output is in output order, each picture as early as max_num_reorder_frames
// allows. No input makes the tracker fail once a header has parsed: losses,
// contradictions and new parameter sets are reported in [Picture] and [Done].
type Tracker struct {
	slots   [MaxSlots]slot
	dpbSize int
	reorder int

	started      bool
	open         bool
	sequence     sequence
	maxLongTerm  int // MaxLongTermFrameIdx, -1 for none
	pending      int // slot of a first field awaiting its second, or -1
	pendingField Fields
	pendingNum   uint32
	pendingRef   bool // that field is a reference field
	age          uint64

	// State of clause 8.2.1, of the previous reference picture and of the
	// previous picture.
	prevMsb           int64
	prevLsb           int64
	prevFrameNumOff   int64
	prevFrameNum      uint32
	prevRefFrameNum   uint32
	recovery          recovery
	recoveryPoint     RecoveryPoint
	haveRecoveryPoint bool

	cur current
}

type sequence struct {
	profile, level         uint8
	chroma                 int
	separatePlanes         bool
	depthLuma, depthChroma int
	width, height          int
	framesOnly             bool
	dpbSize                int
}

type recovery struct {
	active   bool
	reached  bool
	byIntra  bool   // no recovery point message: wait for an intra picture
	target   uint32 // frame_num of the recovery point
	orderCnt int32
}

type current struct {
	slot      int
	fields    Fields
	second    bool
	idr       bool
	reference bool
	frameNum  uint32
	top       int32
	bottom    int32
	msb, lsb  int64
	offset    int64 // FrameNumOffset
	type0     bool

	maxFrameNum uint32
	maxRefs     int
	longTermRef bool
	adaptive    bool
	mmco        [maxMemoryManagement]MemoryManagement
	nmmco       int
	mmco5       bool
	lost        int // frames lost before the picture
	inLists     int // absent references a slice names, of the slice with most
	noTarget    int // operations that named a missing picture
	unrecovered bool
}

// Reset drops every picture and forgets the stream, as before a seek. Nothing
// is output.
func (t *Tracker) Reset() { *t = Tracker{} }

// NumSlots is how many slots the stream uses, or 0 before the first picture.
func (t *Tracker) NumSlots() int {
	if !t.started && !t.open {
		return 0
	}
	return t.dpbSize + 1
}

// Slot returns the state of slot i, the zero value when i is out of range.
func (t *Tracker) Slot(i int) Slot {
	if i < 0 || i >= MaxSlots {
		return Slot{}
	}
	return t.slots[i].Slot
}

// RecoveryPoint gives the tracker the recovery point message of the access unit
// whose first picture is about to begin. It matters when that picture is the
// first after a Reset and is not an IDR picture: pictures are then marked
// Unrecovered until the reference picture whose frame_num is
// recovery_frame_cnt further on, and those that precede it in output after it
// too. Without a message the point is taken to be the first intra reference
// picture, which covers open groups of pictures.
func (t *Tracker) RecoveryPoint(rp RecoveryPoint) {
	t.recoveryPoint, t.haveRecoveryPoint = rp, true
}

// Begin starts a picture from the header of its first slice: it places the
// picture in a slot and gives its order counts and the references before it.
// It returns an error when h was not filled by a Parser or the previous
// picture has not ended.
func (t *Tracker) Begin(h *SliceHeader, p *Picture) error {
	if h.SPS == nil || h.PPS == nil {
		return formatError("Begin without a parsed slice header")
	}
	if t.open {
		return formatError("Begin before the End of the previous picture")
	}
	*p = Picture{References: p.References[:0], NonExisting: p.NonExisting[:0], Output: p.Output[:0], Freed: p.Freed[:0]}
	s := h.SPS
	fields := BothFields
	if h.FieldPic {
		fields = TopField
		if h.BottomField {
			fields = BottomField
		}
	}
	mmco5 := h.HasMMCO5()
	// The running sums of the reference frame cycle, taken once: a gap in
	// frame_num counts the order of many frames from them.
	var cycleBuf [255]int64
	sums := cycleSums(cycleBuf[:0], s.OffsetForRefFrame)
	seq := sequence{
		profile: s.ProfileIDC, level: s.LevelIDC,
		chroma: s.ChromaFormatIDC, separatePlanes: s.SeparateColourPlane,
		depthLuma: s.BitDepthLuma(), depthChroma: s.BitDepthChroma(),
		width: s.PicWidthInMbs(), height: s.FrameHeightInMbs(),
		framesOnly: s.FrameMbsOnly, dpbSize: s.DPBSize(),
	}
	changed := !t.started || seq != t.sequence
	// Clauses 3.36 and 3.37 pair two reference fields or two non-reference
	// fields: a reference field after a non-reference one starts a frame of its
	// own. The other order cannot share frame_num in a conforming stream
	// (clause 7.4.3) and is taken as a pair.
	second := !changed && t.pending >= 0 && h.FieldPic && fields != t.pendingField &&
		h.FrameNum == t.pendingNum && !h.IDR() && !mmco5 && (t.pendingRef || !h.Reference())

	if changed {
		p.NewSequence = true
		p.NewSize = !t.started || seq.width != t.sequence.width || seq.height != t.sequence.height
		if t.started && !h.IDR() {
			// A new size without an IDR picture: end the old stream here.
			t.flushAll(&p.Output, &p.Freed)
			rp, have := t.recoveryPoint, t.haveRecoveryPoint
			t.Reset()
			t.recoveryPoint, t.haveRecoveryPoint = rp, have
		}
	}
	if !t.started {
		t.pending, t.maxLongTerm = -1, -1
	}
	if h.IDR() && !second {
		// Clause C.4.4: an IDR picture empties the buffer.
		if h.NoOutputOfPriorPics {
			for i := range t.slots {
				if t.slots[i].Occupied {
					t.free(i, &p.Freed)
				}
			}
		} else {
			t.flushAll(&p.Output, &p.Freed)
		}
		t.pending = -1
	}
	t.sequence, t.dpbSize, t.reorder = seq, seq.dpbSize, s.ReorderFrames()

	starting := !t.started
	if !second {
		t.pending = -1
		switch {
		case h.IDR():
			t.prevRefFrameNum, t.recovery = 0, recovery{}
		case starting:
			t.prevRefFrameNum, t.prevFrameNum = h.FrameNum, h.FrameNum
			t.recovery = recovery{active: true, byIntra: !t.haveRecoveryPoint, target: h.FrameNum}
			if t.haveRecoveryPoint {
				t.recovery.target = (h.FrameNum + t.recoveryPoint.RecoveryFrameCnt%s.MaxFrameNum()) % s.MaxFrameNum()
			}
		default:
			t.gap(s, h.FrameNum, sums, p)
		}
	}
	t.haveRecoveryPoint = false

	c := &t.cur
	*c = current{fields: fields, second: second, idr: h.IDR(), reference: h.Reference(), frameNum: h.FrameNum,
		type0: s.PicOrderCntType == 0, maxFrameNum: s.MaxFrameNum(), maxRefs: max(s.MaxNumRefFrames, 1),
		longTermRef: h.LongTermReference, adaptive: h.AdaptiveRefPicMarkingMode, mmco5: mmco5,
		lost: p.MissingFrames}
	c.nmmco = copy(c.mmco[:], h.MemoryManagement)

	t.orderCounts(h, sums)
	if second {
		first := &t.slots[t.pending]
		c.slot = t.pending
		if fields == TopField {
			c.bottom = first.BottomOrderCnt
		} else {
			c.top = first.TopOrderCnt
		}
		c.unrecovered = first.broken
	} else {
		c.slot = t.freeSlot(&p.Output, &p.Freed)
		if r := &t.recovery; r.active {
			orderCnt := c.orderCnt()
			if !r.reached && c.reference && (r.byIntra && h.Type.Intra() || !r.byIntra && h.FrameNum == r.target) {
				r.reached, r.orderCnt = true, orderCnt
			}
			c.unrecovered = !r.reached || orderCnt < r.orderCnt
		}
	}

	p.Slot, p.Fields, p.SecondField = c.slot, fields, second
	p.IDR, p.Reference, p.MBAFF = c.idr, c.reference, h.MBAFF()
	p.FrameNum, p.TopOrderCnt, p.BottomOrderCnt = c.frameNum, c.top, c.bottom
	p.LongTerm = c.reference && c.idr && c.longTermRef
	for _, m := range c.mmco[:c.nmmco] {
		if m.Operation == 6 {
			p.LongTerm, p.LongTermFrameIdx = true, int(m.LongTermFrameIdx)
		}
	}
	p.NumSlots, p.Unrecovered = t.dpbSize+1, c.unrecovered
	p.Broken = c.unrecovered || c.lost > 0 || second && t.slots[c.slot].broken
	for i := range t.slots {
		q := &t.slots[i]
		marked, long := q.ShortTerm|q.LongTerm, q.LongTerm != 0
		if !q.Occupied || marked == 0 {
			continue
		}
		r := q.ref(i, marked, long)
		if !long {
			r.PicNum = c.frameNumWrap(q.FrameNum)
		} else {
			r.PicNum = int32(q.LongTermFrameIdx)
		}
		p.References = append(p.References, r)
	}
	t.open = true
	return nil
}

func (q *slot) ref(i int, fields Fields, long bool) Ref {
	r := Ref{Slot: i, Fields: fields, LongTerm: long, NonExisting: q.NonExisting, FrameNum: q.FrameNum,
		TopOrderCnt: q.TopOrderCnt, BottomOrderCnt: q.BottomOrderCnt}
	if long {
		r.LongTermFrameIdx = q.LongTermFrameIdx
	}
	return r
}

// frameNumWrap is FrameNumWrap of clause 8.2.4.1.
func (c *current) frameNumWrap(frameNum uint32) int32 {
	if frameNum > c.frameNum {
		return int32(frameNum) - int32(c.maxFrameNum)
	}
	return int32(frameNum)
}

// orderCnt is PicOrderCnt of the current picture.
func (c *current) orderCnt() int32 {
	switch c.fields {
	case TopField:
		return c.top
	case BottomField:
		return c.bottom
	}
	return min(c.top, c.bottom)
}

// cycleSums appends to dst, for each entry of offset_for_ref_frame, the sum of
// the entries up to and including it.
func cycleSums(dst []int64, offsets []int32) []int64 {
	var sum int64
	for _, v := range offsets {
		sum += int64(v)
		dst = append(dst, sum)
	}
	return dst
}

// orderCounts is clause 8.2.1, with the cycleSums of the sequence. Arithmetic
// that a conforming stream cannot drive out of 32 bits wraps.
func (t *Tracker) orderCounts(h *SliceHeader, sums []int64) {
	s, c := h.SPS, &t.cur
	var top, bottom int64
	if !h.IDR() {
		c.offset = t.prevFrameNumOff
		if t.prevFrameNum > h.FrameNum {
			c.offset += int64(c.maxFrameNum)
		}
	}
	// The offset only ever matters modulo 32 bits.
	c.offset = int64(int32(c.offset))
	switch s.PicOrderCntType {
	case 0:
		prevMsb, prevLsb := t.prevMsb, t.prevLsb
		if h.IDR() {
			prevMsb, prevLsb = 0, 0
		}
		maxLsb, lsb := int64(s.MaxPicOrderCntLsb()), int64(h.PicOrderCntLsb)
		msb := prevMsb
		if lsb < prevLsb && prevLsb-lsb >= maxLsb/2 {
			msb += maxLsb
		} else if lsb > prevLsb && lsb-prevLsb > maxLsb/2 {
			msb -= maxLsb
		}
		c.msb, c.lsb = int64(int32(msb)), lsb
		top = c.msb + lsb
		bottom = top
		if !h.FieldPic {
			bottom = top + int64(h.DeltaPicOrderCntBottom)
		}
	case 1:
		n := int64(len(sums))
		var abs, expected int64
		if n != 0 {
			abs = c.offset + int64(h.FrameNum)
		}
		if !c.reference && abs > 0 {
			abs--
		}
		if abs > 0 {
			expected = (abs-1)/n*sums[n-1] + sums[(abs-1)%n]
		}
		if !c.reference {
			expected += int64(s.OffsetForNonRefPic)
		}
		switch {
		case !h.FieldPic:
			top = expected + int64(h.DeltaPicOrderCnt[0])
			bottom = top + int64(s.OffsetForTopToBottomField) + int64(h.DeltaPicOrderCnt[1])
		case !h.BottomField:
			top = expected + int64(h.DeltaPicOrderCnt[0])
		default:
			bottom = expected + int64(s.OffsetForTopToBottomField) + int64(h.DeltaPicOrderCnt[0])
		}
	default:
		if !h.IDR() {
			top = 2 * (c.offset + int64(h.FrameNum))
			if !c.reference {
				top--
			}
		}
		bottom = top
	}
	c.top, c.bottom = int32(top), int32(bottom)
	if c.fields == TopField {
		c.bottom = 0
	} else if c.fields == BottomField {
		c.top = 0
	}
}

// gap is clauses 8.2.5.2 and C.4.2: frame_num skipped values.
func (t *Tracker) gap(s *SPS, frameNum uint32, sums []int64, p *Picture) {
	m := s.MaxFrameNum()
	prev := t.prevRefFrameNum % m
	if frameNum == prev || frameNum == (prev+1)%m {
		return
	}
	missing := int((frameNum - prev - 1) & (m - 1))
	if !s.GapsInFrameNumValueAllowed {
		p.MissingFrames = missing
		t.prevRefFrameNum = (frameNum - 1) & (m - 1)
		return
	}
	// Each frame made up pushes an older one out, so after as many as the
	// buffer and the reference window hold, more of them change nothing: make
	// only the last ones.
	maxRefs := max(s.MaxNumRefFrames, 1)
	n := min(missing, t.dpbSize+maxRefs+1)
	// The current picture and a slice header of each frame made up differ only
	// in frame_num, and both are large: they are set up once.
	t.cur = current{maxFrameNum: m, maxRefs: maxRefs, fields: BothFields, reference: true}
	h := SliceHeader{NALRefIDC: 1, NALType: NALSlice, SPS: s}
	for k := n; k > 0; k-- {
		num := (frameNum - uint32(k)) & (m - 1)
		t.cur.frameNum, h.FrameNum = num, num
		t.slidingWindow(-1, &p.Freed)
		i := t.freeFrame(&p.Output, &p.Freed)
		t.age++
		q := &t.slots[i]
		*q = slot{Slot: Slot{Occupied: true, Fields: BothFields, ShortTerm: BothFields, NonExisting: true, FrameNum: num}, age: t.age}
		if t.prevFrameNum > num {
			t.prevFrameNumOff = int64(int32(t.prevFrameNumOff + int64(m)))
		}
		t.prevFrameNum, t.prevRefFrameNum = num, num
		if s.PicOrderCntType != 0 {
			t.orderCounts(&h, sums)
			q.TopOrderCnt, q.BottomOrderCnt = t.cur.top, t.cur.bottom
		}
	}
	for i := range t.slots {
		if t.slots[i].Occupied && t.slots[i].NonExisting && int((frameNum-t.slots[i].FrameNum)&(m-1)) <= n {
			p.NonExisting = append(p.NonExisting, i)
		}
	}
}

// End finishes the picture: it marks references (clause 8.2.5), stores the
// picture and says which pictures are now due (C.4). It returns an error only
// without a Begin.
func (t *Tracker) End(d *Done) error {
	if !t.open {
		return formatError("End without a Begin")
	}
	t.open = false
	*d = Done{Output: d.Output[:0], Freed: d.Freed[:0]}
	c := &t.cur
	q := &t.slots[c.slot]
	if !c.second {
		*q = slot{}
	}
	longTerm := false
	switch {
	case !c.reference:
	case c.idr && !c.second:
		// Clause 8.2.5.1.
		t.maxLongTerm = -1
		if c.longTermRef {
			t.maxLongTerm, longTerm = 0, true
			q.LongTermFrameIdx = 0
		}
	case c.adaptive && !c.idr:
		longTerm = t.memoryManagement(&d.Freed)
	default:
		if !(c.second && q.ShortTerm != 0) {
			t.slidingWindow(c.slot, &d.Freed)
		}
	}
	if c.mmco5 {
		temp := c.orderCnt()
		if c.fields&TopField != 0 {
			c.top -= temp
		}
		if c.fields&BottomField != 0 {
			c.bottom -= temp
		}
		c.frameNum = 0
		// Clause C.4.4: what waits is output before the counts restart.
		for t.bump(c.slot, &d.Output, &d.Freed) {
		}
		if t.recovery.reached {
			t.recovery = recovery{}
		}
	}

	t.age++
	if !c.second {
		q.age = t.age
	}
	q.Occupied, q.NeedOutput = true, true
	q.Fields |= c.fields
	q.FrameNum = c.frameNum
	if c.fields&TopField != 0 {
		q.TopOrderCnt = c.top
	}
	if c.fields&BottomField != 0 {
		q.BottomOrderCnt = c.bottom
	}
	if c.reference {
		if longTerm {
			q.LongTerm |= c.fields
			q.ShortTerm &^= c.fields
		} else {
			q.ShortTerm |= c.fields
		}
		t.limitReferences(c.slot, &d.Freed)
	}
	missing := max(c.inLists+c.noTarget, c.lost)
	q.broken = q.broken || c.unrecovered || missing > 0

	if c.fields != BothFields && !c.second {
		t.pending, t.pendingField, t.pendingNum, t.pendingRef = c.slot, c.fields, c.frameNum, c.reference
	} else {
		t.pending = -1
	}
	for i := range t.slots {
		if o := &t.slots[i]; o.Occupied && !o.NeedOutput && o.ShortTerm|o.LongTerm == 0 && i != t.pending {
			t.free(i, &d.Freed)
		}
	}
	// Keep within the buffer size, then within the reorder depth.
	for t.count(false) > t.dpbSize {
		if !t.bumpUnlessPending(&d.Output, &d.Freed) {
			if t.count(true) == 0 {
				t.evict(c.slot, &d.Freed)
				continue
			}
			break
		}
	}
	for t.count(true) > t.reorder && t.bumpUnlessPending(&d.Output, &d.Freed) {
	}

	if c.reference {
		t.prevRefFrameNum = c.frameNum
		if c.type0 {
			switch {
			case !c.mmco5:
				t.prevMsb, t.prevLsb = c.msb, c.lsb
			case c.fields != BottomField:
				t.prevMsb, t.prevLsb = 0, int64(c.top)
			default:
				t.prevMsb, t.prevLsb = 0, 0
			}
		}
	}
	t.prevFrameNum, t.prevFrameNumOff = c.frameNum, c.offset
	if c.mmco5 {
		t.prevFrameNumOff = 0
	}
	t.started = true

	d.Slot, d.Held = c.slot, q.Occupied
	d.TopOrderCnt, d.BottomOrderCnt, d.MissingRefs = c.top, c.bottom, missing
	return nil
}

// Flush ends the stream: it appends to dst every picture still waiting, in
// output order, and resets the tracker.
func (t *Tracker) Flush(dst []Output) []Output {
	if t.open {
		var d Done
		_ = t.End(&d)
		dst = append(dst, d.Output...)
	}
	var freed [MaxSlots]int
	f := freed[:0]
	t.flushAll(&dst, &f)
	t.Reset()
	return dst
}

// slidingWindow is clause 8.2.5.3, sparing the slot of the current picture.
func (t *Tracker) slidingWindow(spare int, freed *[]int) {
	for t.references(spare) >= t.cur.maxRefs {
		if !t.dropOldest(spare, freed) {
			return
		}
	}
}

func (t *Tracker) limitReferences(spare int, freed *[]int) {
	for t.references(-1) > t.cur.maxRefs {
		if !t.dropOldest(spare, freed) {
			return
		}
	}
}

// references counts the frames with a field marked as reference.
func (t *Tracker) references(spare int) int {
	n := 0
	for i := range t.slots {
		if i != spare && t.slots[i].ShortTerm|t.slots[i].LongTerm != 0 {
			n++
		}
	}
	return n
}

// dropOldest unmarks the short-term reference with the smallest FrameNumWrap,
// or, in a damaged stream that has only long-term ones, the long-term
// reference with the smallest index.
func (t *Tracker) dropOldest(spare int, freed *[]int) bool {
	best, long := -1, -1
	for i := range t.slots {
		q := &t.slots[i]
		switch {
		case i == spare:
		case q.ShortTerm != 0:
			if best < 0 || t.cur.frameNumWrap(q.FrameNum) < t.cur.frameNumWrap(t.slots[best].FrameNum) {
				best = i
			}
		case q.LongTerm != 0:
			if long < 0 || q.LongTermFrameIdx < t.slots[long].LongTermFrameIdx {
				long = i
			}
		}
	}
	if best < 0 {
		best = long
	}
	if best < 0 {
		return false
	}
	t.unmark(best, BothFields, freed)
	return true
}

// unmark marks fields of a slot as unused for reference, and empties a slot
// that nothing needs any more.
func (t *Tracker) unmark(i int, fields Fields, freed *[]int) {
	q := &t.slots[i]
	q.ShortTerm &^= fields
	q.LongTerm &^= fields
	if q.Occupied && q.ShortTerm|q.LongTerm == 0 && !q.NeedOutput && !(t.open && i == t.cur.slot) && i != t.pending {
		t.free(i, freed)
	}
}

func (t *Tracker) free(i int, freed *[]int) {
	t.slots[i] = slot{}
	*freed = append(*freed, i)
}

// findPicNum returns the slot and fields that PicNum, or LongTermPicNum with
// long set, names for the current picture (clause 8.2.4.1), or -1.
func (t *Tracker) findPicNum(picNum int32, long bool) (int, Fields) {
	c := &t.cur
	fields, num := BothFields, picNum
	if c.fields != BothFields {
		// Odd numbers are fields of the current parity.
		fields = c.fields
		if picNum&1 == 0 {
			fields ^= BothFields
		}
		num = picNum >> 1
	}
	for i := range t.slots {
		q := &t.slots[i]
		if !long && q.ShortTerm&fields == fields && c.frameNumWrap(q.FrameNum) == num ||
			long && q.LongTerm&fields == fields && int32(q.LongTermFrameIdx) == num {
			return i, fields
		}
	}
	return -1, fields
}

// memoryManagement is clause 8.2.5.4. It reports whether the current picture
// became a long-term reference.
func (t *Tracker) memoryManagement(freed *[]int) (currentLong bool) {
	c := &t.cur
	currPicNum := int32(c.frameNum)
	if c.fields != BothFields {
		currPicNum = 2*currPicNum + 1
	}
	for _, op := range c.mmco[:c.nmmco] {
		switch op.Operation {
		case 1, 3:
			i, fields := t.findPicNum(currPicNum-int32(op.DifferenceOfPicNumsMinus1)-1, false)
			if i < 0 {
				c.noTarget++
				continue
			}
			if op.Operation == 1 {
				t.unmark(i, fields, freed)
				continue
			}
			idx := int(op.LongTermFrameIdx)
			if idx > t.maxLongTerm {
				c.noTarget++
				continue
			}
			t.releaseIndex(idx, i, freed)
			q := &t.slots[i]
			if q.LongTerm != 0 && q.LongTermFrameIdx != idx {
				t.unmark(i, q.LongTerm&^fields, freed)
			}
			q.ShortTerm &^= fields
			q.LongTerm |= fields
			q.LongTermFrameIdx = idx
		case 2:
			i, fields := t.findPicNum(int32(op.LongTermPicNum), true)
			if i < 0 {
				c.noTarget++
				continue
			}
			t.unmark(i, fields, freed)
		case 4:
			t.maxLongTerm = int(op.MaxLongTermFrameIdxPlus1) - 1
			for i := range t.slots {
				if q := &t.slots[i]; q.LongTerm != 0 && q.LongTermFrameIdx > t.maxLongTerm {
					t.unmark(i, q.LongTerm, freed)
				}
			}
		case 5:
			for i := range t.slots {
				if t.slots[i].ShortTerm|t.slots[i].LongTerm != 0 {
					t.unmark(i, BothFields, freed)
				}
			}
			t.maxLongTerm, currentLong = -1, false
		case 6:
			idx := int(op.LongTermFrameIdx)
			if idx > t.maxLongTerm {
				c.noTarget++
				continue
			}
			spare := -1
			if c.second {
				spare = c.slot
			}
			t.releaseIndex(idx, spare, freed)
			if c.second {
				q := &t.slots[c.slot]
				if q.LongTerm != 0 && q.LongTermFrameIdx != idx {
					t.unmark(c.slot, q.LongTerm, freed)
				}
			}
			t.slots[c.slot].LongTermFrameIdx = idx
			currentLong = true
		}
	}
	return currentLong
}

// releaseIndex takes a LongTermFrameIdx away from every frame but keep.
func (t *Tracker) releaseIndex(idx, keep int, freed *[]int) {
	for i := range t.slots {
		if q := &t.slots[i]; i != keep && q.LongTerm != 0 && q.LongTermFrameIdx == idx {
			t.unmark(i, q.LongTerm, freed)
		}
	}
}

// count returns the number of occupied slots, or of those awaiting output.
func (t *Tracker) count(waiting bool) int {
	n := 0
	for i := range t.slots {
		if q := &t.slots[i]; q.Occupied && (!waiting || q.NeedOutput) {
			n++
		}
	}
	return n
}

// next returns the slot whose picture is due first, leaving out spare, or -1.
func (t *Tracker) next(spare int) int {
	best := -1
	var bestCnt int32
	for i := range t.slots {
		q := &t.slots[i]
		if i == spare || !q.Occupied || !q.NeedOutput {
			continue
		}
		cnt := q.orderCnt()
		if best < 0 || cnt < bestCnt || cnt == bestCnt && q.age < t.slots[best].age {
			best, bestCnt = i, cnt
		}
	}
	return best
}

// orderCnt is PicOrderCnt of what the slot holds.
func (q *slot) orderCnt() int32 {
	switch q.Fields {
	case TopField:
		return q.TopOrderCnt
	case BottomField:
		return q.BottomOrderCnt
	}
	return min(q.TopOrderCnt, q.BottomOrderCnt)
}

func (t *Tracker) output(i int, out *[]Output, freed *[]int) {
	q := &t.slots[i]
	*out = append(*out, Output{Slot: i, Fields: q.Fields, TopOrderCnt: q.TopOrderCnt, BottomOrderCnt: q.BottomOrderCnt, Broken: q.broken})
	q.NeedOutput = false
	if q.ShortTerm|q.LongTerm == 0 && i != t.pending {
		t.free(i, freed)
	}
}

// bump outputs the picture due first, apart from the one in spare.
func (t *Tracker) bump(spare int, out *[]Output, freed *[]int) bool {
	i := t.next(spare)
	if i < 0 {
		return false
	}
	t.output(i, out, freed)
	return true
}

// bumpUnlessPending outputs the picture due first unless it is a first field
// that still awaits its second.
func (t *Tracker) bumpUnlessPending(out *[]Output, freed *[]int) bool {
	i := t.next(-1)
	if i < 0 || i == t.pending {
		return false
	}
	t.output(i, out, freed)
	return true
}

func (t *Tracker) flushAll(out *[]Output, freed *[]int) {
	t.pending = -1
	for t.bump(-1, out, freed) {
	}
	for i := range t.slots {
		if t.slots[i].Occupied {
			t.free(i, freed)
		}
	}
}

// evict drops a reference of a stream that holds more than its buffer allows.
func (t *Tracker) evict(spare int, freed *[]int) {
	if !t.dropOldest(spare, freed) {
		for i := range t.slots {
			if i != spare && t.slots[i].Occupied {
				t.free(i, freed)
				return
			}
		}
	}
}

// freeSlot returns a slot for the current picture, making one if the buffer is
// full.
func (t *Tracker) freeSlot(out *[]Output, freed *[]int) int {
	for {
		for i := 0; i <= t.dpbSize; i++ {
			if !t.slots[i].Occupied {
				return i
			}
		}
		if !t.bump(-1, out, freed) {
			t.evict(-1, freed)
		}
	}
}

// freeFrame makes room for a frame stored in the buffer itself.
func (t *Tracker) freeFrame(out *[]Output, freed *[]int) int {
	for t.count(false) >= t.dpbSize {
		if !t.bump(-1, out, freed) {
			t.evict(-1, freed)
		}
	}
	return t.freeSlot(out, freed)
}
