package bench

import (
	"fmt"
	"testing"
)

func load(tb testing.TB, name string) []byte {
	tb.Helper()
	data, err := Load(name)
	if err != nil {
		tb.Fatalf("%v (run gen.sh first)", err)
	}
	return data
}

func report(t *testing.T, row, op, name string, err error) {
	status, detail := "ok", ""
	if err != nil {
		status, detail = "FAIL", err.Error()
		if name == Ours {
			t.Errorf("%s %s: %v", name, op, err)
		}
	}
	fmt.Printf("CHECK\t%s\t%s\t%s\t%s\t%s\n", row, op, name, status, detail)
}

// TestCorrect fails where this library reads or parses wrongly. A competitor
// that does is reported, in a CHECK line, and left out of the comparison.
func TestCorrect(t *testing.T) {
	for _, f := range Files {
		t.Run(f.Name, func(t *testing.T) {
			data := load(t, f.File)
			for _, r := range f.Readers {
				if r.Read != nil {
					report(t, f.Name, "read", r.Name, Check(data, f, r, "read"))
				}
				if r.File != nil {
					report(t, f.Name, "file", r.Name, Check(data, f, r, "file"))
				}
				if r.Seek != nil {
					report(t, f.Name, "seek", r.Name, Check(data, f, r, "seek"))
				}
			}
		})
	}
	for _, s := range Streams {
		t.Run(s.Name, func(t *testing.T) {
			config, packets, err := VideoPackets(load(t, s.File))
			if err != nil {
				t.Fatal(err)
			}
			pictures, shown, err := s.Parse(config, packets)
			if err == nil && (pictures < len(packets) || shown != len(packets)) {
				err = fmt.Errorf("%d packets give %d pictures and %d to show", len(packets), pictures, shown)
			}
			report(t, s.Name, "parse", Ours, err)
		})
	}
}
