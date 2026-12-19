package bundle

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/pprof/profile"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// MaxTraceIDs is the most trace ids a bundle lists for one report.
const MaxTraceIDs = 20

// Capture modes.
const (
	// CaptureRetro is a capture from the buffers that already existed when the person pressed
	// Report slowness: a flight-recorder snapshot and a goroutine profile.
	CaptureRetro = "retro"
	// CaptureRecord is a retro capture followed by a recorded window with CPU, heap, mutex and
	// block profiles.
	CaptureRecord = "record"
)

// CaptureFile is one binary file of a slowness capture, before redaction.
type CaptureFile struct {
	// Name is the file name without its extension, such as host-cpu or plugin-kubernetes-cpu.
	Name string
	Data []byte
}

// Capture is what the slowness capture service (package capture) took: the files that only the
// running app can produce. The bundle redacts them and writes them as the profiles and flight
// items; the perf series and the traces come from the store.
type Capture struct {
	// ID names the capture; the manifest lists it.
	ID string
	// Mode is CaptureRetro or CaptureRecord.
	Mode    string
	TakenAt time.Time
	// Window is the length of the recorded window; 0 for a retro capture.
	Window time.Duration
	// Profiles are gzip pprof files (profiles/<Name>.pb.gz). Flight are runtime traces
	// (flight/<Name>.trace).
	Profiles []CaptureFile
	Flight   []CaptureFile
	// ProfileNotes and FlightNotes say why a file is absent. They hold no collected data.
	ProfileNotes []string
	FlightNotes  []string
}

// perfMetrics are the series of the perf item: frames and interactions by surface, the IPC
// heartbeat, binding latency, stalls, and the memory and CPU of the host, the plugins and the
// WebView.
//
//nolint:gochecknoglobals // A fixed set that nothing writes.
var perfMetrics = map[string]bool{
	telemetrykeys.MetricUIFrameDuration:        true,
	telemetrykeys.MetricUILongFrameCount:       true,
	telemetrykeys.MetricUIInteractionLatency:   true,
	telemetrykeys.MetricIpcHeartbeatRtt:        true,
	telemetrykeys.MetricBindingDuration:        true,
	telemetrykeys.MetricStallCount:             true,
	telemetrykeys.MetricProcessMemoryRss:       true,
	telemetrykeys.MetricProcessMemoryPeakRss:   true,
	telemetrykeys.MetricProcessCPUUtilization:  true,
	telemetrykeys.MetricProcessCPUTime:         true,
	telemetrykeys.MetricProcessGoHeapBytes:     true,
	telemetrykeys.MetricProcessGoroutines:      true,
	telemetrykeys.MetricPluginProcessMemoryRss: true,
	telemetrykeys.MetricPluginProcessCPUTime:   true,
}

// perf collects the performance series of the last [WindowPerf] from the store.
func (c *collector) perf(ctx context.Context) (*Item, error) {
	return c.metricsItem(ctx, "Performance series: frames, interactions, heartbeat, bindings, memory and CPU",
		"perf.jsonl", c.since(WindowPerf), func(name string) bool { return perfMetrics[name] })
}

// profiles redacts the captured profiles. A profile that cannot be read is left out, with a note.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) profiles() *Item {
	it := &Item{Title: "Profiles: CPU, heap, goroutine, mutex and block"}
	cp := c.opts.Capture
	if cp == nil {
		it.Note = "no slowness capture was taken"
		return it
	}
	notes := append([]string(nil), cp.ProfileNotes...)
	for _, f := range cp.Profiles {
		data, err := c.scrubProfile(f.Data)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s left out: %v", f.Name, err))
			continue
		}
		it.Files = append(it.Files, File{Name: "profiles/" + c.redact.fileName(f.Name) + ".pb.gz", Data: data})
	}
	it.Note = c.redact.String(strings.Join(notes, "; "))
	return it
}

// flight keeps the captured flight-recorder traces that hold no local text. A runtime trace
// cannot be rewritten, so one that holds the user name, home folder, host name or a text the
// person asked to hide is left out, with a note.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) flight() *Item {
	it := &Item{Title: "Flight recorder: the last seconds before the report"}
	cp := c.opts.Capture
	if cp == nil {
		it.Note = "no slowness capture was taken"
		return it
	}
	notes := append([]string(nil), cp.FlightNotes...)
	for _, f := range cp.Flight {
		if c.redact.leaks(f.Data) {
			notes = append(notes, f.Name+" left out: it holds text that this bundle hides, and a trace cannot be rewritten")
			continue
		}
		it.Files = append(it.Files, File{Name: "flight/" + c.redact.fileName(f.Name) + ".trace", Data: f.Data})
	}
	it.Note = c.redact.String(strings.Join(notes, "; "))
	return it
}

// scrubProfile reads a pprof profile and returns it again, gzipped, with every name and path in
// it scrubbed. Sample counts and stacks stay as they are.
func (c *collector) scrubProfile(data []byte) ([]byte, error) {
	p, err := profile.ParseData(data)
	if err != nil {
		return nil, err
	}
	seen := map[string]string{}
	scrub := func(s string) string {
		if s == "" {
			return ""
		}
		out, ok := seen[s]
		if !ok {
			out = c.redact.String(s)
			seen[s] = out
		}
		return out
	}
	for _, fn := range p.Function {
		fn.Name, fn.SystemName, fn.Filename = scrub(fn.Name), scrub(fn.SystemName), scrub(fn.Filename)
	}
	for _, m := range p.Mapping {
		m.File, m.BuildID = scrub(m.File), ""
	}
	for _, s := range p.Sample {
		for key, values := range s.Label {
			for i, v := range values {
				values[i] = scrub(v)
			}
			s.Label[key] = values
		}
	}
	for i, comment := range p.Comments {
		p.Comments[i] = scrub(comment)
	}
	var buf bytes.Buffer
	if err = p.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
