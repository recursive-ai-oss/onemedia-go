package h265

// MaxSlots is the largest number of slots a [Tracker] uses: 16 pictures of
// decoded picture buffer and one more, so that there is room whatever a damaged
// stream asks for.
const MaxSlots = 17

// Slot is the state of one position of the decoded picture buffer.
type Slot struct {
	Occupied bool
	// ShortTerm and LongTerm say how the picture is marked for reference.
	// Neither is set for a picture only waiting for output.
	ShortTerm, LongTerm bool
	NeedOutput          bool
	// NonExisting marks a picture made up for a missing reference (clause
	// 8.3.3): nothing was decoded into it.
	NonExisting bool
	PicOrderCnt int32 // PicOrderCntVal
}

type slot struct {
	Slot
	broken    bool // Output.Broken
	damaged   bool // passes Broken on to the pictures that refer to it
	picStruct uint8
	latency   uint32 // PicLatencyCount
	age       uint64 // decoding order
}

// Ref is one reference picture of the current picture.
type Ref struct {
	// Slot is where the picture is held, or -1 for "no reference picture",
	// which only happens when a stream names more pictures than a buffer
	// holds.
	Slot        int
	PicOrderCnt int32 // PicOrderCntVal
	LongTerm    bool  // used for long-term reference
	NonExisting bool  // see [Slot.NonExisting]
}

var noRef = Ref{Slot: -1}

// Output is a picture to show: the next in output order. The caller takes it
// from its slot before the slot is decoded into again.
type Output struct {
	Slot        int
	PicOrderCnt int32
	// Broken reports that the picture was decoded with a missing or broken
	// reference, or precedes in output the point where decoding recovers. A
	// player may choose not to show it.
	Broken bool
	// PicStruct is pic_struct of the picture's timing message, which says how
	// to show it (Table D.2): 0, a progressive frame, when none was given.
	PicStruct uint8
}

// Picture is what [Tracker.Begin] says about the picture to decode. Its slices
// are reused by the next call with the same Picture.
type Picture struct {
	// Skip reports a RASL picture whose references precede the point decoding
	// started from (clause 8.1.3): do not decode it. Call End as for any
	// picture. Slot is -1.
	Skip bool
	// Slot is where to decode to.
	Slot int
	// NumSlots is how many slots the stream uses, numbered from 0: the size
	// of the decoded picture buffer and one more. It changes only when
	// NewSequence is set.
	NumSlots int
	// NewSequence is set on the first picture and whenever the stream format
	// differs from that of the picture before: general_profile_idc,
	// general_tier_flag, general_level_idc, chroma_format_idc, either bit
	// depth, the coded size or NumSlots. Every picture held before has been
	// put in Output or dropped (and listed in Freed), so everything made for
	// the stream, buffers and decoder alike, may be made anew once Output is
	// taken. The pictures in that Output belong to the old format: their size
	// and cropping are those of the sequence parameter set they were decoded
	// with. A skipped picture never sets it.
	NewSequence bool
	// NewSize is set on the first picture and when the coded size differs from
	// that of the picture before. In H.265 it comes only with NewSequence.
	NewSize bool
	IRAP    bool // an intra random access point picture
	IDR     bool // an IDR picture
	// NoRaslOutput is NoRaslOutputFlag, set on an IRAP picture that starts a
	// coded video sequence.
	NoRaslOutput bool
	// SubLayerNonRef marks a picture that no picture of its temporal
	// sub-layer refers to. In the highest sub-layer it may be dropped.
	SubLayerNonRef bool
	TemporalID     uint8 // TemporalId
	PicOrderCnt    int32 // PicOrderCntVal

	// The reference picture sets of clause 8.3.2 that the picture may use:
	// RefPicSetStCurrBefore, RefPicSetStCurrAfter and RefPicSetLtCurr, in
	// their order.
	StCurrBefore []Ref
	StCurrAfter  []Ref
	LtCurr       []Ref
	// References are all pictures marked for reference once the sets are
	// applied, by slot: those above and those kept for later pictures.
	References []Ref
	// NonExisting lists slots filled by this call with pictures that stand
	// for missing references. Nothing is decoded into them; fill them with
	// mid grey (clause 8.3.3.2), after taking Output.
	NonExisting []int
	// MissingRefs is the number of pictures of the three sets above that were
	// not in the buffer.
	MissingRefs int
	// Broken is [Output.Broken] as it will be for this picture.
	Broken bool
	// Output are pictures to take, in order, before decoding this one.
	Output []Output
	// Freed lists the slots this call emptied. A slot in Output and Freed is
	// free once its picture is taken.
	Freed []int
}

