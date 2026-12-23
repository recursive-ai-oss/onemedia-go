package bench

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"time"

	"github.com/at-wat/ebml-go"
	"github.com/at-wat/ebml-go/webm"
	vdkmkv "github.com/deepch/vdk/format/mkv"
	g2mkv "github.com/gen2brain/demux/mkv"
	luispater "github.com/luispater/matroska-go"
	"github.com/remko/go-mkvparse"
	goavmkv "github.com/thesyncim/goav/container/matroska"

	"recursiveai.org/go/onemedia"
)

// maxPacket is more than any packet of the inputs.
const maxPacket = 1 << 20

// atwatRead unmarshals the whole file into ebml-go's WebM structures and walks
// them. Times are in units of the segment's TimecodeScale.
func atwatRead(data []byte, emit func(Packet)) error {
	return atwat(bytes.NewReader(data), emit)
}

func atwat(r io.Reader, emit func(Packet)) error {
	var file struct {
		Header  webm.EBMLHeader `ebml:"EBML"`
		Segment webm.Segment    `ebml:"Segment"`
	}
	if err := ebml.Unmarshal(r, &file, ebml.WithIgnoreUnknown(true)); err != nil {
		return err
	}
	scale := int64(file.Segment.Info.TimecodeScale)
	var blocks []Packet
	for _, c := range file.Segment.Cluster {
		blocks = blocks[:0]
		for _, b := range c.SimpleBlock {
			for _, d := range b.Data {
				blocks = append(blocks, Packet{int(b.TrackNumber), d, (int64(c.Timecode) + int64(b.Timecode)) * scale, b.Keyframe})
			}
		}
		simple := len(blocks)
		for _, g := range c.BlockGroup {
			for _, d := range g.Block.Data {
				blocks = append(blocks, Packet{int(g.Block.TrackNumber), d, (int64(c.Timecode) + int64(g.Block.Timecode)) * scale, g.ReferenceBlock == 0})
			}
		}
		// The structures keep the two kinds apart; time puts them back
		// in order.
		if simple < len(blocks) {
			slices.SortStableFunc(blocks, func(a, b Packet) int { return cmp.Compare(a.PTS, b.PTS) })
		}
		for _, p := range blocks {
			emit(p)
		}
	}
	return nil
}

// remkoHandler takes the blocks go-mkvparse hands over apart, which that
// library leaves to its caller. Laced blocks, which these files have none of,
// are refused.
type remkoHandler struct {
	mkvparse.DefaultHandler
	emit           func(Packet)
	scale, cluster int64
	// A block of a group is held until the group says whether it refers to
	// another.
	block      []byte
	referenced bool
}

func (h *remkoHandler) HandleMasterBegin(id mkvparse.ElementID, _ mkvparse.ElementInfo) (bool, error) {
	if id == mkvparse.BlockGroupElement {
		h.block, h.referenced = nil, false
	}
	return true, nil
}

func (h *remkoHandler) HandleMasterEnd(id mkvparse.ElementID, _ mkvparse.ElementInfo) error {
	if id == mkvparse.BlockGroupElement && h.block != nil {
		return h.give(h.block, !h.referenced)
	}
	return nil
}

func (h *remkoHandler) HandleInteger(id mkvparse.ElementID, v int64, _ mkvparse.ElementInfo) error {
	switch id {
	case mkvparse.TimecodeScaleElement:
		h.scale = v
	case mkvparse.TimecodeElement:
		h.cluster = v
	case mkvparse.ReferenceBlockElement:
		h.referenced = true
	}
	return nil
}

func (h *remkoHandler) HandleBinary(id mkvparse.ElementID, v []byte, _ mkvparse.ElementInfo) error {
	switch id {
	case mkvparse.SimpleBlockElement:
		return h.give(v, len(v) > 3 && v[3]&0x80 != 0)
	case mkvparse.BlockElement:
		h.block = v
	}
	return nil
}

// give emits a block: RFC 9559 10.1, a track number, a time relative to the
// cluster's, flags and the frame.
func (h *remkoHandler) give(b []byte, key bool) error {
	if len(b) < 4 || b[0] < 0x80 || b[3]&0x06 != 0 {
		return errors.New("a block this benchmark does not take apart")
	}
	t := h.cluster + int64(int16(binary.BigEndian.Uint16(b[1:])))
	h.emit(Packet{int(b[0] & 0x7f), b[4:], t * h.scale, key})
	return nil
}

func remkoRead(data []byte, emit func(Packet)) error {
	return mkvparse.Parse(bytes.NewReader(data), &remkoHandler{emit: emit, scale: 1e6})
}

func g2MKVRead(data []byte, emit func(Packet)) error {
	return g2MKV(bytes.NewReader(data), int64(len(data)), emit)
}

