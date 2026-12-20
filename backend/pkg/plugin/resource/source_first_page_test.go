package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageRig is a host whose plugin answers the enumeration of its list with the records it is told to, and counts the reads. The enumeration is the early first page's only source.
type pageRig struct {
	*audienceRig
	reads atomic.Int32
}

// newPageRig answers the first page of the list with the records of the ids, and says that the source holds no more.
func newPageRig(t *testing.T, ids ...string) *pageRig {
	t.Helper()
	rig := &pageRig{audienceRig: newAudienceRig(t, nil)}
	rig.answer(false, ids...)
	return rig
}

func (r *pageRig) answer(more bool, ids ...string) {
	r.answerWith(more, func(*resourcev2.Record) {}, ids...)
}

func (r *pageRig) answerWith(more bool, shape func(*resourcev2.Record), ids ...string) {
	r.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		r.reads.Add(1)
		records := make([]resourcev2.Record, len(ids))
		for i, id := range ids {
			records[i] = sourceTestRecord(request.Target, id, "")
			shape(&records[i])
		}
		// A source that offered more says how many there are in all, which the host never repeats; one that did not says how many it answered.
		exact := strconv.Itoa(len(ids))
		page := resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: &exact}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: "bestEffort"}
		if more {
			next, all := "next", "5025"
			page.NextCursor, page.Count.Value = &next, &all
		}
		return page, nil
	}
}

// open opens a view of the list through the arm for a window, as a page does, and syncs it.
func (r *pageRig) open(ctx context.Context, t *testing.T, first viewdata.First, projection viewdata.Projection) viewdata.Opened {
	t.Helper()
	return r.openOf(ctx, t, r.target, first, projection)
}

func (r *pageRig) openOf(ctx context.Context, t *testing.T, target ResolvedTarget, first viewdata.First, projection viewdata.Projection) viewdata.Opened {
	t.Helper()
	binding := resourcesBindingOf(target)
	binding.First = first
	arm := r.ctrl.ViewArm()
	view, err := arm.Open(ctx, binding, viewdata.Reader{Projection: projection})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, view.ViewID))
	return view
}

func (r *pageRig) eventsOf(t *testing.T, view viewdata.Opened) []viewdata.Event {
	t.Helper()
	var events []viewdata.Event
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		events = append(events, requireSourceViewEvent(t, emitted))
	}
	return events
}

func idsOf(records []viewdata.ViewRecord) []string {
	ids := make([]string, len(records))
	for i, record := range records {
		ids[i] = record.Record.Reference.Address.ID
	}
	return ids
}

func keysByID(records []viewdata.ViewRecord) map[string]string {
	keys := make(map[string]string, len(records))
	for _, record := range records {
		keys[record.Record.Reference.Address.ID] = record.Key
	}
	return keys
}

func pagesOf(events []viewdata.Event) []viewdata.Event {
	var pages []viewdata.Event
	for _, event := range events {
		if event.Kind == viewdata.KindPage {
			pages = append(pages, event)
		}
	}
	return pages
}