// Done is what [Tracker.End] says once a picture has been decoded. Its slices
// are reused by the next call with the same Done.
type Done struct {
	// Output are pictures to take, in order. They may include the one just
	// decoded.
	Output []Output
	// Freed lists the slots this call emptied.
	Freed []int
	// Slot is the slot of the picture, -1 if it was skipped, and Held whether
	// the buffer still holds it.
	Slot int
	Held bool
}

// RefLists are RefPicList0 and RefPicList1 of one slice (clause 8.3.4). Their
// slices are reused by the next call with the same RefLists.
type RefLists struct {
	L0, L1 []Ref
}

// Tracker runs the reference picture logic of H.265 over the pictures of a
// stream in decoding order: order counts (clause 8.3.1), reference picture
// sets (8.3.2), reference lists (8.3.4) and output order (C.5.2), with every
// temporal sub-layer decoded. It holds slot numbers, never pixels. The zero
// value is ready to use.
//
// For each picture call Begin with the header of its first slice segment,
// RefLists for each segment, and End. A slot number names a position of the
// buffer, not a piece of memory: a caller may bind other memory to a slot each
// time Begin picks it, so that pictures still on screen stay untouched.
//
// No input makes the tracker fail once a header has parsed: losses,
// contradictions and new parameter sets are reported in [Picture].
type Tracker struct {
	slots    [MaxSlots]slot
	sequence sequence

	started  bool // a picture has begun since Reset
	open     bool
	eos      bool // an end of sequence came before the next picture
	skipRASL bool // NoRaslOutputFlag of the last IRAP picture
	age      uint64

	prevPOC int32 // PicOrderCntVal of prevTid0Pic

	recovering    bool // decoding started at a recovery point message
	recovered     bool // a picture at recoveryPOC or later has begun
	recoveryPOC   int32
	recoveryPoint RecoveryPoint
	haveRecovery  bool
	timing        PicTiming

	cur current
}

type sequence struct {
	width, height, chroma, depthLuma, depthChroma, size int
	profile, level                                      uint8
	tier                                                bool
}

type current struct {
	skip    bool
	slot    int
	poc     int32
	tid0    bool // may serve as prevTid0Pic
	output  bool // PicOutputFlag
	broken  bool
	damaged bool
	reorder int
	latency uint64         // SpsMaxLatencyPictures, 0 for no limit
	sets    [3][maxSet]Ref // before, after, long-term
	nsets   [3]int
}

// maxSet is the largest number of pictures one set of the current picture has:
// a short-term side or the long-term entries.
const maxSet = maxDpbSize

const (
	setBefore = iota
	setAfter
	setLong
)

// Reset drops every picture and forgets the stream, as before a seek. Nothing
// is output.
func (t *Tracker) Reset() { *t = Tracker{} }

// EndOfSequence tells the tracker of an end of sequence or end of bitstream
// NAL unit: the next picture starts a coded video sequence.
func (t *Tracker) EndOfSequence() { t.eos = true }

// NumSlots is how many slots the stream uses, or 0 before the first picture.
func (t *Tracker) NumSlots() int {
	if !t.started {
		return 0
	}
	return t.sequence.size + 1
}

// Slot returns the state of slot i, the zero value when i is out of range.
func (t *Tracker) Slot(i int) Slot {
	if i < 0 || i >= MaxSlots {
		return Slot{}
	}
	return t.slots[i].Slot
}

// RecoveryPoint gives the tracker the recovery point message of the access unit
// about to begin. It matters when that picture is the first after a Reset and
// is not an IRAP picture: pictures are then Broken until the one recovery_poc_cnt
// further on in output order, and whole from there. Without a message a picture
// is Broken only while it depends on a missing one.
func (t *Tracker) RecoveryPoint(rp RecoveryPoint) {
	t.recoveryPoint, t.haveRecovery = rp, true
}

// PicTiming gives the tracker the picture timing message of the access unit
// about to begin. It is handed on with the picture's [Output].
func (t *Tracker) PicTiming(pt PicTiming) { t.timing = pt }

