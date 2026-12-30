package signals_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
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

const tick = int64(10)

func history(first, last int64, ids ...string) hub.QueryRequest {
	if len(ids) == 0 {
		ids = []string{"cpu"}
	}
	w := signals.Window{From: first * tick, To: last * tick, Step: tick}
	return hub.QueryRequest{Subjects: pods("a"), Signals: ids, Window: signals.ReadWindow{Range: &w}}
}

func rangeCatalog(ids ...string) signals.Catalog {
	catalog := catalogOf(hubtest.Alpha, ids...)
	for i := range catalog.Descriptors {
		catalog.Descriptors[i].RangeReuse = true
	}
	return catalog
}

func ranges(t *testing.T, ids ...string) (*hub.Hub, *hubtest.Fake) {
	t.Helper()
	h, f := setup(t, ids...)
	f.SetCatalog(rangeCatalog(ids...))
	f.OnQuery(squares)
	return h, f
}

// Evaluation depends only on time. Slot four is a real null, distinct both from zero and an omission.
func squares(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
	var reply signals.QueryResponse
	w := *q.Window.Range
	if w.Step == 0 {
		w.Step = tick
	}
	for _, subject := range q.Subjects {
		for _, id := range q.Signals {
			b := signals.NewGridSeries(signals.SeriesSpec{Source: hubtest.Source(hubtest.Alpha), Signal: id}, signals.Grid{From: w.From, Step: w.Step})
			if _, err := b.AddSubject(subject.PluginID, subject.Subject); err != nil {
				panic(err)
			}
			for at := w.From; at <= w.To; at += w.Step {
				if at == 4*tick {
					b.Gap()
				} else {
					x := float64(at) / float64(tick)
					b.Point(x * x)
				}
			}
			frame, err := b.Frame()
			if err != nil {
				panic(err)
			}
			reply.Frames = append(reply.Frames, frame)
		}
	}
	return reply, nil
}

func wire(q signals.QueryRequest) signals.Window { return *q.Window.Range }

func assertDomain(t *testing.T, frame signals.Frame, first, last int64) {
	t.Helper()
	require.NoError(t, frame.Validate(nil))
	require.Equal(t, int(last-first+1), frame.Rows)
	for i := range frame.Rows {
		x := first + int64(i)
		require.Equal(t, x*tick, frame.Fields[0].TimeAt(i))
		require.Equal(t, x == 4, frame.Fields[1].IsNull(i))
		if x != 4 {
			require.InDelta(t, float64(x*x), frame.Fields[1].Numbers[i], 0)
		}
	}
}

func TestRangeClipsAndOwnsGaps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		first := mustQuery(t, h, history(0, 10)).Frames[0]
		first.Fields[1].Numbers[2] = 999
		first.Meta.Subjects[0].Subject.Reference.Address.ID = "changed"
		second, err := h.Query(t.Context(), invocation.ForPlugin(hubtest.Alpha).Principal(), history(2, 7))
		require.NoError(t, err)
		assertDomain(t, second.Frames[0], 2, 7)
		require.Equal(t, "a", second.Frames[0].Meta.Subjects[0].Subject.Reference.Address.ID)
		second.Frames[0].Fields[1].Valid[0] = 0
		assertDomain(t, mustQuery(t, h, history(2, 7)).Frames[0], 2, 7)
		require.Len(t, f.Queries(), 1)
	})
}

func TestRangeCoverageStopsAtReceipt(t *testing.T) {
	const step = 5 * time.Second
	for _, tc := range []struct {
		name         string
		seed, second time.Duration
		hole         time.Duration
	}{
		{"overlap", 45 * time.Second, 30 * time.Second, 0},
		{"same bounds", 45 * time.Second, 45 * time.Second, 0},
		{"not yet begun", step, step, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				base := time.Now()
				end := base.Add(15 * time.Second)
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					w := wire(q)
					w.To = min(w.To, time.Now().UnixMicro())
					q.Window.Range = &w
					return squares(ctx, q)
				})
				mustQuery(t, h, ending(end, tc.seed, step))
				advance(20 * time.Second)
				got := mustQuery(t, h, ending(end, tc.second, step)).Frames[0]
				require.Len(t, f.Queries(), 2)
				hole := wire(f.Queries()[1])
				require.Equal(t, base.Add(tc.hole).UnixMicro(), hole.From)
				require.Equal(t, end.UnixMicro(), hole.To)
				require.Equal(t, int(tc.second/step)+1, got.Rows)
				require.Equal(t, end.UnixMicro(), got.Fields[0].TimeAt(got.Rows-1))
			})
		})
	}
}

