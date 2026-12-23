package bench

import (
	"bytes"
	"errors"
	"io"
	"os"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"
	abema "github.com/abema/go-mp4"
	"github.com/deepch/vdk/av"
	vdkmp4 "github.com/deepch/vdk/format/mp4"
	g2mp4 "github.com/gen2brain/demux/mp4"
	goavmp4 "github.com/thesyncim/goav/container/mp4"
	yaping "github.com/yapingcat/gomedia/go-mp4"
)

// ns converts ticks of a timescale to nanoseconds.
func ns(ticks int64, timescale uint32) int64 {
	if timescale == 0 {
		return 0
	}
	s := int64(timescale)
	return ticks/s*1e9 + ticks%s*1e9/s
}

// eyevinnBytes gives the n bytes of an mdat box that begin at offset at of the
// file. They may be valid only until the next call.
type eyevinnBytes func(mdat *mp4.MdatBox, at, n uint64) ([]byte, error)

// eyevinnRead parses the file and points into it, in memory.
func eyevinnRead(data []byte, emit func(Packet)) error {
	f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	if err != nil {
		return err
	}
	return eyevinnWalk(f, func(_ *mp4.MdatBox, at, n uint64) ([]byte, error) {
		if at > uint64(len(data)) || n > uint64(len(data))-at {
			return nil, io.ErrUnexpectedEOF
		}
		return data[at : at+n], nil
	}, emit)
}

