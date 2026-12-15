package signals_test

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const connection = "c1"

// hostSeconds is the host's clock in the tests, in seconds since the epoch.
const hostSeconds = 1_000_000

func hostNow() time.Time { return time.Unix(hostSeconds, 0) }

func micro(offset time.Duration) int64 { return hostNow().Add(offset).UnixMicro() }

func numericAsk(subjects ...signals.QuerySubject) *hub.Ask {
	ids := []string{"cpu"}
	return &hub.Ask{
		Request: signals.QueryRequest{
			Connection: connection, Subjects: subjects, Signals: ids,
			Window:   signals.ReadWindow{Current: &signals.CurrentRead{At: hostNow().UnixMicro(), MaxSampleAge: 0}, Range: nil, Rows: nil},
			Recipes:  nil,
			Deadline: hub.MetricDeadline,
		},
		Source:      hubtest.Source(hubtest.Alpha),
		Descriptors: map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindNumeric}},
		Now:         hostNow(),
	}
}

func pods(names ...string) []signals.QuerySubject {
	subjects := make([]signals.QuerySubject, len(names))
	for i, name := range names {
		subjects[i] = hubtest.Subject(hubtest.Alpha, connection, "pods", name)
	}
	return subjects
}

func values(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(i)
	}
	return out
}

func numeric(source signals.Source, signal string, subjects []signals.QuerySubject, observedAt int64) signals.Frame {
	return hubtest.NumericFrame(source, signal, subjects, values(len(subjects)), observedAt)
}

func respond(frames ...signals.Frame) signals.QueryResponse {
	return signals.QueryResponse{Frames: frames, NextCursor: ""}
}

func TestAdmitKeepsAFrameThatAnswersWhatWasAsked(t *testing.T) {
	subjects := pods("a", "b")
	frame := numeric(hubtest.Source(hubtest.Alpha), "cpu", subjects, micro(-time.Second))

	got := hub.Admit(numericAsk(subjects...), respond(frame))

	require.Empty(t, got.Refused)
	require.Equal(t, []signals.Frame{frame}, got.Frames)
}

func TestAdmitReplacesAFrameOfTheWrongKind(t *testing.T) {
	subjects := pods("a")
	builder := signals.NewSeries(signals.SeriesSpec{
		Source: hubtest.Source(hubtest.Alpha), Stream: nil, Rows: 1, Signal: "cpu", Display: "", Unit: "", Labels: nil, IdentityScope: "", ObservedAt: 0,
	})
	_, err := builder.AddSubject(subjects[0].PluginID, subjects[0].Subject)
	require.NoError(t, err)
	builder.Point(micro(-time.Minute), 1)
	series, err := builder.Frame()
	require.NoError(t, err)

	got := hub.Admit(numericAsk(subjects...), respond(series))

	requireRefused(t, got, 0, signals.KindSeries)
}

func TestAdmitReplacesAFrameForASignalThatWasNotAsked(t *testing.T) {
	subjects := pods("a")
	got := hub.Admit(numericAsk(subjects...), respond(numeric(hubtest.Source(hubtest.Alpha), "memory", subjects, 0)))
	requireRefused(t, got, 0, signals.KindNumeric)
}

func TestAdmitReplacesAFrameThatNamesASubjectThatWasNotAsked(t *testing.T) {
	got := hub.Admit(numericAsk(pods("a")...), respond(numeric(hubtest.Source(hubtest.Alpha), "cpu", pods("a", "stranger"), 0)))
	requireRefused(t, got, 0, signals.KindNumeric)
}

func TestAdmitReplacesAFrameForASubjectOfAnotherConnection(t *testing.T) {
	other := []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "c2", "pods", "a")}
	got := hub.Admit(numericAsk(pods("a")...), respond(numeric(hubtest.Source(hubtest.Alpha), "cpu", other, 0)))
	requireRefused(t, got, 0, signals.KindNumeric)
}

func TestAdmitReplacesAFrameOfAnotherSource(t *testing.T) {
	subjects := pods("a")
	got := hub.Admit(numericAsk(subjects...), respond(numeric(hubtest.Source(hubtest.Beta), "cpu", subjects, 0)))
	requireRefused(t, got, 0, signals.KindNumeric)
}

func TestAdmitKeepsAFrameOfNoDataThatHasNoSourceAndRefusesOneOfAnotherSource(t *testing.T) {
	ask := numericAsk(pods("a")...)
	none := signals.NoData(signals.KindNumeric, signals.StatusUnsupported, "the provider cannot")
	foreign := signals.NoData(signals.KindNumeric, signals.StatusUnsupported, "the provider cannot")
	foreign.Meta.Source = hubtest.Source(hubtest.Beta)

	got := hub.Admit(ask, respond(none, foreign))

	require.Equal(t, none, got.Frames[0])
	require.Len(t, got.Refused, 1)
	require.Equal(t, 1, got.Refused[0].Index)
}