func TestRangeHolesAreIndependentAndOnGrid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu", "memory")
		seed := mustQuery(t, h, history(3, 7)).Frames[0]
		q := history(0, 10, "cpu", "memory")
		q.Window.Range.To += 5
		release := f.Hold()
		defer release()
		read := start(t.Context(), h, host(), q)
		synctest.Wait()
		advance(3 * hub.DispatchInterval)
		calls := f.Queries()
		require.Len(t, calls, 1+hub.MaxSourceJobs, "the metrics reads of one source hold no more places")
		require.Equal(t, *history(0, 3).Window.Range, wire(calls[1]))
		require.Equal(t, *history(7, 10).Window.Range, wire(calls[2]))
		require.Equal(t, []string{"cpu"}, calls[1].Signals)
		require.Equal(t, []string{"cpu"}, calls[2].Signals)
		release()
		got := <-read
		require.NoError(t, got.err)
		calls = f.Queries()
		require.Len(t, calls, 4)
		require.Equal(t, []string{"memory"}, calls[3].Signals)
		require.Equal(t, *q.Window.Range, wire(calls[3]))
		require.Len(t, got.answer.Frames, 2)
		for _, frame := range got.answer.Frames {
			assertDomain(t, frame, 0, 10)
		}
		assertDomain(t, seed, 3, 7)
	})
}

func TestRangeFences(t *testing.T) {
	for _, kind := range []string{"not declared", "step", "phase", "source points", "expiry", "incarnation", "connection"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				if kind == "not declared" {
					f.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
				}
				mustQuery(t, h, history(0, 10))
				q := history(2, 8)
				switch kind {
				case "step":
					q.Window.Range.Step *= 2
				case "phase":
					q.Window.Range.From++
				case "source points":
					q.Window.Range.Step = 0
				case "expiry":
					advance(hub.CacheTTL)
				case "incarnation":
					q.Subjects[0].Subject.Reference.Incarnation = new("recreated")
				case "connection":
					q.Subjects[0].Subject.Route.Connection = "c2"
				}
				frame := mustQuery(t, h, q).Frames[0]
				require.Equal(t, q.Window.Range.From, frame.Fields[0].TimeAt(0))
				require.Len(t, f.Queries(), 2)
				require.Equal(t, *q.Window.Range, wire(f.Queries()[1]))
			})
		})
	}
}

func TestRangeWholeWireBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		for _, bounds := range [][2]int64{{0, 10}, {20, 20}} {
			first, last := bounds[0], bounds[1]
			q := history(first, last)
			q.Window.Range.To += 9
			assertDomain(t, mustQuery(t, h, q).Frames[0], first, last)
			calls := f.Queries()
			require.Equal(t, *q.Window.Range, wire(calls[len(calls)-1]))
			q.Window.Range.To -= 8
			assertDomain(t, mustQuery(t, h, q).Frames[0], first, last)
		}
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeSelectedClaimControlsReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, provider := hubtest.NewFake(), hubtest.NewFake()
		owner.SetCatalog(rangeCatalog("cpu"))
		provider.SetCatalog(catalogOf(hubtest.Beta, "cpu"))
		provider.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			reply, err := squares(ctx, q)
			reply.Frames[0].Meta.Source = hubtest.Source(hubtest.Beta)
			reply.Frames[0].Fields[1].Numbers[0] = float64(q.Window.Range.To)
			return reply, err
		})
		cfg := withSources(owner, provider)
		cfg.Preferences = choosePlugin(hubtest.Beta)
		h := configured(t, cfg)
		mustQuery(t, h, history(0, 10))
		got := mustQuery(t, h, history(2, 7)).Frames[0]
		require.InDelta(t, float64(7*tick), got.Fields[1].Numbers[0], 0)
		require.Len(t, provider.Queries(), 2)
		require.Empty(t, owner.Queries())
	})
}

func TestRangeExternalSourceStaysOnItsRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		catalog := catalogOf(hubtest.Beta, "cpu")
		catalog.Descriptors[0].RangeReuse = true
		b.SetCatalog(catalog)
		b.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			reply, err := squares(ctx, q)
			reply.Frames[0].Meta.Source = hubtest.Source(hubtest.Beta)
			return reply, err
		})
		selected := route(hubtest.Beta, "first")
		cfg := withSources(a, b)
		cfg.Sources = func(access.Key) []access.Key { return []access.Key{selected} }
		h := configured(t, cfg)
		mustQuery(t, h, history(0, 10))
		clip := mustQuery(t, h, history(1, 9)).Frames[0]
		assertDomain(t, clip, 1, 9)
		require.Equal(t, connection, clip.Meta.Subjects[0].Subject.Route.Connection)
		selected = route(hubtest.Beta, "second")
		mustQuery(t, h, history(1, 9))
		other := history(2, 7)
		other.Subjects[0].Subject.Route.Connection = "other"
		mustQuery(t, h, other)
		calls := b.Queries()
		require.Len(t, calls, 3)
		require.Equal(t, "first", calls[0].Connection)
		require.Equal(t, "second", calls[1].Connection)
		require.Equal(t, *other.Window.Range, wire(calls[2]))
	})
}

func TestRangeMetadataStaysWithOriginalSeries(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		t.Run(strconv.FormatBool(reuse), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				catalog := catalogOf(hubtest.Alpha, "cpu")
				catalog.Descriptors[0].RangeReuse = reuse
				f.SetCatalog(catalog)
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					answer, err := squares(ctx, q)
					answer.Frames[0].Meta.ObservedAt = new(q.Window.Range.To)
					return answer, err
				})
				for range 2 {
					require.Equal(t, 10*tick, *mustQuery(t, h, history(0, 10)).Frames[0].Meta.ObservedAt)
				}
				clip := mustQuery(t, h, history(2, 7)).Frames[0]
				if reuse {
					require.Nil(t, clip.Meta.ObservedAt)
					require.Len(t, f.Queries(), 1)
				} else {
					require.Equal(t, 7*tick, *clip.Meta.ObservedAt)
					require.Len(t, f.Queries(), 2)
				}
			})
		})
	}
}

func TestRangeOverlapSurvivesCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		warm(t, h)
		release := f.Hold()
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := start(ctx, h, host(), history(0, 10))
		synctest.Wait()
		advance(hub.CoalesceDelay)
		joined := start(t.Context(), h, host(), history(2, 7))
		tail := start(t.Context(), h, host(), history(8, 14))
		synctest.Wait()
		cancel() // No intervening dispatch can attach these readers.
		require.ErrorIs(t, (<-first).err, context.Canceled)
		advance(hub.DispatchInterval)
		require.Len(t, f.Queries(), 2)
		require.Equal(t, *history(10, 14).Window.Range, wire(f.Queries()[1]))
		release()
		a, b := <-joined, <-tail
		require.NoError(t, a.err)
		require.NoError(t, b.err)
		assertDomain(t, a.answer.Frames[0], 2, 7)
		assertDomain(t, b.answer.Frames[0], 8, 14)
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeLastWaiterCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		canceled := make(chan struct{})
		f.OnQuery(func(ctx context.Context, _ signals.QueryRequest) (signals.QueryResponse, error) {
			<-ctx.Done()
			close(canceled)
			return respond(), ctx.Err()
		})
		one, cancelOne := context.WithCancel(t.Context())
		two, cancelTwo := context.WithCancel(t.Context())
		first := start(one, h, host(), history(0, 10))
		synctest.Wait()
		advance(hub.CoalesceDelay + hub.DispatchInterval)
		joined := start(two, h, host(), history(2, 7))
		synctest.Wait()
		cancelOne()
		require.ErrorIs(t, (<-first).err, context.Canceled)
		synctest.Wait()
		select {
		case <-canceled:
			t.Fatal("work still has a reader")
		default:
		}
		cancelTwo()
		require.ErrorIs(t, (<-joined).err, context.Canceled)
		<-canceled
		require.Len(t, f.Queries(), 1)
	})
}

func TestRangeSubsetBeforeRemainder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		left, canceled := make(chan struct{}), make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Window.Range.From == 0 {
				<-left
				return squares(ctx, q)
			}
			<-ctx.Done()
			close(canceled)
			return respond(), ctx.Err()
		})
		first := start(t.Context(), h, host(), history(0, 10))
		synctest.Wait()
		advance(hub.CoalesceDelay + hub.DispatchInterval)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tail := start(ctx, h, host(), history(8, 14))
		synctest.Wait()
		advance(hub.DispatchInterval)
		subset := start(t.Context(), h, host(), history(8, 10))
		synctest.Wait()
		close(left)
		require.NoError(t, (<-first).err)
		assertDomain(t, (<-subset).answer.Frames[0], 8, 10)
		cancel()
		require.ErrorIs(t, (<-tail).err, context.Canceled)
		<-canceled
		require.Len(t, f.Queries(), 2)
	})
}

