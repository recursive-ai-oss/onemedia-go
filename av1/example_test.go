package av1_test

import (
	"encoding/hex"
	"fmt"

	"recursiveai.org/go/onemedia/av1"
)

func Example() {
	// Two packets of a 352x288 stream: a key frame, then a frame that shows
	// it again. Their tile data is made up: nothing here decodes it.
	config, _ := hex.DecodeString("81080c000a0b0000004222bf1f32866030")
	packets := []string{"1200320d1001190028a14510088810abcd", "12001a0188"}

	var p av1.Parser
	var t av1.Tracker
	var frame av1.Frame
	var pic av1.Picture
	var done av1.Done
	var obus []av1.OBU

	cfg, err := av1.ParseConfig(config)
	if err == nil {
		err = p.AddConfig(cfg)
	}
	for _, s := range packets {
		packet, _ := hex.DecodeString(s)
		if err == nil {
			obus, err = av1.AppendOBUs(obus[:0], packet)
		}
		for _, o := range obus {
			complete, perr := p.Parse(o, &frame)
			if perr != nil {
				err = perr
			}
			if !complete {
				continue
			}
			if err = t.Begin(&frame, &pic); err != nil {
				break
			}
			for _, out := range pic.Output {
				fmt.Printf("show slot %d\n", out.Slot)
			}
			if !frame.Header.ShowExistingFrame {
				fmt.Printf("decode %d tile(s) of %dx%d into slot %d\n",
					len(frame.Tiles), frame.Header.FrameWidth, frame.Header.FrameHeight, pic.Slot)
			}
			if err = t.End(&done); err != nil {
				break
			}
			for _, out := range done.Output {
				fmt.Printf("show slot %d\n", out.Slot)
			}
		}
	}
	if err != nil {
		fmt.Println(err)
	}
	// Output:
	// decode 1 tile(s) of 352x288 into slot 0
	// show slot 0
	// show slot 0
}
