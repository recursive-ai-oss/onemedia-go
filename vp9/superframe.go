package vp9

// MaxFramesPerPacket is the largest number of frames one superframe holds.
const MaxFramesPerPacket = 8

// CodedFrame is one frame of a packet.
type CodedFrame struct {
	// Offset is where the frame starts in the packet.
	Offset int
	// Data is the frame, a view of the packet.
	Data []byte
}

// AppendFrames appends the frames of a packet to dst and returns it: the frames
// of a superframe in decoding order, hidden ones included, or else the whole
// packet as one frame (Annex B). At most [MaxFramesPerPacket] frames are
// appended. A packet is a superframe only if the marker byte of the index is
// found at both of its ends.
//
// It returns an error, and dst as given, for an empty packet and for an index
// whose sizes are zero or add up to more than the data before the index.
// Bytes between the last frame and the index are ignored.
func AppendFrames(dst []CodedFrame, packet []byte) ([]CodedFrame, error) {
	if len(packet) == 0 {
		return dst, formatError("empty packet")
	}
	marker := packet[len(packet)-1]
	count := int(marker&7) + 1
	width := int(marker>>3&3) + 1
	index := 2 + count*width
	if marker&0xe0 != 0xc0 || index > len(packet) || packet[len(packet)-index] != marker {
		return append(dst, CodedFrame{Data: packet}), nil
	}
	sizes := packet[len(packet)-index+1 : len(packet)-1]
	data := len(packet) - index
	start, offset := len(dst), 0
	for i := range count {
		// The sizes are little-endian.
		var n uint64
		for j := range width {
			n |= uint64(sizes[i*width+j]) << (8 * j)
		}
		if n == 0 || n > uint64(data-offset) {
			return dst[:start], formatError("superframe frame %d of %d bytes where %d are left", i, n, data-offset)
		}
		end := offset + int(n)
		dst = append(dst, CodedFrame{Offset: offset, Data: packet[offset:end:end]})
		offset = end
	}
	return dst, nil
}