// The early first page, as a reader that asks for it is told it: the first rows of the source before the snapshot, a state that says they are some of the rows, and no reset between the page and
// the snapshot that replaces it, whose rows are those it holds (a row both hold has the same key, so nothing is told twice) and no others.
func TestAReaderThatAsksForTheEarlyPageIsToldItBeforeTheSnapshotAndTheSnapshotReplacesItWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1", "r2", "r3")
		rig.answer(true, "r1", "r2", "r3")
		read := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
		rig.ctrl.sources.now = func() time.Time { return read }
		scope, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		require.EqualValues(t, 1, rig.reads.Load())

		events := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage}, kindsOf(events), "the view is told its page and nothing else while the snapshot is read")
		page := events[0]
		require.Equal(t, "1", page.Sequence)
		require.Equal(t, []string{"r1", "r2", "r3"}, idsOf(page.Records), "the rows are told in the order the source answered them")
		require.Equal(t, "snapshotting", page.Status.State)
		require.Equal(t, resourcev2.Count{Kind: "unknown"}, page.Status.Count, "a page never says an exact count, whatever the source said of the whole")
		key, err := viewdata.KeyOf(access.AudienceOf(scope.Principal()), resourcesBindingOf(rig.target), graphquery.DetailTrimmed)
		require.NoError(t, err)
		require.Equal(t, viewdata.DataState{
			Phase: viewdata.PhaseLoading, Freshness: viewdata.FreshnessStale, Coverage: viewdata.CoveragePartial, Truncated: viewdata.TruncationLimit, AsOf: read,
			Source: viewdata.StateSource{Owner: viewdata.OwnerSessions, Key: key.String()},
		}, *page.State)
		for _, record := range page.Records {
			require.Empty(t, record.DisplayName)
			require.Empty(t, record.Facts)
			require.Nil(t, record.Visuals)
		}

		snapshot(opens[0], "r1", "r2", "r4")
		synctest.Wait()
		after := rig.eventsOf(t, view)
		require.Equal(t, []string{viewdata.KindPage, "snapshot", "snapshotEnd"}, kindsOf(after), "the snapshot follows the page and no reset: it replaces the page whole")
		require.NotEqual(t, after[0].ViewGeneration, after[1].ViewGeneration, "the snapshot is a generation of its own")
		require.Equal(t, "1", after[1].Sequence)
		held := slices.Sorted(slices.Values(idsOf(after[1].Records)))
		require.Equal(t, []string{"r1", "r2", "r4"}, held, "the rows the snapshot holds are the rows the reader is left with: r3 is gone and r4 is new")
		pageKeys, snapshotKeys := keysByID(page.Records), keysByID(after[1].Records)
		for _, id := range []string{"r1", "r2"} {
			require.Equal(t, pageKeys[id], snapshotKeys[id], "a row that both hold has one key, so nothing is told twice")
		}
		require.Equal(t, viewdata.PhaseReady, after[2].State.Phase)
		require.Equal(t, viewdata.CoverageComplete, after[2].State.Coverage)
	})
}

// One read for the readers of a session: two windows that ask for the page and one that does not are one enumeration, each of the two is told its own page with the keys of its own rows, and the one
// that did not ask is told none. A page that the source did not cut is not truncated.
func TestThePageIsReadOnceForEveryReaderAndEachOwnerIsToldItsOwnCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1", "r2")
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		_, cctx := rig.window(t)
		viewA := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
		viewB := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		viewC := rig.open(cctx, t, viewdata.FirstNone, viewdata.Projection{})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "one list in three windows is one plugin watch")
		require.EqualValues(t, 1, rig.reads.Load(), "and one page read for the two readers that asked for it")

		pagesA, pagesB := pagesOf(rig.eventsOf(t, viewA)), pagesOf(rig.eventsOf(t, viewB))
		require.Len(t, pagesA, 1)
		require.Len(t, pagesB, 1)
		require.Empty(t, rig.eventsOf(t, viewC), "a reader that did not ask for the page is told none, and nothing else before the snapshot")
		require.NotEqual(t, pagesA[0].ViewID, pagesB[0].ViewID)
		require.Equal(t, []string{"r1", "r2"}, idsOf(pagesA[0].Records))
		require.Equal(t, []string{"r1", "r2"}, idsOf(pagesB[0].Records))
		require.NotEqual(t, pagesA[0].Records[0].Key, pagesB[0].Records[0].Key, "each owner is told the keys of its own rows")
		require.Empty(t, pagesA[0].State.Truncated, "a page that the source did not cut is not truncated")
	})
}

// A page that is read after the snapshot is committed is let go, however the plugin behaves: the reader holds the rows of the snapshot, and the rows of a page never replace them.
func TestAPageThatIsReadAfterTheSnapshotIsNeverTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		reached, release := make(chan struct{}), make(chan struct{})
		rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			rig.reads.Add(1)
			close(reached)
			// A plugin that does not honour its context answers when it is ready.
			<-release
			return resourcev2.SourcePage{Records: []resourcev2.Record{sourceTestRecord(request.Target, "late", "")}, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: "bestEffort"}, nil
		}
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		<-reached
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		session := rig.sessionOf(view)
		require.True(t, rig.hasView(view))
		close(release)
		synctest.Wait()

		require.Equal(t, []string{"snapshot", "snapshotEnd"}, kindsOf(rig.eventsOf(t, view)), "no page is told after the snapshot")
		require.Equal(t, []string{"r1"}, rig.rows(t, view))
		session.mu.Lock()
		defer session.mu.Unlock()
		require.Nil(t, session.page, "and the session holds none")
	})
}

