package h264_test

import (
	"encoding/hex"
	"fmt"

	"recursiveai.org/go/onemedia/h264"
)

// This example runs a container track through the package: the configuration
// record once, then each packet, giving what a decoder needs for each picture.
// The video is three 16x16 pictures, an IDR picture and two P pictures.
func Example() {
	unhex := func(s string) []byte {
		b, _ := hex.DecodeString(s)
		return b
	}
	record := unhex("014d001effe10006674d001ef6f201000468ce3880")
	packets := [][]byte{unhex("000000046588840c"), unhex("00000004419a2430"), unhex("00000004419a4830")}

	var (
		parser      h264.Parser
		tracker     h264.Tracker
		slice, prev h264.SliceHeader
		picture     h264.Picture
		done        h264.Done
		lists       h264.RefLists
		nals        []h264.NAL
		annexB      []byte
		offsets     []int
		open        bool
	)
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	output := func(pictures []h264.Output) {
		for _, o := range pictures {
			fmt.Printf("show slot %d, order count %d\n", o.Slot, o.TopOrderCnt)
		}
	}
	end := func() {
		if open {
			check(tracker.End(&done)) // the picture has been decoded
			output(done.Output)
			open = false
		}
	}

	config, err := h264.ParseConfig(record)
	check(err)
	check(parser.AddConfig(config))
	for _, packet := range packets {
		nals, err = h264.AppendNALs(nals[:0], packet, config.LengthSize)
		check(err)
		// The bitstream to hand to a decoder, and where each slice starts.
		annexB, offsets = h264.AppendAnnexB(annexB[:0], offsets[:0], nals)
		for _, n := range nals {
			switch {
			case n.Type == h264.NALSPS || n.Type == h264.NALPPS:
				check(parser.Add(n))
			case n.Type.IsSlice():
				check(parser.ParseSlice(n, &slice))
				if slice.RedundantPicCnt > 0 {
					continue
				}
				if open && slice.StartsPicture(&prev) {
					end()
				}
				if !open {
					check(tracker.Begin(&slice, &picture))
					output(picture.Output)
					open = true
					fmt.Printf("picture: order count %d, into slot %d, %d references\n",
						picture.TopOrderCnt, picture.Slot, len(picture.References))
				}
				check(tracker.RefLists(&slice, &lists))
				for _, r := range lists.L0 {
					fmt.Printf("  predicts from slot %d\n", r.Slot)
				}
				prev = slice
			}
		}
		// Submit the picture here: annexB, offsets, picture and lists.
	}
	end()
	output(tracker.Flush(nil))

	// Output:
	// picture: order count 0, into slot 0, 0 references
	// picture: order count 2, into slot 1, 1 references
	//   predicts from slot 0
	// picture: order count 4, into slot 2, 2 references
	//   predicts from slot 1
	// show slot 0, order count 0
	// show slot 1, order count 2
	// show slot 2, order count 4
}
