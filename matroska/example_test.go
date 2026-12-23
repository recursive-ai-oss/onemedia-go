package matroska_test

import (
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onemedia/matroska"
)

func ExampleOpen() {
	f, err := os.Open("movie.mkv")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		log.Fatal(err)
	}
	r, err := matroska.Open(f, info.Size())
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range r.Tracks() {
		fmt.Println(t.ID, t.CodecString)
	}
	cues, err := r.Cues()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(cues), "cue points")
}
