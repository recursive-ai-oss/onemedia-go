package mp4

import "encoding/binary"

var be = binary.BigEndian

// boxes walks the boxes packed in data. It stops at the first one that does
// not fit.
type boxes struct {
	data []byte
	pos  int
}

// next returns the type and payload of the next box, and where in data the
// payload starts.
func (b *boxes) next() (typ string, payload []byte, at int, ok bool) {
	rest := b.data[b.pos:]
	if len(rest) < 8 {
		return "", nil, 0, false
	}
	size, head := uint64(be.Uint32(rest)), 8
	typ = fourCC(rest[4:8])
	switch size {
	case 0:
		size = uint64(len(rest))
	case 1:
		if len(rest) < 16 {
			return "", nil, 0, false
		}
		size, head = be.Uint64(rest[8:]), 16
	}
	if size < uint64(head) || size > uint64(len(rest)) {
		return "", nil, 0, false
	}
	at = b.pos + head
	payload = rest[head:size]
	b.pos += int(size)
	return typ, payload, at, true
}

// child returns the payload of the first box of the given type in data.
func child(data []byte, typ string) []byte {
	for b := (boxes{data: data}); ; {
		t, p, _, ok := b.next()
		if !ok {
			return nil
		}
		if t == typ {
			return p
		}
	}
}

// table returns the entries of a full box whose payload is version, flags, an
// entry count and entries of stride bytes. A count beyond what the box holds is
// cut to what it holds.
func table(p []byte, stride int) []byte {
	if len(p) < 8 {
		return nil
	}
	n := min(int64(be.Uint32(p[4:])), int64((len(p)-8)/stride))
	return p[8 : 8+int(n)*stride]
}

// fourCC returns b as a string, without allocating one for the types met in
// every movie fragment.
func fourCC(b []byte) string {
	switch string(b) {
	case "mfhd":
		return "mfhd"
	case "traf":
		return "traf"
	case "tfhd":
		return "tfhd"
	case "tfdt":
		return "tfdt"
	case "trun":
		return "trun"
	case "moof":
		return "moof"
	case "mdat":
		return "mdat"
	}
	return string(b)
}