func rangeStatus(ctx context.Context, q signals.QueryRequest, kind string) (signals.QueryResponse, error) {
	switch kind {
	case "absent":
		return respond(), nil
	case "operational":
		return respond(), errors.New("private upstream detail")
	case "truncated":
		reply, err := squares(ctx, q)
		reply.Frames[0].Meta.Truncated = signals.Cut(signals.CauseRows)
		return reply, err
	case "invalid":
		q.Window.Range.From++
		return squares(ctx, q)
	}
	return respond(signals.NoData(signals.KindSeries, signals.Status(kind), "private upstream detail")), nil
}

func TestRangeStatusIsExact(t *testing.T) {
	for _, kind := range []string{"missing", "failed", "truncated"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				wide := history(0, 10)
				wide.Window.Range.To++
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					if wire(q) == *wide.Window.Range {
						return rangeStatus(ctx, q, kind)
					}
					return squares(ctx, q)
				})
				first := mustQuery(t, h, wide)
				require.Equal(t, first, mustQuery(t, h, wide))
				require.Len(t, f.Queries(), 1)
				if kind == "truncated" {
					require.True(t, first.Frames[0].Meta.Truncated.Truncated)
				} else {
					require.Equal(t, signals.Status(kind), first.Frames[0].Meta.Status)
					require.NotContains(t, first.Frames[0].Meta.Message, "private")
					require.False(t, first.Frames[0].Meta.Truncated.Truncated)
				}
				assertDomain(t, mustQuery(t, h, history(3, 7)).Frames[0], 3, 7)
				assertDomain(t, mustQuery(t, h, wide).Frames[0], 0, 10)
				require.Len(t, f.Queries(), 4, "newer coverage displaces an older exact status")
			})
		})
	}
}

func TestRangeNewOmissionWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		mustQuery(t, h, history(0, 5))
		mustQuery(t, h, history(7, 10))
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Window.Range.From == 5*tick {
				q.Window.Range.From += tick // Re-evaluation no longer has a sample at five.
			}
			return squares(ctx, q)
		})
		for range 2 {
			got := mustQuery(t, h, history(0, 10)).Frames[0]
			require.Equal(t, []int64{0, 10, 20, 30, 40, 60, 70, 80, 90, 100}, got.Fields[0].Times)
			require.True(t, got.Fields[1].IsNull(4))
			require.InDelta(t, 36.0, got.Fields[1].Numbers[5], 0)
		}
		older := mustQuery(t, h, history(0, 5)).Frames[0]
		assertDomain(t, older, 0, 4)
		require.Len(t, f.Queries(), 3)
	})
}

func TestRangeBorrowedStatus(t *testing.T) {
	for _, kind := range []string{"failed", "missing", "truncated", "absent", "operational", "invalid", "wire", "own failure", "same"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				warm(t, h)
				wide, subset := history(0, 10), history(2, 7)
				variant := kind
				switch kind {
				case "same":
					subset, variant = wide, "failed"
				case "wire":
					subset, variant = history(0, 10), "failed"
					wide.Window.Range.To++
					subset.Window.Range.To += 2
				case "own failure":
					variant = "failed"
				}
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					if wire(q) == *wide.Window.Range || kind == "own failure" {
						return rangeStatus(ctx, q, variant)
					}
					return squares(ctx, q)
				})
				release := f.Hold()
				first := start(t.Context(), h, host(), wide)
				synctest.Wait()
				advance(hub.CoalesceDelay)
				second := start(t.Context(), h, host(), subset)
				synctest.Wait()
				release()
				a, b := <-first, <-second
				require.NoError(t, a.err)
				require.NoError(t, b.err)
				require.NotContains(t, a.answer.Frames[0].Meta.Message, "private")
				assertBorrowed(t, h, f, kind, subset, b.answer.Frames[0])
			})
		})
	}
}

