package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// How the host opens a source again after it lost it, and what a page is told meanwhile (source_retry.go, connection_life_health.go): one connection that the host checks, and a clock that runs
// only while the test waits.

type retryRig struct {
	*audienceRig
	mu     sync.Mutex
	server types.ConnectionStatusCode
	hangs  bool
	takes  time.Duration
	checks int
}

// becomes says how the server answers a check from now on.
func (r *retryRig) becomes(server types.ConnectionStatusCode, hangs bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.server, r.hangs = server, hangs
}

// checked is how often the server was checked since the last call.
func (r *retryRig) checked() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	checks := r.checks
	r.checks = 0
	return checks
}

func newRetryRig(t *testing.T, kinds int) *retryRig {
	t.Helper()
	return newRetryRigOf(t, manyTypes(kinds))
}

// manyListedTypes is a catalog of n types that cannot be followed, as of a plugin that declares no source updates.
func manyListedTypes(n int) func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := manyTypes(n)(ctx, request)
		for i := range catalog.Types {
			catalog.Types[i].Capabilities = slices.DeleteFunc(catalog.Types[i].Capabilities, func(c resourcev2.Capability) bool { return c.Operation == resourcev2.OperationSourceUpdates })
		}
		return catalog, err
	}
}

func newRetryRigOf(t *testing.T, catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)) *retryRig {
	t.Helper()
	r := &retryRig{audienceRig: newAudienceRig(t, catalog), mu: sync.Mutex{}, server: types.ConnectionStatusConnected, hangs: false, takes: 0, checks: 0}
	r.provider.CheckConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
		r.mu.Lock()
		r.checks++
		server, hangs, takes := r.server, r.hangs, r.takes
		r.mu.Unlock()
		time.Sleep(takes)
		if hangs {
			<-ctx.Done()
			return types.ConnectionStatus{}, context.DeadlineExceeded
		}
		return types.ConnectionStatus{Status: server}, nil
	}
	r.ctrl.pluginsMu.Lock()
	r.ctrl.plugins["p1"].borrowableStarts = map[string]uint64{"conn-1": r.ctrl.plugins["p1"].sourceEpoch["conn-1"]}
	r.ctrl.pluginsMu.Unlock()
	r.ctrl.healthTrack("p1", "conn-1")
	t.Cleanup(func() { r.ctrl.healthUntrack("p1", "conn-1") })
	return r
}

// page opens the list of a kind as a page does, with one row.
func (r *retryRig) page(ctx context.Context, t *testing.T, kind int) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	view, open := openedList(ctx, t, r.audienceRig, typeNumber(kind), 0)
	require.NoError(t, r.ctrl.ViewArm().Sync(ctx, view.ViewID))
	time.Sleep(time.Second)
	synctest.Wait()
	return view, open
}

// after lets the time pass, and answers the sources that were opened in it.
func (r *retryRig) after(wait time.Duration) []scriptedSourceOpen {
	time.Sleep(wait)
	synctest.Wait()
	opens, _ := r.provider.drain()
	return opens
}

func fails(open scriptedSourceOpen, code string) {
	sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: code, Message: "private"}})
}

