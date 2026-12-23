package bench

import (
	"bytes"
	"crypto/md5"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// listed is what is compared of one packet.
type listed struct {
	size int
	hash string
	pts  float64 // seconds
	key  bool
	// annexB notes bytes that begin with a start code.
	annexB bool
}

// reference reads ffprobe's packet list of a file, by stream.
func reference(name string) (map[int][]listed, error) {
	text, err := os.ReadFile(filepath.Join(DataDir(), name+".packets"))
	if err != nil {
		return nil, err
	}
	streams := map[int][]listed{}
	for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		var p listed
		stream := -1
		for _, field := range strings.Split(line, "|") {
			k, v, _ := strings.Cut(field, "=")
			switch k {
			case "stream_index":
				stream, err = strconv.Atoi(v)
			case "pts_time":
				p.pts, err = strconv.ParseFloat(v, 64)
			case "size":
				p.size, err = strconv.Atoi(v)
			case "flags":
				p.key = strings.HasPrefix(v, "K")
			case "data_hash":
				p.hash = strings.TrimPrefix(v, "MD5:")
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		if stream < 0 || p.hash == "" {
			return nil, errors.New("bad packet list of " + name)
		}
		streams[stream] = append(streams[stream], p)
	}
	return streams, nil
}

// checkRead compares every packet a reader gives with ffprobe's list: the
// same tracks, the same bytes in the same order, times that differ by one
// constant per track (libraries differ in how they apply edit lists and codec
// delays), and for video the same key frames.
func checkRead(data []byte, name string, r Reader) error {
	want, err := reference(name)
	if err != nil {
		return err
	}
	got := map[int][]listed{}
	if err := r.Read(data, func(p Packet) {
		got[p.Track] = append(got[p.Track], listed{len(p.Data), fmt.Sprintf("%x", md5.Sum(p.Data)), float64(p.PTS) / 1e9, p.Key, bytes.HasPrefix(p.Data, []byte{0, 0, 0, 1})})
	}); err != nil {
		return err
	}
	if len(got) != len(want) {
		return fmt.Errorf("gives packets of %d tracks, ffprobe of %d", len(got), len(want))
	}
	tracks := slices.Sorted(maps.Keys(got))
	for i, s := range slices.Sorted(maps.Keys(want)) {
		w, g := want[s], got[tracks[i]]
		if len(g) != len(w) {
			return fmt.Errorf("track %d: %d packets, ffprobe has %d", tracks[i], len(g), len(w))
		}
		video := slices.ContainsFunc(w, func(p listed) bool { return !p.key })
		offset := g[0].pts - w[0].pts
		for n := range w {
			switch {
			case g[n].annexB && g[n].hash != w[n].hash:
				return fmt.Errorf("track %d packet %d is converted to Annex B, not given as stored", tracks[i], n)
			case g[n].size != w[n].size || g[n].hash != w[n].hash:
				return fmt.Errorf("track %d packet %d: %d bytes that are not the stored packet's %d", tracks[i], n, g[n].size, w[n].size)
			case g[n].pts-w[n].pts-offset > 0.0015 || g[n].pts-w[n].pts-offset < -0.0015:
				return fmt.Errorf("track %d packet %d: time %.4f s, ffprobe has %.4f s (%.4f s apart at the start)", tracks[i], n, g[n].pts, w[n].pts, offset)
			case video && g[n].key != w[n].key:
				return fmt.Errorf("track %d packet %d: key frame %v, ffprobe says %v", tracks[i], n, g[n].key, w[n].key)
			}
		}
	}
	return nil
}

// seekTargets are the two places the seek check and benchmark go to in turn,
// between key frames of the twenty-minute inputs.
var seekTargets = [2]time.Duration{800900 * time.Millisecond, 400900 * time.Millisecond}

// gop is the inputs' key frame spacing.
const gop = 2 * time.Second

// checkSeek asks that a seek give a video key frame at or shortly before the
// target.
func checkSeek(data []byte, r Reader) error {
	seek, err := r.Seek(data)
	if err != nil {
		return err
	}
	for _, at := range seekTargets {
		p, err := seek(at)
		if err != nil {
			return err
		}
		if d := at - time.Duration(p.PTS); !p.Key || d < -100*time.Millisecond || d > gop+100*time.Millisecond {
			return fmt.Errorf("a seek to %v gives a packet at %v, key frame %v", at, time.Duration(p.PTS), p.Key)
		}
	}
	return nil
}

var (
	verdicts   = map[string]error{}
	verdictsMu sync.Mutex
)

// Check says whether a reader does an operation, "read", "file" or "seek",
// rightly on a file. A panic fails it.
func Check(data []byte, f File, r Reader, op string) (err error) {
	key := f.Name + "/" + r.Name + "/" + op
	verdictsMu.Lock()
	err, ok := verdicts[key]
	verdictsMu.Unlock()
	if ok {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
		verdictsMu.Lock()
		verdicts[key] = err
		verdictsMu.Unlock()
	}()
	if op == "seek" {
		return checkSeek(data, r)
	}
	if op == "file" {
		r.Read = func(_ []byte, emit func(Packet)) error {
			return r.File(filepath.Join(DataDir(), f.File), emit)
		}
	}
	return checkRead(data, f.File, r)
}
