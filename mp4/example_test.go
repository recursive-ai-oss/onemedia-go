package mp4_test

import (
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onemedia/mp4"
)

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
	r, err := mp4.Open(f, info.Size())
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range r.Tracks() {
		edits, timescale := r.Edits(t.ID)
		fmt.Println(t.ID, t.CodecString, len(edits), "edits, movie timescale", timescale)
	}
}