func breaks(open scriptedSourceOpen) {
	sourceSend(open.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
}

// told are the states that a view was told from the event numbered from, each once when it repeats.
func (r *retryRig) told(t *testing.T, view viewdata.Opened, from int) []string {
	t.Helper()
	var words []string
	for _, emitted := range r.events.EventsWithKey(view.ViewID)[from:] {
		event := requireSourceViewEvent(t, emitted)
		if event.State == nil {
			continue
		}
		word := string(event.State.Phase) + " " + string(event.State.Freshness) + " " + string(event.State.Coverage)
		if len(words) == 0 || words[len(words)-1] != word {
			words = append(words, word)
		}
	}
	return words
}

func (r *retryRig) eventCount(view viewdata.Opened) int {
	return len(r.events.EventsWithKey(view.ViewID))
}

func TestASourceThatFailedIsOpenedAgainAndItsPageIsToldOnlyWhatComesOfIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		seen := r.eventCount(view)
		fails(open, "INTERNAL")
		for _, wait := range []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute} {
			require.Empty(t, r.after(wait-time.Millisecond))
			opens := r.after(wait/4 + time.Second)
			require.Len(t, opens, 1, "after %s and up to a quarter more", wait)
			open = opens[0]
			fails(open, "INTERNAL")
		}
		synctest.Wait()
		require.Equal(t, []string{"failed stale unknown"}, r.told(t, view, seen), "an attempt that fails too says nothing new")

		opens := r.after(sourceRetryLongest * 3 / 2)
		require.Len(t, opens, 1)
		seen = r.eventCount(view)
		snapshot(opens[0], "row", "new")
		time.Sleep(time.Second)
		synctest.Wait()
		require.ElementsMatch(t, []string{"row", "new"}, r.rows(t, view))
		told := r.told(t, view, seen)
		require.Equal(t, "ready live complete", told[len(told)-1])

		// A source that held for long begins anew, and one that did not goes on where it was.
		fails(opens[0], "INTERNAL")
		opens = r.after(sourceRetryLongest * 3 / 2)
		require.Len(t, opens, 1)
		snapshot(opens[0], "row")
		time.Sleep(sourceRetryLongest)
		fails(opens[0], "INTERNAL")
		require.Len(t, r.after(sourceRetryFirst*3/2), 1)
	})
}

func TestAPersonWhoAsksWhileAnAttemptRunsIsToldThatItLoads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		fails(open, "INTERNAL")
		require.Len(t, r.after(sourceRetryFirst*3/2), 1)
		seen := r.eventCount(view)
		require.NoError(t, r.ctrl.refreshView(ctx, "p1", view.ViewID))
		opens := r.after(time.Second)
		require.Len(t, opens, 1)
		require.Contains(t, r.told(t, view, seen), "loading stale unknown")
		snapshot(opens[0], "row")
		require.Empty(t, r.after(time.Hour), "the attempt that it replaced is over")
	})
}

func TestNoSourceIsOpenedAgainThatIsRefusedOrThatNobodyReadsOrWhoseConnectionIsStopped(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *retryRig, context.Context, viewdata.Opened, scriptedSourceOpen){
		"access is denied": func(_ *testing.T, _ *retryRig, _ context.Context, _ viewdata.Opened, open scriptedSourceOpen) {
			fails(open, "FORBIDDEN")
		},
		"the login ended": func(_ *testing.T, _ *retryRig, _ context.Context, _ viewdata.Opened, open scriptedSourceOpen) {
			fails(open, "UNAUTHORIZED")
		},
		"the source cannot serve it": func(_ *testing.T, _ *retryRig, _ context.Context, _ viewdata.Opened, open scriptedSourceOpen) {
			fails(open, "UNSUPPORTED")
		},
		"the page left": func(t *testing.T, r *retryRig, ctx context.Context, view viewdata.Opened, open scriptedSourceOpen) {
			fails(open, "INTERNAL")
			synctest.Wait()
			require.NoError(t, r.ctrl.ViewArm().Close(ctx, view.ViewID))
		},
		"the connection is stopped": func(_ *testing.T, r *retryRig, _ context.Context, _ viewdata.Opened, open scriptedSourceOpen) {
			fails(open, "INTERNAL")
			r.ctrl.healthUntrack("p1", "conn-1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRig(t, 1)
				_, ctx := r.window(t)
				view, open := r.page(ctx, t, 0)
				end(t, r, ctx, view, open)
				require.Empty(t, r.after(time.Hour))
			})
		})
	}
}

func TestAnOutageCostsOneCheckAtATimeAndEveryPageComesBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pages = 30
		r := newRetryRig(t, pages)
		_, ctx := r.window(t)
		views, opens := make([]viewdata.Opened, pages), make([]scriptedSourceOpen, pages)
		for i := range pages {
			views[i], opens[i] = r.page(ctx, t, i)
		}
		for r.checked() == 0 { // The streams break between two checks.
			time.Sleep(time.Second)
		}
		time.Sleep(2 * healthSuspectSpacing)
		r.becomes(types.ConnectionStatusError, false)
		for _, open := range opens {
			breaks(open)
		}
		require.Empty(t, r.after(5*time.Minute), "no source asks a server that does not answer")
		require.LessOrEqual(t, r.checked(), 9, "one check at a time, at most every minute")

		r.becomes(types.ConnectionStatusConnected, false)
		var back []scriptedSourceOpen
		started := time.Now()
		for len(back) < pages && time.Since(started) < healthRetryLongest+pages*sourceRetrySpacing {
			opened := r.after(sourceRetrySpacing)
			require.LessOrEqual(t, len(opened), 2, "one after the other")
			back = append(back, opened...)
		}
		require.Len(t, back, pages, "each source is opened again")
		for _, open := range back {
			snapshot(open, "row")
		}
		require.Empty(t, r.after(time.Minute), "and once")
		for _, view := range views {
			told := r.told(t, view, 0)
			require.Equal(t, "ready live complete", told[len(told)-1])
		}
	})
}

