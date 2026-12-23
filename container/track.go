package container

// Track describes one track of a file. It is fixed when the file is opened.
type Track struct {
	// ID is the file's own number for the track: track_ID in MP4, TrackNumber
	// in Matroska. It is unique within the file, is what [Packet.Track] and
	// [Demuxer.Select] use, and is not an index into the track list.
	ID    int
	Kind  Kind
	Codec Codec
	// CodecString names the codec and profile as in RFC 6381, for example
	// "mp4a.40.2" or "avc1.64001f". For a codec the module does not know it is
	// the file's own identifier: the MP4 sample entry type or the Matroska
	// CodecID. It may be empty.
	CodecString string
	// Config is what a decoder needs before the first packet. There is one
	// format per codec, whatever the container:
	//
	//	MP3     none (nil)
	//	AAC     the AudioSpecificConfig
	//	FLAC    "fLaC" followed by the metadata blocks, STREAMINFO first
	//	Opus    an OpusHead packet as in RFC 7845
	//	Vorbis  the three header packets, Xiph-laced as in Matroska's CodecPrivate
	//	H.264   the contents of the avcC box (AVCDecoderConfigurationRecord)
	//	H.265   the contents of the hvcC box
	//	AV1     the contents of the av1C box
	//	VP9     the contents of the vpcC box, built from the first keyframe
	//	        when the file has none
	//
	// For a codec the module does not know it is the file's private codec data,
	// if any. Parameter sets carried inside the stream stay in the packets.
	Config []byte
	// Timebase is the length of one tick in seconds. PTS, DTS and Duration of
	// this track and its packets count these ticks.
	Timebase Rational
	// Duration is how long the track is presented, in ticks, with edit lists
	// and trimming applied; 0 when unknown.
	Duration int64
	// Language is the track's language as the file gives it, a BCP 47 tag or an
	// ISO 639-2 code; empty when the file gives none or says "und".
	Language string
	// Default reports that the file marks the track as one to play when the
	// user has expressed no preference.
	Default bool
	// Err is nil when the track's packets can be read. Otherwise it says why
	// not, wraps errors.ErrUnsupported (an encrypted track wraps
	// [ErrEncrypted]) and ReadPacket returns no packets for the track. An
	// unknown codec is not such a reason: its packets are read.
	Err error
	// Video is filled in for video tracks and zero otherwise.
	Video Video
	// Audio is filled in for audio tracks and zero otherwise.
	Audio Audio
}

// Video describes a video track as the container declares it. The bitstream
// has the last word on anything it also states. Zero fields are unknown.
type Video struct {
	// Width and Height are the coded picture size in pixels.
	Width, Height int
	// DisplayWidth and DisplayHeight are the size to show the picture at, with
	// the pixel aspect ratio applied and before rotation. They equal Width and
	// Height when the file asks for nothing else.
	DisplayWidth, DisplayHeight int
	// Rotation is the clockwise angle in degrees, 0, 90, 180 or 270, to turn
	// the decoded picture by before showing it.
	Rotation int
	// BitDepth is the number of bits per luma sample.
	BitDepth int
	// FrameRate is the average number of frames per second.
	FrameRate Rational
	// Color is nil when the container does not describe the colour.
	Color *Color
	// Mastering is the HDR mastering display, nil when absent.
	Mastering *MasteringDisplay
	// ContentLight is the HDR content light level, nil when absent.
	ContentLight *ContentLight
}

// Audio describes an audio track. Zero fields are unknown.
type Audio struct {
	// SampleRate is in frames per second, where a frame is one sample for each
	// channel. It is 48000 for Opus. [Packet.SkipStart] and [Packet.SkipEnd]
	// count frames at this rate. For AAC whose configuration declares SBR it is
	// the SBR output rate, not the core's.
	// Where SBR is not declared, this is the core's rate even for a stream that
	// carries it, and a decoder that finds it gives twice the rate: scale
	// SkipStart, SkipEnd and the frames given to SetPreroll between the two.
	SampleRate int
	// Channels is the number of channels.
	Channels int
	// BitDepth is the source's bits per sample, for lossless codecs.
	BitDepth int
}

// Color describes video colour with the code points of ITU-T H.273. A value
// of 2 means unspecified.
type Color struct {
	Primaries uint8 // ColourPrimaries
	Transfer  uint8 // TransferCharacteristics
	Matrix    uint8 // MatrixCoefficients; 0 is the identity matrix (RGB)
	FullRange bool  // samples use the full range rather than the narrow one
}

// Chromaticity is a CIE 1931 xy coordinate.
type Chromaticity struct {
	X, Y float64
}

// MasteringDisplay is the colour volume of the display the content was
// mastered on (SMPTE ST 2086).
type MasteringDisplay struct {
	Red, Green, Blue, WhitePoint Chromaticity
	// MaxLuminance and MinLuminance are in candelas per square metre.
	MaxLuminance, MinLuminance float64
}

// ContentLight is the content light level of CTA-861.3, in candelas per square
// metre.
type ContentLight struct {
	MaxCLL  int // maximum content light level
	MaxFALL int // maximum frame-average light level
}
