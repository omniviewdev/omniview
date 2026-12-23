package signals

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// What a read is charged for a summary counts every number it holds.
func TestASummaryIsChargedForNineNumbers(t *testing.T) {
	var summary Summary
	var frame signals.Frame
	require.Equal(t, frame.Size()+9*8, summary.Size())
}

// First is the first value there is, past the gaps the series begins with, as Last is the last one before those it ends with.
func TestASummaryHoldsItsFirstAndLastValues(t *testing.T) {
	builder := signals.NewSeries(signals.SeriesSpec{Source: signals.Source{PluginID: "metrics", Native: true}, Signal: "cpu", ObservedAt: 50})
	var subject signals.QuerySubject
	subject.PluginID, subject.Subject.Route.Connection = "metrics", "cluster"
	_, err := builder.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	builder.Window(10, 50)
	builder.Gap(10)
	builder.Gap(20)
	builder.Point(30, 4)
	builder.Point(40, 6)
	builder.Gap(50)
	frame, err := builder.Frame()
	require.NoError(t, err)

	got := summaryOf(&frame)

	require.Equal(t, []any{4.0, int64(30), 6.0, int64(40)}, []any{got.First, got.FirstAt, got.Last, got.LastAt})
}