// slow makes every check take so long to answer from now on.
func (r *retryRig) slow(takes time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.takes = takes
}

// A server that was as slow to answer the last good check is slow, and not silent: its pages do not blink with every check.
func TestAServerThatIsAlwaysSlowIsNotCalledSilentEachTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, _ := r.page(ctx, t, 0)
		r.slow(healthRetryFirst + 2*time.Second)
		time.Sleep(time.Minute) // The first slow answer may be taken for silence: nothing says yet how slow the server is.
		synctest.Wait()
		seen := r.eventCount(view)
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		require.Empty(t, r.told(t, view, seen))
		r.slow(0)
		time.Sleep(time.Minute)
	})
}

func TestAServerWhoseRowsChangeWhileACheckWaitsIsNotCalledSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		time.Sleep(time.Minute)
		r.untilChecked()
		seen := r.eventCount(view)
		r.slow(healthRetryFirst + 2*time.Second)
		r.untilChecked()
		time.Sleep(time.Second)
		upserted(open, observationsOf(open.request.Target, "row")[0])
		time.Sleep(healthRetryFirst + 3*time.Second)
		synctest.Wait()
		for _, word := range r.told(t, view, seen) {
			require.Contains(t, word, "ready live")
		}
		r.slow(0)
		time.Sleep(time.Minute)
	})
}

// One answer between silences says little: the rows are current again when a second check says so too.
func TestRowsAreCurrentAgainAfterTwoGoodChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, _ := r.page(ctx, t, 0)
		time.Sleep(time.Minute)
		seen := r.eventCount(view)
		r.becomes(types.ConnectionStatusError, false)
		time.Sleep(healthIntervalRead + healthRetryFirst + time.Second)
		synctest.Wait()
		require.Equal(t, []string{"unavailable stale complete"}, r.told(t, view, seen))

		r.becomes(types.ConnectionStatusConnected, false)
		r.untilChecked()
		require.Equal(t, []string{"unavailable stale complete"}, r.told(t, view, seen), "one good check")
		time.Sleep(healthRetryFirst + time.Second)
		synctest.Wait()
		require.Equal(t, []string{"unavailable stale complete", "ready live complete"}, r.told(t, view, seen))
	})
}

// The next look after a changed row is when nothing has changed for an interval, so that a server that goes quiet right after one is still found in time.
func TestSilenceRightAfterAChangedRowIsFoundWithinAnInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		time.Sleep(time.Minute)
		r.untilChecked()
		time.Sleep(time.Second)
		upserted(open, observationsOf(open.request.Target, "row")[0])
		synctest.Wait()
		seen := r.eventCount(view)

		r.becomes(types.ConnectionStatusConnected, true)
		time.Sleep(healthIntervalRead + healthRetryFirst + time.Second)
		synctest.Wait()
		told := r.told(t, view, seen)
		require.NotEmpty(t, told)
		require.Equal(t, "unavailable stale complete", told[len(told)-1])

		// The server comes back, and the check that still waits ends.
		r.becomes(types.ConnectionStatusConnected, false)
		time.Sleep(healthProbeTimeout + healthRetryLongest)
		synctest.Wait()
	})
}