// A reader that joins a session that holds its snapshot is told the snapshot at once and no page, and the plugin is asked nothing: the rows exist.
func TestAReaderThatJoinsASessionThatHoldsASnapshotIsToldNoPageAndTheSourceIsNotReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "p1")
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		first := rig.open(actx, t, viewdata.FirstNone, viewdata.Projection{})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1", "r2")
		synctest.Wait()

		second := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()
		require.Zero(t, rig.reads.Load(), "the session has its rows: the plugin is not asked for a page")
		require.Equal(t, []string{"snapshot", "snapshotEnd"}, kindsOf(rig.eventsOf(t, second)))
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, second))
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, first))
	})
}

// What a reader is told when the page cannot be read is what it is told without one: the events it is told are those of a reader that asked for none, whatever the refusal was.
func TestAPageThatCannotBeReadTellsTheReaderNothingOfIt(t *testing.T) {
	for name, refusal := range map[string]error{
		"a refusal":      resourcev2.NewError("FORBIDDEN", "The plugin refuses the enumeration."),
		"a failure":      resourcev2.NewError("PROVIDER_ERROR", "The plugin failed."),
		"an unavailable": resourcev2.NewError("UNAVAILABLE", "The plugin cannot be reached."),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newPageRig(t)
				rig.provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
					rig.reads.Add(1)
					return resourcev2.SourcePage{}, refusal
				}
				_, actx := rig.window(t)
				_, bctx := rig.window(t)
				asked := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
				plain := rig.open(bctx, t, viewdata.FirstNone, viewdata.Projection{})
				synctest.Wait()
				opens, _ := rig.provider.drain()
				require.Len(t, opens, 1)
				require.EqualValues(t, 1, rig.reads.Load(), "the page was asked for")
				require.Empty(t, rig.eventsOf(t, asked), "and a reader that asked for it is told nothing of the refusal")
				snapshot(opens[0], "r1")
				synctest.Wait()

				require.Equal(t, kindsOf(rig.eventsOf(t, plain)), kindsOf(rig.eventsOf(t, asked)))
				endOf := func(view viewdata.Opened) viewdata.Event {
					events := rig.eventsOf(t, view)
					return events[len(events)-1]
				}
				require.Equal(t, endOf(plain).State, endOf(asked).State, "its state at the end of the snapshot is the state of the reader that asked for none")
			})
		})
	}
}

// A reader that names fields is told the page cut to them, as it is told the rows of the snapshot, and the cut is never made on the rows that another reader is told: the records of the page are
// the session's, shared, and a reader that cuts copies first. The page tells no display name and no fact to a reader that asks for them: only the snapshot's rows were checked against the type.
func TestAProjectedReaderIsToldAPageCutToItsFieldsAndNoNameNoFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		rig.answerWith(false, func(record *resourcev2.Record) {
			record.Body.Map["extra"] = resourcev2.Value{Kind: "string", String: "kept by the whole reader"}
		}, "r1", "r2")
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		projected := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{Fields: []string{"/name"}, Facts: []string{"tier"}, DisplayName: true})
		whole := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()

		cut, full := pagesOf(rig.eventsOf(t, projected)), pagesOf(rig.eventsOf(t, whole))
		require.Len(t, cut, 1)
		require.Len(t, full, 1)
		for i, record := range cut[0].Records {
			require.Equal(t, map[string]resourcev2.Value{"name": {Kind: "string", String: record.Record.Reference.Address.ID}}, record.Record.Body.Map, "the page is cut to the fields the reader names")
			require.Equal(t, "partial", record.Record.Coverage.Kind, "and says so")
			require.Equal(t, "complete", record.ProjectedFrom)
			require.Empty(t, record.DisplayName)
			require.Empty(t, record.Facts)
			require.Contains(t, full[0].Records[i].Record.Body.Map, "extra", "the whole reader's page is not cut by another reader's")
			require.Equal(t, "complete", full[0].Records[i].Record.Coverage.Kind)
		}
	})
}

