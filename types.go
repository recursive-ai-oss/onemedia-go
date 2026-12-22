package onemedia

import "recursiveai.org/go/onemedia/container"

// Track describes one track: ID, Kind, Codec, CodecString, Config (one format
// per codec), Timebase, Duration, Language, Default, Err (why its packets
// cannot be read), Video and Audio. See [container.Track].
type Track = container.Track

// Video holds the coded and display size, rotation, bit depth, frame rate,
// colour and HDR metadata of a video track. See [container.Video].
type Video = container.Video

// Audio holds the sample rate, channel count and bit depth of an audio track.
// See [container.Audio].
type Audio = container.Audio

// Color describes video colour with ITU-T H.273 code points. See
// [container.Color].
type Color = container.Color

// Chromaticity is a CIE 1931 xy coordinate. See [container.Chromaticity].
type Chromaticity = container.Chromaticity

// MasteringDisplay is HDR mastering display metadata. See
// [container.MasteringDisplay].
type MasteringDisplay = container.MasteringDisplay

// ContentLight is HDR content light level metadata. See
// [container.ContentLight].
type ContentLight = container.ContentLight

// Packet is one coded access unit: Track, Data, PTS, DTS, Duration, Key,
// SkipStart, SkipEnd, Discard and Offset. See [container.Packet].
type Packet = container.Packet

// Rational is the fraction Num/Den, with methods to convert between ticks and
// time. See [container.Rational].
type Rational = container.Rational

// Kind is the kind of media a track carries. See [container.Kind].
type Kind = container.Kind

// The track kinds.
const (
	KindUnknown  = container.KindUnknown  // anything else
	KindVideo    = container.KindVideo    // moving pictures
	KindAudio    = container.KindAudio    // sound
	KindSubtitle = container.KindSubtitle // subtitles and captions
)

// Codec identifies a codec the module knows. See [container.Codec].
type Codec = container.Codec

// The known codecs.
const (
	CodecUnknown = container.CodecUnknown // any codec not listed here
	CodecMP3     = container.CodecMP3     // MPEG audio Layer III
	CodecAAC     = container.CodecAAC     // Advanced Audio Coding
	CodecFLAC    = container.CodecFLAC    // FLAC
	CodecOpus    = container.CodecOpus    // Opus
	CodecVorbis  = container.CodecVorbis  // Vorbis
	CodecH264    = container.CodecH264    // ITU-T H.264 (AVC)
	CodecH265    = container.CodecH265    // ITU-T H.265 (HEVC)
	CodecAV1     = container.CodecAV1     // AV1
	CodecVP9     = container.CodecVP9     // VP9
)

// Limits bounds what a [Reader] will take from a file. A field that is zero
// means its default, so the zero value is the default set:
//
//	MaxTracks       128
//	MaxSamples      1<<26, per track
//	MaxFragments    1<<20 movie fragments or clusters
//	MaxPacketSize   64 MiB
//	MaxHeaderBytes  128 MiB of structure held in memory
//
// See [container.Limits].
type Limits = container.Limits

// Option configures [Open].
type Option = container.Option

// WithLimits sets the reader's limits. Unset fields keep their defaults; of
// several WithLimits options the last wins.
func WithLimits(l Limits) Option { return container.WithLimits(l) }

// Error says where in a file something went wrong, in its Offset, Detail and
// Err fields. See [container.Error].
type Error = container.Error

// The errors of the package, to be tested with errors.Is.
var (
	// ErrFormat reports data that breaks its format's rules.
	ErrFormat = container.ErrFormat
	// ErrLimit reports data that needs more than the [Limits] allow.
	ErrLimit = container.ErrLimit
	// ErrUnknownContainer is what [Open] returns for content in no container
	// the package reads. It wraps errors.ErrUnsupported.
	ErrUnknownContainer = container.ErrUnknownContainer
	// ErrEncrypted reports an encrypted track, in [Track].Err. It wraps
	// errors.ErrUnsupported.
	ErrEncrypted = container.ErrEncrypted
)
