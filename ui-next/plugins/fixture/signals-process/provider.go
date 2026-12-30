// The signals provider of the fixture: a current value and a series of each station from its history, its log and its events. It serves from memory, holds no secret and opens no connection. Its history, its lines and its events are given
// to it, so that signalstest can say what they hold and the process can make them from its clock. The log, live and as rows, is the SDK's (`signals/logs`), with its sources, its selection and its follow; the live session of events is the one
// of the SDK's template (signalstest/minimal).
//
//nolint:exhaustruct // A fixture sets the members its four signals need; the SDK's other members take their zero values on purpose.
package main

import (
	"cmp"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/logs"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

const (
	pluginID     = "fixture-h-signals"
	connectionID = "station-1f0c3a9b72"
	resourceType = "fixture::v1::Station"

	loadNow     = "fixture.load"
	loadHistory = "fixture.load_history"
	logLines    = "fixture.logs"
	happenings  = "fixture.events"

	// lineKind is the one kind of log source, and mainSource the one source of a station.
	lineKind   = "lines"
	mainSource = "main"

	// eventBatch is how many events a frame of a session holds at most.
	eventBatch = 8
	// maxEvents is how many events the memory holds: past it none is added, so that a process that runs for days is bounded.
	maxEvents = 10_000
)

// sample is the load of a station at an instant, in microseconds. A missing one is a status or a gap, never a zero.
type sample struct {
	at      int64
	value   float64
	missing bool
}

type provider struct {
	// history is the samples of a station up to now, oldest first.
	history func(station string) []sample
	log     *logs.Service
	events  *eventLog

	mu   sync.Mutex
	gate chan struct{}
}

var (
	_ signals.Provider = (*provider)(nil)
	_ signals.Streamer = (*provider)(nil)
)

// newProvider makes the provider of a history, of the lines of a station's log (which go on where follow is asked, and else end with what is held, within the bounds of the request) and of an event log.
func newProvider(history func(string) []sample, lines func(logs.OpenRequest) io.ReadCloser, events *eventLog) *provider {
	log, err := logs.NewService(logs.ProviderOptions{
		Resources: map[string]logs.Resource{resourceType: {Resolve: func(context.Context, logs.ResolveRequest) (*logs.ResolveResult, error) {
			return &logs.ResolveResult{Sources: []logs.LogSource{{ID: mainSource, Kind: lineKind, Label: mainSource, Default: true, Instance: "1"}}}, nil
		}}},
		Kinds: map[string]logs.Kind{lineKind: {Open: func(_ context.Context, r logs.OpenRequest) (io.ReadCloser, error) {
			return lines(r), nil
		}}},
	})
	if err != nil { // the registration is a constant of this program
		panic(err)
	}
	return &provider{history: history, log: log, events: events}
}

// hold makes the memory wait until the returned function is called, as a slow source does; signalstest holds it past a deadline.
func (p *provider) hold() func() {
	gate := make(chan struct{})
	p.mu.Lock()
	p.gate = gate
	p.mu.Unlock()
	return func() { p.mu.Lock(); p.gate = nil; p.mu.Unlock(); close(gate) }
}

// available waits for the memory and says whether it answered before ctx ended.
func (p *provider) available(ctx context.Context) bool {
	p.mu.Lock()
	gate := p.gate
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
}

func source(connection string) signals.Source {
	return signals.Source{PluginID: pluginID, ConnectionID: connection, Native: true}
}

func (p *provider) Describe(_ context.Context, r signals.DescribeRequest) (signals.Catalog, error) {
	src := source(r.Connection)
	stations := signals.Applies{Targets: []signals.Target{{Provider: pluginID, Type: resourceType}}}
	withConnection := signals.Applies{Connection: true, Targets: stations.Targets}
	return signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{
		{ID: loadNow, Kind: signals.KindNumeric, Unit: unit.Ratio, Display: "Load now", Applies: stations, Source: src},
		{ID: loadHistory, Kind: signals.KindSeries, Unit: unit.Ratio, Display: "Load", Applies: stations, Source: src},
		{ID: logLines, Kind: signals.KindLogs, Display: "Log", Applies: stations, Source: src, Stream: true},
		{ID: happenings, Kind: signals.KindEvents, Display: "Events", Applies: withConnection, Source: src, Stream: true},
	}}, nil
}

