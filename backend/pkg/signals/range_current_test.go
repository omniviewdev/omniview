package signals_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func asOf(at time.Time, ids ...string) hub.QueryRequest {
	q := current("a", ids...)
	q.Window.Current = &signals.CurrentRead{At: at.UnixMicro(), MaxSampleAge: 2 * time.Minute}
	return q
}

func ending(end time.Time, width, step time.Duration) hub.QueryRequest {
	w := signals.Window{From: end.Add(-width).UnixMicro(), To: end.UnixMicro(), Step: step.Microseconds()}
	return hub.QueryRequest{Subjects: pods("a"), Signals: []string{"cpu"}, Window: signals.ReadWindow{Range: &w}}
}

func recent(t *testing.T) (*hub.Hub, *hubtest.Fake, time.Time) {
	t.Helper()
	h, f := setup(t, "cpu", "memory")
	catalog := catalogOf(hubtest.Alpha, "cpu", "memory")
	catalog.Descriptors[0].RangeToCurrent = true
	f.SetCatalog(catalog)
	f.OnQuery(samples)
	return h, f, time.Now().Add(-2 * time.Second)
}

// The observation is one second before the terminal evaluation. A direct current read returns 9,
// distinguishable both from a promoted value and from a missing value.
func samples(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
	var reply signals.QueryResponse
	for _, id := range q.Signals {
		if q.Window.Current != nil {
			frame := hubtest.NumericFrame(hubtest.Source(hubtest.Alpha), id, q.Subjects, []float64{9}, q.Window.Current.At)
			reply.Frames = append(reply.Frames, frame)
			continue
		}
		w := wire(q)
		frame := terminalSeries(q.Subjects[0], id, w, w.To, "number")
		reply.Frames = append(reply.Frames, frame)
	}
	return reply, nil
}

func terminalSeries(subject signals.QuerySubject, id string, w signals.Window, last int64, kind string) signals.Frame {
	observed := last - time.Second.Microseconds()
	if kind == "empty" {
		observed = 0
	}
	b := signals.NewSeries(signals.SeriesSpec{
		Source: hubtest.Source(hubtest.Alpha), Signal: id, IdentityScope: signals.ScopeName, ObservedAt: observed,
	})
	if _, err := b.AddSubject(subject.PluginID, subject.Subject); err != nil {
		panic(err)
	}
	b.Window(w.From, w.To)
	if kind != "empty" {
		b.Point(w.From, 1)
		switch kind {
		case "gap":
			b.Gap(last)
		case "number":
			b.Point(last, 2)
		}
	}
	frame, err := b.Frame()
	if err != nil {
		panic(err)
	}
	return frame
}

func TestRangeCurrentPreservesObservationAndOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, end := recent(t)
		q := ending(end, 10*time.Second, time.Second)
		seed := mustQuery(t, h, q).Frames[0]
		got := mustQuery(t, h, asOf(time.Now(), "cpu")).Frames[0]
		require.Equal(t, signals.KindNumeric, got.Meta.Kind)
		require.Equal(t, seed.Meta.IdentityScope, got.Meta.IdentityScope)
		require.Equal(t, seed.Meta.Source, got.Meta.Source)
		require.Equal(t, []float64{2}, got.Fields[1].Numbers)
		require.Equal(t, []int64{end.Add(-time.Second).UnixMicro()}, got.Fields[3].Times)
		got.Fields[1].Numbers[0] = 99
		got.Meta.Subjects[0].Subject.Reference.Address.ID = "changed"
		require.Equal(t, seed, mustQuery(t, h, q).Frames[0])
		require.Len(t, f.Queries(), 1)
	})
}

func TestRangeCurrentRequiresFreshTerminalSample(t *testing.T) {
	for _, kind := range []string{"opted out", "no age", "no observation", "stale", "stale at requested instant", "future observation", "after evaluation", "future evaluation", "before evaluation", "gap", "truncated", "ambiguous"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f, end := recent(t)
				read := asOf(time.Now(), "cpu")
				switch kind {
				case "opted out":
					f.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
				case "no age":
					read.Window.Current.MaxSampleAge = 0
				case "stale at requested instant":
					read.Window.Current.At += 3 * time.Minute.Microseconds()
				case "future evaluation":
					end = end.Add(5 * time.Second)
				case "before evaluation":
					read.Window.Current.At = end.Add(-time.Second).UnixMicro()
				}
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					reply, err := samples(ctx, q)
					if q.Window.Current == nil {
						alterSample(q, &reply, kind)
					}
					return reply, err
				})
				mustQuery(t, h, ending(end, 10*time.Second, time.Second))
				got := mustQuery(t, h, read).Frames[0]
				require.Len(t, f.Queries(), 2)
				if kind == "stale at requested instant" {
					// The direct provider also claims a future time; admission clamps it, then ages
					// the result against At, not against the fake host clock.
					require.True(t, got.Fields[1].IsNull(0))
					require.Equal(t, signals.StatusMissing.Code(), int(got.Fields[2].Codes[0]))
				} else {
					require.Equal(t, []float64{9}, got.Fields[1].Numbers)
				}
			})
		})
	}
}

