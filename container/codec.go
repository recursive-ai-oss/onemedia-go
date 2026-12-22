package container

// Kind is the kind of media a track carries.
type Kind uint8

// The track kinds.
const (
	KindUnknown  Kind = iota // anything else, such as timed metadata
	KindVideo                // moving pictures
	KindAudio                // sound
	KindSubtitle             // subtitles and captions
)

var kindNames = [...]string{"unknown", "video", "audio", "subtitle"}

// String returns the kind's name in lower case; "unknown" for any value that
// is not one of the constants.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return kindNames[KindUnknown]
}

// Codec identifies the codecs the module knows. A track in any other codec has
// CodecUnknown and is described by [Track.CodecString] alone.
type Codec uint8

// The known codecs.
const (
	CodecUnknown Codec = iota // any codec not listed here
	CodecMP3                  // MPEG audio Layer III
	CodecAAC                  // Advanced Audio Coding
	CodecFLAC                 // FLAC
	CodecOpus                 // Opus
	CodecVorbis               // Vorbis
	CodecH264                 // ITU-T H.264 (AVC)
	CodecH265                 // ITU-T H.265 (HEVC)
	CodecAV1                  // AV1
	CodecVP9                  // VP9
)

var codecNames = [...]string{"unknown", "mp3", "aac", "flac", "opus", "vorbis", "h264", "h265", "av1", "vp9"}

// String returns the codec's short name, such as "aac" or "h264"; "unknown"
// for any value that is not one of the constants.
func (c Codec) String() string {
	if int(c) < len(codecNames) {
		return codecNames[c]
	}
	return codecNames[CodecUnknown]
}
