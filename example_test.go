package onemedia_test

import (
	"io"
	"log"
	"os"
	"time"

	"recursiveai.org/go/onemedia"
)

// ExampleOpen plays the sound of a file from 30 seconds in.
func ExampleOpen() {
	f, err := os.Open("movie.mp4")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		log.Fatal(err)
	}
	r, err := onemedia.Open(f, info.Size())
	if err != nil {
		log.Fatal(err)
	}

	// The first audio track that can be read, a default one before others.
	var audio onemedia.Track
	found := false
	for _, t := range r.Tracks() {
		if t.Kind == onemedia.KindAudio && t.Err == nil && (!found || t.Default && !audio.Default) {
			audio, found = t, true
		}
	}
	if !found {
		log.Fatal("no audio")
	}
	r.Select(audio.ID)
	// What the audio decoder says it has to decode before the point it resumes
	// at: here two packets and 3840 frames.
	r.SetPreroll(audio.ID, 2, 3840)

	target := 30 * time.Second
	if err := r.Seek(target); err != nil {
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
		// Decode p.Data. Play nothing of a packet with p.Discard set; of
		// the others drop p.SkipStart frames at the start, p.SkipEnd at
		// the end, and what comes before the target:
		start := audio.Timebase.Duration(p.PTS)
		if !p.Discard && start < target {
			log.Printf("drop the first %v of this packet", target-start)
		}
	}
}