func g2MKV(r io.ReaderAt, size int64, emit func(Packet)) error {
	f, err := g2mkv.Open(r, size)
	if err != nil {
		return err
	}
	var buf []byte
	for _, t := range f.Tracks {
		for i := range t.Len() {
			s, err := t.ReadSample(i, buf)
			if err != nil {
				return err
			}
			buf = s.Data[:0]
			emit(Packet{int(t.Number), s.Data, int64(s.PTS), s.Key})
		}
	}
	return nil
}

func goavMKVRead(data []byte, emit func(Packet)) error {
	return goavMKV(bytes.NewReader(data), emit)
}

func goavMKV(r io.Reader, emit func(Packet)) error {
	d, err := goavmkv.NewDemuxer(r, goavmkv.DemuxerOptions{})
	if err != nil {
		return err
	}
	// ReadPacket fills the room the caller gives it.
	p := goavmkv.Packet{Data: make([]byte, 0, maxPacket)}
	for {
		if err := d.ReadPacket(&p); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		emit(Packet{int(p.TrackID), p.Data, p.TimeNS, p.Keyframe})
	}
}

func luispaterRead(data []byte, emit func(Packet)) error {
	return luispaterDemux(bytes.NewReader(data), emit)
}

func luispaterDemux(r io.ReadSeeker, emit func(Packet)) error {
	d, err := luispater.NewDemuxer(r)
	if err != nil {
		return err
	}
	defer d.Close()
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		emit(Packet{int(p.Track), p.Data, int64(p.StartTime), p.Flags&luispater.KF != 0})
	}
}

var matroskaReaders = []Reader{
	ours,
	{Name: "at-wat/ebml-go", Read: atwatRead, File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
		return atwat(bufio.NewReader(f), emit)
	})},
	{Name: "remko/go-mkvparse", Read: remkoRead, File: func(path string, emit func(Packet)) error {
		return mkvparse.ParsePath(path, &remkoHandler{emit: emit, scale: 1e6})
	}},
	{Name: "gen2brain/demux", Read: g2MKVRead, File: onDisk(func(f *os.File, size int64, emit func(Packet)) error {
		return g2MKV(f, size, emit)
	}), Open: func(data []byte) error {
		_, err := g2mkv.Open(bytes.NewReader(data), int64(len(data)))
		return err
	}},
	{Name: "thesyncim/goav", Read: goavMKVRead, File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
		return goavMKV(bufio.NewReader(f), emit)
	}),
		Open: func(data []byte) error {
			_, err := goavmkv.NewDemuxer(bytes.NewReader(data), goavmkv.DemuxerOptions{})
			return err
		},
		Seek: func(data []byte) (func(time.Duration) (Packet, error), error) {
			d, err := goavmkv.NewDemuxer(bytes.NewReader(data), goavmkv.DemuxerOptions{})
			if err != nil {
				return nil, err
			}
			video := videoNumber(data)
			p := goavmkv.Packet{Data: make([]byte, 0, maxPacket)}
			return func(at time.Duration) (Packet, error) {
				if err := d.SeekToTrackTime(uint32(video), int64(at)); err != nil {
					return Packet{}, err
				}
				for {
					err := d.ReadPacket(&p)
					if err != nil || int(p.TrackID) == video {
						return Packet{int(p.TrackID), p.Data, p.TimeNS, p.Keyframe}, err
					}
				}
			}, nil
		}},
	{Name: "luispater/matroska-go", Read: luispaterRead, File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
		return luispaterDemux(f, emit)
	}),
		Open: func(data []byte) error {
			d, err := luispater.NewDemuxer(bytes.NewReader(data))
			if err == nil {
				d.Close()
			}
			return err
		},
		Seek: func(data []byte) (func(time.Duration) (Packet, error), error) {
			d, err := luispater.NewDemuxer(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			video := videoNumber(data)
			return func(at time.Duration) (Packet, error) {
				d.Seek(uint64(at), luispater.SeekToPrevKeyFrame)
				for {
					p, err := d.ReadPacket()
					if err != nil {
						return Packet{}, err
					}
					if int(p.Track) == video {
						return Packet{int(p.Track), p.Data, int64(p.StartTime), p.Flags&luispater.KF != 0}, nil
					}
				}
			}, nil
		}},
	{Name: "deepch/vdk", File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
		return vdkRead(vdkmkv.NewDemuxer(bufio.NewReader(f)), emit)
	}), Read: func(data []byte, emit func(Packet)) error {
		return vdkRead(vdkmkv.NewDemuxer(bytes.NewReader(data)), emit)
	}, Open: func(data []byte) error {
		_, err := vdkmkv.NewDemuxer(bytes.NewReader(data)).Streams()
		return err
	}},
}

// videoNumber is the number of a file's video track.
func videoNumber(data []byte) int {
	r, err := openOurs(data)
	if err != nil {
		return 0
	}
	for _, t := range r.Tracks() {
		if t.Kind == onemedia.KindVideo {
			return t.ID
		}
	}
	return 0
}
