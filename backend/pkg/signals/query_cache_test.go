package signals

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The same value can arrive through an exact read, a fresh description that kept the epoch,
// or promotion from a range. Only the first can carry its original admission into delivery.
func TestCacheAdmissionBelongsToOneSnapshotAndAsk(t *testing.T) {
	now := time.Unix(100, 0)
	at := now.UnixMicro()
	key := access.Key{Plugin: "metrics", Connection: "cluster"}
	source := signals.Source{PluginID: key.Plugin, Native: true}
	desc := signals.Descriptor{ID: "cpu", Kind: signals.KindSeries, Source: source, Unit: unit.None, RangeToCurrent: true}
	var subject signals.QuerySubject
	subject.PluginID, subject.Subject.Route.Connection = key.Plugin, key.Connection
	id, err := identify(subject)
	require.NoError(t, err)
	var cache pairCache
	var p demand
	p.desc, p.revision, p.subject = &desc, 1, subject
	p.key = pairKey{partition{key, key, source, "epoch", readWindow{}, ""}, id, desc.ID, [32]byte{}}
	p.key.window.kind = signals.KindNumeric
	p.key.window.current = signals.CurrentRead{At: at, MaxSampleAge: time.Minute}
	store := func(ask *demand, frame signals.Frame) {
		j := job{pairs: []*demand{ask}, key: key}
		request := j.ask()
		request.Now = now
		answer := Admit(&request, signals.QueryResponse{Frames: []signals.Frame{frame}})
		require.Empty(t, answer.Refused)
		cache.store(ask, j.split(answer, "", "")[ask.key.resultKey()], now, false)
	}
	lookup := func(ask *demand) (*pairResult, bool) {
		read := cacheRead{pairCache: &cache}
		defer read.finish()
		return read.lookup(ask, now)
	}
	numeric := signals.NewNumeric(signals.NumericSpec{Source: source, Signal: desc.ID})
	n, err := numeric.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	numeric.Value(n, 9, at)
	frame, err := numeric.Frame()
	require.NoError(t, err)
	store(&p, frame)
	exact, check := lookup(&p)
	require.False(t, check)
	require.InDelta(t, 9.0, exact.sample.value, 0)
	refreshed := p
	refreshed.revision++
	hit, check := lookup(&refreshed)
	require.Same(t, exact, hit)
	require.True(t, check, "a repeated epoch does not prove an identical descriptor")
	other := p
	other.key.window.current.MaxSampleAge /= 2
	hit, _ = lookup(&other)
	require.Nil(t, hit, "a different age limit is not the same ask")

	series := p
	step := time.Second.Microseconds()
	series.key.window = readWindow{kind: signals.KindSeries, span: signals.Window{From: at - step, To: at, Step: step}}
	builder := signals.NewSeries(signals.SeriesSpec{Source: source, Signal: desc.ID, ObservedAt: at})
	_, err = builder.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	builder.Window(at-step, at)
	builder.Point(at, 4)
	frame, err = builder.Frame()
	require.NoError(t, err)
	store(&series, frame)
	promoted, check := lookup(&other)
	require.True(t, check, "the range's admission is not a current read's admission")
	require.Equal(t, []float64{4}, promoted.frames[0].Fields[valueField].Numbers)
}