func TestAdmitRefusesAFrameThatBreaksTheContractOfAFrame(t *testing.T) {
	subjects := pods("a")
	frame := numeric(hubtest.Source(hubtest.Alpha), "cpu", subjects, 0)
	frame.Rows++ // Every column is now one row short.

	got := hub.Admit(numericAsk(subjects...), respond(frame))

	requireRefused(t, got, 0, signals.KindNumeric)
}

func TestAdmitSaysNothingOfAProviderInTheMessageOfAReplacedFrame(t *testing.T) {
	subjects := pods("a")
	frame := numeric(hubtest.Source(hubtest.Beta), "cpu", subjects, 0)
	frame.Meta.Source.PluginID = "text the provider chose, which must not come out"

	got := hub.Admit(numericAsk(subjects...), respond(frame))

	require.Len(t, got.Refused, 1)
	require.NotContains(t, got.Frames[0].Meta.Message, "text the provider chose")
	require.LessOrEqual(t, len(got.Frames[0].Meta.Message), signals.MaxMessageBytes)
}

func TestAdmitRefusesAResponseWhoseSeriesHoldMorePointsThanTheCap(t *testing.T) {
	subjects := pods("a", "b")
	ask := rangeAsk(subjects...)
	frames := make([]signals.Frame, len(subjects))
	for i := range subjects {
		frames[i] = seriesOf(t, subjects[i], signals.MaxPoints/2+1)
	}

	got := hub.Admit(ask, respond(frames...))

	require.Len(t, got.Refused, 2)
	for i := range frames {
		requireNoData(t, got.Frames[i], signals.KindSeries)
	}
}

func TestAdmitRefusesAResponseThatHoldsMoreBytesThanTheCap(t *testing.T) {
	subjects := pods("a")
	ask := rowsAsk(subjects...)
	line := make([]byte, signals.MaxLogBodyBytes)
	var frames []signals.Frame
	for range signals.MaxResponseBytes/signals.MaxLogBodyBytes + 2 {
		frames = append(frames, logsOf(t, subjects[0], hostNow().UnixMicro(), line))
	}

	got := hub.Admit(ask, respond(frames...))

	require.Len(t, got.Refused, len(frames))
	for i := range frames {
		requireNoData(t, got.Frames[i], signals.KindLogs)
	}
}

func TestAdmitKeepsEachSeriesOfASubjectUpToTheCapAndReplacesTheRest(t *testing.T) {
	subject := pods("a")[0]
	ask := rangeAsk(subject)
	var frames []signals.Frame
	for range signals.MaxSeriesPerSubject + 2 {
		frames = append(frames, seriesOf(t, subject, 1))
	}

	got := hub.Admit(ask, respond(frames...))

	require.Len(t, got.Refused, 2)
	require.Equal(t, signals.MaxSeriesPerSubject, got.Refused[0].Index)
	require.Equal(t, frames[:signals.MaxSeriesPerSubject], got.Frames[:signals.MaxSeriesPerSubject])
}

func TestAdmitKeepsATimeThatIsTenSecondsAheadOfTheHostAsItIs(t *testing.T) {
	subjects := pods("a")
	ahead := micro(10 * time.Second)
	frame := numeric(hubtest.Source(hubtest.Alpha), "cpu", subjects, ahead)

	got := hub.Admit(numericAsk(subjects...), respond(frame))

	require.Empty(t, got.Refused)
	require.Equal(t, []int64{ahead}, got.Frames[0].Fields[3].Times)
	require.False(t, got.Frames[0].Meta.Truncated.Truncated)
}

func TestAdmitClampsATimeThatIsFiveMinutesAheadAndSaysSo(t *testing.T) {
	subjects := pods("a", "b")
	frame := numeric(hubtest.Source(hubtest.Alpha), "cpu", subjects, micro(5*time.Minute))
	before := slices.Clone(frame.Fields[3].Times)

	got := hub.Admit(numericAsk(subjects...), respond(frame))

	require.Empty(t, got.Refused)
	admitted := got.Frames[0]
	require.Equal(t, []int64{hostNow().UnixMicro(), hostNow().UnixMicro()}, admitted.Fields[3].Times)
	require.Equal(t, signals.Cut(signals.CauseClockSkew), admitted.Meta.Truncated)
	require.NoError(t, admitted.Validate(nil))
	require.Equal(t, before, frame.Fields[3].Times, "the provider's frame is not changed")
}

