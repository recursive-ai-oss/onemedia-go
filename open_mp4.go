package onemedia

import (
	"io"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/mp4"
)

func init() {
	register(mp4.Sniff, func(r io.ReaderAt, size int64, opts ...Option) (container.Demuxer, error) {
		return mp4.Open(r, size, opts...)
	})
}