// Begin starts a picture from the header of its first slice segment: it applies
// the picture's reference picture sets, outputs the pictures that are due and
// places the picture in a slot. It returns an error when h was not filled by a
// Parser or the previous picture has not ended.
func (t *Tracker) Begin(h *SliceHeader, p *Picture) error {
	if h.SPS == nil || h.PPS == nil {
		return formatError("Begin without a parsed slice segment header")
	}
	if t.open {
		return formatError("Begin before the End of the previous picture")
	}
	*p = Picture{
		StCurrBefore: p.StCurrBefore[:0], StCurrAfter: p.StCurrAfter[:0], LtCurr: p.LtCurr[:0],
		References: p.References[:0], NonExisting: p.NonExisting[:0], Output: p.Output[:0], Freed: p.Freed[:0],
	}
	type_, sps := h.NALType, h.SPS
	irap := type_.IsIRAP()
	noRasl := irap && (type_.IsIDR() || type_.IsBLA() || !t.started || t.eos)
	p.IRAP, p.IDR, p.NoRaslOutput = irap, type_.IsIDR(), noRasl
	p.SubLayerNonRef, p.TemporalID = type_.IsSubLayerNonRef(), h.TemporalID
	timing := t.timing
	t.timing = PicTiming{}

	if type_.IsRASL() && t.skipRASL {
		p.Skip, p.Slot, p.NumSlots = true, -1, t.NumSlots()
		t.cur = current{skip: true, slot: -1}
		t.open, t.haveRecovery = true, false
		return nil
	}

	seq := sequence{sps.PicWidthInLumaSamples, sps.PicHeightInLumaSamples, sps.ChromaFormatIDC,
		sps.BitDepthLuma(), sps.BitDepthChroma(), min(max(sps.DPBSize(), 1), maxDpbSize),
		sps.ProfileTierLevel.General.ProfileIDC, sps.ProfileTierLevel.LevelIDC, sps.ProfileTierLevel.General.TierFlag}
	// Flushing below forgets the sequence before, so compare first.
	p.NewSize = !t.started || seq.width != t.sequence.width || seq.height != t.sequence.height
	if t.started && seq != t.sequence {
		p.NewSequence = true
		if !noRasl {
			// A new format without the start of a sequence: end the old
			// one here.
			t.flushAll(&p.Output, &p.Freed)
			t.started = false
		}
	}
	fresh := !t.started
	if fresh {
		p.NewSequence = true
	}
	if noRasl && !fresh {
		// Clause C.5.2.2: the sequence before ends.
		if type_ == NALCRA || h.NoOutputOfPriorPics {
			for i := range t.slots {
				if t.slots[i].Occupied {
					t.free(i, &p.Freed)
				}
			}
		} else {
			t.flushAll(&p.Output, &p.Freed)
		}
	}
	t.sequence, t.eos = seq, false
	if irap {
		t.skipRASL = noRasl
	}

	// Clause 8.3.1. Arithmetic that a conforming stream cannot drive out of 32
	// bits wraps.
	maxLsb := sps.MaxPicOrderCntLsb()
	lsb := int32(h.PicOrderCntLsb) & (maxLsb - 1)
	var msb int32
	if fresh {
		// Clause D.3.8: decoding that starts here counts from 0.
		t.prevPOC = 0
	}
	if !noRasl {
		prevLsb := t.prevPOC & (maxLsb - 1)
		msb = t.prevPOC - prevLsb
		if lsb < prevLsb && prevLsb-lsb >= maxLsb/2 {
			msb += maxLsb
		} else if lsb > prevLsb && lsb-prevLsb > maxLsb/2 {
			msb -= maxLsb
		}
	}
	poc := msb + lsb

	c := &t.cur
	*c = current{
		poc: poc, output: h.PicOutput,
		tid0:    h.TemporalID == 0 && !type_.IsRASL() && !type_.IsRADL() && !type_.IsSubLayerNonRef(),
		reorder: sps.ReorderPics(),
	}
	if o := sps.SubLayerOrdering[sps.MaxSubLayersMinus1]; o.MaxLatencyIncreasePlus1 != 0 {
		c.latency = uint64(o.MaxNumReorderPics) + uint64(o.MaxLatencyIncreasePlus1) - 1
	}
	t.started = true

	switch {
	case noRasl:
		t.recovering = false
	case fresh:
		t.recovering, t.recovered = t.haveRecovery, false
		t.recoveryPOC = poc + t.recoveryPoint.RecoveryPocCnt
	}
	t.haveRecovery = false

	missing := t.applyRefPicSets(h, noRasl, p)

	// Clause C.5.2.2: empty what is neither waiting nor referred to, then
	// output until there is room.
	for i := range t.slots {
		if q := &t.slots[i]; q.Occupied && !q.NeedOutput && !q.ShortTerm && !q.LongTerm {
			t.free(i, &p.Freed)
		}
	}
	for !noRasl && (t.due(c) || t.count(false) >= seq.size) {
		if !t.bump(&p.Output, &p.Freed) {
			break
		}
	}

	c.slot = t.freeSlot(&p.Output, &p.Freed)
	t.slots[c.slot] = slot{Slot: Slot{Occupied: true, PicOrderCnt: poc}}
	if missing {
		t.generate(h, p)
	}

	for k := range c.sets {
		for _, r := range c.sets[k][:c.nsets[k]] {
			if r.Slot >= 0 && t.slots[r.Slot].damaged {
				c.damaged = true
			}
			switch k {
			case setBefore:
				p.StCurrBefore = append(p.StCurrBefore, r)
			case setAfter:
				p.StCurrAfter = append(p.StCurrAfter, r)
			default:
				p.LtCurr = append(p.LtCurr, r)
			}
		}
	}
	if p.MissingRefs > 0 {
		c.damaged = true
	}
	if t.recovering && !t.recovered && poc >= t.recoveryPOC {
		// Clause D.3.8: pictures are whole from the recovery point on in
		// output order, whatever they refer to. Those that precede it stay
		// Broken while they wait for output.
		t.recovered, c.damaged = true, p.MissingRefs > 0
		for i := range t.slots {
			if q := &t.slots[i]; !q.NonExisting {
				q.damaged = false
				q.broken = q.broken && q.PicOrderCnt < t.recoveryPOC
			}
		}
	}
	c.broken = c.damaged || t.recovering && poc < t.recoveryPOC
	q := &t.slots[c.slot]
	q.broken, q.damaged, q.picStruct = c.broken, c.damaged, timing.PicStruct
	p.Slot, p.NumSlots, p.PicOrderCnt, p.Broken = c.slot, seq.size+1, poc, c.broken
	for i := range t.slots {
		if q := &t.slots[i]; i != c.slot && q.Occupied && (q.ShortTerm || q.LongTerm) {
			p.References = append(p.References, Ref{i, q.PicOrderCnt, q.LongTerm, q.NonExisting})
		}
	}
	t.open = true
	return nil
}

