package logengine_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// lines is every line that the log holds.
func (s *session) lines() []logengine.Line {
	s.t.Helper()
	page, err := s.log.Read(0, 1<<20, 1<<30)
	require.NoError(s.t, err)
	return page.Lines
}

// sources are those of the log, by id.
func (s *session) sources() map[string]logengine.Source {
	s.t.Helper()
	list, err := s.log.Sources()
	require.NoError(s.t, err)
	byID := map[string]logengine.Source{}
	for _, source := range list {
		byID[source.ID] = source
	}
	require.Len(s.t, byID, len(list))
	return byID
}

func TestALineHasWhatItsSourceSaysOfItAndElseWhatItHolds(t *testing.T) {
	const own = `{"time":"2027-01-02T09:00:07Z","level":"error","msg":"no room"}`
	s := open(t)
	s.send(
		ln{source: "a", ms: 1000, text: own, level: severity.Debug, origin: signals.OriginPrevious, replay: true},
		ln{source: "a", ms: 2000, text: own},
		ln{source: "a", ms: 3000, text: "stopped", origin: signals.OriginSystem},
		ln{source: "a", ms: 4000, text: `10.0.0.1 - - [02/Jan/2027:09:00:00 +0000] "GET / HTTP/1.1" 502 12`},
	)
	got := s.lines()
	require.Len(t, got, 4)
	number := s.sources()["a"].Number
	assert.Equal(t, logengine.Line{
		Number: 1, Text: []byte(own), Time: base + 1_000_000, Level: severity.Debug, Source: number, Format: scan.JSON,
		Flags: logengine.FlagPrevious | logengine.FlagReplay,
	}, got[0])
	assert.Equal(t, severity.Error, got[1].Level)
	assert.Zero(t, got[1].Flags)
	assert.Equal(t, logengine.FlagSystem, got[2].Flags)
	assert.Equal(t, severity.Severity(""), got[2].Level)
	assert.Equal(t, scan.Plain, got[2].Format)
	assert.Equal(t, severity.Error, got[3].Level)
	assert.Equal(t, logengine.FlagLevelDerived, got[3].Flags)
	assert.Equal(t, scan.Access, got[3].Format)
}

func TestTheTimeThatALineHoldsCountsOnlyWhereItsSourceGivesNone(t *testing.T) {
	const text = "2027-01-02T09:00:07Z started"
	s := open(t)
	// What the SDK writes among the lines has a time, and says nothing of the source.
	s.send(ln{source: "a", ms: 1000, text: "connected", origin: signals.OriginSystem}, untimed("a", text), untimed("a", "no time"))
	s.send(ln{source: "b", ms: 1000, text: "the first MiB of a long line"}, untimed("b", text))
	s.log.End(hub.EndCompleted)
	times := map[string][]int64{}
	names := map[uint32]string{s.sources()["a"].Number: "a", s.sources()["b"].Number: "b"}
	for _, line := range s.lines() {
		times[names[line.Source]] = append(times[names[line.Source]], line.Time)
	}
	assert.Equal(t, map[string][]int64{"a": {base + 1_000_000, base + 7_000_000, 0}, "b": {base + 1_000_000, 0}}, times)
}

func TestASourceIsWhatItsLastReportSays(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateWaiting)
	assert.Equal(t, logengine.ReplayUnknown, s.sources()["a"].Replay)
	s.report("a", signals.StateConnecting)
	assert.Equal(t, logengine.ReplayRunning, s.sources()["a"].Replay, "one that opens may be about to send what it held")
	s.caughtUp("a")
	assert.Equal(t, logengine.ReplayOver, s.sources()["a"].Replay)
	s.report("a", signals.StateEnded)
	s.report("a", signals.StateConnecting)
	assert.Equal(t, logengine.ReplayOver, s.sources()["a"].Replay, "one that has caught up is not waited for again")
	s.send(replayed("a", 100))
	assert.Equal(t, logengine.ReplayRunning, s.sources()["a"].Replay)
	s.log.Report(signals.SessionEvent{Kind: signals.SessionSource, Source: signals.SourceInfo{
		ID: "a", Label: "the a", State: signals.StateFailed, FailureCode: "DENIED", Labels: []signals.Label{{Key: "pod", Value: "a"}},
	}})
	got := s.sources()["a"]
	assert.Equal(t, "the a", got.Label)
	assert.Equal(t, signals.StateFailed, got.State)
	assert.Equal(t, "DENIED", got.FailureCode)
	assert.Equal(t, uint32(1), got.Number, "it is the same source")
}

func TestASourceThatOnlyALineOrTheEndOfItsReplayNamesStreams(t *testing.T) {
	s := open(t)
	s.send(at("a", 100))
	s.caughtUp("b")
	sources := s.sources()
	assert.Equal(t, signals.StateStreaming, sources["a"].State)
	assert.Equal(t, []signals.Label{{Key: "pod", Value: "a"}}, sources["a"].Labels)
	assert.Equal(t, signals.StateStreaming, sources["b"].State)
	s.report("b", signals.StateStreaming)
	assert.Equal(t, logengine.ReplayOver, s.sources()["b"].Replay, "the report that comes late does not begin it again")
}

func TestASourceThatLeftIsListedForAsLongAsALineOfItIsHeld(t *testing.T) {
	s := open(t)
	s.send(at("a", 100))
	s.report("b", signals.StateWaiting)
	s.report("b", signals.StateRemoved)
	assert.NotContains(t, s.sources(), "b", "it never had a line")
	s.log.Report(signals.SessionEvent{Kind: signals.SessionSource, Source: signals.SourceInfo{ID: "pinned", State: signals.StateRemoved, Pinned: true}})
	assert.Contains(t, s.sources(), "pinned", "the selection still names it")
	s.retire("a")
	assert.True(t, s.sources()["a"].Retired)
	s.send(at("a", 200))
	assert.False(t, s.sources()["a"].Retired, "its stream opened again, with a new entry")
	assert.Equal(t, uint32(1), s.sources()["a"].Number)
}

