# Speed of onemedia

The bars:

- opening a file and reading all its packets: at or ahead of the fastest
  pure-Go reader, for MP4 and for Matroska/WebM;
- parsing video headers with the reference tracker: at most 1% of one CPU core
  at 60 frames a second, for H.264, H.265 and VP9 (and AV1 when it is here).

    ./run.sh

makes the inputs, checks every reader, runs the benchmarks at `-cpu 1` and
prints one line per input and operation. It needs ffmpeg (with libx264,
libx265, libvpx and libopus), ffprobe, and a Go toolchain of the version in
`go.mod`; this is a module of its own, so the library itself keeps requiring
nothing. `./run.sh -c 1 -t 1x` shows quickly that everything runs, and
`./run.sh '^mp4-h264-aac/read'` runs a part.

## Readers

| Container | Compared with |
|---|---|
| MP4 | Eyevinn/mp4ff, abema/go-mp4, gen2brain/demux, thesyncim/goav, yapingcat/gomedia, deepch/vdk |
| Matroska, WebM | at-wat/ebml-go, remko/go-mkvparse, gen2brain/demux, thesyncim/goav, luispater/matroska-go, deepch/vdk |

Versions are in `go.mod`. All are Go code; libraries that use cgo or carry a C
or WebAssembly build of another one are left out.

## Assembly

Where a competitor has assembly, the bar is against its build without it, and
its default build is shown beside it. None of the packages these benchmarks
build, the readers above and their dependencies included, has any on amd64 or
arm64 outside the standard library (`go list -deps -test` shows their assembly
files), so each is timed once and the table has one competitor column.

Each is used through its public API. Where a library parses the structure but
does not hand out packets, the benchmark does the rest in the obvious way:

- mp4ff and go-mp4: walking the sample tables (and mp4ff's fragments) and
  pointing into the file in memory. go-mp4's Probe gives no samples of
  fragmented files.
- go-mkvparse: taking each block's header apart (no laced blocks, which these
  inputs have none of).
- ebml-go: unmarshalling the file into its WebM structures.

Some libraries copy a packet's bytes (onemedia into a buffer it reuses) and
others point into the file. Some give packets track by track, onemedia in file
order.

## Correctness first

A reader counts for an input only if it gives the packets ffprobe lists: the
same tracks, the same bytes in the same order (by MD5), times that differ from
ffprobe's by one constant per track (to 1.5 ms), and the same video key
frames. A seek counts only if the next video packet is a key frame at or
within one key frame interval before the time asked for. A reader that fails is
listed under the table with the reason and is not timed for that input.
`go test -run TestCorrect -v` shows every result.

## What is timed

- **read**: open the file from memory and read every packet. The bar. The
  benchmarks of mp4ff and go-mp4 hand out slices of that memory, so no packet
  is copied; the others give the caller each packet in bytes of its own.
- **file**: open the file on disk and give every packet's bytes, as a player
  would, with what each reader loads and copies included and its total
  allocation shown. Each is used as it documents reading a file: mp4ff both
  ways, `ReadMP4File` loading all of it (`mp4ff-whole`, packets pointing into
  the loaded file) and `DecModeLazyMdat` with one `MdatBox.CopyData` for each
  chunk or track run; go-mp4, which reads no media itself, a `ReadAt` for each
  chunk. Readers that take only an `io.Reader` get a `bufio.Reader`, except
  go-mkvparse, which has `ParsePath`. The file is in the operating system's
  cache after the first read.
- **open**: open only, where a library has that step. Libraries read different
  amounts here.
- **seek**: one seek in an open file and the next video packet.
- **parse**: split each packet into its units, parse every header and run the
  reference tracker, including its reference lists. No Annex B copy and no
  decoding. The result is the share of one core needed at 60 frames a second.

## Inputs

`gen.sh` makes them in `data/`, which is not committed, from ffmpeg's test
picture and synthetic sound: twenty minutes of H.264 with AAC (MP4, fragmented
MP4, Matroska) and of VP9 with Opus (WebM), 320x180 at 30 frames a second, a
minute of it encoded and repeated; and five seconds of 1920x1080 at 60 frames a
second in H.264, H.265 and VP9 for the parsing rows.
