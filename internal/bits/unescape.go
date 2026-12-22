package bits

// Unescape appends to dst the raw byte sequence payload of an H.264 or H.265
// NAL unit: src with each emulation_prevention_three_byte, the 03 of 00 00 03,
// removed (clause 7.4.1 of both). dst must not overlap src.
func Unescape(dst, src []byte) []byte {
	zeros, start := 0, 0
	for i, b := range src {
		if zeros >= 2 && b == 3 {
			dst = append(dst, src[start:i]...)
			start, zeros = i+1, 0
			continue
		}
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return append(dst, src[start:]...)
}