// applyRefPicSets is clause 8.3.2: it marks every picture held as short-term,
// long-term or unused, and fills the three sets of the current picture. It
// reports whether one of them has a picture that is not held; its Slot is then
// -1 and MissingRefs counts it.
func (t *Tracker) applyRefPicSets(h *SliceHeader, noRasl bool, p *Picture) (missing bool) {
	c := &t.cur
	if noRasl {
		for i := range t.slots {
			t.slots[i].ShortTerm, t.slots[i].LongTerm = false, false
		}
	}
	if h.NALType.IsIDR() {
		for i := range t.slots {
			t.slots[i].ShortTerm, t.slots[i].LongTerm = false, false
		}
		return false
	}
	maxLsb := h.SPS.MaxPicOrderCntLsb()
	var long, short [MaxSlots]bool
	// add puts the reference to the picture in slot i, or to none, in set k.
	add := func(k, i int, poc int32, isLong bool) {
		if c.nsets[k] == maxSet {
			return
		}
		r := Ref{Slot: i, PicOrderCnt: poc, LongTerm: isLong}
		if i >= 0 {
			r.PicOrderCnt, r.NonExisting = t.slots[i].PicOrderCnt, t.slots[i].NonExisting
		} else {
			missing = true
			p.MissingRefs++
		}
		c.sets[k][c.nsets[k]] = r
		c.nsets[k]++
	}

	// The long-term pictures first: they may be marked short-term until now.
	for _, l := range h.LongTerm[:h.NumLongTermSps+h.NumLongTermPics] {
		poc, mask := int32(l.PocLsbLt), maxLsb-1
		if l.DeltaPocMsbPresent {
			poc += c.poc - int32(l.DeltaPocMsbCycleTotal)*maxLsb - c.poc&(maxLsb-1)
			mask = -1
		}
		found := -1
		for i := range t.slots {
			q := &t.slots[i]
			if q.Occupied && (q.ShortTerm || q.LongTerm) && !long[i] && q.PicOrderCnt&mask == poc {
				found = i
				break
			}
		}
		if found >= 0 {
			long[found] = true
		}
		if l.UsedByCurrPicLt {
			add(setLong, found, poc, true)
		}
	}
	s := &h.ShortTermRefPicSet
	shortTerm := func(k int, poc int32, used bool) {
		found := -1
		for i := range t.slots {
			q := &t.slots[i]
			if q.Occupied && q.ShortTerm && !long[i] && !short[i] && q.PicOrderCnt == poc {
				found = i
				break
			}
		}
		if found >= 0 {
			short[found] = true
		}
		if used {
			add(k, found, poc, false)
		}
	}
	for i := range s.NumNegativePics {
		shortTerm(setBefore, c.poc+s.DeltaPocS0[i], s.UsedByCurrPicS0[i])
	}
	for i := range s.NumPositivePics {
		shortTerm(setAfter, c.poc+s.DeltaPocS1[i], s.UsedByCurrPicS1[i])
	}
	for i := range t.slots {
		t.slots[i].ShortTerm, t.slots[i].LongTerm = short[i], long[i]
	}
	return missing
}

