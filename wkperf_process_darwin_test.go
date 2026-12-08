//go:build darwin && cgo && wkperf && !production && !server

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

func TestWKPerfProcessIdentityChange(t *testing.T) {
	var previous wkPerfProcessIdentity
	for _, sample := range []struct {
		pid     int
		start   uint64
		changed bool
	}{
		{100, 10, false}, // first sample
		{100, 10, false}, // same identity
		{101, 20, true},  // worker swap
		{101, 30, true},  // reused PID
		{101, 30, false}, // transition reported once
	} {
		if got := previous.observe(sample.pid, sample.start); got != sample.changed {
			t.Errorf("observe(%d, %d) = %v; want %v", sample.pid, sample.start, got, sample.changed)
		}
	}
}

func TestWKPerfProcessMetricsPresence(t *testing.T) {
	for _, sample := range []wkPerfObservedProcess{
		{Scope: "shared", State: "absent"},
		{Scope: "shared", State: "sampled", PID: 100, Metrics: wkPerfProcessMetrics{StartMachTicks: 10}},
	} {
		data, err := json.Marshal(sample)
		if err != nil {
			t.Fatal(err)
		}
		var fields struct {
			Metrics map[string]uint64 `json:"metrics"`
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if sample.State == "absent" && fields.Metrics != nil {
			t.Fatalf("absent GPU row contains metrics: %s", data)
		}
		if sample.State == "sampled" && len(fields.Metrics) != 4 {
			t.Fatalf("sampled GPU row lost zero-valued metrics: %s", data)
		}
	}
}

func TestWKPerfProcessSampleUsesReadBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.ndjson")
	recorder, err := wkperf.Start(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(recorder.Close)
	recorder.Mark("test.before_read")
	sample := readWKPerfTimedProcesses(nil)
	recorder.Mark("test.after_read")
	var webContent, gpu wkPerfProcessIdentity
	sample.record(recorder, &webContent, &gpu)
	recorder.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var before, after int64
	for {
		var row struct {
			wkperf.ClockReading
			Stage  string                `json:"stage"`
			Detail wkPerfProcessSnapshot `json:"detail"`
		}
		if err := decoder.Decode(&row); err != nil {
			if err == io.EOF {
				t.Fatal("process sample missing")
			}
			t.Fatal(err)
		}
		switch row.Stage {
		case "test.before_read":
			before = row.TS
		case "test.after_read":
			after = row.TS
		case wkPerfProcessStage:
			duration := row.Detail.SampleDurationNS
			if before == 0 || after == 0 || row.TS < before || row.TS+duration > after ||
				duration <= 0 || duration != sample.duration.Nanoseconds() {
				t.Fatalf("sample read [%d, %d] is not within [%d, %d]", row.TS, row.TS+duration, before, after)
			}
			return
		}
	}
}