func TestAdmitClampsTheObservedTimeOfASeriesAndTheTimesOfEvents(t *testing.T) {
	subject := pods("a")[0]
	series := seriesOfObserved(t, subject, micro(5*time.Minute))
	got := hub.Admit(rangeAsk(subject), respond(series))
	require.Empty(t, got.Refused)
	require.Equal(t, hostNow().UnixMicro(), *got.Frames[0].Meta.ObservedAt)
	require.Equal(t, signals.Cut(signals.CauseClockSkew), got.Frames[0].Meta.Truncated)

	events := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: nil, Rows: 2})
	n, err := events.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	for i, at := range []int64{micro(6 * time.Minute), micro(-time.Minute)} {
		events.Event(signals.Event{
			Time: at, Last: 0, Severity: severity.Warning, Reason: "r", Message: "m", Subject: n, Count: 1, ID: "e" + strconv.Itoa(i),
		})
	}
	frame, err := events.Frame()
	require.NoError(t, err)

	ask := rowsAsk(subject)
	ask.Descriptors = map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindEvents}}
	got = hub.Admit(ask, respond(frame))
	require.Empty(t, got.Refused)
	require.Equal(t, hostNow().UnixMicro(), got.Frames[0].Fields[0].Times[0])
	require.Equal(t, micro(-time.Minute), got.Frames[0].Fields[0].Times[1])
	require.Equal(t, signals.Cut(signals.CauseClockSkew), got.Frames[0].Meta.Truncated)
}

func TestAdmitDoesNotCheckTheLinesOfALogsFrameForTheClock(t *testing.T) {
	subject := pods("a")[0]
	frame := logsOf(t, subject, micro(time.Hour), []byte("a line from the future"))

	got := hub.Admit(rowsAsk(subject), respond(frame))

	require.Empty(t, got.Refused)
	require.Equal(t, frame, got.Frames[0])
	require.False(t, got.Frames[0].Meta.Truncated.Truncated)
}

func rangeAsk(subjects ...signals.QuerySubject) *hub.Ask {
	ask := numericAsk(subjects...)
	ask.Request.Window = signals.ReadWindow{Current: nil, Range: &signals.Window{From: micro(-time.Hour), To: hostNow().UnixMicro(), Step: 0}, Rows: nil}
	ask.Descriptors = map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindSeries}}
	return ask
}

func rowsAsk(subjects ...signals.QuerySubject) *hub.Ask {
	ask := numericAsk(subjects...)
	ask.Request.Window = signals.ReadWindow{Current: nil, Range: nil, Rows: &signals.RowsRead{Since: 0, Until: 0, Limit: 100, Cursor: "", Order: signals.OrderNewestFirst}}
	ask.Descriptors = map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindLogs}}
	return ask
}

func seriesOf(t *testing.T, subject signals.QuerySubject, points int) signals.Frame {
	t.Helper()
	return seriesOfObservedPoints(t, subject, points, 0)
}

func seriesOfObserved(t *testing.T, subject signals.QuerySubject, observedAt int64) signals.Frame {
	t.Helper()
	return seriesOfObservedPoints(t, subject, 1, observedAt)
}

func seriesOfObservedPoints(t *testing.T, subject signals.QuerySubject, points int, observedAt int64) signals.Frame {
	t.Helper()
	builder := signals.NewSeries(signals.SeriesSpec{
		Source: hubtest.Source(hubtest.Alpha), Stream: nil, Rows: points, Signal: "cpu", Display: "", Unit: "", Labels: nil, IdentityScope: "", ObservedAt: observedAt,
	})
	_, err := builder.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	for i := range points {
		builder.Point(micro(-time.Hour)+int64(i)*int64(time.Millisecond/time.Microsecond), float64(i))
	}
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

func logsOf(t *testing.T, subject signals.QuerySubject, at int64, body []byte) signals.Frame {
	t.Helper()
	builder := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: nil, Rows: 1, Bytes: len(body)})
	n, err := builder.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	source, err := builder.AddSource("log-1", n, true)
	require.NoError(t, err)
	builder.Line(signals.Line{Source: source, Time: at, Body: body, Severity: "", Origin: "", Replay: false})
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

func requireRefused(t *testing.T, got hub.Admitted, index int, kind signals.Kind) {
	t.Helper()
	require.Len(t, got.Refused, 1)
	require.Equal(t, index, got.Refused[0].Index)
	requireNoData(t, got.Frames[index], kind)
	require.Equal(t, got.Refused[0].Message, got.Frames[index].Meta.Message)
}

func requireNoData(t *testing.T, frame signals.Frame, kind signals.Kind) {
	t.Helper()
	require.Equal(t, kind, frame.Meta.Kind)
	require.Equal(t, signals.StatusFailed, frame.Meta.Status)
	require.Zero(t, frame.Rows)
	require.Empty(t, frame.Fields)
	require.NoError(t, frame.Validate(nil))
}