func TestAPageIsToldThatItsRowsAreTheLastKnownWhenTheServerStopsAnswering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, _ := r.page(ctx, t, 0)
		time.Sleep(time.Minute)
		seen := r.eventCount(view)

		// A server that is away for one check is told to nobody.
		r.becomes(types.ConnectionStatusError, false)
		time.Sleep(healthIntervalRead)
		r.becomes(types.ConnectionStatusConnected, false)
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Empty(t, r.told(t, view, seen))

		// The network goes away, and nothing ends the stream. Within one interval the page is told that nothing answers, and when something did last.
		r.becomes(types.ConnectionStatusConnected, true)
		cut := time.Now()
		time.Sleep(healthIntervalRead + healthRetryFirst + time.Second)
		synctest.Wait()
		require.Equal(t, []string{"unavailable stale complete"}, r.told(t, view, seen), "before the check gave up, and with its rows")
		event := requireSourceViewEvent(t, r.events.EventsWithKey(view.ViewID)[r.eventCount(view)-1])
		require.Equal(t, "UNAVAILABLE", event.State.Error.Code)
		require.WithinRange(t, event.State.AsOf, cut.Add(-healthIntervalRead-time.Second), cut)
		require.Equal(t, []string{"row"}, r.rows(t, view))

		r.becomes(types.ConnectionStatusConnected, false)
		time.Sleep(healthProbeTimeout + healthRetryLongest + time.Second)
		synctest.Wait()
		require.Equal(t, []string{"unavailable stale complete", "ready live complete"}, r.told(t, view, seen))
		require.Empty(t, r.after(time.Minute), "a stream that held is not opened again")
	})
}

func TestACoverageThatChangesAloneIsToldAndHasTheConnectionChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		time.Sleep(6 * time.Second)
		seen := r.eventCount(view)
		r.checked()
		coverage := func(enumeration string) {
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}}})
			synctest.Wait()
		}
		coverage(resourcev2.EnumerationUnknown)
		require.Equal(t, []string{"ready live unknown"}, r.told(t, view, seen))
		require.Equal(t, 1, r.checked(), "at once")
		coverage(resourcev2.EnumerationExhausted)
		require.Equal(t, []string{"ready live unknown", "ready live complete"}, r.told(t, view, seen))
		coverage(resourcev2.EnumerationUnknown)
		require.Zero(t, r.checked(), "and not again for each source that says so")
	})
}

// connected is how often the windows were told that the connection answers again: each time they open all that they read once more.
func (r *retryRig) connected() int {
	n := 0
	for _, emitted := range r.events.EventsWithKey(EventConnectionStatus) {
		if payload, ok := emitted.Data[0].(ConnectionStatusPayload); ok && payload.Status == "CONNECTED" {
			n++
		}
	}
	return n
}

// untilChecked lets the time pass until the server was asked.
func (r *retryRig) untilChecked() {
	r.checked()
	for range int(time.Hour / time.Second) {
		time.Sleep(time.Second)
		synctest.Wait()
		if r.checked() != 0 {
			return
		}
	}
	panic("the server was not asked for an hour")
}

func TestAPageThatFailedInAShortOutageIsReadAgainWhateverItReads(t *testing.T) {
	for name, c := range map[string]struct {
		catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
		server  types.ConnectionStatusCode
		code    string
		opens   int
	}{
		"a plugin that follows nothing":     {manyListedTypes(1), types.ConnectionStatusError, "UNAVAILABLE", 1},
		"and that refused":                  {manyListedTypes(1), types.ConnectionStatusError, "FORBIDDEN", 1},
		"a followed list, login refused":    {manyTypes(1), types.ConnectionStatusUnauthorized, "UNAUTHORIZED", 1},
		"a list that cannot be served":      {manyListedTypes(1), types.ConnectionStatusError, "UNSUPPORTED", 0},
		"a followed list, server not there": {manyTypes(1), types.ConnectionStatusError, "UNAVAILABLE", 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRigOf(t, c.catalog)
				_, ctx := r.window(t)
				time.Sleep(2 * time.Second)
				r.becomes(c.server, false)
				view, err := r.ctrl.ViewArm().Open(ctx, resourcesBindingOf(admittedReadTarget(t, r.ctrl, "p1", "conn-1", typeNumber(0))), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, r.ctrl.ViewArm().Sync(ctx, view.ViewID))
				opens := r.after(time.Millisecond)
				require.Len(t, opens, 1)
				fails(opens[0], c.code)
				r.untilChecked()
				r.becomes(types.ConnectionStatusConnected, false)
				opens = r.after(30 * time.Second)
				require.Len(t, opens, c.opens)
				for _, open := range opens {
					snapshot(open, "row")
				}
				require.Empty(t, r.after(10*time.Minute), "once")
				require.Zero(t, r.connected(), "and no other page is read again")
				if c.opens != 0 {
					told := r.told(t, view, 0)
					require.Equal(t, "ready", strings.Fields(told[len(told)-1])[0])
					require.Equal(t, []string{"row"}, r.rows(t, view))
					s := viewOf(r.ctrl, view.ViewID).session
					s.mu.Lock()
					defer s.mu.Unlock()
					require.False(t, s.retrying, "the next read of it is told as one")
				}
			})
		})
	}
}

