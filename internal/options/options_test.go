package options

import (
	"testing"

	"recursiveai.org/go/onemedia/container"
)

func TestLimits(t *testing.T) {
	got := Limits([]container.Option{nil, container.WithLimits(container.Limits{MaxTracks: 3})})
	want := container.Limits{MaxTracks: 3}.WithDefaults()
	if got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}
