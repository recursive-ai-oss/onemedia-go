// Package core holds the errors every package of the module shares, so that
// errors.Is agrees across container readers and codec parsers, and the form of
// the open options.
package core

import "errors"

var (
	// ErrFormat reports data that breaks its format's rules.
	ErrFormat = errors.New("onemedia: invalid data")
	// ErrLimit reports data that needs more than a limit allows.
	ErrLimit = errors.New("onemedia: limit exceeded")
)

// Options is what the options of an open function add up to: the fields of
// container.Limits, as given.
type Options struct {
	MaxTracks      int
	MaxSamples     int
	MaxFragments   int
	MaxPacketBytes int
	MaxHeaderBytes int
}

// Option configures the opening of a file.
type Option func(*Options)