func (p *provider) Query(ctx context.Context, r signals.QueryRequest) (signals.QueryResponse, error) {
	// A read of rows is of one signal; that of the log is the SDK's.
	if r.Window.Rows != nil && len(r.Signals) == 1 && r.Signals[0] == logLines {
		return p.log.Query(ctx, r)
	}
	src := source(r.Connection)
	up := p.available(ctx)
	var frames []signals.Frame
	var next string
	for _, id := range r.Signals {
		switch {
		case id == loadNow && r.Window.Current != nil:
			frames = append(frames, p.now(r, src, up))
		case id == loadHistory && r.Window.Range != nil:
			frames = append(frames, p.series(ctx, r, src, up)...)
		case id == happenings && r.Window.Rows != nil && r.Window.Rows.Order == signals.OrderNewestFirst && up:
			frame, cursor, err := p.eventRows(r, src)
			if err != nil {
				return signals.QueryResponse{}, err
			}
			frames, next = append(frames, frame), cursor
		default: // not a signal of this provider, or not a read of it: unsupported, and never a value
			frames = append(frames, signals.NoData(frameKind(id, r.Window), signals.StatusUnsupported, ""))
		}
	}
	return signals.QueryResponse{Frames: frames, NextCursor: next}, nil
}

// frameKind is the kind of the frame that answers a read of the signal that this provider has no value for.
func frameKind(id string, w signals.ReadWindow) signals.Kind {
	switch {
	case id == happenings:
		return signals.KindEvents
	case w.Range != nil:
		return signals.KindSeries
	case w.Rows != nil:
		return signals.KindLogs
	}
	return signals.KindNumeric
}

// eventRows answers the newest events of the window, as many as were asked for at most, each with the id that a live session gives it. When more remain the frame says so, and the cursor that it answers continues after the last one.
func (p *provider) eventRows(r signals.QueryRequest, src signals.Source) (signals.Frame, string, error) {
	rows := r.Window.Rows
	// The cursor is the time and the place of the last event that was answered: what follows it is older, or of the same instant and written after it.
	lastAt, lastPlace := int64(0), -1
	if rows.Cursor != "" {
		at, place, found := strings.Cut(rows.Cursor, ".")
		var atErr, placeErr error
		lastAt, atErr = strconv.ParseInt(at, 10, 64)
		lastPlace, placeErr = strconv.Atoi(place)
		if !found || atErr != nil || placeErr != nil || lastPlace < 0 {
			return signals.Frame{}, "", signals.Invalid(nil)
		}
	}
	held, _ := p.events.from(0)
	places := make([]int, 0, len(held))
	for i, e := range held {
		after := lastPlace < 0 || e.at < lastAt || (e.at == lastAt && i > lastPlace)
		if after && e.at >= rows.Since && (rows.Until == 0 || e.at <= rows.Until) {
			places = append(places, i)
		}
	}
	slices.SortStableFunc(places, func(a, b int) int { return cmp.Compare(held[b].at, held[a].at) })
	var cursor string
	if len(places) > rows.Limit {
		places = places[:rows.Limit]
		last := places[len(places)-1]
		cursor = strconv.FormatInt(held[last].at, 10) + "." + strconv.Itoa(last)
	}

	b := signals.NewEvents(signals.EventsSpec{Source: src, Rows: len(places)})
	if len(places) > 0 {
		subject, err := b.AddSubject(r.Subjects[0].PluginID, r.Subjects[0].Subject)
		if err != nil {
			return signals.Frame{}, "", err
		}
		for _, i := range places {
			b.Event(eventOf(held[i], i, subject))
		}
	}
	frame, err := b.Frame()
	if err == nil && cursor != "" {
		frame.Meta.Truncated = signals.Cut(append(frame.Meta.Truncated.Causes, signals.CauseRows)...)
	}
	return frame, cursor, err
}

