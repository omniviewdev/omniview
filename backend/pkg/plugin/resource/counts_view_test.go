package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// countsRig is a host whose plugin serves Pods, which live in a namespace, and Nodes and Leases, and answers the count of a type that it is asked for one record of.
type countsRig struct {
	*audienceRig

	mu sync.Mutex
	// says is what the plugin says of a type, or of a type in one namespace ("type namespace"), and asked what it was asked, in order.
	says  map[string]resourcev2.Count
	fails map[string][]error
	asked []string
	// catalogs counts the reads of the plugin's catalog, and slow is how long each takes.
	catalogs atomic.Int32
	slow     atomic.Int64
	// hangs is a type that the plugin never answers for.
	hangs string
}

func exactly(n int) resourcev2.Count {
	return resourcev2.Count{Kind: "exact", Value: new(strconv.Itoa(n))}
}

func countsCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", "native::Pod")
	base := catalog.Types[0]
	catalog.Types = nil
	for _, typ := range []string{"native::Pod", "Node", "Lease"} {
		descriptor := base
		descriptor.Type, descriptor.DisplayName, descriptor.DefaultRepresentation = typ, typ, "native"
		descriptor.Capabilities = append(slices.Clone(base.Capabilities), resourcev2.Capability{
			Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityGapFree,
		})
		if typ == "native::Pod" {
			descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			for i := range descriptor.Capabilities {
				descriptor.Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny, Values: nil}}
			}
		}
		catalog.Types = append(catalog.Types, descriptor)
	}
	return catalog, nil
}

func newCountsRig(t *testing.T) *countsRig {
	t.Helper()
	r := &countsRig{says: make(map[string]resourcev2.Count), fails: make(map[string][]error)}
	r.audienceRig = newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		r.catalogs.Add(1)
		time.Sleep(time.Duration(r.slow.Load()))
		return countsCatalog(ctx, request)
	})
	r.provider.EnumerateFunc = func(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		var page resourcev2.SourcePage
		if request.Target.Type == r.hangs {
			<-ctx.Done()
			return page, ctx.Err()
		}
		key := []string{request.Target.Type}
		for _, constraint := range request.Target.Scope {
			if constraint.Values != nil {
				key = append(key, strings.Join(*constraint.Values, ","))
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		asked := strings.Join(key, " ")
		r.asked = append(r.asked, asked)
		if fails := r.fails[asked]; len(fails) != 0 {
			r.fails[asked] = fails[1:]
			return page, fails[0]
		}
		page.Records, page.Count, page.Consistency = []resourcev2.Record{}, r.says[asked], resourcev2.ConsistencyBestEffort
		page.Coverage = resourcev2.Coverage{Kind: "complete", Paths: []string{}, Reason: ""}
		return page, nil
	}
	return r
}

func (r *countsRig) questions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := slices.Sorted(slices.Values(r.asked))
	r.asked = nil
	return asked
}

func (r *countsRig) counts(ctx context.Context, t *testing.T, scope resourcev2.QueryScope, types ...string) viewdata.Opened {
	t.Helper()
	arm := r.ctrl.CountsArm()
	view, err := arm.Open(ctx, viewdata.CountsBinding{Plugin: "p1", Connection: "conn-1", Types: types, Scope: scope}, viewdata.Reader{})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(ctx, view.ViewID))
	return view
}

// told is the last answer that a view was told, as text and in the order of the text: the type, and its number ("~" for an estimate) or its reason.
func (r *countsRig) told(t *testing.T, view viewdata.Opened) []string {
	t.Helper()
	settle()
	var rows []string
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		if event.Counts == nil {
			continue
		}
		rows = nil
		for _, row := range event.Counts.Rows {
			text := string(row.Reason)
			if row.Count != nil {
				text = strconv.FormatInt(*row.Count, 10)
			}
			if row.Approximate {
				text = "~" + text
			}
			rows = append(rows, row.Type+" "+text)
		}
	}
	slices.Sort(rows)
	return rows
}

// settle lets the changes gather for as long as the owner lets them.
func settle() {
	synctest.Wait()
	time.Sleep(2 * countsInterval)
	synctest.Wait()
}

func podsIn(target resourcev2.ReadTarget, names ...string) []resourcev2.SourceObservation {
	rows := make([]resourcev2.SourceObservation, len(names))
	for i, name := range names {
		namespace, _, _ := strings.Cut(name, "/")
		record := sourceTestRecord(target, name, "")
		record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
		rows[i] = resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
	}
	return rows
}

