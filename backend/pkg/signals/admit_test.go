package signals_test

import (
	"bytes"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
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
		Descriptors: map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindNumeric, Unit: unit.None}},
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

func TestAdmitMatchesTheIncarnationOfTheRequestedPod(t *testing.T) {
	for _, test := range []struct {
		name         string
		asked, given *string
	}{
		{"recreated", new("uid-a"), new("uid-b")},
		{"omitted", new("uid-a"), nil},
		{"added", nil, new("uid-b")},
	} {
		t.Run(test.name, func(t *testing.T) {
			asked, given := pods("a")[0], pods("a")[0]
			asked.Subject.Reference.Incarnation = test.asked
			given.Subject.Reference.Incarnation = test.given
			frame := logsOf(t, given, micro(0), []byte("private line"))

			got := hub.Admit(rowsAsk(asked), respond(frame))

			requireRefused(t, got, 0, signals.KindLogs)
		})
	}
}

func TestAdmitMatchesTheValueUnitToTheDescriptor(t *testing.T) {
	subjects := pods("a")
	for _, ask := range []*hub.Ask{numericAsk(subjects...), rangeAsk(subjects...)} {
		desc := ask.Descriptors["cpu"]
		desc.Unit = unit.Cores
		ask.Descriptors[desc.ID] = desc
		frame := numeric(ask.Source, desc.ID, subjects, micro(0))
		if desc.Kind == signals.KindSeries {
			frame = seriesOf(t, subjects[0], 1)
		}
		frame.Fields[1].Unit = unit.Bytes
		require.NoError(t, frame.Validate(nil))
		requireRefused(t, hub.Admit(ask, respond(frame)), 0, desc.Kind)

		frame.Fields[1].Unit = desc.Unit
		require.Empty(t, hub.Admit(ask, respond(frame)).Refused)
	}
}

func TestAdmitRejectsConflictingNumericPairsBySubjectNotTableNumber(t *testing.T) {
	subjects := pods("a", "b", "c")
	ask := numericAsk(subjects...)
	first := numeric(ask.Source, "cpu", subjects[:2], micro(0))
	conflict := hubtest.NumericFrame(ask.Source, "cpu", pods("c", "a"), []float64{2, 99}, micro(0))
	last := numeric(ask.Source, "cpu", subjects[2:], micro(0))

	got := hub.Admit(ask, respond(first, conflict, last))

	requireRefused(t, got, 1, signals.KindNumeric)
	require.Equal(t, first, got.Frames[0])
	require.Equal(t, last, got.Frames[2], "a refused frame cannot claim a pair")
}

func TestAdmitRejectsTwoTableNumbersForOneNumericPair(t *testing.T) {
	subjects := pods("a", "b")
	ask := numericAsk(subjects...)
	frame := numeric(ask.Source, "cpu", subjects, micro(0))
	frame.Meta.Subjects[1] = frame.Meta.Subjects[0]
	frame.Meta.Subjects[1].N = 1
	require.NoError(t, frame.Validate(nil))

	requireRefused(t, hub.Admit(ask, respond(frame)), 0, signals.KindNumeric)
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

	require.Equal(t, signals.StatusUnsupported, got.Frames[0].Meta.Status)
	require.NotEmpty(t, got.Frames[0].Meta.Message)
	require.NotEqual(t, none.Meta.Message, got.Frames[0].Meta.Message)
	require.Len(t, got.Refused, 1)
	require.Equal(t, 1, got.Refused[0].Index)
}