func assertBorrowed(t *testing.T, h *hub.Hub, f *hubtest.Fake, kind string, subset hub.QueryRequest, frame signals.Frame) {
	t.Helper()
	if kind == "invalid" || kind == "same" {
		require.Equal(t, signals.StatusFailed, frame.Meta.Status)
		require.Len(t, f.Queries(), 1)
		if kind == "invalid" {
			f.OnQuery(squares)
			assertDomain(t, mustQuery(t, h, history(0, 10)).Frames[0], 0, 10)
			require.Len(t, f.Queries(), 2)
		}
		return
	}
	require.Len(t, f.Queries(), 2)
	require.Equal(t, *subset.Window.Range, wire(f.Queries()[1]))
	if kind == "own failure" {
		require.Equal(t, signals.StatusFailed, frame.Meta.Status)
	} else {
		assertDomain(t, frame, subset.Window.Range.From/tick, subset.Window.Range.To/tick)
	}
}

func TestRangeFailureOfSecondHole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		mustQuery(t, h, history(3, 7))
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return rangeStatus(ctx, q, "failed")
		})
		tail := start(t.Context(), h, host(), history(7, 10))
		synctest.Wait()
		wide := start(t.Context(), h, host(), history(0, 10))
		synctest.Wait()
		for _, read := range []<-chan queryReply{tail, wide} {
			got := <-read
			require.NoError(t, got.err)
			require.Equal(t, signals.StatusFailed, got.answer.Frames[0].Meta.Status)
		}
		require.Len(t, f.Queries(), 2)
		require.Equal(t, *history(7, 10).Window.Range, wire(f.Queries()[1]))
	})
}

func TestRangeMissingFragment(t *testing.T) {
	for _, which := range []string{"left", "right"} {
		t.Run(which, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				mustQuery(t, h, history(3, 7))
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					if (q.Window.Range.From == 0) == (which == "left") {
						return rangeStatus(ctx, q, "missing")
					}
					return squares(ctx, q)
				})
				got := mustQuery(t, h, history(0, 10)).Frames[0]
				require.True(t, got.Meta.Truncated.Truncated)
				if which == "left" {
					assertDomain(t, got, 3, 7)
					require.Len(t, f.Queries(), 2)
				} else {
					assertDomain(t, got, 0, 7)
					require.Len(t, f.Queries(), 3)
				}
				require.False(t, mustQuery(t, h, history(3, 7)).Frames[0].Meta.Truncated.Truncated)
			})
		})
	}
}

func TestRangeTruncatedHoleCannotEraseKnownBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		mustQuery(t, h, history(0, 5))
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			q.Window.Range.From += tick
			reply, err := squares(ctx, q)
			reply.Frames[0].Meta.Truncated = signals.Cut(signals.CauseBytes)
			return reply, err
		})
		got := mustQuery(t, h, history(0, 10)).Frames[0]
		assertDomain(t, got, 0, 10)
		require.Contains(t, got.Meta.Truncated.Causes, signals.CauseBytes)
		f.OnQuery(squares)
		assertDomain(t, mustQuery(t, h, history(0, 10)).Frames[0], 0, 10)
		require.Len(t, f.Queries(), 3, "an incomplete fragment never settles the surrounding grid")
	})
}

func TestRangeBorrowerGetsOwnPointBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		warm(t, h)
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			reply, err := squares(ctx, q)
			if q.Window.Range.From == 0 {
				reply.Frames = slices.Repeat(reply.Frames, 2)
			}
			return reply, err
		})
		wide := start(t.Context(), h, host(), history(0, signals.MaxPoints/2))
		synctest.Wait()
		subset := start(t.Context(), h, host(), history(2, 7))
		synctest.Wait()
		require.ErrorIs(t, (<-wide).err, hub.NewError(hub.ClassTooLarge))
		got := <-subset
		require.NoError(t, got.err)
		assertDomain(t, got.answer.Frames[0], 2, 7)
		require.Len(t, f.Queries(), 2)
		require.Equal(t, *history(2, 7).Window.Range, wire(f.Queries()[1]))
	})
}

func TestRangeRefusalIsolatedFromOtherHoles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu", "disk")
		mustQuery(t, h, history(0, 3, "cpu", "disk"))
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			got, err := squares(ctx, q)
			for i, id := range q.Signals {
				if id == "disk" {
					got.Frames[i].Fields[0].Grid.From++
					got.Frames[i].Meta.Window.From++
					got.Frames[i].Meta.Window.To++
				}
			}
			return got, err
		})
		good := start(t.Context(), h, host(), history(0, 7))
		bad := start(t.Context(), h, host(), history(0, 7, "disk"))
		synctest.Wait()
		one, two := <-good, <-bad
		require.NoError(t, one.err)
		require.NoError(t, two.err)
		assertDomain(t, one.answer.Frames[0], 0, 7)
		require.Equal(t, signals.StatusFailed, two.answer.Frames[0].Meta.Status)
		require.Len(t, f.Queries(), 4)
	})
}