// The host holds the Pods, for a page here and for the graph in the app: the sidebar's count is the size of what it holds, follows it, and asks the plugin nothing.
func TestACountIsTheSizeOfTheSessionThatHoldsTheTypeAndFollowsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		_, page := rig.window(t)
		_, sidebar := rig.window(t)
		rig.open(page, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		view := rig.counts(sidebar, t, nil, "native::Pod")
		require.Equal(t, []string{"native::Pod loading"}, rig.told(t, view), "a list that is being read has no number yet, and nobody asks for one")

		answer(opens[0], podsIn(opens[0].request.Target, "a/1", "a/2", "b/1")...)
		require.Equal(t, []string{"native::Pod 3"}, rig.told(t, view))
		upserted(opens[0], podsIn(opens[0].request.Target, "c/1")[0])
		require.Equal(t, []string{"native::Pod 4"}, rig.told(t, view))
		require.Empty(t, rig.questions())
		opens, _ = rig.provider.drain()
		require.Empty(t, opens, "a count opens no stream")
	})
}

// A few namespaces are counted in the list of every namespace, together, and the kinds that live in no namespace are counted whole beside them.
func TestTheNamespacesOfAChoiceAreCountedInTheListOfEveryNamespace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		answer(opens[0], podsIn(opens[0].request.Target, "a/1", "a/2", "b/1", "c/1", "d/1", "d/2")...)
		view := rig.counts(ctx, t, resourcev2.QueryScope{oneOfScope("namespace", "a", "b", "d")}, "native::Pod", "Node")
		require.Equal(t, []string{"Node 60", "native::Pod 5"}, rig.told(t, view))
		upserted(opens[0], podsIn(opens[0].request.Target, "c/2")[0])
		require.Equal(t, []string{"Node 60", "native::Pod 5"}, rig.told(t, view))
		upserted(opens[0], podsIn(opens[0].request.Target, "b/2")[0])
		require.Equal(t, []string{"Node 60", "native::Pod 6"}, rig.told(t, view))
		require.Equal(t, []string{"Node"}, rig.questions())
	})
}

// A type that nobody holds is asked for once, whoever reads the count, and an estimate says that it is one. When a page opens the type, its size takes over, and it stays when the page goes.
func TestATypeThatNobodyHoldsIsAskedForOnceUntilAPageHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.ctrl.sources.maxIdle = 0
		rig.says["native::Pod"] = resourcev2.Count{Kind: "estimate", Value: new("89")}
		rig.says["Node"] = exactly(0)
		_, ctx := rig.window(t)
		_, other := rig.window(t)
		view, again := rig.counts(ctx, t, nil, "native::Pod", "Node"), rig.counts(other, t, nil, "Node", "native::Pod")
		require.Equal(t, []string{"Node 0", "native::Pod ~89"}, rig.told(t, view))
		require.Equal(t, []string{"Node 0", "native::Pod ~89"}, rig.told(t, again))
		require.Equal(t, []string{"Node", "native::Pod"}, rig.questions())

		page := rig.open(ctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Equal(t, []string{"Node 0", "native::Pod ~89"}, rig.told(t, view), "the estimate stays while the list is read")
		answer(opens[0], podsIn(opens[0].request.Target, "a/1", "a/2")...)
		require.Equal(t, []string{"Node 0", "native::Pod 2"}, rig.told(t, view))
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", page.ViewID))
		require.Equal(t, []string{"Node 0", "native::Pod 2"}, rig.told(t, view))
		require.Empty(t, rig.questions())

		rig.says["native::Pod"] = exactly(7)
		time.Sleep(viewdata.AnswerRefreshInterval)
		require.NoError(t, rig.ctrl.CountsArm().Refresh(ctx, view.ViewID))
		require.Equal(t, []string{"Node 0", "native::Pod 7"}, rig.told(t, view), "a reader that asks again is told what the plugin says now")
	})
}

// A plugin counts one namespace without reading it, and several only by reading them: a choice that no list holds is the sum of one question for each.
func TestAChoiceOfNamespacesThatNobodyHoldsIsTheSumOfOneQuestionForEach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["native::Pod a"], rig.says["native::Pod b"], rig.says["native::Pod c"] = exactly(1), resourcev2.Count{Kind: "estimate", Value: new("20")}, exactly(300)
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, resourcev2.QueryScope{oneOfScope("namespace", "a", "b", "c")}, "native::Pod")
		require.Equal(t, []string{"native::Pod ~321"}, rig.told(t, view))
		require.Equal(t, []string{"native::Pod a", "native::Pod b", "native::Pod c"}, rig.questions())
	})
}

