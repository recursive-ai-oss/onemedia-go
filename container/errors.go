package container

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemedia/internal/core"
)

// The errors of the module. Test for them with errors.Is; a feature or codec
// that is not supported wraps errors.ErrUnsupported.
var (
	// ErrFormat reports data that breaks its format's rules.
	ErrFormat = core.ErrFormat
	// ErrLimit reports data that needs more than the [Limits] allow.
	ErrLimit = core.ErrLimit
	// ErrUnknownContainer reports content that is in no container the module
	// reads. It wraps errors.ErrUnsupported.
	ErrUnknownContainer = fmt.Errorf("onemedia: unrecognised container: %w", errors.ErrUnsupported)
	// ErrEncrypted reports an encrypted track, in [Track.Err]. It wraps
	// errors.ErrUnsupported.
	ErrEncrypted = fmt.Errorf("onemedia: encrypted: %w", errors.ErrUnsupported)
)

// Error says where in a file something went wrong. Readers return it, as
// *Error, for errors found in the file's content; use errors.As to get at it.
type Error struct {
	// Offset is the position in the file of the structure at fault.
	Offset int64
	// Reason says what is wrong. It may be empty.
	Reason string
	// Err is the class of the error: ErrFormat, ErrLimit or an error wrapping
	// errors.ErrUnsupported. It may also wrap a cause.
	Err error
}

// Error returns the class, the reason and the offset.
func (e *Error) Error() string {
	class := "onemedia: error"
	if e.Err != nil {
		class = e.Err.Error()
	}
	if e.Reason == "" {
		return fmt.Sprintf("%s at offset %d", class, e.Offset)
	}
	return fmt.Sprintf("%s: %s at offset %d", class, e.Reason, e.Offset)
}

// Unwrap returns Err.
func (e *Error) Unwrap() error { return e.Err }
