// Package options turns the options of an open function into limits.
package options

import (
	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/core"
)

// Limits applies opts in order and returns the limits with every field set.
// Nil options are ignored.
func Limits(opts []container.Option) container.Limits {
	var o core.Options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return container.Limits(o).WithDefaults()
}
