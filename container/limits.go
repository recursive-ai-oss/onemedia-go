package container

// The limits used where a field of [Limits] is zero.
const (
	DefaultMaxTracks      = 128
	DefaultMaxSamples     = 1 << 26 // over 300 hours of video at 60 frames a second
	DefaultMaxFragments   = 1 << 20
	DefaultMaxPacketSize  = 64 << 20  // 64 MiB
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
	// MaxPacketSize is the largest packet, in bytes, after any container
	// compression is undone (default 64 MiB).
	MaxPacketSize int
	// MaxHeaderBytes is the most bytes of structure (track headers, codec
	// configuration, sample tables, indexes) a reader may hold in memory at
	// once (default 128 MiB).
	MaxHeaderBytes int64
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
	if l.MaxPacketSize <= 0 {
		l.MaxPacketSize = DefaultMaxPacketSize
	}
	if l.MaxHeaderBytes <= 0 {
		l.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	return l
}

// Options is what the Option values given to an open function add up to.
type Options struct {
	// Limits has every field set.
	Limits Limits
}

// Option configures the opening of a file.
type Option func(*Options)

// WithLimits sets the reader's limits. Unset fields keep their defaults; of
// several WithLimits options the last wins.
func WithLimits(l Limits) Option {
	return func(o *Options) { o.Limits = l }
}

// NewOptions applies opts in order and fills in the defaults. Nil options are
// ignored. Open functions of format packages call it.
func NewOptions(opts ...Option) Options {
	var o Options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	o.Limits = o.Limits.WithDefaults()
	return o
}