// eventOf is an event of the log as a frame holds it. Its id is its place in the log, which a read and a live session share.
func eventOf(e happening, place int, subject uint32) signals.Event {
	return signals.Event{Time: e.at, Severity: severity.Info, Reason: "Sampled", Message: e.message, Subject: subject, ID: strconv.Itoa(place)}
}

func stationOf(s signals.QuerySubject) string {
	if ref := s.Subject.Reference; ref != nil {
		return ref.Address.ID
	}
	return ""
}

// now answers the latest sample of each station, or a status for one that has none.
func (p *provider) now(r signals.QueryRequest, src signals.Source, up bool) signals.Frame {
	b := signals.NewNumeric(signals.NumericSpec{Source: src, Signal: loadNow, Display: "Load now", Unit: unit.Ratio})
	for _, s := range r.Subjects {
		n, _ := b.AddSubject(s.PluginID, s.Subject)
		history := p.history(stationOf(s))
		switch {
		case !up:
			b.NoValue(n, signals.StatusFailed, 0)
		case len(history) == 0:
			b.NoValue(n, signals.StatusMissing, 0)
		case history[len(history)-1].missing:
			b.NoValue(n, signals.StatusMissing, history[len(history)-1].at)
		default:
			b.Value(n, history[len(history)-1].value, history[len(history)-1].at)
		}
	}
	frame, _ := b.Frame()
	return frame
}

// series answers the samples of each station in the window: on its grid when it has a step, and as they are when it has none.
func (p *provider) series(ctx context.Context, r signals.QueryRequest, src signals.Source, up bool) []signals.Frame {
	failed := []signals.Frame{signals.NoData(signals.KindSeries, signals.StatusFailed, "")}
	if !up {
		return failed
	}
	w := r.Window.Range
	var frames []signals.Frame
	for _, s := range r.Subjects {
		history := p.history(stationOf(s))
		spec := signals.SeriesSpec{Source: src, Signal: loadHistory, Display: "Load", Unit: unit.Ratio}
		if len(history) > 0 {
			spec.ObservedAt = history[len(history)-1].at
		}
		var frame signals.Frame
		var err error
		if w.Step > 0 {
			frame, err = grid(ctx, spec, s, history, w)
		} else {
			frame, err = raw(ctx, spec, s, history, w)
		}
		if err != nil || ctx.Err() != nil {
			return failed
		}
		frames = append(frames, frame)
	}
	return frames
}

// grid answers a slot for each step of the window, with a gap where the source has no sample.
func grid(ctx context.Context, spec signals.SeriesSpec, s signals.QuerySubject, history []sample, w *signals.Window) (signals.Frame, error) {
	b := signals.NewGridSeries(spec, signals.Grid{From: w.From, Step: w.Step})
	_, _ = b.AddSubject(s.PluginID, s.Subject)
	next := 0
	for at, n := w.From, 0; at <= w.To && n < signals.MaxPoints && ctx.Err() == nil; at, n = at+w.Step, n+1 {
		for next < len(history) && history[next].at < at {
			next++
		}
		if next < len(history) && history[next].at == at && !history[next].missing {
			b.Point(history[next].value)
		} else {
			b.Gap()
		}
	}
	return b.Frame()
}

// raw answers the samples of the window as the source holds them.
func raw(ctx context.Context, spec signals.SeriesSpec, s signals.QuerySubject, history []sample, w *signals.Window) (signals.Frame, error) {
	b := signals.NewSeries(spec)
	b.Window(w.From, w.To)
	_, _ = b.AddSubject(s.PluginID, s.Subject)
	for i := 0; i < len(history) && i < signals.MaxPoints && ctx.Err() == nil; i++ {
		switch at := history[i]; {
		case at.at < w.From || at.at > w.To:
		case at.missing:
			b.Gap(at.at)
		default:
			b.Point(at.at, at.value)
		}
	}
	return b.Frame()
}