func alterSample(q signals.QueryRequest, reply *signals.QueryResponse, kind string) {
	f := &reply.Frames[0]
	switch kind {
	case "no observation":
		f.Meta.ObservedAt = nil
	case "stale":
		f.Meta.ObservedAt = new(time.Now().Add(-3 * time.Minute).UnixMicro())
	case "future observation":
		f.Meta.ObservedAt = new(time.Now().Add(time.Minute).UnixMicro())
	case "after evaluation":
		f.Meta.ObservedAt = new(q.Window.Range.To + 1)
	case "gap":
		*f = terminalSeries(q.Subjects[0], "cpu", wire(q), q.Window.Range.To, kind)
	case "truncated":
		f.Meta.Truncated = signals.Cut(signals.CauseRows)
	case "ambiguous":
		reply.Frames = append(reply.Frames, *f)
	}
}

func TestRangeCurrentFences(t *testing.T) {
	for _, kind := range []string{"expiry", "incarnation", "retire", "other owner"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f, end := recent(t)
				mustQuery(t, h, ending(end, 10*time.Second, time.Second))
				read := asOf(time.Now(), "cpu")
				switch kind {
				case "expiry":
					advance(hub.CacheTTL)
				case "incarnation":
					read.Subjects[0].Subject.Reference.Incarnation = new("replacement")
				case "retire":
					h.Retire(hubtest.Alpha, connection)
				case "other owner":
					read.Subjects[0].Subject.Route.Connection = "other"
				}
				got := mustQuery(t, h, read)
				require.Equal(t, []float64{9}, got.Frames[0].Fields[1].Numbers)
				require.Len(t, f.Queries(), 2)
			})
		})
	}
}

func TestRangeCurrentExactWins(t *testing.T) {
	for _, kind := range []string{"value", "frame absence", "row absence"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f, end := recent(t)
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					if q.Window.Current == nil || kind == "value" {
						return samples(ctx, q)
					}
					if kind == "frame absence" {
						return respond(signals.NoData(signals.KindNumeric, signals.StatusMissing, "private")), nil
					}
					b := signals.NewNumeric(signals.NumericSpec{Signal: "cpu", Source: hubtest.Source(hubtest.Alpha)})
					n, err := b.AddSubject(q.Subjects[0].PluginID, q.Subjects[0].Subject)
					if err != nil {
						panic(err)
					}
					b.NoValue(n, signals.StatusMissing, 0)
					frame, err := b.Frame()
					return respond(frame), err
				})
				now := asOf(time.Now(), "cpu")
				first := mustQuery(t, h, now)
				mustQuery(t, h, ending(end, 10*time.Second, time.Second))
				require.Equal(t, first, mustQuery(t, h, now))
				require.NotContains(t, first.Frames[0].Meta.Message, "private")
				require.Len(t, f.Queries(), 2)
			})
		})
	}
}

func TestRangeCurrentLatestEvaluationWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, end := recent(t)
		mustQuery(t, h, ending(end, 10*time.Second, time.Second))
		mustQuery(t, h, ending(end.Add(-30*time.Second), 10*time.Second, time.Second))
		got := mustQuery(t, h, asOf(time.Now(), "cpu")).Frames[0]
		require.Equal(t, []int64{end.Add(-time.Second).UnixMicro()}, got.Fields[3].Times)
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeCurrentOptInPerSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, end := recent(t)
		rangeQuery := ending(end, 10*time.Second, time.Second)
		rangeQuery.Signals = []string{"cpu", "memory"}
		mustQuery(t, h, rangeQuery)
		got := mustQuery(t, h, asOf(time.Now(), "cpu", "memory"))
		require.Len(t, got.Frames, 2)
		require.Equal(t, []float64{2}, got.Frames[0].Fields[1].Numbers)
		require.Equal(t, []float64{9}, got.Frames[1].Fields[1].Numbers)
		require.Len(t, f.Queries(), 2)
		require.Equal(t, []string{"memory"}, f.Queries()[1].Signals)
	})
}

func TestRangeCurrentLaterAbsence(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		offset     time.Duration
		first      bool
		promoted   bool
	}{
		{"later gap", "gap", time.Second, false, false},
		{"later omission", "omitted", time.Second, false, false},
		{"later empty", "empty", time.Second, false, false},
		{"same evaluation newer gap", "gap", 0, false, false},
		{"same evaluation newer value", "gap", 0, true, true},
		{"earlier gap", "gap", -time.Second, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f, end := recent(t)
				number := ending(end, 10*time.Second, time.Second)
				other := ending(end.Add(tc.offset), 20*time.Second, time.Second)
				checkAbsence(t, h, f, number, other, tc.kind, tc.first, tc.promoted)
			})
		})
	}
}

