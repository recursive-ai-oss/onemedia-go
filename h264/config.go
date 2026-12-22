package h264

import "encoding/binary"

// Config is the AVCDecoderConfigurationRecord of ISO/IEC 14496-15, the
// contents of an avcC box and of a Matroska CodecPrivate for H.264.
type Config struct {
	Profile       uint8 // AVCProfileIndication
	Compatibility uint8 // profile_compatibility
	Level         uint8 // AVCLevelIndication
	LengthSize    int   // bytes of the length before each NAL unit: lengthSizeMinusOne+1
	// SPS and PPS are the parameter set NAL units, views of the record.
	SPS, PPS [][]byte
}

// ParseConfig reads a configuration record. The fields that High profiles may
// add after the parameter sets repeat what the SPS says and are not read.
func ParseConfig(b []byte) (Config, error) {
	if len(b) < 7 || b[0] != 1 {
		return Config{}, formatError("not an AVC configuration record")
	}
	c := Config{Profile: b[1], Compatibility: b[2], Level: b[3], LengthSize: int(b[4]&3) + 1}
	rest := b[5:]
	for pass, mask := range [2]byte{0x1f, 0xff} {
		if len(rest) < 1 {
			return Config{}, formatError("configuration record ends early")
		}
		count := int(rest[0] & mask)
		rest = rest[1:]
		for range count {
			if len(rest) < 2 {
				return Config{}, formatError("configuration record ends early")
			}
			n := int(binary.BigEndian.Uint16(rest))
			if n > len(rest)-2 {
				return Config{}, formatError("parameter set passes the end of the configuration record")
			}
			set := rest[2 : 2+n : 2+n]
			rest = rest[2+n:]
			if pass == 0 {
				c.SPS = append(c.SPS, set)
			} else {
				c.PPS = append(c.PPS, set)
			}
		}
	}
	return c, nil
}
