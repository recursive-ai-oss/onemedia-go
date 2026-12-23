package onemedia

import (
	"io"

	"recursiveai.org/go/onemedia/container"
)

// format is one container that [Open] can detect.
//
// A format package provides two functions and never imports this package:
//
//	// Sniff reports whether head, the first container.SniffLen bytes of a
//	// file or all of a shorter one, begins this container. It must accept
//	// any length, including zero.
//	func Sniff(head []byte) bool
//
//	// Open reads the file's structure, not its media.
//	func Open(r io.ReaderAt, size int64, opts ...container.Option) (*Reader, error)
//
// where *Reader implements [container.Demuxer], whose documentation is the
// contract, and Open takes its limits from
// opts with internal/options. It is registered by
// a file of its own in this package, named open_<package>.go:
//
//	func init() {
//		register(mp4.Sniff, func(r io.ReaderAt, size int64, opts ...Option) (container.Demuxer, error) {
//			return mp4.Open(r, size, opts...)
//		})
//	}
//
// No two formats may accept the same content.
type format struct {
	sniff func(head []byte) bool
	open  func(r io.ReaderAt, size int64, opts ...Option) (container.Demuxer, error)
}

var formats []format

func register(sniff func([]byte) bool, open func(io.ReaderAt, int64, ...Option) (container.Demuxer, error)) {
	formats = append(formats, format{sniff, open})
}
