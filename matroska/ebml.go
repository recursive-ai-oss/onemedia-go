package matroska

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// Element IDs (RFC 8794 and RFC 9559 5.1), with their length markers.
const (
	idEBML               = 0x1A45DFA3
	idEBMLReadVersion    = 0x42F7
	idEBMLMaxIDLength    = 0x42F2
	idEBMLMaxSizeLength  = 0x42F3
	idDocType            = 0x4282
	idDocTypeReadVersion = 0x4285

	idSegment     = 0x18538067
	idSeekHead    = 0x114D9B74
	idSeek        = 0x4DBB
	idSeekID      = 0x53AB
	idSeekPos     = 0x53AC
	idInfo        = 0x1549A966
	idScale       = 0x2AD7B1
	idDuration    = 0x4489
	idTracks      = 0x1654AE6B
	idCluster     = 0x1F43B675
	idCues        = 0x1C53BB6B
	idChapters    = 0x1043A770
	idTags        = 0x1254C367
	idAttachments = 0x1941A469
	idCRC32       = 0xBF
	idVoid        = 0xEC

	idTimestamp      = 0xE7
	idSimpleBlock    = 0xA3
	idBlockGroup     = 0xA0
	idBlock          = 0xA1
	idBlockDuration  = 0x9B
	idReferenceBlock = 0xFB
	idDiscardPadding = 0x75A2

	idCuePoint           = 0xBB
	idCueTime            = 0xB3
	idCueTrackPositions  = 0xB7
	idCueTrack           = 0xF7
	idCueClusterPosition = 0xF1

	idTrackEntry      = 0xAE
	idTrackNumber     = 0xD7
	idTrackType       = 0x83
	idFlagDefault     = 0x88
	idDefaultDuration = 0x23E383
	idLanguage        = 0x22B59C
	idLanguageBCP47   = 0x22B59D
	idCodecID         = 0x86
	idCodecPrivate    = 0x63A2
	idCodecDelay      = 0x56AA

	idContentEncodings     = 0x6D80
	idContentEncoding      = 0x6240
	idContentEncodingOrder = 0x5031
	idContentEncodingScope = 0x5032
	idContentEncodingType  = 0x5033
	idContentCompression   = 0x5034
	idContentCompAlgo      = 0x4254
	idContentCompSettings  = 0x4255

	idVideo           = 0xE0
	idPixelWidth      = 0xB0
	idPixelHeight     = 0xBA
	idCropBottom      = 0x54AA
	idCropTop         = 0x54BB
	idCropLeft        = 0x54CC
	idCropRight       = 0x54DD
	idDisplayWidth    = 0x54B0
	idDisplayHeight   = 0x54BA
	idDisplayUnit     = 0x54B2
	idColour          = 0x55B0
	idMatrix          = 0x55B1
	idBitsPerChannel  = 0x55B2
	idSitingVert      = 0x55B8
	idRange           = 0x55B9
	idTransfer        = 0x55BA
	idPrimaries       = 0x55BB
	idMaxCLL          = 0x55BC
	idMaxFALL         = 0x55BD
	idMastering       = 0x55D0
	idRedX            = 0x55D1
	idLuminanceMax    = 0x55D9
	idLuminanceMin    = 0x55DA
	idProjection      = 0x7670
	idProjectionType  = 0x7671
	idProjectionYaw   = 0x7673
	idProjectionPitch = 0x7674
	idProjectionRoll  = 0x7675

	idAudio          = 0xE1
	idSamplingFreq   = 0xB5
	idOutputSampling = 0x78B5
	idChannels       = 0x9F
	idBitDepth       = 0x6264
)

var be = binary.BigEndian

// unknownSize marks an element whose size is all ones (RFC 8794 6.2).
const unknownSize = -1

// vint decodes the variable-size integer at the start of b (RFC 8794 4). It
// returns the value without its marker and the length, 0 when b does not hold a
// whole one of at most eight bytes.
func vint(b []byte) (v uint64, n int) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0
	}
	n = bits.LeadingZeros8(b[0]) + 1
	if n > len(b) {
		return 0, 0
	}
	v = uint64(b[0]) & (0xFF >> n)
	for _, c := range b[1:n] {
		v = v<<8 | uint64(c)
	}
	return v, n
}

// sizeValue decodes an element data size, unknownSize included.
func sizeValue(b []byte) (size int64, n int) {
	v, n := vint(b)
	if n > 0 && v == 1<<(7*n)-1 {
		return unknownSize, n
	}
	return int64(v), n
}

// next splits the first element off b. A truncated or malformed element ends
// the sequence, so a loop over next always consumes input or stops.
func next(b []byte) (id uint32, payload, rest []byte, ok bool) {
	if len(b) == 0 || b[0] < 0x10 {
		return 0, nil, nil, false
	}
	n := bits.LeadingZeros8(b[0]) + 1
	if n > len(b) {
		return 0, nil, nil, false
	}
	for _, c := range b[:n] {
		id = id<<8 | uint32(c)
	}
	size, m := sizeValue(b[n:])
	if m == 0 || size < 0 || size > int64(len(b)-n-m) {
		return 0, nil, nil, false
	}
	b = b[n+m:]
	return id, b[:size], b[size:], true
}

// find returns the payload of the first child of b with the ID, or nil.
func find(b []byte, want uint32) []byte {
	for {
		id, p, rest, ok := next(b)
		if !ok {
			return nil
		}
		if id == want {
			return p
		}
		b = rest
	}
}

// uintValue reads an unsigned integer element, def when it is empty or longer
// than eight bytes (RFC 8794 7.2).
func uintValue(p []byte, def uint64) uint64 {
	if len(p) == 0 || len(p) > 8 {
		return def
	}
	var v uint64
	for _, c := range p {
		v = v<<8 | uint64(c)
	}
	return v
}

func intValue(p []byte) int64 {
	if len(p) == 0 || len(p) > 8 {
		return 0
	}
	shift := 64 - 8*len(p)
	return int64(uintValue(p, 0)<<shift) >> shift
}

// floatValue reads a float element (RFC 8794 7.3), def when it is absent,
// malformed or not finite.
func floatValue(p []byte, def float64) float64 {
	var v float64
	switch len(p) {
	case 4:
		v = float64(math.Float32frombits(be.Uint32(p)))
	case 8:
		v = math.Float64frombits(be.Uint64(p))
	default:
		return def
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}