func TestAdmitUsesOnlyHostSentencesForProviderStatuses(t *testing.T) {
	ask := numericAsk(pods("a")...)
	for _, status := range signals.Statuses() {
		if status == signals.StatusOK {
			continue
		}
		first := signals.NoData(signals.KindNumeric, status, "provider secret\nforged diagnostic")
		second := signals.NoData(signals.KindNumeric, status, "another diagnostic")
		got := hub.Admit(ask, respond(first, second))

		require.Empty(t, got.Refused)
		require.Equal(t, status, got.Frames[0].Meta.Status)
		require.NotEmpty(t, got.Frames[0].Meta.Message)
		require.Equal(t, got.Frames[0].Meta.Message, got.Frames[1].Meta.Message)
		require.NotContains(t, got.Frames[0].Meta.Message, "diagnostic")
		require.NoError(t, got.Frames[0].Validate(nil))
		if status == signals.StatusFailed {
			require.Equal(t, hub.NewError(hub.ClassFailed).GRPCStatus().Message(), got.Frames[0].Meta.Message)
		}
	}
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

func TestAdmitDoesNotCreditNegativeRowsAgainstThePointCap(t *testing.T) {
	subjects := pods("a", "b")
	bad := seriesOf(t, subjects[0], 1)
	bad.Rows = -1
	got := hub.Admit(rangeAsk(subjects...), respond(bad, seriesOf(t, subjects[0], signals.MaxPoints), seriesOf(t, subjects[1], 1)))

	require.NotEmpty(t, got.Refused)
	for i := range got.Frames {
		requireNoData(t, got.Frames[i], signals.KindSeries)
	}
}

func TestAdmitBoundsTheRefusalOfTooManyEmptyFrames(t *testing.T) {
	frames := make([]signals.Frame, signals.MaxSubjects*signals.MaxSignals*signals.MaxSeriesPerSubject+1)
	got := hub.Admit(numericAsk(pods("a")...), respond(frames...))

	if len(got.Frames) != 1 || len(got.Refused) != 1 {
		t.Fatalf("expected one response refusal, got %d frames and %d refusals", len(got.Frames), len(got.Refused))
	}
	requireNoData(t, got.Frames[0], signals.KindNumeric)
	require.Equal(t, got.Refused[0].Message, got.Frames[0].Meta.Message)
}

func TestAdmitAccountsForTheBytesOfReplacementFrames(t *testing.T) {
	subject := pods("a")[0]
	// Printable bytes: the SDK repairs a control character in a log body, which would change the body's size.
	line := bytes.Repeat([]byte("a"), signals.MaxLogBodyBytes)
	full := logsOf(t, subject, micro(0), line)
	overhead := full.Size() - len(line)
	last := logsOf(t, subject, micro(0), line[:len(line)-4*overhead])
	response := respond(full, full, full, last, signals.Frame{})
	require.Equal(t, signals.MaxResponseBytes, 3*full.Size()+last.Size())

	got := hub.Admit(rowsAsk(subject), response)

	require.NotEmpty(t, got.Refused)
	require.NoError(t, respond(got.Frames...).Validate())
}

func TestAdmitSharesTheRequestedRowBudgetAcrossFrames(t *testing.T) {
	subject := pods("a")[0]
	ask := rowsAsk(subject)
	ask.Request.Window.Rows.Limit = 1
	a := logsOf(t, subject, micro(0), []byte("a"))
	b := logsOf(t, subject, micro(-time.Second), []byte("b"))

	got := hub.Admit(ask, respond(a, b))

	require.NotEmpty(t, got.Refused)
	for i := range got.Frames {
		requireNoData(t, got.Frames[i], signals.KindLogs)
	}
	require.Empty(t, hub.Admit(ask, respond(a)).Refused)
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

func TestAdmitChecksSeriesAgainstTheRequestedRangeAndGrid(t *testing.T) {
	subject := pods("a")[0]
	ask := rangeAsk(subject)
	window := ask.Request.Window.Range
	window.Step = time.Second.Microseconds()
	for _, test := range []struct {
		name  string
		times []int64
	}{
		{"before", []int64{window.From - window.Step}},
		{"after", []int64{window.To + window.Step}},
		{"off grid after end", []int64{window.To + 1}},
		{"interior off grid", []int64{window.From, window.From + 1, window.To}},
	} {
		t.Run(test.name, func(t *testing.T) {
			frame := seriesOf(t, subject, len(test.times))
			frame.Fields[0].Times = test.times
			require.NoError(t, frame.Validate(nil))
			requireRefused(t, hub.Admit(ask, respond(frame)), 0, signals.KindSeries)
		})
	}

	spec := signals.SeriesSpec{Source: ask.Source, Signal: "cpu"}
	grid := signals.NewGridSeries(spec, signals.Grid{From: window.From, Step: window.Step / 2})
	_, err := grid.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	grid.Point(1)
	grid.Point(2)
	grid.Point(3)
	frame, err := grid.Frame()
	require.NoError(t, err)
	requireRefused(t, hub.Admit(ask, respond(frame)), 0, signals.KindSeries)

	window.Step /= 2
	require.Empty(t, hub.Admit(ask, respond(frame)).Refused)
	window.Step = 0
	window.To = window.From
	requireRefused(t, hub.Admit(ask, respond(frame)), 0, signals.KindSeries)
}

func TestAdmitMarksStaleCurrentSamplesMissingRelativeToAt(t *testing.T) {
	subjects := pods("a", "b", "c")
	ask := numericAsk(subjects...)
	ask.Request.Window.Current.At = micro(-time.Minute)
	ask.Request.Window.Current.MaxSampleAge = time.Second
	frame := numeric(ask.Source, "cpu", subjects, micro(-time.Minute-time.Second))
	frame.Fields[3].Times[1] = micro(-time.Hour)
	frame.Fields[3].Times[2]--
	got := hub.Admit(ask, respond(frame))

	require.Empty(t, got.Refused)
	admitted := got.Frames[0]
	require.NoError(t, admitted.Validate(nil))
	require.False(t, admitted.Fields[1].IsNull(0), "a sample exactly at the age limit still answers")
	for _, i := range []int{1, 2} {
		require.Equal(t, signals.StatusMissing, signals.StatusFromCode(int(admitted.Fields[2].Codes[i])))
		require.True(t, admitted.Fields[1].IsNull(i))
		require.Zero(t, admitted.Fields[1].Numbers[i])
		require.False(t, frame.Fields[1].IsNull(i))
		require.Equal(t, signals.StatusOK, signals.StatusFromCode(int(frame.Fields[2].Codes[i])))
	}
	require.Equal(t, values(len(subjects)), frame.Fields[1].Numbers)
}

func TestAdmitPreservesOtherNullsAndClampsWithoutMutatingCurrentValues(t *testing.T) {
	subjects := pods("a", "b", "c")
	ask := numericAsk(subjects...)
	ask.Request.Window.Current.MaxSampleAge = time.Second
	builder := signals.NewNumeric(signals.NumericSpec{Source: ask.Source, Signal: "cpu"})
	for i := range subjects {
		_, err := builder.AddSubject(subjects[i].PluginID, subjects[i].Subject)
		require.NoError(t, err)
	}
	builder.NoValue(0, signals.StatusDenied, micro(-time.Hour))
	builder.Value(1, 5, micro(-time.Hour))
	builder.Value(2, 6, micro(time.Hour))
	frame, err := builder.Frame()
	require.NoError(t, err)

	got := hub.Admit(ask, respond(frame))

	require.Empty(t, got.Refused)
	admitted := got.Frames[0]
	require.NoError(t, admitted.Validate(nil))
	require.Equal(t, signals.StatusDenied, signals.StatusFromCode(int(admitted.Fields[2].Codes[0])))
	require.True(t, admitted.Fields[1].IsNull(1))
	require.False(t, admitted.Fields[1].IsNull(2))
	require.Equal(t, micro(0), admitted.Fields[3].Times[2])
	require.False(t, frame.Fields[1].IsNull(1))
	require.Equal(t, micro(time.Hour), frame.Fields[3].Times[2])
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

// A host whose clock is slow sees the newest events of a right frame as too far ahead. Clamping those alone would put them before the ones that are ahead by less, and the newest-first order of the frame would be broken.
func TestAnEventsReadWithASlowHostClockIsAdmitted(t *testing.T) {
	subject := pods("a")[0]
	events := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: nil, Rows: 3})
	n, err := events.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	for i, at := range []int64{micro(6 * time.Minute), micro(signals.MaxClockSkew), micro(-time.Minute)} {
		events.Event(signals.Event{
			Time: at, Last: 0, Severity: severity.Warning, Reason: "r", Message: "m", Subject: n, Count: 1, ID: "e" + strconv.Itoa(i),
		})
	}
	frame, err := events.Frame()
	require.NoError(t, err)
	before := slices.Clone(frame.Fields[0].Times)
	ask := rowsAsk(subject)
	ask.Descriptors = map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindEvents}}

	got := hub.Admit(ask, respond(frame))

	require.Empty(t, got.Refused)
	now := hostNow().UnixMicro()
	require.Equal(t, []int64{now, now, micro(-time.Minute)}, got.Frames[0].Fields[0].Times)
	require.Equal(t, signals.Cut(signals.CauseClockSkew), got.Frames[0].Meta.Truncated)
	require.NoError(t, got.Frames[0].Validate(nil))
	require.Equal(t, before, frame.Fields[0].Times, "the provider's frame is not changed")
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
	ask.Descriptors = map[string]signals.Descriptor{"cpu": {ID: "cpu", Kind: signals.KindSeries, Unit: unit.None}}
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