func TestASourceStaysWhileOneOfItsEntriesDoes(t *testing.T) {
	s := open(t)
	s.send(at("a", 100))
	old := s.numbers["a"]
	delete(s.numbers, "a")
	s.send(at("a", 200)) // A new entry, before the old one is retired.
	s.log.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{old}}})
	assert.False(t, s.sources()["a"].Retired)
	s.send(at("a", 300))
	assert.Equal(t, []string{"a@100", "a@200", "a@300"}, s.shown())
}

func TestTheStateOfALog(t *testing.T) {
	s := open(t)
	assert.Equal(t, logengine.State{Status: logengine.StatusStarting}, s.log.State())
	s.report("a", signals.StateStreaming)
	assert.Equal(t, logengine.StatusStarting, s.log.State().Status)
	s.send(at("a", 100))
	assert.Equal(t, logengine.StatusStreaming, s.log.State().Status)
	s.log.End(hub.EndRestarted)
	assert.Equal(t, logengine.StatusEnded, s.log.State().Status)
	assert.Equal(t, hub.EndRestarted, s.log.State().Cause)
	assert.Equal(t, signals.StateEnded, s.sources()["a"].State)
	assert.Equal(t, []string{"a@100"}, s.shown(), "the lines stay")

	silent := open(t)
	silent.log.Report(signals.SessionEvent{Kind: signals.SessionReady})
	assert.Equal(t, logengine.StatusStreaming, silent.log.State().Status)
}

// A reader keeps the number that it read the sources at, and asks again for those that changed since.
func TestTheNumberOfTheSourcesRisesWithEachChangeAndSaysWhichChanged(t *testing.T) {
	s := open(t)
	s.report("a", signals.StateStreaming)
	s.report("b", signals.StateStreaming)
	read := s.log.State().Sources
	require.NotZero(t, read)

	s.caughtUp("a")

	assert.Greater(t, s.log.State().Sources, read)
	assert.Greater(t, s.sources()["a"].Changed, read)
	assert.LessOrEqual(t, s.sources()["b"].Changed, read)
	read = s.log.State().Sources
	s.caughtUp("a")
	assert.Equal(t, read, s.log.State().Sources, "what was said before is no change")

	s.know("a")
	s.retire("a")
	assert.NotContains(t, s.sources(), "a")
	assert.Greater(t, s.log.State().Sources, read, "a source that is no longer listed is a change")
}

func TestALogThatIsClosedOrRevokedHoldsNothingAndRefusesEverything(t *testing.T) {
	for name, test := range map[string]struct {
		end   func(*logengine.Log)
		want  error
		cause hub.EndCause
	}{
		"closed":                    {(*logengine.Log).Close, logengine.ErrClosed, hub.EndClosed},
		"revoked":                   {(*logengine.Log).Revoke, logengine.ErrRevoked, hub.EndDenied},
		"denied":                    {func(l *logengine.Log) { l.End(hub.EndDenied) }, logengine.ErrRevoked, hub.EndDenied},
		"revoked and then closed":   {func(l *logengine.Log) { l.Revoke(); l.Close() }, logengine.ErrClosed, hub.EndClosed},
		"closed and then revoked":   {func(l *logengine.Log) { l.Close(); l.Revoke() }, logengine.ErrClosed, hub.EndClosed},
		"closed and then once more": {func(l *logengine.Log) { l.Close(); l.Close() }, logengine.ErrClosed, hub.EndClosed},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClock()
			engine := logengine.New(logengine.DefaultBudget, c.clock())
			s := newSession(t, engine.Open(), c)
			s.know("a", "b")
			s.send(at("a", 100), at("b", 50))
			require.NotZero(t, engine.Used())
			changed, stop := s.log.Watch()
			defer stop()
			<-changed

			test.end(s.log)
			assert.Zero(t, engine.Used())
			assert.Zero(t, c.armed())
			<-changed // Whoever watches is told.
			_, err := s.log.Read(1, 10, 100)
			require.ErrorIs(t, err, test.want)
			_, err = s.log.ReadBack(1, 10, 100)
			require.ErrorIs(t, err, test.want)
			_, err = s.log.Detail(1)
			require.ErrorIs(t, err, test.want)
			_, err = s.log.Histogram(0, nil, 1)
			require.ErrorIs(t, err, test.want)
			_, err = s.log.Sources()
			require.ErrorIs(t, err, test.want)
			assert.Equal(t, logengine.StatusEnded, s.log.State().Status)
			assert.Equal(t, test.cause, s.log.State().Cause)

			// What was on its way comes to nothing.
			s.send(at("a", 200))
			s.report("a", signals.StateEnded)
			s.log.End(hub.EndClosed)
			assert.Zero(t, engine.Used())
		})
	}
}

func TestManyChangesAreToldOnceAndNoChangeNever(t *testing.T) {
	s := several(t, "a", "b")
	changed, stop := s.log.Watch()
	assert.Len(t, changed, 1, "a reader begins with a read")
	<-changed
	s.clock.advance(time.Hour)
	assert.Empty(t, changed)
	for range 10 {
		s.send(at("a", 100))
	}
	assert.Len(t, changed, 1)
	<-changed
	s.clock.advance(logengine.HoldTime)
	assert.Len(t, changed, 1, "the lines that waited were let go")
	<-changed
	stop()
	s.send(at("a", 200))
	assert.Empty(t, changed)
}