// What a window asked for and did not get is no session that the host could open again: the window has to hear that the server is back.
func TestAWindowWhoseCallFailedInAShortOutageHearsThatItIsOver(t *testing.T) {
	for name, c := range map[string]struct {
		code string
		told int
	}{"not reached": {"UNAVAILABLE", 1}, "failed": {"PROVIDER_ERROR", 1}, "not allowed": {"FORBIDDEN", 0}, "nonsense": {"INVALID_REQUEST", 0}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRig(t, 1)
				_, ctx := r.window(t)
				call := func() {
					admitted, err := r.ctrl.admit(ctx, "resource.Get", invocation.Target{Provider: "p1", Connection: "conn-1"})
					require.NoError(t, err)
					err = resourcev2.NewError(c.code, "")
					finishResource(admitted, &err)
				}
				call()
				r.after(time.Minute)
				require.Zero(t, r.connected(), "the server answered every check")
				r.becomes(types.ConnectionStatusError, false)
				r.untilChecked()
				call()
				r.becomes(types.ConnectionStatusConnected, false)
				r.after(time.Minute)
				require.Equal(t, c.told, r.connected())
			})
		})
	}
}

// A type whose binding never matches the catalog resets its connection, three times in a minute at most, and then not again until somebody asks.
func TestAFailedSourceThatIsOpenedAgainDoesNotLiftTheLimitOfItsResets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 2)
		_, ctx := r.window(t)
		r.page(ctx, t, 1)
		view, _ := r.page(ctx, t, 0)
		bad := viewOf(r.ctrl, view.ViewID).session
		mismatch := func() {
			bad.mu.Lock()
			generation, plugin, epoch := bad.generation, bad.pluginGeneration, captureCatalogAdmission(bad.ctx, bad.pluginGeneration).epoch
			bad.mu.Unlock()
			bad.invalidateBinding(generation, plugin, epoch)
		}
		mismatch()
		others := 0
		for range 600 {
			for _, open := range r.after(time.Second) {
				if open.request.Target.Type == typeNumber(0) {
					mismatch()
					continue
				}
				others++
				snapshot(open, "row")
			}
		}
		require.Equal(t, len(sourceReopenBackoff), others, "the other page of the connection")
	})
}

// openedIn lets the time pass in steps of 100 ms, and answers how many sources were opened, and the most in one step. answer is what each is told.
func (r *retryRig) openedIn(wait time.Duration, answer func(scriptedSourceOpen)) (int, int) {
	total, most := 0, 0
	for range wait / (100 * time.Millisecond) {
		opens := r.after(100 * time.Millisecond)
		total, most = total+len(opens), max(most, len(opens))
		for _, open := range opens {
			answer(open)
		}
	}
	return total, most
}

func TestManyFailedPagesAreOpenedAgainApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pages = 30
		r := newRetryRig(t, pages)
		_, ctx := r.window(t)
		opens := make([]scriptedSourceOpen, pages)
		for i := range pages {
			_, opens[i] = r.page(ctx, t, i)
		}
		for _, open := range opens {
			fails(open, "INTERNAL")
		}
		total, most := r.openedIn(10*time.Minute, func(open scriptedSourceOpen) { fails(open, "INTERNAL") })
		t.Logf("30 pages, 10 minutes: %d opens, at most %d in 100 ms", total, most)
		require.LessOrEqual(t, most, 1)
		require.LessOrEqual(t, total, 12*pages)
		require.GreaterOrEqual(t, total, 8*pages)
	})
}

func TestManyConnectionsComeBackApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const connections, pages = 20, 10
		r := newRetryRig(t, pages)
		_, ctx := r.window(t)
		var streams []scriptedSourceOpen
		for c := 1; c <= connections; c++ {
			id := "conn-" + strconv.Itoa(c)
			for kind := range pages {
				_, err := r.ctrl.ViewArm().Open(ctx, resourcesBindingOf(admittedReadTarget(t, r.ctrl, "p1", id, typeNumber(kind))), viewdata.Reader{})
				require.NoError(t, err)
				opens := r.after(0)
				require.Len(t, opens, 1)
				snapshot(opens[0], "row")
				streams = append(streams, opens[0])
			}
			if c > 1 {
				r.ctrl.pluginsMu.Lock()
				plugin := r.ctrl.plugins["p1"]
				plugin.borrowableStarts[id] = plugin.sourceEpoch[id]
				r.ctrl.pluginsMu.Unlock()
				r.ctrl.healthTrack("p1", id)
				t.Cleanup(func() { r.ctrl.healthUntrack("p1", id) })
			}
		}
		r.after(3 * time.Second)
		r.becomes(types.ConnectionStatusError, false)
		for _, stream := range streams {
			breaks(stream)
		}
		require.Empty(t, r.after(5*time.Minute))
		checks := r.checked()
		r.becomes(types.ConnectionStatusConnected, false)
		total, most := r.openedIn(3*time.Minute, func(open scriptedSourceOpen) { snapshot(open, "row") })
		t.Logf("20 connections of 10 lists, away 5 minutes: %d checks, then %d opens, at most %d in 100 ms", checks, total, most)
		require.Equal(t, connections*pages, total)
		require.LessOrEqual(t, most, 5, "of all connections together")
		require.LessOrEqual(t, checks, connections*8)
	})
}

func TestOnlyAPageThatIsKeptCurrentHasItsConnectionCheckedOften(t *testing.T) {
	for name, c := range map[string]struct {
		catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
		changes func(scriptedSourceOpen)
		checks  int
	}{
		"followed":                      {manyTypes(1), nil, 60},
		"read once":                     {manyListedTypes(1), nil, 20},
		"followed, and its rows change": {manyTypes(1), func(open scriptedSourceOpen) { upserted(open, heavyRow(open.request.Target, "row", 0)) }, 20},
		"followed, and it says that it lost its server": {manyTypes(1), func(open scriptedSourceOpen) {
			frame := upsert(heavyRow(open.request.Target, "row", 0))
			frame.Changes.Coverage = &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationUnknown, Consistency: resourcev2.ConsistencyBestEffort}
			sourceSend(open.stream, frame)
		}, 60},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRigOf(t, c.catalog)
				_, ctx := r.window(t)
				_, open := r.page(ctx, t, 0)
				time.Sleep(time.Minute)
				r.checked()
				for range 120 {
					if c.changes != nil {
						c.changes(open)
					}
					require.Empty(t, r.after(5*time.Second))
				}
				require.InDelta(t, c.checks, r.checked(), 1, "in ten minutes")
			})
		})
	}
}

func TestAPageThatOpensHasTheNextCheckBroughtForward(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		r.untilChecked()
		r.page(ctx, t, 0)
		r.after(healthIntervalRead - 2*time.Second)
		require.Zero(t, r.checked())
		r.after(2 * time.Second)
		require.Equal(t, 1, r.checked())
	})
}

func TestAStartOpensWhatFailedWhileTheConnectionWasStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		r.provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: id}}, nil
		}
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		r.ctrl.healthUntrack("p1", "conn-1")
		fails(open, "INTERNAL")
		require.Empty(t, r.after(time.Hour))
		r.ctrl.forgetRunningClient("p1", "conn-1")
		_, err := r.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
		require.NoError(t, err)
		require.Len(t, r.after(3*time.Second), 1)
	})
}

func TestTheWaitBeginsAnewAfterAnOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		fails(open, "INTERNAL")
		for range 3 { // 5, 10 and 20 s: the next wait is 40 s.
			opens := r.after(30 * time.Second)
			require.Len(t, opens, 1)
			fails(opens[0], "INTERNAL")
		}
		r.becomes(types.ConnectionStatusError, false)
		r.untilChecked()
		r.becomes(types.ConnectionStatusConnected, false)
		opens := r.after(healthRetryFirst + 3*time.Second)
		require.Len(t, opens, 1)
		fails(opens[0], "INTERNAL")
		require.Len(t, r.after(sourceRetryFirst*3/2), 1)
	})
}

// A refresh replaces the attempt that waited. The one that it replaced must not open the source of the refresh once more.
func TestAnAttemptThatWasReplacedOpensNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		s := viewOf(r.ctrl, view.ViewID).session
		fails(open, "INTERNAL")
		synctest.Wait()
		s.mu.Lock()
		retry, generation := s.retry, s.generation
		s.mu.Unlock()
		require.NoError(t, r.ctrl.refreshView(ctx, "p1", view.ViewID))
		opens := r.after(0)
		require.Len(t, opens, 1)
		fails(opens[0], "INTERNAL")
		synctest.Wait()
		s.retryNow(retry, generation, s.retriesLocked)
		require.Empty(t, r.after(0), "an attempt from before the refresh")
		s.mu.Lock()
		retry, generation = s.retry, s.generation
		s.retryAfterLocked(time.Hour, s.retriesLocked)
		s.mu.Unlock()
		s.retryNow(retry, generation, s.retriesLocked)
		require.Empty(t, r.after(0), "an attempt that a later one replaced")
	})
}

func TestARowThatIsReadAnewIsNotStaleForAnOldOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, _ := r.page(ctx, t, 0)
		s := viewOf(r.ctrl, view.ViewID).session
		s.mu.Lock()
		s.quietLocked(true, time.Time{})
		s.mu.Unlock()
		time.Sleep(time.Second)
		require.NoError(t, r.ctrl.refreshView(ctx, "p1", view.ViewID))
		opens := r.after(0)
		require.Len(t, opens, 1)
		snapshot(opens[0], "row")
		time.Sleep(time.Second)
		synctest.Wait()
		told := r.told(t, view, 0)
		require.Equal(t, "ready live complete", told[len(told)-1])
	})
}

func TestASourceThatSaysItselfThatItsServerIsQuietIsStillToldAsUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		view, open := r.page(ctx, t, 0)
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationUnknown, Consistency: resourcev2.ConsistencyBestEffort}}})
		r.becomes(types.ConnectionStatusError, false)
		time.Sleep(healthLostAfter)
		synctest.Wait()
		s := viewOf(r.ctrl, view.ViewID).session
		s.mu.Lock()
		quiet := s.quiet
		s.mu.Unlock()
		require.True(t, quiet)
		told := r.told(t, view, 0)
		require.Equal(t, "unavailable stale unknown", told[len(told)-1], "it does not know its coverage, and nothing answers: it is never said to be live")
	})
}

// The rows of an idle list come from the server: when they are known again, the server answers, and the pages need not wait for the next check.
func TestASourceThatFindsItsServerAgainHasTheConnectionChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		coverage := func(enumeration string) {
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}}})
			synctest.Wait()
		}
		r.becomes(types.ConnectionStatusError, false)
		coverage(resourcev2.EnumerationUnknown)
		r.after(5 * time.Minute)
		r.untilChecked() // The next one by the clock is a minute away.
		time.Sleep(healthRetryFirst)
		r.becomes(types.ConnectionStatusConnected, false)
		coverage(resourcev2.EnumerationExhausted)
		require.Equal(t, 1, r.checked())
		require.Equal(t, 1, r.connected())
	})
}

// A source that was opened into the outage may never be answered.
func TestAnOpenThatHangsSinceTheOutageIsMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 2)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		r.untilChecked()
		breaks(open)
		require.Len(t, r.after(time.Second), 1, "opened again before a check found the outage")
		r.becomes(types.ConnectionStatusError, false)
		r.after(time.Minute)
		r.becomes(types.ConnectionStatusConnected, false)
		opens := r.after(2 * time.Minute)
		require.Len(t, opens, 1)
		snapshot(opens[0], "row")
		require.Empty(t, r.after(10*time.Minute))
	})
}

