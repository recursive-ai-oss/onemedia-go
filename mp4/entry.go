package mp4

import (
	"bytes"
	"math"
	"strings"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// parseSampleEntry reads the first entry of stsd.
func (r *Reader) parseSampleEntry(stsd []byte, ct *container.Track, t *track) {
	if len(stsd) < 8 {
		return
	}
	b := boxes{data: stsd[8:]}
	typ, entry, _, ok := b.next()
	if !ok {
		return
	}
	fixed := 8
	switch ct.Kind {
	case container.KindVideo:
		fixed = 78
	case container.KindAudio:
		fixed = 28
		// QuickTime sound descriptions of versions 1 and 2 are longer. An stsd
		// of version 1 is the ISO form, whose entries are not.
		if stsd[0] == 0 && len(entry) >= 10 {
			switch be.Uint16(entry[8:]) {
			case 1:
				fixed = 44
			case 2:
				fixed = 64
			}
		}
	}
	if len(entry) < fixed {
		ct.CodecString = fourcc(typ)
		return
	}
	children := entry[fixed:]
	if typ == "encv" || typ == "enca" {
		ct.Err = &container.Error{Detail: "mp4: encrypted track", Err: container.ErrEncrypted}
		if f := child(child(children, "sinf"), "frma"); len(f) >= 4 {
			typ = string(f[:4])
		}
	}
	ct.CodecString = fourcc(typ)
	switch ct.Kind {
	case container.KindVideo:
		videoEntry(typ, entry, children, &ct.Video, ct)
	case container.KindAudio:
		audioEntry(typ, entry, children, ct, t)
	}
}

func fourcc(typ string) string { return strings.TrimRight(typ, " \x00") }

func videoEntry(typ string, entry, children []byte, v *container.Video, ct *container.Track) {
	v.Width, v.Height = int(be.Uint16(entry[24:])), int(be.Uint16(entry[26:]))

	if c := child(children, "colr"); len(c) >= 10 && (string(c[:4]) == "nclx" || string(c[:4]) == "nclc") {
		v.Color = &container.Color{
			Primaries: code(be.Uint16(c[4:])), Transfer: code(be.Uint16(c[6:])), Matrix: code(be.Uint16(c[8:])),
			FullRange: c[0] == 'n' && c[3] == 'x' && len(c) >= 11 && c[10]&0x80 != 0,
		}
	}
	var declared *codecconf.CICP
	if c := v.Color; c != nil {
		declared = &codecconf.CICP{Primaries: c.Primaries, Transfer: c.Transfer, Matrix: c.Matrix, FullRange: c.FullRange}
	}

	var info codecconf.VideoInfo
	var ok bool
	switch typ {
	case "avc1", "avc3":
		ct.Codec, ct.Config = container.CodecH264, bytes.Clone(child(children, "avcC"))
		info, ok = codecconf.AVC(typ, ct.Config)
	case "hvc1", "hev1":
		ct.Codec, ct.Config = container.CodecH265, bytes.Clone(child(children, "hvcC"))
		info, ok = codecconf.HEVC(typ, ct.Config)
	case "av01":
		ct.Codec, ct.Config = container.CodecAV1, bytes.Clone(child(children, "av1C"))
		info, ok = codecconf.AV1(ct.Config, declared)
	case "vp09":
		ct.Codec = container.CodecVP9
		if c := child(children, "vpcC"); len(c) > 4 && c[0] == 1 {
			ct.Config = bytes.Clone(c[4:])
			var colour codecconf.CICP
			info, colour, ok = codecconf.VP9(ct.Config)
			if ok && v.Color == nil {
				v.Color = &container.Color{Primaries: colour.Primaries, Transfer: colour.Transfer, Matrix: colour.Matrix, FullRange: colour.FullRange}
			}
		}
	}
	if ok {
		ct.CodecString, v.BitDepth = info.String, info.BitDepth
	}

	w, h := float64(v.Width), float64(v.Height)
	shaped := false
	if c := child(children, "clap"); len(c) >= 16 && be.Uint32(c[4:]) > 0 && be.Uint32(c[12:]) > 0 {
		cw := float64(be.Uint32(c)) / float64(be.Uint32(c[4:]))
		ch := float64(be.Uint32(c[8:])) / float64(be.Uint32(c[12:]))
		if cw >= 1 && cw <= w && ch >= 1 && ch <= h {
			w, h, shaped = cw, ch, true
		}
	}
	if p := child(children, "pasp"); len(p) >= 8 && be.Uint32(p) > 0 && be.Uint32(p[4:]) > 0 {
		if wide := math.Round(w * float64(be.Uint32(p)) / float64(be.Uint32(p[4:]))); wide >= 1 && wide < 1<<24 {
			w, shaped = wide, true
		}
	}
	if shaped {
		v.DisplayWidth, v.DisplayHeight = int(math.Round(w)), int(math.Round(h))
	}

	if m := child(children, "mdcv"); len(m) >= 24 {
		// Primaries in the order green, blue, red, in units of 0.00002.
		xy := func(i int) container.Chromaticity {
			return container.Chromaticity{X: float64(be.Uint16(m[i:])) / 50000, Y: float64(be.Uint16(m[i+2:])) / 50000}
		}
		v.Mastering = &container.MasteringDisplay{Green: xy(0), Blue: xy(4), Red: xy(8), WhitePoint: xy(12),
			MaxLuminance: float64(be.Uint32(m[16:])) / 10000, MinLuminance: float64(be.Uint32(m[20:])) / 10000}
	} else if m := child(children, "SmDm"); len(m) >= 28 {
		// The VP codec binding: red, green, blue in 0.16 fixed point.
		xy := func(i int) container.Chromaticity {
			return container.Chromaticity{X: float64(be.Uint16(m[i:])) / 65536, Y: float64(be.Uint16(m[i+2:])) / 65536}
		}
		v.Mastering = &container.MasteringDisplay{Red: xy(4), Green: xy(8), Blue: xy(12), WhitePoint: xy(16),
			MaxLuminance: float64(be.Uint32(m[20:])) / 256, MinLuminance: float64(be.Uint32(m[24:])) / 16384}
	}
	if c := child(children, "clli"); len(c) >= 4 {
		v.ContentLight = &container.ContentLight{MaxCLL: int(be.Uint16(c)), MaxFALL: int(be.Uint16(c[2:]))}
	} else if c := child(children, "CoLL"); len(c) >= 8 {
		v.ContentLight = &container.ContentLight{MaxCLL: int(be.Uint16(c[4:])), MaxFALL: int(be.Uint16(c[6:]))}
	}
}

// code narrows an H.273 code point; values that do not fit are unspecified.
func code(v uint16) uint8 {
	if v > 255 {
		return 2
	}
	return uint8(v)
}

func audioEntry(typ string, entry, children []byte, ct *container.Track, t *track) {
	a := &ct.Audio
	a.Channels = int(be.Uint16(entry[16:]))
	a.SampleRate = int(be.Uint32(entry[24:]) >> 16)
	if len(entry) >= 64 && be.Uint16(entry[8:]) == 2 {
		if f := math.Float64frombits(be.Uint64(entry[32:])); f >= 1 && f < 1<<31 {
			a.SampleRate = int(f)
		}
		a.Channels = int(be.Uint16(entry[42:]))
	}

	var info codecconf.AudioInfo
	var ok bool
	switch typ {
	case "mp4a":
		esds := child(children, "esds")
		if esds == nil {
			esds = child(child(children, "wave"), "esds")
		}
		oti, specific := parseESDS(esds)
		if oti != 0 {
			ct.CodecString = "mp4a." + hex2(oti)
		}
		switch oti {
		case 0x40, 0x66, 0x67, 0x68: // MPEG-4 audio and the MPEG-2 AAC profiles
			info, ok = codecconf.AAC(specific)
			if ok && info.ObjectType == 34 {
				ct.Codec = container.CodecMP3
			} else {
				ct.Codec, ct.Config = container.CodecAAC, bytes.Clone(specific)
				if oti != 0x40 {
					info.String = ct.CodecString
				}
			}
		case 0x69, 0x6b: // MPEG-2 and MPEG-1 audio
			ct.Codec = container.CodecMP3
			info = codecconf.MP3(a.SampleRate)
			info.String, ok = ct.CodecString, true
		case 0xdd: // Vorbis, by convention
			if len(specific) > 0 && specific[0] == 2 {
				ct.Codec, ct.Config, ct.CodecString = container.CodecVorbis, bytes.Clone(specific), "vorbis"
			}
		default:
			ct.Config = bytes.Clone(specific)
		}
	case ".mp3":
		ct.Codec = container.CodecMP3
		info = codecconf.MP3(a.SampleRate)
		info.String, ok = "mp4a.6b", true
	case "Opus":
		ct.Codec, t.opus = container.CodecOpus, true
		ct.CodecString, a.SampleRate = "opus", 48000
		if head, good := codecconf.OpusHeadFromDOps(child(children, "dOps")); good {
			ct.Config = head
			info, _, ok = codecconf.OpusHead(head)
		}
	case "fLaC":
		ct.Codec, ct.CodecString = container.CodecFLAC, "flac"
		if d := child(children, "dfLa"); len(d) > 4 {
			ct.Config = append([]byte("fLaC"), d[4:]...)
			info, ok = codecconf.FLAC(ct.Config)
		}
	}
	if !ok {
		return
	}
	if info.String != "" {
		ct.CodecString = info.String
	}
	if info.Rate > 0 {
		a.SampleRate = info.Rate
	}
	if info.Channels > 0 {
		a.Channels = info.Channels
	}
	a.BitDepth, t.frame = info.BitDepth, info.FrameSize
	t.sbrRate = info.CoreRate
}

func hex2(v byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>4], digits[v&15]})
}

