package vp9_test

import (
	"fmt"

	"recursiveai.org/go/onemedia/vp9"
)

// Example decodes the packets of a track: a hidden frame and a shown one in a
// superframe, then a header that shows the hidden frame.
func Example() {
	packets := [][]byte{keyFrame(64, 64).bytes(), nil, showExisting(1)}
	hidden := interFrame(1 << 1)
	hidden.hidden = true
	packets[1] = superframe(hidden.bytes(), interFrame(1).bytes())

	var (
		p      vp9.Parser
		t      vp9.Tracker
		frames []vp9.CodedFrame
		frame  vp9.Frame
		pic    vp9.Picture
		done   vp9.Done
	)
	show := func(out []vp9.Output) {
		for _, o := range out {
			fmt.Printf("  show slot %d, %dx%d\n", o.Slot, o.Width, o.Height)
		}
	}
	for i, packet := range packets {
		fmt.Println("packet", i)
		var err error
		frames, err = vp9.AppendFrames(frames[:0], packet)
		if err != nil {
			fmt.Println(err)
			return
		}
		for _, c := range frames {
			if err := p.Parse(c, &frame); err != nil {
				fmt.Println(err)
				continue // skip a frame that cannot be read
			}
			if err := t.Begin(&frame, &pic); err != nil {
				fmt.Println(err)
				return
			}
			show(pic.Output)
			if !frame.Header.ShowExistingFrame {
				// Hand the hardware frame.Header, frame.Data, frame.Tiles,
				// pic.NameSlots, and pic.Slot to decode into.
				fmt.Printf("  decode into slot %d\n", pic.Slot)
			}
			if err := t.End(&done); err != nil {
				fmt.Println(err)
				return
			}
			show(done.Output)
		}
	}
	// Output:
	// packet 0
	//   decode into slot 0
	//   show slot 0, 64x64
	// packet 1
	//   decode into slot 1
	//   decode into slot 2
	//   show slot 2, 64x64
	// packet 2
	//   show slot 1, 64x64
}