// eyevinnLazy leaves the media on disk (DecModeLazyMdat) and copies each chunk
// or track run into one buffer with MdatBox.CopyData.
func eyevinnLazy(file *os.File, _ int64, emit func(Packet)) error {
	f, err := mp4.DecodeFile(file, mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	return eyevinnWalk(f, func(mdat *mp4.MdatBox, at, n uint64) ([]byte, error) {
		buf.Reset()
		_, err := mdat.CopyData(int64(at), int64(n), file, &buf)
		return buf.Bytes(), err
	}, emit)
}

// eyevinnWhole is mp4ff's ReadMP4File, which loads the whole file.
func eyevinnWhole(path string, emit func(Packet)) error {
	f, err := mp4.ReadMP4File(path)
	if err != nil {
		return err
	}
	return eyevinnWalk(f, func(mdat *mp4.MdatBox, at, n uint64) ([]byte, error) {
		from := at - mdat.PayloadAbsoluteOffset()
		if from > uint64(len(mdat.Data)) || n > uint64(len(mdat.Data))-from {
			return nil, io.ErrUnexpectedEOF
		}
		return mdat.Data[from : from+n], nil
	}, emit)
}

// eyevinnWalk takes the sample tables, or fragments, that mp4ff parsed.
func eyevinnWalk(f *mp4.File, load eyevinnBytes, emit func(Packet)) error {
	if f.IsFragmented() {
		return eyevinnFragments(f, load, emit)
	}
	for _, trak := range f.Moov.Traks {
		id, scale := int(trak.Tkhd.TrackID), trak.Mdia.Mdhd.Timescale
		stbl := trak.Mdia.Minf.Stbl
		count := trak.GetNrSamples()
		samples, err := trak.GetSampleData(1, count)
		if err != nil {
			return err
		}
		ranges, err := trak.GetRangesForSampleInterval(1, count)
		if err != nil {
			return err
		}
		var dts int64
		n := 0
		for _, r := range ranges {
			chunk, err := load(f.Mdat, r.Offset, r.Size)
			if err != nil {
				return err
			}
			for at := uint64(0); at < r.Size && n < len(samples); n++ {
				s := samples[n]
				if at+uint64(s.Size) > uint64(len(chunk)) {
					return io.ErrUnexpectedEOF
				}
				key := stbl.Stss == nil || stbl.Stss.IsSyncSample(uint32(n+1))
				emit(Packet{id, chunk[at : at+uint64(s.Size)], ns(dts+int64(s.CompositionTimeOffset), scale), key})
				at += uint64(s.Size)
				dts += int64(s.Dur)
			}
		}
	}
	return nil
}

func eyevinnFragments(f *mp4.File, load eyevinnBytes, emit func(Packet)) error {
	if f.Init == nil || f.Init.Moov.Mvex == nil {
		return errors.New("no initialization segment")
	}
	for _, trak := range f.Init.Moov.Traks {
		id, scale := trak.Tkhd.TrackID, trak.Mdia.Mdhd.Timescale
		trex, ok := f.Init.Moov.Mvex.GetTrex(id)
		if !ok {
			return errors.New("no trex")
		}
		for _, segment := range f.Segments {
			for _, fragment := range segment.Fragments {
				for _, traf := range fragment.Moof.Trafs {
					if traf.Tfhd.TrackID != id {
						continue
					}
					tfhd := traf.Tfhd
					base := fragment.Moof.StartPos
					if tfhd.HasBaseDataOffset() {
						base = tfhd.BaseDataOffset
					}
					var dts int64
					if traf.Tfdt != nil {
						dts = int64(traf.Tfdt.BaseMediaDecodeTime())
					}
					for _, trun := range traf.Truns {
						trun.AddSampleDefaultValues(tfhd, trex)
						var size uint64
						for _, s := range trun.Samples {
							size += uint64(s.Size)
						}
						run, err := load(fragment.Mdat, base+uint64(int64(trun.DataOffset)), size)
						if err != nil {
							return err
						}
						if size > uint64(len(run)) {
							return io.ErrUnexpectedEOF
						}
						at := uint64(0)
						for _, s := range trun.Samples {
							// ISO/IEC 14496-12 8.8.3.1: sample_is_non_sync_sample.
							key := s.Flags&0x00010000 == 0
							emit(Packet{int(id), run[at : at+uint64(s.Size)], ns(dts+int64(s.CompositionTimeOffset), scale), key})
							at += uint64(s.Size)
							dts += int64(s.Dur)
						}
					}
				}
			}
		}
	}
	return nil
}

// abemaRead walks the tables go-mp4's Probe returns. Probe gives no sync
// samples, which are read from stss, and no samples of fragments.
func abemaRead(data []byte, emit func(Packet)) error {
	return abemaWalk(bytes.NewReader(data), func(at, n uint64) ([]byte, error) {
		if at > uint64(len(data)) || n > uint64(len(data))-at {
			return nil, io.ErrUnexpectedEOF
		}
		return data[at : at+n], nil
	}, emit)
}

// abemaFile reads each chunk into one buffer: go-mp4 reads no media itself.
func abemaFile(f *os.File, _ int64, emit func(Packet)) error {
	var buf []byte
	return abemaWalk(f, func(at, n uint64) ([]byte, error) {
		if n > uint64(cap(buf)) {
			buf = make([]byte, n)
		}
		_, err := f.ReadAt(buf[:n], int64(at))
		return buf[:n], err
	}, emit)
}

func abemaWalk(r io.ReadSeeker, load func(at, n uint64) ([]byte, error), emit func(Packet)) error {
	info, err := abema.Probe(r)
	if err != nil {
		return err
	}
	boxes, err := abema.ExtractBoxesWithPayload(r, nil, []abema.BoxPath{
		{abema.BoxTypeMoov(), abema.BoxTypeTrak(), abema.BoxTypeTkhd()},
		{abema.BoxTypeMoov(), abema.BoxTypeTrak(), abema.BoxTypeMdia(), abema.BoxTypeMinf(), abema.BoxTypeStbl(), abema.BoxTypeStss()},
	})
	if err != nil {
		return err
	}
	sync := map[uint32][]uint32{}
	var id uint32
	for _, b := range boxes {
		switch p := b.Payload.(type) {
		case *abema.Tkhd:
			id = p.TrackID
		case *abema.Stss:
			sync[id] = p.SampleNumber
		}
	}
	for _, t := range info.Tracks {
		if len(t.Samples) == 0 {
			return errors.New("Probe gives no samples")
		}
		keys, all := sync[t.TrackID], false
		if _, ok := sync[t.TrackID]; !ok {
			all = true
		}
		var dts int64
		n := 0
		for _, c := range t.Chunks {
			var size uint64
			for i := 0; i < int(c.SamplesPerChunk) && n+i < len(t.Samples); i++ {
				size += uint64(t.Samples[n+i].Size)
			}
			chunk, err := load(c.DataOffset, size)
			if err != nil {
				return err
			}
			at := uint64(0)
			for i := uint32(0); i < c.SamplesPerChunk && n < len(t.Samples); i++ {
				s := t.Samples[n]
				n++
				key := all
				if len(keys) > 0 && keys[0] == uint32(n) {
					key, keys = true, keys[1:]
				}
				emit(Packet{int(t.TrackID), chunk[at : at+uint64(s.Size)], ns(dts+s.CompositionTimeOffset, t.Timescale), key})
				at += uint64(s.Size)
				dts += int64(s.TimeDelta)
			}
		}
	}
	return nil
}

func g2MP4Read(data []byte, emit func(Packet)) error {
	return g2MP4(bytes.NewReader(data), int64(len(data)), emit)
}

func g2MP4(r io.ReaderAt, size int64, emit func(Packet)) error {
	f, err := g2mp4.Open(r, size)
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
			emit(Packet{int(t.ID), s.Data, ns(s.PTS, t.Timescale), s.Key})
		}
	}
	return nil
}