// parseESDS returns the object type indication and the decoder specific
// information of an esds box (ISO/IEC 14496-1 7.2.6).
func parseESDS(p []byte) (oti byte, specific []byte) {
	if len(p) < 4 {
		return 0, nil
	}
	// descriptor returns the payload of the first descriptor in d with the tag.
	descriptor := func(d []byte, want byte) []byte {
		for len(d) >= 2 {
			tag, n, i := d[0], 0, 1
			for i < len(d) && i <= 4 {
				c := d[i]
				n = n<<7 | int(c&0x7f)
				i++
				if c&0x80 == 0 {
					break
				}
			}
			n = min(n, len(d)-i)
			if tag == want {
				return d[i : i+n]
			}
			d = d[i+n:]
		}
		return nil
	}
	es := descriptor(p[4:], 3)
	if len(es) < 3 {
		return 0, nil
	}
	flags, at := es[2], 3
	if flags&0x80 != 0 {
		at += 2
	}
	if flags&0x40 != 0 && at < len(es) {
		at += 1 + int(es[at])
	}
	if flags&0x20 != 0 {
		at += 2
	}
	if at > len(es) {
		return 0, nil
	}
	config := descriptor(es[at:], 4)
	if len(config) < 13 {
		return 0, nil
	}
	return config[0], descriptor(config[13:], 5)
}
