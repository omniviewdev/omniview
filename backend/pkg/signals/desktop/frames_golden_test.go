package desktop_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The frames of testdata/frames are what the window's codec is written and tested against: one of each kind and column form, as the SDK's encoder writes it, beside what Go holds of each. Run with UPDATE_GOLDEN=1 to write them.

const (
	frameStart = 1_795_000_000_000_000
	frameStep  = 15_000_000
)

func framePod(name string) resourcev2.Subject {
	incarnation := "uid-" + name
	return resourcev2.Subject{
		Route: resourcev2.AccessRoute{Connection: "a"},
		Reference: &resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "alpha", Authority: "authority-of-a", Type: "things", Scope: []resourcev2.ScopeEntry{{Dimension: "area", Value: "one"}}, ID: name},
			Incarnation: &incarnation,
		},
	}
}

func frameSource() signals.Source {
	return signals.Source{PluginID: "alpha", ConnectionID: "a", ProviderID: "alpha", DatasourceUID: "ds-1", DatasourceKind: "prometheus"}
}

func goldenFrames(t *testing.T) map[string]signals.Frame {
	t.Helper()
	built := func(frame signals.Frame, err error) signals.Frame {
		t.Helper()
		require.NoError(t, err)
		return frame
	}
	subject := func(add func(string, resourcev2.Subject) (uint32, error), of resourcev2.Subject) uint32 {
		t.Helper()
		n, err := add("alpha", of)
		require.NoError(t, err)
		return n
	}

	grid := signals.NewGridSeries(signals.SeriesSpec{
		Source: frameSource(), Rows: 6, Signal: "cpu_usage", Display: "CPU usage", Unit: unit.Cores, IdentityScope: signals.ScopeIncarnation, ObservedAt: frameStart + 5*frameStep,
		// A label is data whatever its words: a window must not take it for more.
		Labels: []signals.Label{{Key: "toString", Value: "__proto__"}, {Key: "zone", Value: "<b>a</b>"}},
	}, signals.Grid{From: frameStart, Step: frameStep})
	subject(grid.AddSubject, framePod("one"))
	for i := range 6 {
		if i == 0 || i == 3 {
			grid.Gap()
			continue
		}
		grid.Point(float64(i) / 8)
	}

	irregular := signals.NewSeries(signals.SeriesSpec{Rows: 5, Signal: "latency", Unit: unit.Seconds, IdentityScope: signals.ScopeName})
	subject(irregular.AddSubject, framePod("one"))
	at := int64(frameStart)
	for i := range 5 {
		if i == 2 {
			irregular.Gap(at)
		} else {
			irregular.Point(at, float64(i))
		}
		at += frameStep + int64(i)*137_000
	}
	irregular.Window(frameStart, at)

	numeric := signals.NewNumeric(signals.NumericSpec{Source: frameSource(), Rows: 3, Signal: "cpu_usage", Unit: unit.Cores, IdentityScope: signals.ScopeName})
	first := subject(numeric.AddSubject, framePod("one"))
	second := subject(numeric.AddSubject, framePod("two"))
	wide := subject(numeric.AddSubject, resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "a"}})
	numeric.Value(first, 0, frameStart)
	numeric.NoValue(second, signals.StatusMissing, 0)
	numeric.NoValue(wide, signals.StatusDenied, frameStart+frameStep)

	logs := signals.NewLogs(signals.LogsSpec{Source: frameSource(), Rows: 4, Stream: &signals.Stream{Seq: 42, FirstSubject: 7, FirstSource: 11}})
	pod := subject(logs.AddSubject, framePod("one"))
	source, err := logs.AddSource("__proto__", pod, true, signals.Label{Key: "toString", Value: "__proto__"})
	require.NoError(t, err)
	for _, line := range []signals.Line{
		{Source: source, Time: frameStart, Body: []byte("said \"hi\" <b>&</b>\nand\ttabbed \u2028 caf\u00e9 \U0001F600"), Severity: severity.Warning},
		{Source: source, Body: []byte("")},
		{Source: source, Time: frameStart - 1000, Body: []byte("from before"), Severity: severity.Debug, Replay: true},
		{Source: source, Time: frameStart + 2000, Body: []byte("\xff not utf-8"), Origin: signals.OriginPrevious},
	} {
		logs.Line(line)
	}

	events := signals.NewEvents(signals.EventsSpec{Source: frameSource(), Rows: 3})
	about := subject(events.AddSubject, framePod("one"))
	for _, event := range []signals.Event{
		{Time: frameStart + 2_000_000, Severity: severity.Warning, Reason: "BackOff", Message: "restarting", Subject: about, ID: "e-1", Origin: "agent", Last: frameStart + 9_000_000, Count: 3},
		{Time: frameStart + 5_000_000, Severity: severity.Info, Reason: "Pulled", Message: "pulled", Subject: about, ID: "e-2", Origin: "agent"},
		{Time: frameStart + 1_000_000, Severity: severity.Error, Reason: "__proto__", Subject: about, ID: "e-3", Origin: "agent", Count: 7},
	} {
		events.Event(event)
	}

	emptyGrid := signals.NewGridSeries(signals.SeriesSpec{Signal: "cpu_usage", Unit: unit.Cores}, signals.Grid{From: frameStart, Step: frameStep})
	subject(emptyGrid.AddSubject, resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "a"}})

	cut := built(signals.NewLogs(signals.LogsSpec{Source: frameSource()}).Frame())
	cut.Meta.Truncated = signals.Cut(signals.Causes()...)

	return map[string]signals.Frame{
		"series-grid":      built(grid.Frame()),
		"series-irregular": built(irregular.Frame()),
		"series-empty":     built(emptyGrid.Frame()),
		"numeric":          built(numeric.Frame()),
		"logs-stream":      built(logs.Frame()),
		"events":           built(events.Frame()),
		"truncated":        cut,
		"no-data":          signals.NoData(signals.KindNumeric, signals.StatusDenied, "access to the source was denied"),
	}
}