func checkAbsence(t *testing.T, h *hub.Hub, f *hubtest.Fake, number, other hub.QueryRequest, kind string, first, promoted bool) {
	t.Helper()
	f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
		if q.Window.Range != nil && wire(q) == *other.Window.Range {
			return respond(terminalSeries(q.Subjects[0], "cpu", wire(q), q.Window.Range.To, kind)), nil
		}
		return samples(ctx, q)
	})
	if first {
		mustQuery(t, h, other)
		mustQuery(t, h, number)
	} else {
		mustQuery(t, h, number)
		mustQuery(t, h, other)
	}
	got := mustQuery(t, h, asOf(time.Now(), "cpu"))
	if promoted {
		require.Equal(t, []float64{2}, got.Frames[0].Fields[1].Numbers)
		require.Len(t, f.Queries(), 2)
	} else {
		require.Equal(t, []float64{9}, got.Frames[0].Fields[1].Numbers)
		require.Len(t, f.Queries(), 3)
	}
}

func TestRangeCurrentFutureEndKeepsLastSample(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, end := recent(t)
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Window.Range != nil {
				return respond(terminalSeries(q.Subjects[0], "cpu", wire(q), end.UnixMicro(), "number")), nil
			}
			return samples(ctx, q)
		})
		// The sample is the last grid point reached at receipt. A later lookup must not
		// infer absence from points that were still in the future when the answer landed.
		mustQuery(t, h, ending(end.Add(time.Hour), time.Hour+5*time.Second, 5*time.Second))
		advance(6 * time.Second)
		got := mustQuery(t, h, asOf(time.Now(), "cpu"))
		require.Equal(t, []int64{end.Add(-time.Second).UnixMicro()}, got.Frames[0].Fields[3].Times)
		require.Len(t, f.Queries(), 1)
	})
}

func TestRangeCurrentOmissionBeforeReceiptBlocksPromotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, _ := recent(t)
		base := time.Now()
		last := base.Add(-5 * time.Minute)
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Window.Range != nil {
				return respond(terminalSeries(q.Subjects[0], "cpu", wire(q), last.UnixMicro(), "number")), nil
			}
			return samples(ctx, q)
		})
		mustQuery(t, h, ending(base.Add(10*time.Minute), 20*time.Minute, time.Minute))
		read := asOf(last, "cpu")
		read.Window.Current.MaxSampleAge = 10 * time.Minute
		require.Equal(t, []float64{2}, mustQuery(t, h, read).Frames[0].Fields[1].Numbers)
		read.Window.Current.At = base.UnixMicro()
		got := mustQuery(t, h, read)
		require.Equal(t, []float64{9}, got.Frames[0].Fields[1].Numbers)
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeCurrentEmptyFutureFence(t *testing.T) {
	for _, tc := range []struct {
		name         string
		from, step   time.Duration
		first, reuse bool
	}{
		{"reached later grid point", -5 * time.Second, time.Second, false, false},
		{"older fetch reached later grid point", -5 * time.Second, time.Second, true, false},
		{"coarse grid last evaluated earlier", -30 * time.Second, time.Minute, false, true},
		{"same point reached later", -time.Minute, time.Minute, false, false},
		{"same point reached earlier", -time.Minute, time.Minute, true, true},
		{"not yet begun", time.Minute, time.Second, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f, end := recent(t)
				number := ending(end, 10*time.Second, time.Second)
				other := ending(end.Add(time.Hour), time.Hour-tc.from, tc.step)
				checkAbsence(t, h, f, number, other, "empty", tc.first, tc.reuse)
			})
		})
	}
}

func TestRangeCurrentLookupCannotAdvanceFence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, _ := recent(t)
		base := time.Now()
		f.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(terminalSeries(q.Subjects[0], "cpu", wire(q), 0, "empty")), nil
		})
		mustQuery(t, h, ending(base.Add(time.Minute), 80*time.Second, 10*time.Second))
		advance(5 * time.Second)
		f.OnQuery(samples)
		mustQuery(t, h, ending(base.Add(5*time.Second), 10*time.Second, time.Second))
		for _, offset := range []time.Duration{6 * time.Second, 11 * time.Second} {
			advance(time.Until(base.Add(offset)))
			got := mustQuery(t, h, asOf(time.Now(), "cpu"))
			require.Equal(t, []float64{2}, got.Frames[0].Fields[1].Numbers)
		}
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeCurrentRechecksPermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := new(countPolicy)
		policy.left.Store(3)
		f := hubtest.NewFake()
		catalog := catalogOf(hubtest.Alpha, "cpu")
		catalog.Descriptors[0].RangeToCurrent = true
		f.SetCatalog(catalog)
		f.OnQuery(samples)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: f}, Policy: policy})
		mustQuery(t, h, ending(time.Now(), 10*time.Second, time.Second))
		got, err := h.Query(t.Context(), invocation.ForAgent("session").Principal(), asOf(time.Now(), "cpu"))
		require.ErrorIs(t, err, access.ErrNotPermitted)
		require.Empty(t, got)
		require.Len(t, f.Queries(), 1)
	})
}