// generate is clause 8.3.3 for the pictures of the three sets that are not
// held: each gets a slot, marked as the set says and never output.
func (t *Tracker) generate(h *SliceHeader, p *Picture) {
	c := &t.cur
	for k := range c.sets {
		for j := range c.sets[k][:c.nsets[k]] {
			r := &c.sets[k][j]
			if r.Slot >= 0 {
				continue
			}
			i := t.emptySlot()
			for i < 0 && t.bump(&p.Output, &p.Freed) {
				i = t.emptySlot()
			}
			if i < 0 {
				continue // every slot is a reference: none to give
			}
			t.age++
			t.slots[i] = slot{Slot: Slot{Occupied: true, ShortTerm: k != setLong, LongTerm: k == setLong,
				NonExisting: true, PicOrderCnt: r.PicOrderCnt}, broken: true, damaged: true, age: t.age}
			r.Slot, r.NonExisting = i, true
			p.NonExisting = append(p.NonExisting, i)
		}
	}
}

func (t *Tracker) emptySlot() int {
	for i := range t.sequence.size + 1 {
		if !t.slots[i].Occupied {
			return i
		}
	}
	return -1
}

// freeSlot returns an empty slot for the current picture, making one by output
// and then, when every slot is a reference, by dropping the oldest.
func (t *Tracker) freeSlot(out *[]Output, freed *[]int) int {
	for {
		if i := t.emptySlot(); i >= 0 {
			return i
		}
		if !t.bump(out, freed) {
			break
		}
	}
	oldest := 0
	for i := range t.sequence.size + 1 {
		if t.slots[i].age < t.slots[oldest].age {
			oldest = i
		}
	}
	t.free(oldest, freed)
	for k := range t.cur.sets {
		for j := range t.cur.sets[k][:t.cur.nsets[k]] {
			if r := &t.cur.sets[k][j]; r.Slot == oldest {
				r.Slot = -1
			}
		}
	}
	return oldest
}

func (t *Tracker) free(i int, freed *[]int) {
	t.slots[i] = slot{}
	*freed = append(*freed, i)
}

// count is the number of pictures held, or of those waiting for output.
func (t *Tracker) count(waiting bool) int {
	n := 0
	for i := range t.slots {
		if q := &t.slots[i]; q.Occupied && (!waiting || q.NeedOutput) {
			n++
		}
	}
	return n
}

// due reports whether the reorder or latency limit asks for an output.
func (t *Tracker) due(c *current) bool {
	if t.count(true) > c.reorder {
		return true
	}
	if c.latency != 0 {
		for i := range t.slots {
			if t.slots[i].NeedOutput && uint64(t.slots[i].latency) >= c.latency {
				return true
			}
		}
	}
	return false
}

