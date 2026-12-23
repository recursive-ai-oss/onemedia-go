package bench

import (
	"bytes"
	"io"
	"os"
	"time"

	"recursiveai.org/go/onemedia"
)

func openOurs(data []byte) (*onemedia.Reader, error) {
	return onemedia.Open(bytes.NewReader(data), int64(len(data)))
}

// readOurs gives every packet of r to emit.
func readOurs(r *onemedia.Reader, emit func(Packet)) error {
	tracks := r.Tracks()
	var scale [64]onemedia.Rational
	for _, t := range tracks {
		if t.ID >= 0 && t.ID < len(scale) {
			scale[t.ID] = t.Timebase
		}
	}
	var p onemedia.Packet
	for {
		if err := r.ReadPacket(&p); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		b := scale[p.Track&63]
		emit(Packet{Track: p.Track, Data: p.Data, PTS: int64(b.Duration(p.PTS)), Key: p.Key})
	}
}

var ours = Reader{
	Name: Ours,
	Read: func(data []byte, emit func(Packet)) error {
		r, err := openOurs(data)
		if err != nil {
			return err
		}
		return readOurs(r, emit)
	},
	File: onDisk(func(f *os.File, size int64, emit func(Packet)) error {
		r, err := onemedia.Open(f, size)
		if err != nil {
			return err
		}
		return readOurs(r, emit)
	}),
	Open: func(data []byte) error {
		_, err := openOurs(data)
		return err
	},
	Seek: func(data []byte) (func(time.Duration) (Packet, error), error) {
		r, err := openOurs(data)
		if err != nil {
			return nil, err
		}
		var video onemedia.Track
		for _, t := range r.Tracks() {
			if t.Kind == onemedia.KindVideo {
				video = t
			}
		}
		r.Select(video.ID)
		var p onemedia.Packet
		return func(at time.Duration) (Packet, error) {
			if err := r.Seek(at); err != nil {
				return Packet{}, err
			}
			err := r.ReadPacket(&p)
			return Packet{Track: p.Track, Data: p.Data, PTS: int64(video.Timebase.Duration(p.PTS)), Key: p.Key}, err
		}, nil
	},
}
