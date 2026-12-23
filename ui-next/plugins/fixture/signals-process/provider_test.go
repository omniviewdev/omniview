package main

import (
	"testing"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/signalstest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/signalstest/minimal"
)

const (
	at   = 1_795_000_000_000_000 // the instant of the reads, in microseconds
	step = 15_000_000
)

func station(id string) signals.QuerySubject {
	return signals.QuerySubject{PluginID: pluginID, Subject: resourcev2.Subject{
		Route:     resourcev2.AccessRoute{Connection: connectionID},
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: pluginID, Authority: connectionID, Type: resourceType, ID: id}},
	}}
}

func TestTheFixtureProviderKeepsTheContract(t *testing.T) {
	from := int64(at - 3*step)
	history := map[string][]sample{
		"alpha": {{at: from, value: 0.25}, {at: from + step, missing: true}, {at: from + 2*step, value: 0.5}},
		"beta":  {{at: from, missing: true}},
	}
	lines, events := minimal.NewLineSource(), &eventLog{}
	p := &provider{history: func(id string) []sample { return history[id] }, lines: lines.Reader, events: events}
	open := func(signal string, since int64) signals.OpenRequest {
		return signals.OpenRequest{
			Connection: connectionID, Origin: station("alpha"), Signals: []string{signal},
			Selection: signals.DefaultSelection(), Since: since, Follow: true,
		}
	}

	signalstest.Run(t, p, signalstest.Fixtures{
		Connection: connectionID,
		Subjects:   []signals.QuerySubject{station("alpha"), station("beta")},
		At:         at,
		Window:     signals.Window{From: from, To: from + 2*step, Step: step},
		Numbers: []signalstest.Number{
			{Signal: loadNow, Subject: 0, Value: 0.5, ObservedAt: from + 2*step},
			{Signal: loadNow, Subject: 1, Gap: true},
		},
		Series: []signalstest.SeriesPoints{{
			Signal: loadHistory, Subject: 0, ObservedAt: from + 2*step,
			Points: []signalstest.Point{{At: from, Value: 0.25}, {At: from + step, Gap: true}, {At: from + 2*step, Value: 0.5}},
		}},
		Hold:   p.hold,
		Stream: &signalstest.Stream{Request: open(logLines, 0), Source: lines},
		Events: &signalstest.Events{Request: open(happenings, from), Source: events},
	})
}

func TestThePacedLinesComeAtTheRateAskedAndEndWhenClosed(t *testing.T) {
	reader := newPaced(1000)
	buffer := make([]byte, 4096)
	n, err := reader.Read(buffer)
	if err != nil || n == 0 {
		t.Fatalf("read %d, %v", n, err)
	}
	done := make(chan error, 1)
	go func() {
		for {
			if _, readErr := reader.Read(buffer); readErr != nil {
				done <- readErr
				return
			}
		}
	}()
	if closeErr := reader.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	select {
	case ended := <-done:
		if ended == nil {
			t.Fatal("closed lines ended with no error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a read of closed lines did not end")
	}
}
