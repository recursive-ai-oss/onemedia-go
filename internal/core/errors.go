// Package core holds the errors every package of the module shares, so that
// errors.Is agrees across container readers and codec parsers.
package core

import "errors"

var (
	// ErrFormat reports data that breaks its format's rules.
	ErrFormat = errors.New("onemedia: invalid data")
	// ErrLimit reports data that needs more than a limit allows.
	ErrLimit = errors.New("onemedia: limit exceeded")
)
