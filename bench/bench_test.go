package bench

import (
	"path/filepath"
	"testing"
)

// BenchmarkMedia is named row/operation/library. Operations on a container:
// read (open a file in memory and read every packet), open, seek (one seek in
// an open file and the video packet after it). On a video track: parse (every
// header of the packets, through the reference tracker).
func BenchmarkMedia(b *testing.B) {
	for _, f := range Files {
		b.Run(f.Name, func(b *testing.B) {
			data := load(b, f.File)
			for _, op := range []string{"read", "file", "open", "seek"} {
				b.Run(op, func(b *testing.B) {
					for _, r := range f.Readers {
						if op == "read" && r.Read == nil || op == "file" && r.File == nil ||
							op == "open" && r.Open == nil || op == "seek" && r.Seek == nil {
							continue
						}
						b.Run(r.Name, func(b *testing.B) {
							needs := "read"
							if op == "seek" || op == "file" {
								needs = op
							}
							if err := Check(data, f, r, needs); err != nil {
								b.Skip("wrong output: ", err)
							}
							benchReader(b, data, filepath.Join(DataDir(), f.File), r, op)
						})
					}
				})
			}
		})
	}
	for _, s := range Streams {
		b.Run(s.Name+"/parse/"+Ours, func(b *testing.B) { benchParse(b, s) })
	}
}

func benchReader(b *testing.B, data []byte, path string, r Reader, op string) {
	b.ReportAllocs()
	switch op {
	case "read":
		b.SetBytes(int64(len(data)))
		// Every reader's packets go to the same place.
		total := 0
		emit := func(p Packet) { total += len(p.Data) }
		for b.Loop() {
			if err := r.Read(data, emit); err != nil {
				b.Fatal(err)
			}
		}
	case "file":
		b.SetBytes(int64(len(data)))
		total := 0
		emit := func(p Packet) { total += len(p.Data) }
		for b.Loop() {
			if err := r.File(path, emit); err != nil {
				b.Fatal(err)
			}
		}
	case "open":
		for b.Loop() {
			if err := r.Open(data); err != nil {
				b.Fatal(err)
			}
		}
	case "seek":
		seek, err := r.Seek(data)
		if err != nil {
			b.Fatal(err)
		}
		for i := 0; b.Loop(); i++ {
			if _, err := seek(seekTargets[i&1]); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func benchParse(b *testing.B, s Stream) {
	config, packets, err := VideoPackets(load(b, s.File))
	if err != nil {
		b.Fatal(err)
	}
	size := 0
	for _, p := range packets {
		size += len(p)
	}
	b.SetBytes(int64(size))
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := s.Parse(config, packets); err != nil {
			b.Fatal(err)
		}
	}
	// The share of one core that parsing takes when the video plays at 60
	// frames a second.
	perFrame := b.Elapsed().Seconds() / float64(b.N) / float64(len(packets))
	b.ReportMetric(perFrame*60*100, "%core")
}
