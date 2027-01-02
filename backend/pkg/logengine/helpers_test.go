package logengine_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// clock is a time that only the test moves. What is due runs on the goroutine of the test.
type clock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*timer
	// fired counts the timers that ran, and most is the most that were armed at once.
	fired, most int
}

type timer struct {
	clock *clock
	at    time.Time
	run   func()
}

func newClock() *clock { return &clock{now: time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)} }

func (c *clock) clock() logengine.Clock {
	return logengine.Clock{Now: c.time, AfterFunc: c.afterFunc}
}

func (c *clock) time() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) afterFunc(d time.Duration, run func()) logengine.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &timer{clock: c, at: c.now.Add(d), run: run}
	c.timers = append(c.timers, t)
	c.most = max(c.most, len(c.timers))
	return t
}

func (t *timer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	before := len(t.clock.timers)
	t.clock.timers = slices.DeleteFunc(t.clock.timers, func(each *timer) bool { return each == t })
	return len(t.clock.timers) < before
}

func (c *clock) armed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// advance moves the time on, and runs each timer at its time.
func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	end := c.now.Add(d)
	for {
		next := -1
		for i, t := range c.timers {
			if !t.at.After(end) && (next < 0 || t.at.Before(c.timers[next].at)) {
				next = i
			}
		}
		if next < 0 {
			break
		}
		due := c.timers[next]
		c.timers = slices.Delete(c.timers, next, next+1)
		c.now = due.at
		c.fired++
		c.mu.Unlock()
		due.run()
		c.mu.Lock()
	}
	c.now = end
	c.mu.Unlock()
}

// base is the time that the lines of the tests are written after.
var base = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC).UnixMicro() //nolint:gochecknoglobals // A constant that Go cannot write as one.

// ln is a line of a source, written at ms after base, or without a time.
type ln struct {
	source string
	ms     int64
	text   string
	noTime bool
	replay bool
	level  severity.Severity
	origin signals.LogOrigin
}

// at is a line whose text says what it is.
func at(source string, ms int64) ln {
	return ln{source: source, ms: ms, text: fmt.Sprintf("%s@%d", source, ms)}
}

func replayed(source string, ms int64) ln {
	l := at(source, ms)
	l.replay = true
	return l
}

// session makes the frames and the reports of one session, as the hub gives them to a log.
type session struct {
	t testing.TB
	// engine is that of a session that [open] made.
	engine *logengine.Engine
	log    *logengine.Log
	clock  *clock
	seq    uint64
	// numbers are those of the sources in the session's table, and next the next one.
	numbers map[string]uint32
	next    uint32
}

func newSession(t testing.TB, log *logengine.Log, c *clock) *session {
	return &session{t: t, log: log, clock: c, numbers: map[string]uint32{}}
}

// open is the session of a log of an engine of its own.
func open(t testing.TB) *session {
	c := newClock()
	engine := logengine.New(logengine.DefaultBudget, c.clock())
	s := newSession(t, engine.Open(), c)
	s.engine = engine
	return s
}

// know gives the log the entries of sources that have no line yet.
func (s *session) know(ids ...string) {
	s.t.Helper()
	s.log.Frame(s.build(ids, nil))
}

func (s *session) frame(lines ...ln) signals.Frame {
	s.t.Helper()
	var ids []string
	for _, l := range lines {
		ids = append(ids, l.source)
	}
	return s.build(ids, lines)
}

func (s *session) build(ids []string, lines []ln) signals.Frame {
	s.t.Helper()
	s.seq++
	subjects := uint32(1)
	if s.seq == 1 {
		subjects = 0
	}
	builder := signals.NewLogs(signals.LogsSpec{
		Source: hubtest.Source(hubtest.Alpha), Stream: &signals.Stream{Seq: s.seq, FirstSubject: subjects, FirstSource: s.next}, Rows: len(lines),
	})
	if s.seq == 1 {
		subject := hubtest.Subject(hubtest.Alpha, "a", "things", "one")
		_, err := builder.AddSubject(subject.PluginID, subject.Subject)
		require.NoError(s.t, err)
	}
	for _, id := range ids {
		if _, known := s.numbers[id]; !known {
			n, err := builder.AddSource(id, 0, true, signals.Label{Key: "pod", Value: id})
			require.NoError(s.t, err)
			s.numbers[id] = n
			s.next++
		}
	}
	for _, l := range lines {
		line := signals.Line{Source: s.numbers[l.source], Time: base + l.ms*1000, Body: []byte(l.text), Severity: l.level, Origin: l.origin, Replay: l.replay}
		if l.noTime {
			line.Time = 0
		}
		builder.Line(line)
	}
	frame, err := builder.Frame()
	require.NoError(s.t, err)
	return frame
}

func (s *session) send(lines ...ln) {
	s.t.Helper()
	s.log.Frame(s.frame(lines...))
}

func (s *session) report(id string, state signals.SourceState) {
	s.log.Report(signals.SessionEvent{Kind: signals.SessionSource, Source: signals.SourceInfo{ID: id, Label: id, State: state, Selected: true}})
}

func (s *session) caughtUp(id string) {
	s.log.Report(signals.SessionEvent{Kind: signals.SessionCaughtUp, SourceID: id})
}

// retire ends the entry of a source in the session's table.
func (s *session) retire(id string) {
	s.log.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{s.numbers[id]}}})
	delete(s.numbers, id)
}

// shown is all that the log holds, with a marker written as the count of the lines that it stands before.
func (s *session) shown() []string {
	s.t.Helper()
	page, err := s.log.Read(0, 1<<20, 1<<30)
	require.NoError(s.t, err)
	sources, err := s.log.Sources()
	require.NoError(s.t, err)
	texts := []string{}
	for _, line := range page.Lines {
		if line.Flags&logengine.FlagJoined != 0 {
			i := slices.IndexFunc(sources, func(each logengine.Source) bool { return each.Number == line.Source })
			texts = append(texts, fmt.Sprintf("[%s joined, %d]", sources[i].ID, line.Joined))
			continue
		}
		texts = append(texts, string(line.Text))
	}
	return texts
}

func numbers(page logengine.Page) []uint64 {
	got := make([]uint64, len(page.Lines))
	for i, line := range page.Lines {
		got[i] = line.Number
	}
	return got
}