// Each type has its own word: one that may not be listed, one that the connection does not serve, one that the plugin cannot count and one that it could count only at the second try.
func TestATypeWithNoNumberSaysWhyBesideTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.fails["native::Pod"] = []error{resourcev2.NewError("FORBIDDEN", "no")}
		rig.fails["Node"] = []error{resourcev2.NewError("UNAVAILABLE", "not now")}
		rig.says["Node"], rig.says["Lease"] = exactly(60), resourcev2.Count{Kind: "unknown", Value: nil}
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "native::Pod", "Node", "Lease", "Gone")
		require.Equal(t, []string{"Gone unavailable", "Lease unavailable", "Node unavailable", "native::Pod noAccess"}, rig.told(t, view))
		time.Sleep(countsRetry)
		require.Equal(t, []string{"Gone unavailable", "Lease unavailable", "Node 60", "native::Pod noAccess"}, rig.told(t, view))
		require.Equal(t, []string{"Lease", "Node", "Node", "native::Pod"}, rig.questions(), "a refusal is not asked about again")
	})
}

// A plugin that is out for longer than a few tries is asked again until it answers, less and less often. A question that it never answers takes no place from the others for long.
func TestAPluginThatIsOutIsAskedUntilItAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"], rig.hangs = exactly(60), "Lease"
		for range 10 {
			rig.fails["Node"] = append(rig.fails["Node"], resourcev2.NewError("UNAVAILABLE", "not now"))
		}
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "Node", "Lease")
		require.Equal(t, []string{"Lease loading", "Node unavailable"}, rig.told(t, view))
		time.Sleep(countsAskLimit)
		require.Equal(t, []string{"Lease unavailable", "Node unavailable"}, rig.told(t, view))
		time.Sleep(10 * countsRetryMost)
		require.Equal(t, []string{"Lease unavailable", "Node 60"}, rig.told(t, view))
		require.Len(t, rig.questions(), 11)
	})
}

// A limit may pass: a cluster that throttles for a moment is said in the same words as an answer that will never fit. It is asked a few times, further apart
// each time, and then no more.
func TestAQuestionOverALimitIsAskedAFewTimesAndThenNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		for range 10 {
			rig.fails["Node"] = append(rig.fails["Node"], resourcev2.NewError("RESOURCE_LIMIT", "too large"))
		}
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "Node")
		require.Equal(t, []string{"Node unavailable"}, rig.told(t, view))
		time.Sleep(10 * countsRetryMost)
		require.Equal(t, []string{"Node", "Node", "Node", "Node"}, rig.questions())
		require.Equal(t, []string{"Node unavailable"}, rig.told(t, view))
	})
}

func TestACountOfAClusterThatThrottledForAMomentIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		for range 2 {
			rig.fails["Node"] = append(rig.fails["Node"], resourcev2.NewError("RESOURCE_LIMIT", "throttled"))
		}
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "Node")
		require.Equal(t, []string{"Node unavailable"}, rig.told(t, view))
		time.Sleep(countsRetryMost)
		require.Equal(t, []string{"Node 60"}, rig.told(t, view))
	})
}

// A host that is only busy answers with the same code, and is asked until it answers.
func TestAQuestionThatFoundTheHostBusyIsAskedUntilItAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		for range 6 {
			rig.fails["Node"] = append(rig.fails["Node"], apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "saturated")))
		}
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "Node")
		require.Equal(t, []string{"Node unavailable"}, rig.told(t, view))
		time.Sleep(5 * countsRetryMost)
		require.Equal(t, []string{"Node 60"}, rig.told(t, view))
	})
}

// A busy list costs the plugin nothing: its changes are counted without a read of the catalog and with no new question about the types that nobody holds. That holds from the start,
// where the catalog may take longer than the changes take to come.
func TestTheChangesOfABusyListAreCountedFromWhatTheHostHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		answer(opens[0], podsIn(opens[0].request.Target, "a/0")...)
		rig.slow.Store(int64(3 * countsInterval))
		before := rig.catalogs.Load()
		view := rig.counts(ctx, t, nil, "native::Pod", "Node")
		change := func(from, to int) {
			for i := from; i < to; i++ {
				upserted(opens[0], podsIn(opens[0].request.Target, "a/"+strconv.Itoa(i))[0])
				time.Sleep(countsInterval / 5)
			}
		}
		change(1, 101)
		require.NotEmpty(t, rig.told(t, view))
		require.Equal(t, []string{"Node 60", "native::Pod 101"}, rig.told(t, view))
		change(101, 201)
		require.Equal(t, []string{"Node 60", "native::Pod 201"}, rig.told(t, view))
		require.LessOrEqual(t, rig.catalogs.Load()-before, int32(2))
		require.Equal(t, []string{"Node"}, rig.questions())
	})
}