func TestRangeSeriesByLabel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu")
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			one, _ := squares(ctx, q)
			two, _ := squares(ctx, q)
			one.Frames[0].Fields[1].Labels = []signals.Label{{Key: "group", Value: "one"}}
			two.Frames[0].Fields[1].Labels = []signals.Label{{Key: "group", Value: "two"}}
			for i := range two.Frames[0].Rows {
				if !two.Frames[0].Fields[1].IsNull(i) {
					two.Frames[0].Fields[1].Numbers[i]++
				}
			}
			reply := respond(one.Frames[0], two.Frames[0])
			if q.Window.Range.From != 0 {
				slices.Reverse(reply.Frames)
			}
			return reply, nil
		})
		mustQuery(t, h, history(0, 5))
		got := mustQuery(t, h, history(1, 10))
		require.Len(t, got.Frames, 2)
		assertDomain(t, got.Frames[0], 1, 10)
		require.Equal(t, "two", got.Frames[1].Fields[1].Labels[0].Value)
		require.InDelta(t, 2.0, got.Frames[1].Fields[1].Numbers[0], 0)
		require.InDelta(t, 101.0, got.Frames[1].Fields[1].Numbers[9], 0)
	})
}

func TestRangeCacheOverflowBeforeOtherWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu", "memory", "disk")
		const last = signals.MaxPoints / 2
		mustQuery(t, h, history(0, last+1, "cpu"))
		mustQuery(t, h, history(0, last+1, "memory"))
		_, err := h.Query(t.Context(), host(), history(0, last, "cpu", "disk", "memory"))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.Len(t, f.Queries(), 2, "the disk pair was never sent")
	})
}

func TestRangeFragmentOverflowRetiresWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "cpu", "memory", "disk")
		const last = signals.MaxPoints / 2
		mustQuery(t, h, history(0, last, "cpu"))
		mustQuery(t, h, history(0, 2, "disk"))
		release, canceled := make(chan struct{}), make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Signals[0] == "disk" {
				<-release
				return squares(ctx, q)
			}
			<-ctx.Done()
			close(canceled)
			return respond(), ctx.Err()
		})
		read := start(t.Context(), h, host(), history(0, last, "cpu", "disk", "memory"))
		synctest.Wait()
		advance(2 * hub.DispatchInterval)
		calls := f.Queries()
		require.Len(t, calls, 4)
		require.Equal(t, *history(2, last).Window.Range, wire(calls[2]))
		require.Equal(t, []string{"memory"}, calls[3].Signals)
		other := start(t.Context(), h, host(), history(4, 9, "disk"))
		synctest.Wait()
		close(release)
		require.ErrorIs(t, (<-read).err, hub.NewError(hub.ClassTooLarge))
		assertDomain(t, (<-other).answer.Frames[0], 4, 9)
		<-canceled
		require.Len(t, f.Queries(), 4)
	})
}

// Each label references the same small string. Size charges every occurrence as the wire does.
func TestRangeBytesOverflowRetiresWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := ranges(t, "a", "b", "c", "d", "e")
		text := strings.Repeat("x", signals.MaxLabelValueBytes)
		large := func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			base, err := squares(ctx, q)
			frames := slices.Repeat(base.Frames, signals.MaxSeriesPerSubject)
			for i := range frames {
				frames[i].Fields = slices.Clone(frames[i].Fields)
				for j := range signals.MaxLabels {
					label := signals.Label{Key: strconv.Itoa(i) + "-" + strconv.Itoa(j), Value: text}
					frames[i].Fields[1].Labels = append(frames[i].Fields[1].Labels, label)
				}
			}
			return respond(frames...), err
		}
		f.OnQuery(large)
		for _, id := range []string{"a", "b", "c"} {
			mustQuery(t, h, history(0, 5, id))
		}
		release, canceled := make(chan struct{}), make(chan struct{})
		f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Signals[0] == "d" {
				<-release
				return large(ctx, q)
			}
			<-ctx.Done()
			close(canceled)
			return respond(), ctx.Err()
		})
		owner := start(t.Context(), h, host(), history(0, 8, "d"))
		synctest.Wait()
		advance(hub.DispatchInterval)
		q := history(1, 5, "a", "b", "c", "d", "e")
		reader := start(t.Context(), h, host(), q)
		synctest.Wait()
		advance(hub.DispatchInterval)
		require.Len(t, f.Queries(), 5)
		close(release)
		require.NoError(t, (<-owner).err)
		require.ErrorIs(t, (<-reader).err, hub.NewError(hub.ClassTooLarge))
		<-canceled
		// The same fourth contribution from cache rejects before a new call can start.
		_, err := h.Query(t.Context(), host(), q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		require.Len(t, f.Queries(), 5)
	})
}

