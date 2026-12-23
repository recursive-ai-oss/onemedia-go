// Package bench measures the speed of onemedia: its container readers against
// other pure-Go readers, and its video header parsing against a budget. See
// README.md for the method.
package bench

import (
	"os"
	"path/filepath"
	"time"
)

// Packet is one packet as a reader gave it.
type Packet struct {
	// Track is the file's own track number.
	Track int
	// Data may be valid only until emit returns.
	Data []byte
	// PTS is in nanoseconds.
	PTS int64
	// Key is compared for video only.
	Key bool
}

// Reader is one library's reader of one container.
type Reader struct {
	Name string
	// Read opens a file held in memory and gives every packet to emit.
	Read func(data []byte, emit func(Packet)) error
	// File opens a file on disk and gives every packet to emit, as the
	// library documents reading one. A reader may have it without Read.
	File func(path string, emit func(Packet)) error
	// Open only opens. It is nil where a library has no separate step.
	Open func(data []byte) error
	// Seek opens a file and returns a function that seeks to a time and reads
	// the next video packet. It is nil where a library does not seek.
	Seek func(data []byte) (func(time.Duration) (Packet, error), error)
}

// Ours is the name of this library's entry.
const Ours = "onemedia"

// File is one input the readers are compared on.
type File struct {
	Name, File string
	Readers    []Reader
}

// Files lists the container inputs gen.sh makes.
var Files = []File{
	{"mp4-h264-aac", "mp4-h264-aac.mp4", mp4Readers},
	{"mp4-fragmented", "mp4-fragmented.mp4", mp4Readers},
	{"mkv-h264-aac", "mkv-h264-aac.mkv", matroskaReaders},
	{"webm-vp9-opus", "webm-vp9-opus.webm", matroskaReaders},
}

// DataDir is where gen.sh put the inputs.
func DataDir() string {
	if d := os.Getenv("BENCH_DATA"); d != "" {
		return d
	}
	return "data"
}

// onDisk makes a File of a function that reads an open file.
func onDisk(read func(f *os.File, size int64, emit func(Packet)) error) func(string, func(Packet)) error {
	return func(path string, emit func(Packet)) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		return read(f, st.Size(), emit)
	}
}

// Load reads an input.
func Load(name string) ([]byte, error) { return os.ReadFile(filepath.Join(DataDir(), name)) }