// The page is cut at one batch of bytes, in the order of the rows, and says that it was cut even when the source offered no more.
func TestAPageIsCutAtOneBatchOfBytesAndSaysItWasCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		// The host bounds what a record weighs when it is told, never by less than it weighs: a record of this size is counted for several times its bytes, so a batch holds two.
		big := resourcev2.Value{Kind: "string", String: strings.Repeat("x", 300<<10)}
		rig.answerWith(false, func(record *resourcev2.Record) { record.Body.Map["blob"] = big }, "r1", "r2", "r3", "r4", "r5", "r6")
		_, ctx := rig.window(t)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()

		pages := pagesOf(rig.eventsOf(t, view))
		require.Len(t, pages, 1)
		held := idsOf(pages[0].Records)
		require.NotEmpty(t, held)
		require.Less(t, len(held), 6, "the page holds what fits one batch")
		require.Equal(t, []string{"r1", "r2", "r3", "r4", "r5", "r6"}[:len(held)], held, "it is the first rows, in order")
		require.Equal(t, viewdata.TruncationLimit, pages[0].State.Truncated)
	})
}

// A reader is told the page only the way it is told rows. The host is asked about every owner of the session before the page is copied into a view, and an owner that it refuses is retired alone, with
// its view: it is told no row, and the owner that is admitted is told its page.
func TestAPageIsToldOnlyToTheOwnersTheHostAdmitsAndARefusedOwnerIsRetiredAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t)
		gate := rig.gate()
		reached, release := make(chan struct{}), make(chan struct{})
		rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			rig.reads.Add(1)
			close(reached)
			<-release
			return resourcev2.SourcePage{Records: []resourcev2.Record{sourceTestRecord(request.Target, "r1", "")}, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: "bestEffort"}, nil
		}
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
		viewB := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		<-reached
		gate.refuse(b)
		close(release)
		synctest.Wait()

		require.Len(t, pagesOf(rig.eventsOf(t, viewA)), 1, "the owner that the host admits is told its page")
		require.Empty(t, rig.delivered(t, viewB), "the owner that the host refuses is told no row of it")
		require.False(t, rig.hasView(viewB), "and its view is retired")
		require.True(t, rig.hasView(viewA))
		require.Equal(t, 1, rig.sessions(), "the session stays for the owner that is admitted")
	})
}

// heldWindows holds the delivery at the lookup of the window that it tells, which is the last thing it does before it asks the host about the recipient of a batch.
type heldWindows struct {
	inner   viewdata.Windows
	entered chan struct{}
	release chan struct{}
}

func (w *heldWindows) WindowOf(owner string) (application.Window, error) {
	w.entered <- struct{}{}
	<-w.release
	return w.inner.WindowOf(owner)
}

// A page that waits in the window's queue is asked about again when the window is told: the host refuses the owner after the page was made, and the page is not told.
func TestAPageThatWaitsInTheQueueIsAskedAboutAgainAtHandOffAndNotToldToAnOwnerTheHostRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1")
		gate := rig.gate()
		a, ctx := rig.window(t)
		held := &heldWindows{inner: testViewWindows{emitter: rig.events}, entered: make(chan struct{}, 4), release: make(chan struct{})}
		rig.ctrl.sources.delivery.SetWindows(held)
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		<-held.entered
		gate.refuse(a)
		close(held.release)
		synctest.Wait()

		require.Empty(t, rig.delivered(t, view), "the page is not told to an owner that the host refuses by the time the window is told")
		require.False(t, rig.hasView(view), "and the owner is retired with its view")
	})
}

