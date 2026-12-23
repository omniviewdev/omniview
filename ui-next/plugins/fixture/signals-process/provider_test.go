package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/logs"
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
	p := newProvider(func(id string) []sample { return history[id] }, func(r logs.OpenRequest) io.ReadCloser {
		// A read of rows reads a source to its end, and a session of signalstest keeps its source until it ends it:
		// the read, which asks for a tail, is given what is held, so that it does not wait for its deadline.
		if r.TailLines > 0 {
			return stationLines(nil)(r)
		}
		return lines.Reader()
	}, events)
	open := func(signal string, since int64) signals.OpenRequest {
		return signals.OpenRequest{
			Connection: connectionID, Origin: station("alpha"), Signals: []string{signal},
			// The log is read without follow, as the SDK's own suite reads its logs service: a followed stream that
			// ends is opened again. The source of signalstest goes on until it is ended either way.
			Selection: signals.DefaultSelection(), Since: since, Follow: signal == happenings,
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

func rateOf(rate int) func() int { return func() int { return rate } }

// sink keeps what a session sends.
type sink struct {
	mu    sync.Mutex
	seq   uint64
	rows  int
	ended chan struct{}
	once  sync.Once
}

func (s *sink) Next() signals.Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return signals.Stream{Seq: s.seq + 1, FirstSubject: 1, FirstSource: 1}
}

func (s *sink) Send(_ context.Context, frame signals.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.rows += frame.Rows
	return nil
}

func (s *sink) Report(_ context.Context, event signals.SessionEvent) error {
	if event.Kind == signals.SessionEnded {
		s.once.Do(func() { close(s.ended) })
	}
	return nil
}

// A session that follows nothing ends when it has sent the lines that are held, and one whose selection selects nothing streams none.
func TestAReadOfLinesKeepsTheSelectionAndFollowOfTheRequest(t *testing.T) {
	p := newProvider(clockHistory, stationLines(rateOf(1000)), &eventLog{})
	for name, selection := range map[string]signals.Selection{"default": signals.DefaultSelection(), "nothing": {}} {
		to := &sink{ended: make(chan struct{})}
		session, err := p.Open(t.Context(), signals.OpenRequest{
			Connection: connectionID, Origin: station("alpha"), Signals: []string{logLines}, Selection: selection,
		}, to)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-to.ended:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: a session that follows nothing did not end", name)
		}
		to.mu.Lock()
		rows := to.rows
		to.mu.Unlock()
		if (rows > 0) != (name == "default") {
			t.Errorf("%s: %d lines", name, rows)
		}
		if err = session.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// The bounds that a request puts on a source's lines, as the SDK hands them to it.
func TestTheLinesKeepTheTailAndTheStartOfARequest(t *testing.T) {
	p := newProvider(clockHistory, stationLines(rateOf(1000)), &eventLog{})
	later := time.Now().Add(time.Hour).UnixMicro()
	for name, c := range map[string]struct {
		tail, since int64
		want        int
	}{"all": {want: heldLines}, "the last 60": {tail: 60, want: 60}, "from in an hour": {since: later, want: 0}} {
		to := &sink{ended: make(chan struct{})}
		session, err := p.Open(t.Context(), signals.OpenRequest{
			Connection: connectionID, Origin: station("alpha"), Signals: []string{logLines}, Selection: signals.DefaultSelection(),
			Tail: c.tail, Since: c.since,
		}, to)
		if err != nil {
			t.Fatal(err)
		}
		<-to.ended
		to.mu.Lock()
		rows := to.rows
		to.mu.Unlock()
		if rows != c.want {
			t.Errorf("%s: %d lines, want %d", name, rows, c.want)
		}
		if err = session.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// A read that does not hold every event says so, and continues where it stopped.
func TestALimitedReadOfEventsSaysThatMoreRemainAndGoesOn(t *testing.T) {
	events := &eventLog{}
	// Two happened at one instant: the continuation loses neither and repeats neither.
	for i, message := range []string{"a", "b", "c", "d", "e"} {
		events.Add(message, int64(at+min(i, 3)*step))
	}
	p := newProvider(clockHistory, stationLines(rateOf(1000)), events)
	read := signals.RowsRead{Limit: 2, Order: signals.OrderNewestFirst}
	messages, pages := []string{}, 0
	for ; pages < 5; pages++ {
		response, err := p.Query(t.Context(), signals.QueryRequest{
			Connection: connectionID, Subjects: []signals.QuerySubject{station("alpha")}, Signals: []string{happenings},
			Window: signals.ReadWindow{Rows: &read}, Deadline: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		frame := response.Frames[0]
		for _, field := range frame.Fields {
			for row := range frame.Rows {
				if field.Name == "message" {
					messages = append(messages, string(field.Bytes(row)))
				}
			}
		}
		if more := response.NextCursor != ""; more != slices.Contains(frame.Meta.Truncated.Causes, signals.CauseRows) {
			t.Fatalf("page %d: cursor %q, causes %v", pages, response.NextCursor, frame.Meta.Truncated.Causes)
		}
		if response.NextCursor == "" {
			break
		}
		read.Cursor = response.NextCursor
	}
	if !slices.Equal(messages, []string{"d", "e", "c", "b", "a"}) || pages != 2 {
		t.Fatalf("%v over %d continuations", messages, pages)
	}
}

// The read that follows a drop: the newest events first, within the rows asked for, with the ids that the live stream gives them.
func TestEventsAreReadAsRows(t *testing.T) {
	events := &eventLog{}
	for i, message := range []string{"a", "b", "c"} {
		events.Add(message, int64(at+i*step))
	}
	p := newProvider(clockHistory, stationLines(rateOf(1000)), events)

	response, err := p.Query(t.Context(), signals.QueryRequest{
		Connection: connectionID, Subjects: []signals.QuerySubject{station("alpha")}, Signals: []string{happenings},
		Window: signals.ReadWindow{Rows: &signals.RowsRead{Since: at + step, Limit: 1, Order: signals.OrderNewestFirst}}, Deadline: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := response.Frames[0]
	if frame.Meta.Status != signals.StatusOK || frame.Rows != 1 {
		t.Fatalf("%s with %d rows", frame.Meta.Status, frame.Rows)
	}
	ids, messages := []string{}, []string{}
	for _, field := range frame.Fields {
		for row := range frame.Rows {
			switch field.Name {
			case "id":
				ids = append(ids, string(field.Bytes(row)))
			case "message":
				messages = append(messages, string(field.Bytes(row)))
			}
		}
	}
	if !slices.Equal(ids, []string{"2"}) || !slices.Equal(messages, []string{"c"}) {
		t.Fatalf("ids %v, messages %v", ids, messages)
	}
}

func TestTheRestOfARateIsCarriedOver(t *testing.T) {
	ticks := make(chan time.Time)
	reader := newPaced(199, ticks, time.Time{})
	go func() {
		for range 100 { // a second of ticks
			ticks <- time.Time{}
		}
		ticks <- time.Time{} // taken only when the lines of the second were all read
		_ = reader.Close()
	}()
	read, err := io.ReadAll(reader)
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	// The tick after the second adds its own line.
	if got := bytes.Count(read, []byte("\n")); got < 199 || got > 201 {
		t.Fatalf("%d lines in a second at 199 a second", got)
	}
}

func TestTheLineRateIsReadInTheInstalledPlugin(t *testing.T) {
	directory := t.TempDir()
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if got := lineRate(root); got != defaultLineRate {
		t.Fatalf("without the file, %d", got)
	}
	if err = os.WriteFile(filepath.Join(directory, "line-rate"), []byte("250\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := lineRate(root); got != 250 {
		t.Fatalf("%d", got)
	}
}

func TestThePacedLinesComeAtTheRateAskedAndEndWhenClosed(t *testing.T) {
	reader := newPaced(1000, nil, time.Time{})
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
