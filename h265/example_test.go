package h265_test

import (
	"encoding/hex"
	"fmt"

	"recursiveai.org/go/onemedia/h265"
)

// This example runs a container track through the package: the configuration
// record once, then each packet, giving what a decoder needs for each picture.
// The video is four 64x64 pictures, decoded in the order 0, 2, 1, 3, their
// slice data cut short.
func Example() {
	unhex := func(s string) []byte {
		b, _ := hex.DecodeString(s)
		return b
	}
	record := unhex("0101600000009000000000001ef000fcfdf8f800000f03a00001001840010c01ffff016000000300" +
		"90000003000003001e913024a10001002942010101600000030090000003000003001ea02081059644e4930bc05a020000030002000003003210a2000100074401c172b02240")
	packets := [][]byte{
		unhex("0000000c2801ac1860bde2e39f27b331"),
		unhex("000000090201d0115660c1f16a"),
		unhex("0000000a0001e024be1832c08680"),
		unhex("0000000a0201d019f59830408780"),
	}

	var (
		parser      h265.Parser
		tracker     h265.Tracker
		slice, prev h265.SliceHeader
		picture     h265.Picture
		done        h265.Done
		lists       h265.RefLists
		nals        []h265.NAL
		annexB      []byte
		offsets     []int
		open        bool
	)
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	output := func(pictures []h265.Output) {
		for _, o := range pictures {
			fmt.Printf("show slot %d, order count %d\n", o.Slot, o.PicOrderCnt)
		}
	}
	end := func() {
		if open {
			check(tracker.End(&done)) // the picture has been decoded
			output(done.Output)
			open = false
		}
	}

	config, err := h265.ParseConfig(record)
	check(err)
	check(parser.AddConfig(config))
	for _, packet := range packets {
		parser.StartPacket() // a slice continues nothing of an earlier packet
		nals, err = h265.AppendNALs(nals[:0], packet, config.LengthSize)
		check(err)
		// The bitstream to hand to a decoder, and where each slice starts.
		annexB, offsets = h265.AppendAnnexB(annexB[:0], offsets[:0], nals)
		for _, n := range nals {
			if !n.IsSlice() {
				check(parser.Add(n)) // parameter sets; other units are ignored
				continue
			}
			check(parser.ParseSlice(n, &slice))
			if open && slice.StartsPicture(&prev) {
				end()
			}
			if !open {
				check(tracker.Begin(&slice, &picture))
				output(picture.Output)
				open = true
				fmt.Printf("picture: order count %d, into slot %d\n", picture.PicOrderCnt, picture.Slot)
			}
			check(tracker.RefLists(&slice, &lists))
			for _, r := range lists.L0 {
				fmt.Printf("  list 0: slot %d\n", r.Slot)
			}
			for _, r := range lists.L1 {
				fmt.Printf("  list 1: slot %d\n", r.Slot)
			}
			prev = slice
		}
		// Submit the picture here: annexB, offsets, picture and lists.
	}
	end()
	output(tracker.Flush(nil))

	// Output:
	// picture: order count 0, into slot 0
	// picture: order count 2, into slot 1
	//   list 0: slot 0
	// show slot 0, order count 0
	// picture: order count 1, into slot 2
	//   list 0: slot 0
	//   list 1: slot 1
	// show slot 2, order count 1
	// picture: order count 3, into slot 2
	//   list 0: slot 1
	// show slot 1, order count 2
	// show slot 2, order count 3
}
