package av1

// Config is the AV1CodecConfigurationRecord of the AV1 binding to the ISO base
// media file format, the contents of an av1C box and of a Matroska
// CodecPrivate for AV1.
type Config struct {
	SeqProfile           uint8
	SeqLevelIdx0         uint8
	SeqTier0             uint8
	HighBitdepth         bool
	TwelveBit            bool
	Monochrome           bool
	ChromaSubsamplingX   uint8
	ChromaSubsamplingY   uint8
	ChromaSamplePosition uint8
	// InitialPresentationDelayPresent says whether
	// InitialPresentationDelayMinusOne was given.
	InitialPresentationDelayPresent  bool
	InitialPresentationDelayMinusOne uint8
	// ConfigOBUs are the record's OBUs, normally a sequence header and perhaps
	// metadata: a view of the record.
	ConfigOBUs []byte
}

// ParseConfig reads a configuration record of version 1.
func ParseConfig(rec []byte) (Config, error) {
	var c Config
	if len(rec) < 4 {
		return c, formatError("configuration record of %d bytes", len(rec))
	}
	if rec[0] != 0x81 {
		return c, formatError("configuration record starts with %#02x", rec[0])
	}
	c.SeqProfile = rec[1] >> 5
	c.SeqLevelIdx0 = rec[1] & 31
	c.SeqTier0 = rec[2] >> 7
	c.HighBitdepth = rec[2]&0x40 != 0
	c.TwelveBit = rec[2]&0x20 != 0
	c.Monochrome = rec[2]&0x10 != 0
	c.ChromaSubsamplingX = rec[2] >> 3 & 1
	c.ChromaSubsamplingY = rec[2] >> 2 & 1
	c.ChromaSamplePosition = rec[2] & 3
	if rec[3]&0x10 != 0 {
		c.InitialPresentationDelayPresent = true
		c.InitialPresentationDelayMinusOne = rec[3] & 15
	}
	c.ConfigOBUs = rec[4:]
	return c, nil
}

// Supported returns nil for the video the package is meant for, profile 0 at 8
// or 10 bits, and an error wrapping errors.ErrUnsupported otherwise, as
// [SequenceHeader.Supported] does.
func (c *Config) Supported() error {
	depth := 8
	if c.TwelveBit {
		depth = 12
	} else if c.HighBitdepth {
		depth = 10
	}
	return supported(c.SeqProfile, depth)
}
