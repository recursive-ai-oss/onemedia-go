# onemedia

**Under development. Nothing is published yet, and the API can still change.**

Pure Go reading of MP4, MOV, Matroska and WebM for playback, and the H.264,
H.265, AV1 and VP9 header parsing a hardware video decoder needs. No cgo, no
dependencies.

```go
f, err := os.Open("movie.mp4") // or .m4a, .mov, .mkv, .webm
if err != nil {
	log.Fatal(err)
}
defer f.Close()
info, err := f.Stat()
if err != nil {
	log.Fatal(err)
}
r, err := onemedia.Open(f, info.Size()) // the format is recognised from the content
if err != nil {
	log.Fatal(err)
}
for _, t := range r.Tracks() {
	fmt.Println(t.ID, t.Kind, t.CodecString) // 1 video avc1.64001f
}
if err := r.Seek(30 * time.Second); err != nil { // to the last keyframe before it
	log.Fatal(err)
}
var p onemedia.Packet
for {
	err := r.ReadPacket(&p)
	if err == io.EOF {
		break
	}
	if err != nil {
		log.Fatal(err)
	}
	// p.Data is one compressed picture or piece of sound, for your decoder.
	// The next ReadPacket reuses it.
}
```

- **One API for both container families.** Tracks, times and codec settings look
  the same whether the file is an MP4 or a WebM.
- **Times are ready to use.** Edit lists, encoder delay and padding are already
  worked out, so picture and sound line up and gapless audio stays gapless.
- **Drives a hardware decoder.** For each picture you get the parsed headers, the
  reference pictures, the memory slot to decode into and what to show next: what
  APIs such as Vulkan Video and VA-API ask for.
- **Limits for files you don't trust.** Memory follows the bytes really present,
  never a size the file claims. Tracks, samples, fragments, packet size and header
  size are capped, and you can change each cap (`Limits`). The MP4 and Matroska
  readers and the parsers for all four video codecs have been fuzzed, 18 targets
  for half an hour each, without a failure.
- **Light at run time.** Opening reads the structure and not the media. No
  goroutines, and no allocation per packet once warmed up.

onemedia reads. It does not decode pictures or sound, and it does not write or
edit files.

## Install

```sh
go get recursiveai.org/go/onemedia
```

Go 1.24 or later.

## What it reads

| Files | |
|---|---|
| `.mp4`, `.m4a`, `.m4v`, `.mov` | plain and fragmented, edit lists, rotation, colour and HDR data |
| `.mkv`, `.webm` | with or without an index, every lacing form, codec delay and padding |

Audio packets come with the settings a decoder needs for MP3, AAC, FLAC, Opus and
Vorbis. Tracks in other codecs are listed with their codec string. Encrypted
tracks are listed, and their packets cannot be read.

| Package | For hardware decoding of |
|---|---|
| [`h264`](https://pkg.go.dev/recursiveai.org/go/onemedia/h264) | H.264 (AVC) |
| [`h265`](https://pkg.go.dev/recursiveai.org/go/onemedia/h265) | H.265 (HEVC) |
| [`av1`](https://pkg.go.dev/recursiveai.org/go/onemedia/av1) | AV1 |
| [`vp9`](https://pkg.go.dev/recursiveai.org/go/onemedia/vp9) | VP9 |

These work alone too, on packets from anywhere.

## Documentation

[API reference](https://pkg.go.dev/recursiveai.org/go/onemedia), with a complete
decoding loop for each video codec.

## Licence

MIT or Apache-2.0, at your choice ([MIT](LICENSE-MIT),
[Apache-2.0](LICENSE-APACHE)). See
[third-party notices](THIRD-PARTY-NOTICES.md).