// A denial is terminal: the owner that the host refuses after it was told the page is told no row after it, and its view is gone, while the owner that stays is told the snapshot.
func TestAnOwnerRefusedAfterItsPageIsToldNoSnapshotAndTheOtherIsToldItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1", "r2")
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA := rig.open(actx, t, viewdata.FirstPage, viewdata.Projection{})
		viewB := rig.open(bctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		require.Len(t, pagesOf(rig.eventsOf(t, viewB)), 1)

		gate.refuse(b)
		snapshot(opens[0], "r1", "r3")
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, slices.Sorted(slices.Values(rig.delivered(t, viewB))), "the owner that was refused is told the page it was told, and no row after it")
		require.False(t, rig.hasView(viewB))
		require.Equal(t, []string{"r1", "r3"}, rig.rows(t, viewA))
	})
}

// A browser page is told no row: it is sent the topic with no data, and pulls its own views' events. The page is among them for the window that owns the view and for no other, and the host is asked about
// the owner again at the pull: an owner that it refuses by then is given nothing.
func TestAPageIsPulledByTheWindowThatOwnsItAndAskedAboutAgainAtThePull(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "an owner that the host admits"
		if refused {
			name = "an owner that the host refuses by the pull"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newPageRig(t, "r1", "r2")
				gate := rig.gate()
				owner, ctx := rig.window(t)
				_, other := rig.window(t)
				d := newDeliveryUnderTest()
				rig.ctrl.sources.delivery = d.Delivery
				page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
				d.windows.reach(owner.Principal().Owner(), page)
				view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
				synctest.Wait()
				require.Equal(t, [][]any{{viewdata.Batch{}}}, page.global, "the page of the browser is told that events are held, and none of them")
				ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
				foreign, err := rig.ctrl.pullViewEvents(other, ids, since)
				require.NoError(t, err)
				require.Empty(t, foreign, "another window pulls nothing of this view")

				if refused {
					// The pull is the owner's own and is admitted; what the host refuses is the rows of the type.
					gate.refuseType(owner, rig.target.Target.Type)
				}
				own, err := rig.ctrl.pullViewEvents(ctx, ids, since)
				require.NoError(t, err)
				if refused {
					for _, event := range own.Events {
						require.Empty(t, event.Records, "the owner that the host refuses is told no row of the page")
					}
					return
				}
				require.Equal(t, []string{view.ViewID + "/page/1"}, eventsOf(own.Events))
				require.Equal(t, []string{"r1", "r2"}, idsOf(own.Events[0].Records))
			})
		})
	}
}

// A window gives one slot of its views for a view that asks for the page, and gives it back once: the page is no view of its own.
func TestAViewThatAsksForThePageTakesOneSlotOfTheWindowAndGivesItBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1")
		_, ctx := rig.window(t)
		schemas := rig.ctrl.SchemaArm()
		schema := schemaViewBinding(rig.target.Target.Type, "")
		open := func() error {
			_, err := schemas.Open(ctx, schema, viewdata.Reader{})
			return err
		}
		view := rig.open(ctx, t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()
		require.Len(t, pagesOf(rig.eventsOf(t, view)), 1)
		for range viewdata.MaxWindowViews - 1 {
			require.NoError(t, open())
		}
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()), "the view and its page are one of the window's 256")

		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
		synctest.Wait()
		require.NoError(t, open(), "the view gave one slot back")
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()), "and no more")
	})
}

// Two audiences never share a page: an agent that reads the list that a window reads has an upstream of its own, and reads its own page.
func TestAnotherAudienceReadsAPageOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newPageRig(t, "r1")
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
		_, wctx := rig.window(t)
		agent := invocation.ForAgent("agent-session")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		windowView := rig.open(wctx, t, viewdata.FirstPage, viewdata.Projection{})
		agentView := rig.open(agent.Context(t.Context()), t, viewdata.FirstPage, viewdata.Projection{})
		synctest.Wait()

		require.EqualValues(t, 2, rig.reads.Load(), "a window and an agent never read one page")
		require.Equal(t, 2, rig.sessions())
		require.Len(t, pagesOf(rig.eventsOf(t, windowView)), 1)
		require.Len(t, pagesOf(rig.eventsOf(t, agentView)), 1)
	})
}
