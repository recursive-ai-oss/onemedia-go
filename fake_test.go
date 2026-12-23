package onemedia

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/options"
	"recursiveai.org/go/onemedia/internal/source"
)

// A made-up container that exercises the seam. All integers are big endian.
//
//	file   = "FAKE" count(u8) track*count record*
//	track  = id(u8) kind(u8)
//	record = track(u8) key(u8) pts(i32, ms) duration(u32) length(u32) data

func init() {
	register(fakeSniff, func(r io.ReaderAt, size int64, opts ...Option) (container.Demuxer, error) {
		return fakeOpen(r, size, opts...)
	})
}

func fakeSniff(head []byte) bool { return bytes.HasPrefix(head, []byte("FAKE")) }

const fakeHeader = 14

type fakeDemuxer struct {
	src      source.Source
	win      *source.Window
	limits   container.Limits
	tracks   []container.Track
	selected []bool // by track index
	first    int64  // offset of the first record
	off      int64  // offset of the next record
	target   int64  // seek target in ms
	err      error  // returned until a Seek
}

func fakeOpen(r io.ReaderAt, size int64, opts ...container.Option) (*fakeDemuxer, error) {
	src, err := source.New(r, size)
	if err != nil {
		return nil, err
	}
	d := &fakeDemuxer{src: src, win: source.NewWindow(src, 4096), limits: options.Limits(opts)}
	h, err := d.win.Bytes(0, 5)
	if err != nil {
		return nil, &container.Error{Reason: "header", Err: fmt.Errorf("%w: %w", ErrFormat, err)}
	}
	n := int(h[4])
	if n > d.limits.MaxTracks {
		return nil, &container.Error{Offset: 4, Reason: "too many tracks", Err: ErrLimit}
	}
	for i := range n {
		b, err := d.win.Bytes(5+2*int64(i), 2)
		if err != nil {
			return nil, &container.Error{Offset: 5, Reason: "tracks", Err: fmt.Errorf("%w: %w", ErrFormat, err)}
		}
		d.tracks = append(d.tracks, container.Track{ID: int(b[0]), Kind: container.Kind(b[1]), Timebase: container.Rational{Num: 1, Den: 1000}})
		d.selected = append(d.selected, true)
	}
	d.first = 5 + 2*int64(n)
	d.off = d.first
	d.target = -1
	return d, nil
}

func (d *fakeDemuxer) Tracks() []container.Track       { return d.tracks }
func (d *fakeDemuxer) Duration() (time.Duration, bool) { return 0, false }

func (d *fakeDemuxer) SetPreroll(int, int, int) {}

func (d *fakeDemuxer) Select(ids ...int) {
	for i, t := range d.tracks {
		d.selected[i] = len(ids) == 0 || slices.Contains(ids, t.ID)
	}
}

type fakeRecord struct {
	track         int // index
	key           bool
	pts, duration int64
	data, length  int64 // data's offset and length
}

// record parses the record header at off; io.EOF stands for the end of the
// file, whether clean or cut short.
func (d *fakeDemuxer) record(off int64) (rec fakeRecord, err error) {
	h, err := d.win.Bytes(off, fakeHeader)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return rec, io.EOF
	}
	if err != nil {
		return rec, fmt.Errorf("fake: %w", err)
	}
	rec.track = slices.IndexFunc(d.tracks, func(t container.Track) bool { return t.ID == int(h[0]) })
	if rec.track < 0 {
		return rec, &container.Error{Offset: off, Reason: "unknown track", Err: ErrFormat}
	}
	rec.key = h[1] != 0
	rec.pts = int64(int32(binary.BigEndian.Uint32(h[2:])))
	rec.duration = int64(binary.BigEndian.Uint32(h[6:]))
	rec.length = int64(binary.BigEndian.Uint32(h[10:]))
	rec.data = off + fakeHeader
	if d.src.Check(rec.data, rec.length) != nil {
		return rec, io.EOF
	}
	return rec, nil
}

func (d *fakeDemuxer) ReadPacket(p *container.Packet) error {
	if d.err != nil {
		return d.err
	}
	for {
		rec, err := d.record(d.off)
		if err != nil {
			if errors.Is(err, ErrFormat) {
				d.err = err
			}
			return err
		}
		if !d.selected[rec.track] {
			d.off = rec.data + rec.length
			continue
		}
		data, err := d.src.Append(p.Data[:0], rec.data, rec.length, int64(d.limits.MaxPacketBytes))
		if err != nil {
			if errors.Is(err, ErrLimit) {
				d.err = &container.Error{Offset: d.off, Reason: "packet size", Err: err}
				return d.err
			}
			p.Data = data
			return fmt.Errorf("fake: %w", err)
		}
		t := d.tracks[rec.track]
		*p = container.Packet{Track: t.ID, Data: data, PTS: rec.pts, DTS: rec.pts, Duration: rec.duration, Key: rec.key, Offset: rec.data}
		switch {
		case t.Kind == KindAudio && rec.pts+rec.duration <= d.target:
			p.Discard = true
			if rec.pts < 0 {
				p.SkipStart = int(min(-rec.pts, rec.duration))
			}
		case t.Kind == KindVideo:
			p.Discard = rec.pts < 0 || rec.pts+rec.duration <= d.target
		case t.Kind == KindAudio && rec.pts < 0:
			p.SkipStart = int(min(-rec.pts, rec.duration))
		}
		d.off = rec.data + rec.length
		return nil
	}
}

// Seek scans for the earliest of the offsets each selected video and audio
// track has to start from.
func (d *fakeDemuxer) Seek(t time.Duration) error {
	if t < 0 {
		d.off, d.target, d.err = d.first, -1, nil
		return nil
	}
	target := container.Rational{Num: 1, Den: 1000}.Ticks(t)
	start := make([]int64, len(d.tracks))
	for off := d.first; ; {
		rec, err := d.record(off)
		if err == io.EOF || errors.Is(err, ErrFormat) {
			break
		}
		if err != nil {
			return err
		}
		if start[rec.track] == 0 || rec.pts <= target && (rec.key || d.tracks[rec.track].Kind == KindAudio) {
			start[rec.track] = off
		}
		off = rec.data + rec.length
	}
	d.off = 0
	for i, off := range start {
		if d.selected[i] && off != 0 && (d.off == 0 || off < d.off) {
			d.off = off
		}
	}
	if d.off == 0 {
		d.off = d.first
	}
	d.target, d.err = target, nil
	return nil
}