// goHolds is what Go holds of each row of each field of a frame: what a reader of the wire must find.
func goHolds(frame signals.Frame) []map[string]any {
	fields := []map[string]any{}
	for _, field := range frame.Fields {
		values := make([]any, frame.Rows)
		for i := range values {
			if field.IsNull(i) {
				continue
			}
			switch field.Type {
			case signals.TypeTime:
				// A log line with no time of its own holds 0, which a reader gives as none.
				if frame.Meta.Kind != signals.KindLogs || field.TimeAt(i) != 0 {
					values[i] = field.TimeAt(i)
				}
			case signals.TypeNumber:
				values[i] = field.Numbers[i]
			case signals.TypeInt:
				values[i] = field.Ints[i]
			case signals.TypeString:
				// The encoder writes U+FFFD for each byte that is not UTF-8, as a conversion to runes reads it.
				values[i] = string([]rune(string(field.Bytes(i))))
			case signals.TypeBool:
				values[i] = field.Bool(i)
			case signals.TypeEnum:
				if field.Codes[i] != 0 {
					values[i] = field.Codes[i]
				}
			case signals.TypeSubject, signals.TypeSource:
				values[i] = field.Refs[i]
			}
		}
		labels := [][2]string{}
		for _, label := range field.Labels {
			labels = append(labels, [2]string{label.Key, label.Value})
		}
		fields = append(fields, map[string]any{"name": field.Name, "display": field.Display, "type": field.Type, "unit": field.Unit, "labels": labels, "values": values})
	}
	return fields
}

func TestTheWindowFramesMatchTheirGoldens(t *testing.T) {
	for name, frame := range goldenFrames(t) {
		wire, err := frame.AppendJSON(nil)
		require.NoError(t, err, name)
		values, err := json.MarshalIndent(map[string]any{"rows": frame.Rows, "kind": frame.Meta.Kind, "fields": goHolds(frame)}, "", "  ")
		require.NoError(t, err, name)
		for file, got := range map[string][]byte{name + ".json": append(wire, '\n'), name + ".values.json": append(values, '\n')} {
			path := filepath.Join("testdata", "frames", file)
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, got, 0o600))
			}
			want, readErr := os.ReadFile(path)
			require.NoError(t, readErr, "run with UPDATE_GOLDEN=1")
			assert.True(t, bytes.Equal(want, got), "%s is not what the encoder writes now", file)
		}
	}
}
