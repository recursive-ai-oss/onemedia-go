// Package codecconf reads the codec configuration records that containers carry
// and gives their RFC 6381 codec strings. The container readers share it, so
// that a codec has one Config format whatever the container.
//
// Every function accepts any input: a short or malformed record gives ok false.
package codecconf

import (
	"encoding/binary"
	"fmt"

	"recursiveai.org/go/onemedia/internal/bits"
)

// AudioInfo is what an audio configuration says.
type AudioInfo struct {
	String     string
	Rate       int // output rate in frames a second
	Channels   int // 0 when the configuration does not settle it
	BitDepth   int
	FrameSize  int // frames one packet decodes to at Rate; 0 when it varies
	ObjectType int // AAC: the first audio object type
	// CoreRate is the AAC core's sampling rate when the configuration declares
	// spectral band replication (SBR), and 0 otherwise.
	CoreRate int
}

var aacRates = [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// AAC reads an AudioSpecificConfig (ISO/IEC 14496-3 1.6.2.1). SBR is declared
// by audio object type 5 or 29, or by the backward compatible extension after
// the GASpecificConfig (1.6.5). The frame size follows 3GPP TS 26.401: 1024 or
// 960 core frames, doubled by SBR that doubles the rate.
func AAC(asc []byte) (AudioInfo, bool) {
	r := bits.NewReader(asc)
	objectType := func() int {
		aot := int(r.U(5))
		if aot == 31 {
			aot = 32 + int(r.U(6))
		}
		return aot
	}
	rate := func() int {
		i := int(r.U(4))
		if i == 15 {
			return int(r.U(24))
		}
		if i < len(aacRates) {
			return aacRates[i]
		}
		return 0
	}
	aot := objectType()
	core := rate()
	channels := int(r.U(4))
	if r.Err() != nil || aot == 0 {
		return AudioInfo{}, false
	}
	info := AudioInfo{String: fmt.Sprintf("mp4a.40.%d", aot), Rate: core, ObjectType: aot}
	switch {
	case channels >= 1 && channels <= 6:
		info.Channels = channels
	case channels == 7:
		info.Channels = 8
	}
	sbr := 1
	if aot == 5 || aot == 29 {
		if ext := rate(); ext > 0 && r.Err() == nil {
			info.Rate, info.CoreRate = ext, core
			if ext == 2*core {
				sbr = 2
			}
		}
		if aot == 29 && info.Channels == 1 {
			info.Channels = 2 // parametric stereo
		}
		aot = objectType()
	}
	if aot == 34 { // MPEG audio Layer III
		info.FrameSize = mp3FrameSize(info.Rate)
		return info, r.Err() == nil
	}
	// GASpecificConfig begins with frameLengthFlag.
	switch aot {
	case 1, 2, 3, 4, 6, 7:
		info.FrameSize = 1024
		if r.Flag() {
			info.FrameSize = 960
		}
		// A channel configuration of 0 puts a program_config_element before the
		// extension, which is then not looked for.
		if info.ObjectType != 5 && info.ObjectType != 29 && aot <= 4 && channels != 0 {
			ext, stereo := compatibleSBR(&r, rate)
			if ext == core || ext == 2*core && core > 0 {
				info.Rate, info.CoreRate = ext, core
				if ext == 2*core {
					sbr = 2
				}
				if stereo && info.Channels == 1 {
					info.Channels = 2
				}
			}
		}
		info.FrameSize *= sbr
	}
	return info, true
}

// compatibleSBR reads the rest of a GASpecificConfig, whose frameLengthFlag has
// been read, and the backward compatible SBR extension after it. It returns
// the extension's sampling rate, or 0 if SBR is not declared, and whether
// parametric stereo is.
func compatibleSBR(r *bits.Reader, rate func() int) (ext int, stereo bool) {
	if r.Flag() { // dependsOnCoreCoder
		r.U(14)
	}
	if r.Flag() { // extensionFlag: extensionFlag3 alone for these object types
		r.U(1)
	}
	if r.U(11) != 0x2b7 || r.U(5) != 5 || !r.Flag() {
		return 0, false
	}
	ext = rate()
	if r.Err() != nil {
		return 0, false
	}
	// A short read gives zero bits, which match neither value.
	stereo = r.U(11) == 0x548 && r.Flag()
	return ext, stereo
}

func mp3FrameSize(rate int) int {
	if rate > 0 && rate < 32000 {
		return 576
	}
	return 1152
}

// MP3 describes an MPEG audio Layer III track of the given rate.
func MP3(rate int) AudioInfo { return AudioInfo{Rate: rate, FrameSize: mp3FrameSize(rate)} }

// OpusHeadFromDOps converts the payload of a dOps box (Encapsulation of Opus
// in ISO Base Media File Format, 4.3.2) to the OpusHead of RFC 7845 5.1.
func OpusHeadFromDOps(d []byte) ([]byte, bool) {
	if len(d) < 11 || d[0] != 0 || d[1] == 0 {
		return nil, false
	}
	channels, family := int(d[1]), d[10]
	n := 11
	if family != 0 {
		n += 2 + channels
	}
	if len(d) < n {
		return nil, false
	}
	h := append([]byte("OpusHead"), 1, d[1])
	h = binary.LittleEndian.AppendUint16(h, binary.BigEndian.Uint16(d[2:])) // PreSkip
	h = binary.LittleEndian.AppendUint32(h, binary.BigEndian.Uint32(d[4:])) // InputSampleRate
	h = binary.LittleEndian.AppendUint16(h, binary.BigEndian.Uint16(d[8:])) // OutputGain
	return append(h, d[10:n]...), true
}

// OpusHead reads an OpusHead packet and also returns its pre-skip.
func OpusHead(h []byte) (info AudioInfo, preSkip int, ok bool) {
	if len(h) < 19 || string(h[:8]) != "OpusHead" || h[9] == 0 {
		return AudioInfo{}, 0, false
	}
	return AudioInfo{String: "opus", Rate: 48000, Channels: int(h[9])}, int(binary.LittleEndian.Uint16(h[10:])), true
}

// OpusPacketFrames returns the number of 48 kHz frames an Opus packet holds,
// from its TOC byte (RFC 6716 3.1 and 3.2), or 0 if it cannot say.
func OpusPacketFrames(p []byte) int {
	if len(p) == 0 {
		return 0
	}
	config := int(p[0] >> 3)
	var size int
	switch {
	case config < 12: // SILK: 10, 20, 40, 60 ms
		size = [...]int{480, 960, 1920, 2880}[config&3]
	case config < 16: // Hybrid: 10, 20 ms
		size = 480 << (config & 1)
	default: // CELT: 2.5, 5, 10, 20 ms
		size = 120 << (config & 3)
	}
	count := 1
	switch p[0] & 3 {
	case 1, 2:
		count = 2
	case 3:
		if len(p) < 2 {
			return 0
		}
		count = int(p[1] & 0x3f)
	}
	if size*count > 5760 {
		return 0
	}
	return size * count
}

// FLAC reads "fLaC" followed by metadata blocks, STREAMINFO first (RFC 9639 8).
func FLAC(config []byte) (AudioInfo, bool) {
	if len(config) < 8+34 || string(config[:4]) != "fLaC" || config[4]&0x7f != 0 {
		return AudioInfo{}, false
	}
	s := config[8:]
	v := binary.BigEndian.Uint64(s[10:])
	info := AudioInfo{String: "flac", Rate: int(v >> 44), Channels: int(v>>41&7) + 1, BitDepth: int(v>>36&31) + 1}
	if lo, hi := binary.BigEndian.Uint16(s), binary.BigEndian.Uint16(s[2:]); lo == hi {
		info.FrameSize = int(lo)
	}
	return info, true
}
