package codecconf

import "testing"

func TestOpusPacketFrames(t *testing.T) {
	// RFC 6716 Table 2 and 3.2.
	for _, c := range []struct {
		packet []byte
		want   int
	}{
		{[]byte{3 << 3}, 2880}, {[]byte{13 << 3}, 960}, {[]byte{16 << 3}, 120}, {[]byte{31<<3 | 1}, 1920},
		{[]byte{31<<3 | 3, 6}, 5760}, {[]byte{31<<3 | 3, 7}, 0}, {[]byte{31<<3 | 3}, 0}, {nil, 0},
	} {
		if got := OpusPacketFrames(c.packet); got != c.want {
			t.Errorf("%x: %d, want %d", c.packet, got, c.want)
		}
	}
}

// ISO/IEC 14496-3 1.6.5: SBR and parametric stereo declared after the
// GASpecificConfig.
func TestAACCompatibleSignalling(t *testing.T) {
	for _, c := range []struct {
		config                          string
		rate, core, channels, frameSize int
	}{
		{"\x13\x90\x56\xe5\xa0", 44100, 22050, 2, 2048},         // SBR
		{"\x13\x88\x56\xe5\xa5\x48\x80", 44100, 22050, 2, 2048}, // SBR and parametric stereo
		{"\x13\x88\x56\xe5\xb8", 22050, 22050, 1, 1024},         // downsampled SBR
		{"\x13\x88\x56\xe5\x00", 22050, 0, 1, 1024},             // SBR declared absent
		{"\x13\x88\x56", 22050, 0, 1, 1024},                     // cut short
		{"\x13\x88", 22050, 0, 1, 1024},
	} {
		info, ok := AAC([]byte(c.config))
		if !ok || info.Rate != c.rate || info.CoreRate != c.core || info.Channels != c.channels ||
			info.FrameSize != c.frameSize || info.String != "mp4a.40.2" {
			t.Errorf("%x: %+v", c.config, info)
		}
	}
}

func FuzzConfigs(f *testing.F) {
	for _, s := range []string{
		"\x12\x10", "\x2b\x92\x08\x00", "\x13\x88\x56\xe5\xa5\x48\x80", "\xf8\x9f\x20",
		"\x00\x02\x01\x38\x00\x00\xac\x44\xff\x00\x01\x02\x00\x00\x01",
		"\x01\x6e\x00\x1f\xff\xe1\x00\x02ab\x01\x00\x01c\xfd\xfa\xfa\x00",
		"\x01\x01\x60\x00\x00\x00\xb0\x00\x00\x00\x00\x00\x5d\xf0\x00\xfc\xfd\xf8\xf8\x00\x00\x0f\x00",
		"\x81\x09\x4c\x00", "\x00\x1f\x82\x01\x01\x01\x00\x00", "fLaC\x80\x00\x00\x22",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		AAC(b)
		AVC("avc1", b)
		HEVC("hvc1", b)
		AV1(b, nil)
		VP9(b)
		FLAC(b)
		if h, ok := OpusHeadFromDOps(b); ok {
			if _, _, ok := OpusHead(h); !ok && len(h) >= 19 {
				t.Fatalf("converted OpusHead does not read back: %x", h)
			}
		}
		OpusHead(b)
		if n := OpusPacketFrames(b); n < 0 || n > 5760 {
			t.Fatal(n)
		}
	})
}
