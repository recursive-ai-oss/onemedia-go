package onemedia

import (
	"io"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/matroska"
)

func init() {
	register(matroska.Sniff, func(r io.ReaderAt, size int64, opts ...Option) (container.Demuxer, error) {
		return matroska.Open(r, size, opts...)
	})
}
