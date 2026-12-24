//nolint:gocognit,mnd // A measurement tool: literals are experiment parameters, and the span mix is fixed data.
package main

import (
	"fmt"
	"io"
	"slices"
	"sort"
)

// printTable writes a Markdown table. Deltas are paired: each is a level's value minus the
// off value from the same repetition and rate. Cells give the median and [min..max].
func printTable(w io.Writer, results []*result, levels []string, rates []float64) {
	fmt.Fprintln(w, "| rate (spans/s) | level | CPU % of one core | Δ CPU, points | RSS end MiB | Δ RSS end MiB | Δ peak RSS MiB | upload req | upload KiB | n |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|")
	for _, rate := range rates {
		offByRep := map[int]*result{}
		for _, r := range results {
			if r.Level == "off" && r.Rate == rate {
				offByRep[r.Rep] = r
			}
		}
		for _, lvl := range levels {
			var cpu, dcpu, rss, drss, dpeak, req, kib []float64
			for _, r := range results {
				if r.Level != lvl || r.Rate != rate {
					continue
				}
				cpu = append(cpu, r.CPUPct)
				rss = append(rss, float64(r.RSSEnd)/1024)
				req = append(req, float64(r.UploadReq))
				kib = append(kib, r.UploadKiB)
				if base, ok := offByRep[r.Rep]; ok {
					dcpu = append(dcpu, r.CPUPct-base.CPUPct)
					drss = append(drss, float64(r.RSSEnd-base.RSSEnd)/1024)
					dpeak = append(dpeak, float64(r.RSSPeak-base.RSSPeak)/1024)
				}
			}
			if len(cpu) == 0 {
				continue
			}
			d := func(v []float64, f string) string {
				if lvl == "off" {
					return "–"
				}
				return spread(v, f)
			}
			fmt.Fprintf(w, "| %v | %s | %.2f | %s | %.1f | %s | %s | %s | %s | %d |\n", rate, lvl, median(cpu),
				d(dcpu, "%+.2f"), median(rss), d(drss, "%+.1f"), d(dpeak, "%+.1f"),
				spread(req, "%.0f"), spread(kib, "%.0f"), len(cpu))
		}
	}
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	sort.Float64s(s)
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

func spread(v []float64, f string) string {
	if len(v) == 0 {
		return "n/a"
	}
	lo, hi := slices.Min(v), slices.Max(v)
	return fmt.Sprintf(f+" ["+f+".."+f+"]", median(v), lo, hi)
}
