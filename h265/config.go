package h265

import "encoding/binary"

// Config is the HEVCDecoderConfigurationRecord of ISO/IEC 14496-15, the
// contents of an hvcC box and of a Matroska CodecPrivate for H.265.
type Config struct {
	ProfileSpace       uint8  // general_profile_space
	TierFlag           bool   // general_tier_flag
	ProfileIDC         uint8  // general_profile_idc
	CompatibilityFlags uint32 // general_profile_compatibility_flags, flag 0 the top bit
	// ConstraintFlags are general_constraint_indicator_flags, the 48 bits
	// after the compatibility flags, in the low bits.
	ConstraintFlags           uint64
	LevelIDC                  uint8  // general_level_idc
	MinSpatialSegmentationIDC uint16 // min_spatial_segmentation_idc
	ParallelismType           uint8  // parallelismType
	ChromaFormatIDC           uint8  // chromaFormat
	BitDepthLumaMinus8        uint8  // bitDepthLumaMinus8
	BitDepthChromaMinus8      uint8  // bitDepthChromaMinus8
	AvgFrameRate              uint16 // avgFrameRate, in frames per 256 seconds; 0 when unknown
	ConstantFrameRate         uint8  // constantFrameRate
	NumTemporalLayers         uint8  // numTemporalLayers
	TemporalIDNested          bool   // temporalIdNested
	LengthSize                int    // bytes of the length before each NAL unit: lengthSizeMinusOne+1
	// Arrays are the NAL units of the record, usually the parameter sets.
	Arrays []ConfigArray
}

// ConfigArray is one array of NAL units of one type in a [Config].
type ConfigArray struct {
	Complete bool     // array_completeness: no further units of the type are in the stream
	Type     NALType  // NAL_unit_type
	Units    [][]byte // the units, views of the record
}

// ParseConfig reads a configuration record. Version 0, written by early
// implementations, is read as version 1.
func ParseConfig(b []byte) (Config, error) {
	if len(b) < 23 || b[0] > 1 {
		return Config{}, formatError("not an HEVC configuration record")
	}
	c := Config{
		ProfileSpace:              b[1] >> 6,
		TierFlag:                  b[1]&0x20 != 0,
		ProfileIDC:                b[1] & 31,
		CompatibilityFlags:        binary.BigEndian.Uint32(b[2:]),
		ConstraintFlags:           binary.BigEndian.Uint64(b[4:]) & (1<<48 - 1),
		LevelIDC:                  b[12],
		MinSpatialSegmentationIDC: binary.BigEndian.Uint16(b[13:]) & 0xfff,
		ParallelismType:           b[15] & 3,
		ChromaFormatIDC:           b[16] & 3,
		BitDepthLumaMinus8:        b[17] & 7,
		BitDepthChromaMinus8:      b[18] & 7,
		AvgFrameRate:              binary.BigEndian.Uint16(b[19:]),
		ConstantFrameRate:         b[21] >> 6,
		NumTemporalLayers:         b[21] >> 3 & 7,
		TemporalIDNested:          b[21]&4 != 0,
		LengthSize:                int(b[21]&3) + 1,
	}
	rest := b[23:]
	for range int(b[22]) {
		if len(rest) < 3 {
			return Config{}, formatError("configuration record ends early")
		}
		a := ConfigArray{Complete: rest[0]&0x80 != 0, Type: NALType(rest[0] & 63)}
		count := int(binary.BigEndian.Uint16(rest[1:]))
		rest = rest[3:]
		for range count {
			if len(rest) < 2 {
				return Config{}, formatError("configuration record ends early")
			}
			n := int(binary.BigEndian.Uint16(rest))
			if n > len(rest)-2 {
				return Config{}, formatError("NAL unit passes the end of the configuration record")
			}
			a.Units = append(a.Units, rest[2:2+n:2+n])
			rest = rest[2+n:]
		}
		c.Arrays = append(c.Arrays, a)
	}
	return c, nil
}
