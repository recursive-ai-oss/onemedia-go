package container

import "recursiveai.org/go/onemedia/internal/core"

// The limits used where a field of [Limits] is zero.
const (
	DefaultMaxTracks      = 128
	DefaultMaxSamples     = 1 << 26 // over 300 hours of video at 60 frames a second
	DefaultMaxFragments   = 1 << 20
	DefaultMaxPacketBytes = 64 << 20  // 64 MiB
	DefaultMaxHeaderBytes = 128 << 20 // 128 MiB
)

// Limits bounds what a reader will take from a file. A field that is zero or
// negative means its default, so the zero value is the default set. Exceeding
// a limit is an error wrapping [ErrLimit].
type Limits struct {
	// MaxTracks is the most tracks a file may have (default 128).
	MaxTracks int
	// MaxSamples is the most samples, or blocks' frames, one track may have
	// (default 1<<26).
	MaxSamples int
	// MaxFragments is the most movie fragments, or Matroska clusters, a file
	// may have (default 1<<20).
	MaxFragments int
	// MaxPacketBytes is the largest packet, in bytes, after any container
	// compression is undone (default 64 MiB).
	MaxPacketBytes int
	// MaxHeaderBytes is the most bytes of structure (track headers, codec
	// configuration, sample tables, indexes) a reader may hold in memory at
	// once (default 128 MiB).
	MaxHeaderBytes int
}

// WithDefaults returns l with every unset field replaced by its default.
func (l Limits) WithDefaults() Limits {
	if l.MaxTracks <= 0 {
		l.MaxTracks = DefaultMaxTracks
	}
	if l.MaxSamples <= 0 {
		l.MaxSamples = DefaultMaxSamples
	}
	if l.MaxFragments <= 0 {
		l.MaxFragments = DefaultMaxFragments
	}
	if l.MaxPacketBytes <= 0 {
		l.MaxPacketBytes = DefaultMaxPacketBytes
	}
	if l.MaxHeaderBytes <= 0 {
		l.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	return l
}

// Option configures the opening of a file. [WithLimits] makes one; a nil
// Option is ignored.
type Option = core.Option

// WithLimits sets the reader's limits. Unset fields keep their defaults; of
// several WithLimits options the last wins.
func WithLimits(l Limits) Option {
	return func(o *core.Options) { *o = core.Options(l) }
}
