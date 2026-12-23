package h264

// RefLists are the reference picture lists of one slice (clause 8.2.4). The
// slices are views of the struct itself, rewritten by the next call with it.
type RefLists struct {
	// L0 and L1 are RefPicList0 and RefPicList1: num_ref_idx_active entries,
	// L1 for B slices only, both empty for I and SI slices. In a frame the
	// entries are frames, also with MBAFF, whose field macroblocks take the two
	// fields of each (clause 8.4.2.1). In a field picture they are fields.
	L0, L1 []Ref
	// InitL0 and InitL1 are the lists as initialised (clause 8.2.4.2), before
	// the modifications of the slice header.
	InitL0, InitL1 []Ref
	// Missing reports that an entry of L0 or L1 has no picture.
	Missing bool

	buf [4][33]Ref
}

// entry is a list entry while a list is built.
type entry struct {
	slot   int8 // -1 for none
	fields Fields
	long   bool
	picNum int32
}

var noEntry = entry{slot: -1}

type entries struct {
	n int
	e [2 * MaxSlots]entry
}

func (l *entries) add(e entry) {
	if l.n < len(l.e) {
		l.e[l.n] = e
		l.n++
	}
}

// frames is a list of frames by slot, sorted by key.
type frames struct {
	n    int
	slot [MaxSlots]int8
	key  [MaxSlots]int64
}

func (f *frames) insert(slot int, key int64) {
	i := f.n
	for ; i > 0 && f.key[i-1] > key; i-- {
		f.slot[i], f.key[i] = f.slot[i-1], f.key[i-1]
	}
	f.slot[i], f.key[i] = int8(slot), key
	f.n++
}

// Keys that put one run of order counts before another.
const secondRun = 1 << 40

// RefLists builds the reference lists of a slice of the picture begun last. It
// returns an error without one.
func (t *Tracker) RefLists(h *SliceHeader, l *RefLists) error {
	if !t.open || h.SPS == nil {
		return formatError("RefLists outside Begin and End")
	}
	l.L0, l.L1, l.InitL0, l.InitL1, l.Missing = l.buf[0][:0], l.buf[1][:0], l.buf[2][:0], l.buf[3][:0], false
	if h.Type.Intra() {
		return nil
	}
	lists := 1
	if h.Type == SliceB {
		lists = 2
	}
	var full [2]entries
	missing := 0 // references this slice names that are not there
	t.initialLists(h.Type == SliceB, &full)
	for x := range lists {
		n := h.NumRefIdxL0ActiveMinus1 + 1
		mods, modified := h.ModificationL0, h.RefPicListModificationFlagL0
		if x == 1 {
			n = h.NumRefIdxL1ActiveMinus1 + 1
			mods, modified = h.ModificationL1, h.RefPicListModificationFlagL1
		}
		n = min(max(n, 0), 32)
		var list [34]entry
		for i := range list {
			if i < full[x].n && i < n {
				list[i] = full[x].e[i]
			} else {
				list[i] = noEntry
			}
		}
		init := t.refs(l.buf[2+x][:0], list[:n])
		absent := 0
		if modified {
			absent = t.modify(list[:n+1], mods)
		}
		// A list may be longer than the references there are; a slice with
		// none at all has lost them.
		if full[x].n == 0 {
			absent = n
		}
		missing += absent
		final := t.refs(l.buf[x][:0], list[:n])
		for _, e := range list[:n] {
			if e.slot < 0 {
				l.Missing = true
			}
		}
		if x == 0 {
			l.L0, l.InitL0 = final, init
		} else {
			l.L1, l.InitL1 = final, init
		}
	}
	t.cur.inLists = max(t.cur.inLists, missing)
	return nil
}

func (t *Tracker) refs(dst []Ref, list []entry) []Ref {
	for _, e := range list {
		if e.slot < 0 {
			dst = append(dst, Ref{Slot: -1})
			continue
		}
		r := t.slots[e.slot].ref(int(e.slot), e.fields, e.long)
		r.PicNum = e.picNum
		dst = append(dst, r)
	}
	return dst
}

