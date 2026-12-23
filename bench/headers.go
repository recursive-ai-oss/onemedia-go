package bench

import (
	"bytes"
	"fmt"

	"recursiveai.org/go/onemedia"
	"recursiveai.org/go/onemedia/av1"
	"recursiveai.org/go/onemedia/h264"
	"recursiveai.org/go/onemedia/h265"
	"recursiveai.org/go/onemedia/vp9"
)

// Stream is one input of the header parsing rows: a video track's
// configuration and packets, held in memory.
type Stream struct {
	Name, File string
	// Parse reads every header and runs the reference tracker over the
	// packets, giving how many pictures were decoded and how many put out.
	Parse func(config []byte, packets [][]byte) (pictures, shown int, err error)
}

// Streams lists the header parsing rows.
var Streams = []Stream{
	{"h264-1080p", "headers-h264.mp4", parseH264},
	{"h265-1080p", "headers-h265.mp4", parseH265},
	{"vp9-1080p", "headers-vp9.webm", parseVP9},
	{"av1-1080p", "headers-av1.mp4", parseAV1},
}

// VideoPackets takes the video track out of a file.
func VideoPackets(data []byte) (config []byte, packets [][]byte, err error) {
	r, err := openOurs(data)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range r.Tracks() {
		if t.Kind == onemedia.KindVideo {
			r.Select(t.ID)
			config = t.Config
		}
	}
	err = readOurs(r, func(p Packet) { packets = append(packets, bytes.Clone(p.Data)) })
	if err == nil && len(packets) == 0 {
		err = fmt.Errorf("no video packets")
	}
	return config, packets, err
}

func parseH264(config []byte, packets [][]byte) (pictures, shown int, err error) {
	var (
		parser      h264.Parser
		tracker     h264.Tracker
		slice, prev h264.SliceHeader
		picture     h264.Picture
		done        h264.Done
		lists       h264.RefLists
		nals        []h264.NAL
		open        bool
	)
	c, err := h264.ParseConfig(config)
	if err == nil {
		err = parser.AddConfig(c)
	}
	if err != nil {
		return 0, 0, err
	}
	end := func() error {
		if !open {
			return nil
		}
		open = false
		err := tracker.End(&done)
		shown += len(done.Output)
		return err
	}
	for _, packet := range packets {
		if nals, err = h264.AppendNALs(nals[:0], packet, c.LengthSize); err != nil {
			return pictures, shown, err
		}
		for _, n := range nals {
			switch {
			case n.Type == h264.NALSPS || n.Type == h264.NALPPS:
				err = parser.Add(n)
			case n.Type.IsSlice():
				if err = parser.ParseSlice(n, &slice); err != nil || slice.RedundantPicCnt > 0 {
					break
				}
				if open && slice.StartsPicture(&prev) {
					err = end()
				}
				if err == nil && !open {
					err = tracker.Begin(&slice, &picture)
					shown += len(picture.Output)
					pictures++
					open = true
				}
				if err == nil {
					err = tracker.RefLists(&slice, &lists)
				}
				prev = slice
			}
			if err != nil {
				return pictures, shown, err
			}
		}
	}
	err = end()
	shown += len(tracker.Flush(nil))
	return pictures, shown, err
}

func parseH265(config []byte, packets [][]byte) (pictures, shown int, err error) {
	var (
		parser      h265.Parser
		tracker     h265.Tracker
		slice, prev h265.SliceHeader
		picture     h265.Picture
		done        h265.Done
		lists       h265.RefLists
		nals        []h265.NAL
		open        bool
	)
	c, err := h265.ParseConfig(config)
	if err == nil {
		err = parser.AddConfig(c)
	}
	if err != nil {
		return 0, 0, err
	}
	end := func() error {
		if !open {
			return nil
		}
		open = false
		err := tracker.End(&done)
		shown += len(done.Output)
		return err
	}
	for _, packet := range packets {
		parser.StartPacket()
		if nals, err = h265.AppendNALs(nals[:0], packet, c.LengthSize); err != nil {
			return pictures, shown, err
		}
		for _, n := range nals {
			if !n.IsSlice() {
				if err = parser.Add(n); err != nil {
					return pictures, shown, err
				}
				continue
			}
			if err = parser.ParseSlice(n, &slice); err != nil {
				return pictures, shown, err
			}
			if open && slice.StartsPicture(&prev) {
				err = end()
			}
			if err == nil && !open {
				err = tracker.Begin(&slice, &picture)
				shown += len(picture.Output)
				pictures++
				open = true
			}
			if err == nil {
				err = tracker.RefLists(&slice, &lists)
			}
			if err != nil {
				return pictures, shown, err
			}
			prev = slice
		}
	}
	err = end()
	shown += len(tracker.Flush(nil))
	return pictures, shown, err
}

func parseVP9(config []byte, packets [][]byte) (pictures, shown int, err error) {
	var (
		parser  vp9.Parser
		tracker vp9.Tracker
		frames  []vp9.CodedFrame
		frame   vp9.Frame
		picture vp9.Picture
		done    vp9.Done
	)
	if len(config) > 0 {
		c, err := vp9.ParseConfig(config)
		if err != nil {
			return 0, 0, err
		}
		parser.AddConfig(c)
	}
	for _, packet := range packets {
		if frames, err = vp9.AppendFrames(frames[:0], packet); err != nil {
			return pictures, shown, err
		}
		for _, f := range frames {
			if err = parser.Parse(f, &frame); err == nil {
				err = tracker.Begin(&frame, &picture)
			}
			if err != nil {
				return pictures, shown, err
			}
			shown += len(picture.Output)
			if !frame.Header.ShowExistingFrame {
				pictures++
			}
			if err = tracker.End(&done); err != nil {
				return pictures, shown, err
			}
			shown += len(done.Output)
		}
	}
	return pictures, shown, nil
}

func parseAV1(config []byte, packets [][]byte) (pictures, shown int, err error) {
	var (
		parser  av1.Parser
		tracker av1.Tracker
		obus    []av1.OBU
		frame   av1.Frame
		picture av1.Picture
		done    av1.Done
	)
	c, err := av1.ParseConfig(config)
	if err == nil {
		err = parser.AddConfig(c)
	}
	if err != nil {
		return 0, 0, err
	}
	for _, packet := range packets {
		if obus, err = av1.AppendOBUs(obus[:0], packet); err != nil {
			return pictures, shown, err
		}
		for _, o := range obus {
			complete, err := parser.Parse(o, &frame)
			if err == nil && complete {
				err = tracker.Begin(&frame, &picture)
			}
			if err != nil {
				return pictures, shown, err
			}
			if !complete {
				continue
			}
			shown += len(picture.Output)
			if !picture.Skip {
				pictures++
			}
			if err = tracker.End(&done); err != nil {
				return pictures, shown, err
			}
			shown += len(done.Output)
		}
	}
	shown += len(tracker.Flush(nil))
	return pictures, shown, nil
}
