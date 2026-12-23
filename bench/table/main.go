// Command table reads the logs of the correctness test and the benchmarks and
// prints one line per row and operation.
package main

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

const ours = "onemedia"

type key struct{ row, op string }

type result struct{ ns, rate, core, alloc []float64 }

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

func main() {
	var order []key
	results := map[key]map[string]*result{}
	var failed []string
	seen := map[string]bool{}
	for _, name := range os.Args[1:] {
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		s := bufio.NewScanner(f)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			line := s.Text()
			if c := strings.Split(line, "\t"); len(c) >= 6 && c[0] == "CHECK" {
				if c[4] != "ok" && !seen[line] {
					failed = append(failed, fmt.Sprintf("%s %s %s: %s", c[1], c[2], c[3], c[5]))
					seen[line] = true
				}
				continue
			}
			w := strings.Fields(line)
			if len(w) < 4 || !strings.HasPrefix(w[0], "Benchmark") {
				continue
			}
			part := strings.SplitN(w[0], "/", 4)
			if len(part) != 4 {
				continue
			}
			k, lib := key{part[1], part[2]}, part[3]
			if results[k] == nil {
				results[k] = map[string]*result{}
				order = append(order, k)
			}
			r := results[k][lib]
			if r == nil {
				r = &result{}
				results[k][lib] = r
			}
			for i := 2; i+1 < len(w); i += 2 {
				v, err := strconv.ParseFloat(w[i], 64)
				if err != nil {
					continue
				}
				switch w[i+1] {
				case "ns/op":
					r.ns = append(r.ns, v)
				case "MB/s":
					r.rate = append(r.rate, v)
				case "B/op":
					r.alloc = append(r.alloc, v)
				case "%core":
					r.core = append(r.core, v)
				}
			}
		}
		f.Close()
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "row\toperation\tours\tbest competitor\tratio\tbar")
	for _, k := range order {
		value := func(r *result) string {
			t := fmt.Sprintf("%.3g ms", median(r.ns)/1e6)
			if len(r.core) > 0 {
				t = fmt.Sprintf("%.3f%% of a core at 60 fps", median(r.core))
			} else if len(r.rate) > 0 {
				t += fmt.Sprintf(" (%.0f MB/s)", median(r.rate))
			}
			// Reading from disk, what each loads or copies matters too.
			if k.op == "file" && len(r.alloc) > 0 {
				t += fmt.Sprintf(" %.3g MB allocated", median(r.alloc)/1e6)
			}
			return t
		}
		bestName := ""
		for lib, r := range results[k] {
			if lib != ours && (bestName == "" || median(r.ns) < median(results[k][bestName].ns)) {
				bestName = lib
			}
		}
		mine, best, ratio, bar := "-", "none", "-", "-"
		r := results[k][ours]
		if r != nil {
			mine = value(r)
		}
		if bestName != "" {
			best = bestName + " " + value(results[k][bestName])
		}
		// The bars are on reading and on parsing; opening and seeking are shown
		// for information.
		judged := k.op == "read" || k.op == "parse"
		switch {
		case r == nil:
			if judged {
				bar = "NOT MET (no result)"
			}
		case k.op == "parse":
			bar = verdict(median(r.core) <= 1) + " (at most 1%)"
		case bestName != "":
			x := median(results[k][bestName].ns) / median(r.ns)
			ratio = fmt.Sprintf("%.2f", x)
			if judged {
				bar = verdict(x >= 1)
			}
		case judged:
			bar = "met (no competitor)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", k.row, k.op, mine, best, ratio, bar)
	}
	w.Flush()
	fmt.Println("\nratio is the best competitor's time over ours: 1 or more means ours is as fast or faster.")
	if len(failed) > 0 {
		fmt.Println("\nLeft out, having failed the correctness check:")
		for _, f := range failed {
			fmt.Println("  " + f)
		}
	}
}

func verdict(met bool) string {
	if met {
		return "met"
	}
	return "NOT MET"
}