// initialLists is clause 8.2.4.2.
func (t *Tracker) initialLists(bSlice bool, out *[2]entries) {
	c := &t.cur
	field := c.fields != BothFields
	// The order count of the current picture.
	cur := int64(c.orderCnt())
	var short [2]frames
	var long frames
	for i := range t.slots {
		q := &t.slots[i]
		if !q.Occupied {
			continue
		}
		// A frame is used by frames only with both fields marked; by fields
		// with either.
		if field && q.LongTerm != 0 || q.LongTerm == BothFields {
			long.insert(i, int64(q.LongTermFrameIdx))
		}
		if !(field && q.ShortTerm != 0 || q.ShortTerm == BothFields) {
			continue
		}
		if !bSlice {
			short[0].insert(i, -int64(c.frameNumWrap(q.FrameNum)))
			continue
		}
		if q.NonExisting && c.type0 {
			continue
		}
		// PicOrderCnt of the reference entry: a field of a frame that is no
		// longer marked is not part of it (clause 8.2.4.2.4).
		entry := *q
		entry.Fields = q.ShortTerm
		cnt := int64(entry.orderCnt())
		// List 0: what precedes, nearest first, then what follows. List 1 the
		// other way round. In field decoding an equal count precedes.
		if cnt < cur || field && cnt == cur {
			short[0].insert(i, -cnt)
			short[1].insert(i, secondRun-cnt)
		} else {
			short[0].insert(i, secondRun+cnt)
			short[1].insert(i, cnt)
		}
	}
	lists := 1
	if bSlice {
		lists = 2
	}
	for x := range lists {
		if field {
			t.alternate(&out[x], &short[x], false)
			t.alternate(&out[x], &long, true)
			continue
		}
		for _, s := range short[x].slot[:short[x].n] {
			out[x].add(entry{slot: s, fields: BothFields, picNum: c.frameNumWrap(t.slots[s].FrameNum)})
		}
		for _, s := range long.slot[:long.n] {
			out[x].add(entry{slot: s, fields: BothFields, long: true, picNum: int32(t.slots[s].LongTermFrameIdx)})
		}
	}
	// A second list equal to the first has its first two entries exchanged.
	if l0, l1 := &out[0], &out[1]; bSlice && l1.n > 1 && l1.n == l0.n && *l1 == *l0 {
		l1.e[0], l1.e[1] = l1.e[1], l1.e[0]
	}
}

// alternate is clause 8.2.4.2.5: the fields of an ordered list of frames,
// taking the two parities in turn, the current one first.
func (t *Tracker) alternate(out *entries, f *frames, long bool) {
	c := &t.cur
	parity := [2]Fields{c.fields, c.fields ^ BothFields}
	var at [2]int
	for turn := 0; ; turn ^= 1 {
		found := false
		for _, k := range [2]int{turn, turn ^ 1} {
			for !found && at[k] < f.n {
				s := f.slot[at[k]]
				at[k]++
				q := &t.slots[s]
				marked := q.ShortTerm
				if long {
					marked = q.LongTerm
				}
				if marked&parity[k] == 0 {
					continue
				}
				e := entry{slot: s, fields: parity[k], long: long}
				if long {
					e.picNum = int32(2 * q.LongTermFrameIdx)
				} else {
					e.picNum = 2 * c.frameNumWrap(q.FrameNum)
				}
				if k == 0 {
					e.picNum++
				}
				out.add(e)
				found = true
			}
			if found {
				break
			}
		}
		if !found {
			return
		}
	}
}

// modify is clause 8.2.4.3. list has one entry more than the list has.
func (t *Tracker) modify(list []entry, mods []RefPicListModification) (absent int) {
	c := &t.cur
	n := len(list) - 1
	currPicNum, maxPicNum := int64(c.frameNum), int64(c.maxFrameNum)
	if c.fields != BothFields {
		currPicNum, maxPicNum = 2*currPicNum+1, 2*maxPicNum
	}
	pred := currPicNum
	for idx, m := range mods {
		if idx >= n {
			break
		}
		long := m.IDC == 2
		var picNum int32
		if long {
			picNum = int32(m.LongTermPicNum)
		} else {
			diff := int64(m.AbsDiffPicNumMinus1) + 1
			if m.IDC == 0 {
				diff = -diff
			}
			// picNumLXNoWrap, held in [0, MaxPicNum).
			pred = ((pred+diff)%maxPicNum + maxPicNum) % maxPicNum
			n := pred
			if n > currPicNum {
				n -= maxPicNum
			}
			picNum = int32(n)
		}
		e := noEntry
		if s, fields := t.findPicNum(picNum, long); s >= 0 {
			e = entry{slot: int8(s), fields: fields, long: long, picNum: picNum}
		} else {
			absent++
		}
		copy(list[idx+1:], list[idx:n])
		list[idx] = e
		k := idx + 1
		for i := idx + 1; i <= n; i++ {
			if o := list[i]; e.slot < 0 || o.slot < 0 || o.long != long || o.picNum != picNum {
				list[k] = o
				k++
			}
		}
		for ; k <= n; k++ {
			list[k] = noEntry
		}
	}
	return absent
}