// bump is the process of clause C.5.2.4: it outputs the waiting picture with
// the smallest order count, and reports false when none waits.
func (t *Tracker) bump(out *[]Output, freed *[]int) bool {
	best := -1
	for i := range t.slots {
		if q := &t.slots[i]; q.NeedOutput && (best < 0 || q.PicOrderCnt < t.slots[best].PicOrderCnt ||
			q.PicOrderCnt == t.slots[best].PicOrderCnt && q.age < t.slots[best].age) {
			best = i
		}
	}
	if best < 0 {
		return false
	}
	q := &t.slots[best]
	*out = append(*out, Output{Slot: best, PicOrderCnt: q.PicOrderCnt, Broken: q.broken, PicStruct: q.picStruct})
	q.NeedOutput = false
	if !q.ShortTerm && !q.LongTerm {
		t.free(best, freed)
	}
	return true
}

func (t *Tracker) flushAll(out *[]Output, freed *[]int) {
	for t.bump(out, freed) {
	}
	for i := range t.slots {
		if t.slots[i].Occupied {
			t.free(i, freed)
		}
	}
}

// RefLists builds the reference picture lists of one slice of the picture in
// progress (clause 8.3.4). Both are empty for an I slice, L1 for a P slice,
// and both for a skipped picture.
func (t *Tracker) RefLists(h *SliceHeader, l *RefLists) error {
	if !t.open {
		return formatError("RefLists outside a picture")
	}
	l.L0, l.L1 = l.L0[:0], l.L1[:0]
	if t.cur.skip || h.Type == SliceI || h.PPS == nil {
		return nil
	}
	var modify []uint8
	if h.RefPicListModificationFlagL0 {
		modify = h.ListEntryL0[:]
	}
	l.L0 = t.list(l.L0, [3]int{setBefore, setAfter, setLong}, h.NumRefIdxL0ActiveMinus1+1, modify)
	if h.Type == SliceB {
		modify = nil
		if h.RefPicListModificationFlagL1 {
			modify = h.ListEntryL1[:]
		}
		l.L1 = t.list(l.L1, [3]int{setAfter, setBefore, setLong}, h.NumRefIdxL1ActiveMinus1+1, modify)
	}
	return nil
}

// list is equations 8-8 to 8-11. A current picture that refers to itself
// (screen content coding) is not placed in the list.
func (t *Tracker) list(dst []Ref, order [3]int, active int, modify []uint8) []Ref {
	c := &t.cur
	active = min(max(active, 0), MaxRefIdx)
	var temp [3 * maxSet]Ref
	n := 0
	for _, k := range order {
		n += copy(temp[n:], c.sets[k][:c.nsets[k]])
	}
	for i := range active {
		j := i
		if modify != nil {
			j = int(modify[i])
		}
		r := noRef
		if n > 0 {
			// The temporary list repeats the sets as often as it takes.
			r = temp[j%n]
		}
		dst = append(dst, r)
	}
	return dst
}

// End finishes the picture: it is marked as a short-term reference, set waiting
// for output, and the pictures then due are output (clause C.5.2.3).
func (t *Tracker) End(d *Done) error {
	if !t.open {
		return formatError("End without a Begin")
	}
	t.open = false
	*d = Done{Output: d.Output[:0], Freed: d.Freed[:0], Slot: t.cur.slot}
	c := &t.cur
	if c.skip {
		return nil
	}
	if c.output {
		for i := range t.slots {
			if q := &t.slots[i]; q.NeedOutput && q.PicOrderCnt > c.poc {
				q.latency++
			}
		}
	}
	t.age++
	q := &t.slots[c.slot]
	q.ShortTerm, q.NeedOutput, q.age = true, c.output, t.age
	if c.tid0 {
		t.prevPOC = c.poc
	}
	for t.due(c) && t.bump(&d.Output, &d.Freed) {
	}
	d.Held = t.slots[c.slot].Occupied
	return nil
}

// Flush ends the stream: it ends the picture in progress, if any, appends to
// dst every picture still waiting, in output order, and resets the tracker.
func (t *Tracker) Flush(dst []Output) []Output {
	var d Done
	if t.open {
		_ = t.End(&d)
		dst = append(dst, d.Output...)
	}
	var freed [MaxSlots * 2]int
	f := freed[:0]
	t.flushAll(&dst, &f)
	t.Reset()
	return dst
}
