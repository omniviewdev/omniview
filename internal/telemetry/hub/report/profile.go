package report

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/google/pprof/profile"
)

// topFunctions is how many functions a profile preview lists (plan 05 section 2.8).
const topFunctions = 20

type cost struct{ flat, cum int64 }

// sampleIndex is the profile's default sample type, else its last, which is pprof's convention.
func sampleIndex(p *profile.Profile) int {
	idx := len(p.SampleType) - 1
	for i, st := range p.SampleType {
		if p.DefaultSampleType != "" && st.Type == p.DefaultSampleType {
			idx = i
		}
	}
	return idx
}

// frames lists the function names of a sample, the innermost first.
func frames(s *profile.Sample) []string {
	var out []string
	for _, loc := range s.Location {
		for _, ln := range loc.Line {
			if ln.Function != nil {
				out = append(out, ln.Function.Name)
			} else {
				out = append(out, "?")
			}
		}
	}
	return out
}

// costs adds up, for each function, the samples it owns (innermost frame) and those it is part of (counted once per sample).
func costs(p *profile.Profile, idx int) map[string]*cost {
	byName := map[string]*cost{}
	for _, s := range p.Sample {
		if idx >= len(s.Value) {
			continue
		}
		seen := map[string]bool{}
		for i, name := range frames(s) {
			c := byName[name]
			if c == nil {
				c = new(cost)
				byName[name] = c
			}
			if i == 0 {
				c.flat += s.Value[idx]
			}
			if !seen[name] {
				seen[name] = true
				c.cum += s.Value[idx]
			}
		}
	}
	return byName
}

// profileTable draws a pprof profile as its top functions by own (flat) cost, in the profile's default sample type, with the cost
// of the function and its callees (cum) beside it. A profile that cannot be read is drawn as text that says so.
func profileTable(pf *PreviewFile, data []byte) {
	p, err := profile.ParseData(data)
	if err != nil || len(p.SampleType) == 0 {
		pf.Kind, pf.Total = KindText, 1
		pf.Text = "This profile cannot be read here."
		return
	}
	idx := sampleIndex(p)
	byName := costs(p, idx)
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := byName[names[i]], byName[names[j]]
		if a.flat != b.flat {
			return a.flat > b.flat
		}
		if a.cum != b.cum {
			return a.cum > b.cum
		}
		return names[i] < names[j]
	})
	st := p.SampleType[idx]
	pf.Kind, pf.Columns = KindTable, []string{"Function", "Own (" + st.Type + ", " + st.Unit + ")", "With callees"}
	pf.Total = len(names)
	pf.Truncated = len(names) > topFunctions
	for _, n := range names[:min(len(names), topFunctions)] {
		c := byName[n]
		pf.Rows = append(pf.Rows, []string{cell(n), strconv.FormatInt(c.flat, 10), strconv.FormatInt(c.cum, 10)})
	}
}

// traceNote draws a runtime trace, which only a trace viewer reads, as its size.
func traceNote(pf *PreviewFile, size int) {
	pf.Kind, pf.Total = KindText, 1
	pf.Text = fmt.Sprintf("Go runtime trace, %d bytes. Open it with `go tool trace`.", size)
}