// Open starts a session of the signal that the request names: of the log, which is the SDK's, or of the events.
func (p *provider) Open(ctx context.Context, r signals.OpenRequest, sink signals.Sink) (signals.Session, error) {
	if r.Signals[0] != happenings {
		return p.log.Open(ctx, r, sink)
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &session{cancel: cancel, done: make(chan struct{})}
	go s.runEvents(ctx, r, sink, p.events)
	return s, nil
}

// session is a live session of events: it has no sources to choose among.
type session struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// runEvents sends the events since the start that the request asks for, says that the session is ready once the host has every one, and follows the source.
func (s *session) runEvents(ctx context.Context, r signals.OpenRequest, sink signals.Sink, events *eventLog) {
	defer close(s.done)
	var subject uint32
	ready := false
	for offset := 0; ; {
		held, changed := events.from(offset)
		if err := sendAll(ctx, r, sink, held, offset, &subject); err != nil {
			if ctx.Err() == nil {
				_ = sink.Report(ctx, signals.SessionEvent{Kind: signals.SessionEnded, Cause: signals.EndFailed})
			}
			return
		}
		offset += len(held)
		if !ready {
			if pending, _ := events.from(offset); len(pending) > 0 {
				continue
			}
			if err := sink.Report(ctx, signals.SessionEvent{Kind: signals.SessionReady}); err != nil {
				return
			}
			ready = true
		}
		if !r.Follow {
			_ = sink.Report(ctx, signals.SessionEvent{Kind: signals.SessionEnded, Cause: signals.EndCompleted})
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// sendAll sends the events held from the offset on, a frame for each batch.
func sendAll(ctx context.Context, r signals.OpenRequest, sink signals.Sink, held []happening, offset int, subject *uint32) error {
	for start := 0; start < len(held); start += eventBatch {
		if err := send(ctx, r, sink, held[start:min(start+eventBatch, len(held))], offset+start, subject); err != nil {
			return err
		}
	}
	return nil
}

// send sends a frame of the events of a batch that are since the start of the request. first is the place of the batch in the source.
func send(ctx context.Context, r signals.OpenRequest, sink signals.Sink, batch []happening, first int, subject *uint32) error {
	next := sink.Next()
	b := signals.NewEvents(signals.EventsSpec{Source: source(r.Connection), Stream: &next, Rows: len(batch)})
	introduced := *subject
	rows := 0
	for i, e := range batch {
		if e.at < r.Since {
			continue
		}
		if introduced == 0 {
			n, err := b.AddSubject(r.Origin.PluginID, r.Origin.Subject)
			if err != nil {
				return err
			}
			introduced = n
		}
		b.Event(eventOf(e, first+i, introduced))
		rows++
	}
	if rows == 0 {
		return nil
	}
	frame, err := b.Frame()
	if err == nil {
		err = sink.Send(ctx, frame)
	}
	if err != nil {
		return err
	}
	*subject = introduced
	return nil
}

func (s *session) Update(context.Context, signals.Selection) (signals.SelectionResult, error) {
	return signals.SelectionResult{}, signals.Unsupported(nil)
}

func (s *session) ListSources(context.Context, signals.SourcesRequest) (signals.SourcePage, error) {
	return signals.SourcePage{}, signals.Unsupported(nil)
}

func (s *session) ListFacetValues(context.Context, signals.FacetValuesRequest) (signals.FacetValuePage, error) {
	return signals.FacetValuePage{}, signals.Unsupported(nil)
}

// Close stops the session and waits for it to stop, or for ctx to end.
func (s *session) Close(ctx context.Context) error {
	s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// eventLog is the memory of the events signal, in the order that they were written. signalstest writes to it (a signalstest.EventSource).
type eventLog struct {
	mu     sync.Mutex
	events []happening
	// changed is closed when an event is written. It is made when a reader first waits.
	changed chan struct{}
}

type happening struct {
	at      int64
	message string
}

// Reset empties the log.
func (l *eventLog) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events, l.changed = nil, nil
}

// Add writes an event that happened at the instant, in microseconds.
func (l *eventLog) Add(message string, at int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) >= maxEvents {
		return
	}
	l.events = append(l.events, happening{at, message})
	if l.changed != nil {
		close(l.changed)
		l.changed = nil
	}
}

// from returns the events from the offset on, and what is closed when there are more.
func (l *eventLog) from(offset int) ([]happening, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.changed == nil {
		l.changed = make(chan struct{})
	}
	return l.events[min(offset, len(l.events)):], l.changed
}
