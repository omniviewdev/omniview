package signals_test

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// next is a frame that the session would take: the next in its order, of its source, about its origin.
func next(s *hubtest.Session) signals.Frame {
	at := s.Sink.Next()
	return hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), at, s.Request.Origin, "source-"+strconv.FormatUint(at.Seq, 10), "line")
}

// refusedEnds asserts that the session ends as failed on what bad does, and that the sink is given nothing of it: it has the one frame and the reports from before.
func refusedEnds(t *testing.T, reports int, bad func(*testing.T, *hubtest.Session) error) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, sink, at := l.open(t, window(), connection)
		require.NoError(t, at.Sink.Send(t.Context(), next(at)))

		require.ErrorIs(t, bad(t, at), signals.ErrSessionEnded)

		require.Equal(t, []hub.EndCause{hub.EndFailed}, sink.ended())
		require.Equal(t, 1, sink.taken(), "nothing of the refused frame reaches the sink")
		require.Len(t, sink.reports, reports)
		synctest.Wait()
		require.Equal(t, 1, at.Closes())
	})
}

func TestAFrameThatBreaksItsSessionEndsIt(t *testing.T) {
	change := func(alter func(*signals.Frame)) func(*testing.T, *hubtest.Session) error {
		return func(t *testing.T, s *hubtest.Session) error {
			frame := next(s)
			alter(&frame)
			return s.Sink.Send(t.Context(), frame)
		}
	}
	at := func(alter func(*signals.Stream)) func(*testing.T, *hubtest.Session) error {
		return func(t *testing.T, s *hubtest.Session) error {
			numbers := s.Sink.Next()
			alter(&numbers)
			return s.Sink.Send(t.Context(), hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), numbers, s.Request.Origin, "other", "line"))
		}
	}
	about := func(subject signals.QuerySubject) func(*testing.T, *hubtest.Session) error {
		return func(t *testing.T, s *hubtest.Session) error {
			return s.Sink.Send(t.Context(), hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), s.Sink.Next(), subject, "other", "line"))
		}
	}
	for name, bad := range map[string]func(*testing.T, *hubtest.Session) error{
		"a query frame":                     change(func(f *signals.Frame) { f.Meta.Seq = nil }),
		"a gap in the order":                at(func(s *signals.Stream) { s.Seq++ }),
		"a frame again":                     at(func(s *signals.Stream) { s.Seq-- }),
		"a subject number that was used":    at(func(s *signals.Stream) { s.FirstSubject = 0 }),
		"a subject number that was skipped": at(func(s *signals.Stream) { s.FirstSubject++ }),
		"a source number that was skipped":  at(func(s *signals.Stream) { s.FirstSource++ }),
		"the other kind": func(t *testing.T, s *hubtest.Session) error {
			return s.Sink.Send(t.Context(), hubtest.EventsFrame(hubtest.Source(hubtest.Alpha), s.Sink.Next(), s.Request.Origin, 1))
		},
		"another source":                  change(func(f *signals.Frame) { f.Meta.Source = hubtest.Source(hubtest.Beta) }),
		"a subject of another connection": about(thing("elsewhere")),
		"a subject of another plugin":     about(hubtest.Subject(hubtest.Beta, connection, "things", "a")),
		"a frame the SDK refuses":         change(func(f *signals.Frame) { f.Rows++ }),
		"a report the SDK refuses": func(t *testing.T, s *hubtest.Session) error {
			return report(t, s, signals.SessionEvent{Kind: signals.SessionCaughtUp})
		},
		"a retirement of what is not held": func(t *testing.T, s *hubtest.Session) error {
			return report(t, s, signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{7}}})
		},
	} {
		t.Run(name, func(t *testing.T) { refusedEnds(t, 0, bad) })
	}
}

func TestARetiredNumberIsNeverUsedAgain(t *testing.T) {
	refusedEnds(t, 1, func(t *testing.T, s *hubtest.Session) error {
		retired := signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Subjects: []uint32{0}, Sources: []uint32{0}}}
		require.NoError(t, report(t, s, retired))
		numbers := s.Sink.Next()
		numbers.FirstSubject, numbers.FirstSource = 0, 0
		return s.Sink.Send(t.Context(), hubtest.LogsFrame(hubtest.Source(hubtest.Alpha), numbers, s.Request.Origin, "again", "line"))
	})
}

func TestARetirementIsPassedOnInItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		session, sink, at := l.open(t, window(), connection)
		require.NoError(t, at.Sink.Send(t.Context(), next(at)))
		retired := signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Subjects: []uint32{0}, Sources: []uint32{0}}}

		require.NoError(t, report(t, at, retired))
		require.NoError(t, at.Sink.Send(t.Context(), next(at)))

		require.Equal(t, []string{"frame", "taken", "report", "frame", "taken"}, sink.got)
		require.Equal(t, retired, sink.reports[0])
		session.Close()
	})
}

// The entries a session holds are bounded, so a provider that never retires cannot grow what the host keeps of it.
func TestTheTablesOfASessionAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		_, sink, at := l.open(t, window(), connection)
		full := func() signals.Frame {
			numbers := at.Sink.Next()
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &numbers})
			for i := range signals.MaxTableEntries {
				_, err := builder.AddSubject(hubtest.Alpha, hubtest.SubjectOf(hubtest.Alpha, connection, "things", strconv.Itoa(int(numbers.FirstSubject)+i)))
				require.NoError(t, err)
			}
			frame, err := builder.Frame()
			require.NoError(t, err)
			return frame
		}
		request := liveLogs(connection)
		request.Signal = eventsSignal
		_, err := l.hub.Open(t.Context(), window(), request, sink)
		require.NoError(t, err)
		at = l.alpha.Sessions()[1]
		for range signals.MaxSessionTableEntries / signals.MaxTableEntries {
			require.NoError(t, at.Sink.Send(t.Context(), full()))
		}
		require.Empty(t, sink.ended())

		require.ErrorIs(t, at.Sink.Send(t.Context(), full()), signals.ErrSessionEnded)

		require.Equal(t, []hub.EndCause{hub.EndFailed}, sink.ended())
		l.hub.Close()
	})
}

func TestAFrameOfNoDataCarriesTheHostsSentence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		session, sink, at := l.open(t, window(), connection)
		frame := signals.NoData(signals.KindLogs, signals.StatusFailed, "the provider's words")
		seq := at.Sink.Next().Seq
		frame.Meta.Seq = &seq

		require.NoError(t, at.Sink.Send(t.Context(), frame))

		require.Equal(t, hub.ClassFailed.Status(), sink.frames[0].Meta.Status)
		require.Equal(t, hub.Table()[len(hub.Table())-1].Sentence, sink.frames[0].Meta.Message)
		require.Equal(t, "the provider's words", frame.Meta.Message)
		session.Close()
	})
}

func TestAnEventFarAheadIsClampedAndMarked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t)
		sink, who := &recorder{}, window()
		request := liveLogs(connection)
		request.Signal = eventsSignal
		session, err := l.hub.Open(t.Context(), who, request, sink)
		require.NoError(t, err)
		at := l.alpha.Sessions()[0]
		now := time.Now()
		ahead, within, past := now.Add(5*time.Minute).UnixMicro(), now.Add(signals.MaxClockSkew).UnixMicro(), now.Add(-time.Minute).UnixMicro()

		send := func(times ...int64) signals.Frame {
			frame := hubtest.EventsFrame(hubtest.Source(hubtest.Alpha), at.Sink.Next(), at.Request.Origin, times...)
			require.NoError(t, at.Sink.Send(context.Background(), frame))
			return frame
		}
		original := send(ahead, past)
		send(within)

		require.Equal(t, []int64{now.UnixMicro(), past}, sink.frames[0].Fields[0].Times)
		require.Equal(t, signals.Cut(signals.CauseClockSkew), sink.frames[0].Meta.Truncated)
		require.Equal(t, ahead, original.Fields[0].Times[0], "the provider's frame is not changed")
		require.Equal(t, []int64{within}, sink.frames[1].Fields[0].Times)
		require.False(t, sink.frames[1].Meta.Truncated.Truncated)
		session.Close()
	})
}