func TestRangeChargesHolesAndRotatesPrincipals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := route(hubtest.Alpha, connection)
		f := hubtest.NewFake()
		f.SetCatalog(rangeCatalog("cpu"))
		f.OnQuery(squares)
		h := configured(t, hub.Config{Providers: hubtest.Providers{owner.Plugin: f}, Policy: hubtest.Policy(nil, owner)})
		mustQuery(t, h, history(3, 7))
		agent := invocation.ForAgent("session").Principal()
		q := history(0, 10)
		for i := 1; i < signals.MaxSubjects; i++ {
			q.Subjects = append(q.Subjects, pods(strconv.Itoa(i))[0])
		}
		for i := 1; i < signals.MaxSignals; i++ {
			q.Signals = append(q.Signals, "signal"+strconv.Itoa(i))
		}
		_, err := h.Query(t.Context(), agent, q)
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge), "two holes exceed the agent's remaining share")
		require.Len(t, f.Queries(), 1)
		one := start(t.Context(), h, agent, history(0, 10))
		synctest.Wait()
		two := start(t.Context(), h, host(), history(20, 25))
		synctest.Wait()
		require.NoError(t, (<-one).err)
		require.NoError(t, (<-two).err)
		calls := f.Queries()
		require.Len(t, calls, 4)
		require.Equal(t, *history(0, 3).Window.Range, wire(calls[1]))
		require.Equal(t, *history(20, 25).Window.Range, wire(calls[2]))
		require.Equal(t, *history(7, 10).Window.Range, wire(calls[3]))
	})
}

func TestRangeDeliveryRechecksPermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := new(countPolicy)
		f := hubtest.NewFake()
		f.SetCatalog(rangeCatalog("cpu"))
		f.OnQuery(squares)
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: f}, Policy: policy})
		policy.left.Store(2)
		mustQuery(t, h, history(0, 10))
		other := invocation.ForAgent("session").Principal()
		for _, q := range []hub.QueryRequest{history(2, 7), history(2, 12)} {
			policy.left.Store(1)
			answer, err := h.Query(t.Context(), other, q)
			require.ErrorIs(t, err, access.ErrNotPermitted)
			require.Empty(t, answer)
		}
		require.Len(t, f.Queries(), 2)
	})
}

func TestRangeRetireAndEpochFenceLateHoles(t *testing.T) {
	for _, fence := range []string{"retire", "epoch"} {
		t.Run(fence, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := ranges(t, "cpu")
				warm(t, h)
				advance(hub.CatalogTTL - 2*time.Second)
				mustQuery(t, h, history(0, 5))
				release := make(chan struct{})
				f.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
					<-release // Ignore cancellation and return after the replacement is installed.
					return squares(ctx, q)
				})
				pending := start(t.Context(), h, host(), history(0, 10))
				synctest.Wait()
				advance(hub.DispatchInterval)
				require.Equal(t, *history(5, 10).Window.Range, wire(f.Queries()[1]))
				if fence == "retire" {
					h.Retire(hubtest.Alpha, connection)
				} else {
					advance(2 * time.Second)
					next := rangeCatalog("cpu")
					next.Epoch = "next"
					f.SetCatalog(next)
				}
				warm(t, h)
				require.ErrorIs(t, (<-pending).err, hub.NewError(hub.ClassUnavailable))
				close(release)
				synctest.Wait()
				assertDomain(t, mustQuery(t, h, history(0, 10)).Frames[0], 0, 10)
				require.Len(t, f.Queries(), 3)
				require.Equal(t, *history(0, 10).Window.Range, wire(f.Queries()[2]))
			})
		})
	}
}