// goavMP4Read: the library's CTS is the presentation time.
func goavMP4Read(data []byte, emit func(Packet)) error {
	return goavMP4(bytes.NewReader(data), int64(len(data)), emit)
}

func goavMP4(r io.ReaderAt, size int64, emit func(Packet)) error {
	d, err := goavmp4.NewDemuxer(r, size)
	if err != nil {
		return err
	}
	tracks := d.Tracks()
	var s goavmp4.Sample
	var buf []byte
	for {
		if err := d.ReadInto(buf, &s); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		buf = s.Data[:0]
		emit(Packet{int(tracks[s.TrackIndex].ID), s.Data, ns(s.CTS, s.Timescale), s.Keyframe})
	}
}

func yapingRead(data []byte, emit func(Packet)) error {
	return yaping4(bytes.NewReader(data), emit)
}

func yaping4(r io.ReadSeeker, emit func(Packet)) error {
	d := yaping.CreateMp4Demuxer(r)
	if _, err := d.ReadHead(); err != nil {
		return err
	}
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		// Its times are in milliseconds, and it has no key frame flag.
		emit(Packet{Track: p.TrackId, Data: p.Data, PTS: int64(p.Pts) * 1e6})
	}
}

// vdkRead serves vdk's readers of both containers.
func vdkRead(d interface {
	Streams() ([]av.CodecData, error)
	ReadPacket() (av.Packet, error)
}, emit func(Packet)) error {
	if _, err := d.Streams(); err != nil {
		return err
	}
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		emit(Packet{Track: int(p.Idx) + 1, Data: p.Data, PTS: int64(p.Time + p.CompositionTime), Key: p.IsKeyFrame})
	}
}

var mp4Readers = []Reader{
	ours,
	{Name: "Eyevinn/mp4ff-whole", File: eyevinnWhole},
	{Name: "Eyevinn/mp4ff", Read: eyevinnRead, File: onDisk(eyevinnLazy), Open: func(data []byte) error {
		_, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeMode(mp4.DecModeLazyMdat))
		return err
	}},
	{Name: "abema/go-mp4", Read: abemaRead, File: onDisk(abemaFile), Open: func(data []byte) error {
		_, err := abema.Probe(bytes.NewReader(data))
		return err
	}},
	{Name: "gen2brain/demux", Read: g2MP4Read, File: onDisk(func(f *os.File, size int64, emit func(Packet)) error {
		return g2MP4(f, size, emit)
	}), Open: func(data []byte) error {
		_, err := g2mp4.Open(bytes.NewReader(data), int64(len(data)))
		return err
	}},
	{Name: "thesyncim/goav", Read: goavMP4Read, File: onDisk(func(f *os.File, size int64, emit func(Packet)) error {
		return goavMP4(f, size, emit)
	}), Open: func(data []byte) error {
		_, err := goavmp4.NewDemuxer(bytes.NewReader(data), int64(len(data)))
		return err
	}},
	{Name: "yapingcat/gomedia", Read: yapingRead, File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
		return yaping4(f, emit)
	}), Open: func(data []byte) error {
		_, err := yaping.CreateMp4Demuxer(bytes.NewReader(data)).ReadHead()
		return err
	}},
	{Name: "deepch/vdk",
		File: onDisk(func(f *os.File, _ int64, emit func(Packet)) error {
			return vdkRead(vdkmp4.NewDemuxer(f), emit)
		}),
		Read: func(data []byte, emit func(Packet)) error {
			return vdkRead(vdkmp4.NewDemuxer(bytes.NewReader(data)), emit)
		},
		Open: func(data []byte) error {
			_, err := vdkmp4.NewDemuxer(bytes.NewReader(data)).Streams()
			return err
		},
		Seek: func(data []byte) (func(time.Duration) (Packet, error), error) {
			d := vdkmp4.NewDemuxer(bytes.NewReader(data))
			if _, err := d.Streams(); err != nil {
				return nil, err
			}
			return func(at time.Duration) (Packet, error) {
				if err := d.SeekToTime(at); err != nil {
					return Packet{}, err
				}
				for {
					p, err := d.ReadPacket()
					if err != nil || p.Idx == 0 {
						return Packet{Track: 1, Data: p.Data, PTS: int64(p.Time + p.CompositionTime), Key: p.IsKeyFrame}, err
					}
				}
			}, nil
		}},
}