// A list that was read once beside one that is followed is the older of the two, though its scope is the very one that is counted.
func TestAListThatIsFollowedIsCountedBeforeOneThatWasReadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		_, ctx := rig.window(t)
		scope := resourcev2.QueryScope{oneOfScope("namespace", "a")}
		once := rig.request
		once.Updates, once.Target.Scope = "none", scope
		old, err := rig.ctrl.openView(ctx, "p1", once)
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.syncView(ctx, "p1", old.ViewID))
		synctest.Wait()
		opens, _ := rig.provider.drain()
		answer(opens[0], podsIn(opens[0].request.Target, "a/1")...)
		view := rig.counts(ctx, t, scope, "native::Pod")
		require.Equal(t, []string{"native::Pod 1"}, rig.told(t, view))
		rig.open(ctx, t)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		answer(opens[0], podsIn(opens[0].request.Target, "a/1", "a/2", "b/1")...)
		require.Equal(t, []string{"native::Pod 2"}, rig.told(t, view))
	})
}

// A refusal is newer than what the plugin said before it: when the page that was refused closes, the plugin is asked again.
func TestARefusalIsNotUndoneByAnOlderAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.ctrl.sources.maxIdle = 0
		rig.says["native::Pod"] = exactly(89)
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "native::Pod")
		require.Equal(t, []string{"native::Pod 89"}, rig.told(t, view))
		page := rig.open(ctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		sourceSend(opens[0].stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "no"}})
		require.Equal(t, []string{"native::Pod noAccess"}, rig.told(t, view))
		rig.fails["native::Pod"] = []error{resourcev2.NewError("FORBIDDEN", "no")}
		rig.questions()
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", page.ViewID))
		require.Equal(t, []string{"native::Pod noAccess"}, rig.told(t, view))
		require.Equal(t, []string{"native::Pod"}, rig.questions())
	})
}

// countsRefusal is a host that lets nobody read one type.
type countsRefusal struct{ typ string }

func (a countsRefusal) Authorize(_ invocation.Principal, _ string, target invocation.Target) error {
	if target.ResourceType == a.typ {
		return errDeliveryHidden
	}
	return nil
}

func TestATypeThatTheHostRefusesIsNotCountedThoughTheHostHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		_, ctx := rig.window(t)
		rig.open(ctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		answer(opens[0], podsIn(opens[0].request.Target, "a/1")...)
		synctest.Wait()
		rig.ctrl.boundary = invocation.NewBoundary(countsRefusal{typ: "native::Pod"})
		view := rig.counts(ctx, t, nil, "native::Pod", "Node")
		require.Equal(t, []string{"Node 60", "native::Pod noAccess"}, rig.told(t, view))
	})
}

// The counts of a connection that is configured again are not those of the one before: they are taken back, and read again from its catalog.
func TestTheCountsOfAConnectionThatIsConfiguredAgainAreReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCountsRig(t)
		rig.says["Node"] = exactly(60)
		_, ctx := rig.window(t)
		view := rig.counts(ctx, t, nil, "Node")
		require.Equal(t, []string{"Node 60"}, rig.told(t, view))
		rig.says["Node"] = exactly(3)
		require.NoError(t, rig.ctrl.invalidateProfileRoutes("p1", []string{"conn-1"}))
		_, err := rig.ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: rig.target.Target.Route, Type: "Node", Representation: "native", Scope: nil})
		require.NoError(t, err)
		require.Equal(t, []string{"Node 3"}, rig.told(t, view))
	})
}

// A type that the graph lists is not asked for: right after connecting the host would ask the plugin for each of them as it opens its list. One whose list it is refused is asked for.
func TestATypeThatTheGraphIsAboutToListIsNotAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		var asked []string
		rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			asked = append(asked, request.Target.Type)
			return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "no")
		}
		rig.ingest.connectionReady("p1", "conn-1")
		_, ctx := windowScope(t, rig.ctrl)
		arm := rig.ctrl.CountsArm()
		view, err := arm.Open(ctx, viewdata.CountsBinding{Plugin: "p1", Connection: "conn-1", Types: []string{"pods", "nodes"}, Scope: nil}, viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, view.ViewID))
		nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
		settle()
		events, ok := rig.ctrl.emitter.(*recordingEmitter)
		require.True(t, ok)
		counts := &countsRig{audienceRig: &audienceRig{ctrl: rig.ctrl, events: events}}
		require.Equal(t, []string{"nodes loading", "pods loading"}, counts.told(t, view))
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", ingestNodeName("node-1"), nil))
		require.Equal(t, []string{"nodes loading", "pods 1"}, counts.told(t, view))
		require.Empty(t, asked)
		sourceSend(nodes.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "no"}})
		require.Equal(t, []string{"nodes noAccess", "pods 1"}, counts.told(t, view))
	})
}