func TestASourceThatLosesItsServerHasItCheckedAlsoRightAfterAChangedRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		r.untilChecked()
		r.after(2 * time.Second)
		upserted(open, heavyRow(open.request.Target, "row", 0))
		synctest.Wait()
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationUnknown, Consistency: resourcev2.ConsistencyBestEffort}}})
		synctest.Wait()
		require.Equal(t, 1, r.checked())
	})
}

// A server or proxy that comes back can refuse a login once. Only a refusal that a second check repeats, with nothing else found between, needs a person.
func TestOneRefusedLoginDoesNotEndTheChecks(t *testing.T) {
	refused, away, denied := types.ConnectionStatusUnauthorized, types.ConnectionStatusError, types.ConnectionStatusForbidden
	for name, c := range map[string]struct {
		found []types.ConnectionStatusCode
		ends  bool
	}{
		"after an outage":                   {[]types.ConnectionStatusCode{away, away, away, refused}, false},
		"after one failure":                 {[]types.ConnectionStatusCode{away, refused}, false},
		"after access was denied":           {[]types.ConnectionStatusCode{denied, denied, refused}, false},
		"twice, with an outage between":     {[]types.ConnectionStatusCode{refused, away, refused}, false},
		"twice, with a good answer between": {[]types.ConnectionStatusCode{refused, types.ConnectionStatusConnected, refused}, false},
		"twice in a row after an outage":    {[]types.ConnectionStatusCode{away, away, refused, refused}, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRig(t, 1)
				_, ctx := r.window(t)
				r.page(ctx, t, 0)
				for _, found := range c.found {
					r.becomes(found, false)
					r.untilChecked()
				}
				r.becomes(types.ConnectionStatusConnected, false)
				r.after(5 * time.Minute)
				if c.ends {
					require.Zero(t, r.checked())
					return
				}
				require.NotZero(t, r.checked())
				require.Equal(t, healthAnswers, r.ctrl.healthNow("p1", "conn-1"))
			})
		})
	}
}

func TestTwoWindowsThatAreRefusedAtOnceDoNotEndTheChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		r.page(ctx, t, 0)
		r.becomes(types.ConnectionStatusUnauthorized, false)
		for range 2 {
			_, err := r.ctrl.CheckConnection(ctx, "p1", "conn-1")
			require.NoError(t, err)
		}
		r.becomes(types.ConnectionStatusConnected, false)
		r.checked()
		r.after(5 * time.Minute)
		require.NotZero(t, r.checked())
		require.Equal(t, healthAnswers, r.ctrl.healthNow("p1", "conn-1"))
	})
}

// A large list of a slow server would never end if each check that fails now and then began it anew.
func TestAnOpenThatIsSlowIsNotMadeAgainForSingleFailedChecks(t *testing.T) {
	for name, hangs := range map[string]bool{"failed": false, "not answered in time": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRetryRig(t, 1)
				_, ctx := r.window(t)
				_, err := r.ctrl.ViewArm().Open(ctx, resourcesBindingOf(admittedReadTarget(t, r.ctrl, "p1", "conn-1", typeNumber(0))), viewdata.Reader{})
				require.NoError(t, err)
				opens := r.after(6 * time.Second)
				require.Len(t, opens, 1)
				for range 5 {
					r.becomes(types.ConnectionStatusError, hangs)
					r.untilChecked()
					r.becomes(types.ConnectionStatusConnected, false)
					require.Empty(t, r.after(20*time.Second))
				}
				snapshot(opens[0], "row")
				synctest.Wait()
			})
		})
	}
}

// What a page reads during a login can fail for want of it. The page comes back when the login is done, and not when its own next try is due.
func TestAPageThatFailedDuringALoginComesBackWhenItIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRetryRig(t, 1)
		_, ctx := r.window(t)
		_, open := r.page(ctx, t, 0)
		r.becomes(types.ConnectionStatusPending, false)
		for range 6 {
			fails(open, "INTERNAL")
			if opens := r.after(75 * time.Second); len(opens) > 0 {
				open = opens[len(opens)-1]
			}
		}
		fails(open, "INTERNAL")
		r.after(healthRetryFirst)
		r.becomes(types.ConnectionStatusConnected, false)
		require.NotEmpty(t, r.after(2*healthRetryFirst))
	})
}
