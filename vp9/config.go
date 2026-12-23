package vp9

// Config is the VPCodecConfigurationRecord of the VP Codec ISO Media File
// Format Binding after its version and flags: the contents of a vpcC box, and
// the configuration a container track of this module carries for VP9.
type Config struct {
	Profile uint8
	// Level is ten times the level number: 31 is level 3.1.
	Level    uint8
	BitDepth uint8
	// ChromaSubsampling is 0 for 4:2:0 with chroma between the rows, 1 for
	// 4:2:0 co-located, 2 for 4:2:2 and 3 for 4:4:4.
	ChromaSubsampling uint8
	VideoFullRange    bool
	// ColourPrimaries, TransferCharacteristics and MatrixCoefficients are
	// ITU-T H.273 code points.
	ColourPrimaries         uint8
	TransferCharacteristics uint8
	MatrixCoefficients      uint8
	// CodecInitializationData is empty for VP9 by the binding; what a record
	// holds is given as a view of it.
	CodecInitializationData []byte
}

// ParseConfig reads a configuration record. Bytes after the codec
// initialization data are ignored.
func ParseConfig(rec []byte) (Config, error) {
	if len(rec) < 8 {
		return Config{}, formatError("configuration record of %d bytes", len(rec))
	}
	c := Config{
		Profile:                 rec[0],
		Level:                   rec[1],
		BitDepth:                rec[2] >> 4,
		ChromaSubsampling:       rec[2] >> 1 & 7,
		VideoFullRange:          rec[2]&1 != 0,
		ColourPrimaries:         rec[3],
		TransferCharacteristics: rec[4],
		MatrixCoefficients:      rec[5],
	}
	n := int(rec[6])<<8 | int(rec[7])
	if n > len(rec)-8 {
		return Config{}, formatError("codec initialization data passes the end of the configuration record")
	}
	c.CodecInitializationData = rec[8 : 8+n : 8+n]
	return c, nil
}

// Supported returns nil for the video the package is meant for, profile 0 and
// 10-bit profile 2, and an error wrapping errors.ErrUnsupported otherwise.
func (c *Config) Supported() error {
	return supported(c.Profile, c.BitDepth)
}
