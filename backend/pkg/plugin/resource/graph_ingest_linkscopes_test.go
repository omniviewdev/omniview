package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a listing says of what it does not name. A whole one says that it is not there; any other says nothing of it: what was seen stays, and the reader is told that it may not be all.

func TestAListingIsWholeOnlyWhenNothingWasLeftOutOfIt(t *testing.T) {
	for name, tc := range map[string]struct {
		exhaustive, uncertain bool
		ended                 error
		want                  bool
	}{
		"everything was enumerated":                        {true, false, nil, true},
		"the plugin listed only part":                      {false, false, nil, false},
		"a row is one that the session does not vouch for": {true, true, nil, false},
		"part, with such a row":                            {false, true, nil, false},
		"the listing was cancelled":                        {true, false, context.Canceled, false},
		"another session took its place":                   {true, false, errSourceReadTransition, false},
		"the plugin refused it":                            {true, false, errSourceReadDenied, false},
		"the session failed":                               {true, false, errSourceReadClosed, false},
	} {
		assert.Equal(t, tc.want, wholeListing(tc.exhaustive, tc.uncertain, tc.ended), name)
	}
}

func TestAScopeIsAskedForByTheSessionThatListsIt(t *testing.T) {
	typed := func(scopes ingestScopes, identity ...string) *ingestType {
		return &ingestType{scopes: scopes, identity: identity}
	}
	whole := ingestScopes{mode: ingestScopeWhole}
	finite := ingestScopes{mode: ingestScopeFinite, keys: []string{"ns=a", "ns=b"}}
	member := ingestScopes{mode: ingestScopeMember, selected: map[string][]string{"region": {"east", "north"}}}
	for name, tc := range map[string]struct {
		typ   *ingestType
		scope string
		want  bool
	}{
		"every scope is listed":                        {typed(whole, "ns"), "ns=any", true},
		"a type that has no scope":                     {typed(whole), "", true},
		"a scope of a type that has none now":          {typed(whole), "ns=a", false},
		"one of a list":                                {typed(finite, "ns"), "ns=b", true},
		"none of the list":                             {typed(finite, "ns"), "ns=c", false},
		"a region that is selected":                    {typed(member, "region", "zone"), "region=east&zone=any", true},
		"a region that is not":                         {typed(member, "region", "zone"), "region=south&zone=any", false},
		"a zone that names no region":                  {typed(member, "region", "zone"), "zone=any", false},
		"a dimension that identifies nothing any more": {typed(member, "region", "zone"), "region=east&rack=any", false},
		"a scope that is none":                         {typed(whole, "ns"), "%", false},
	} {
		assert.Equal(t, tc.want, tc.typ.asks(tc.scope), name)
	}
}

// regionsAndZones makes pods a type listed region by region of some regions, with a zone that only its members name, so that a scope of it comes and goes with them.
func regionsAndZones(rig *ingestRig, regions ...string) {
	catalog := rig.provider.currentCatalog()
	rig.provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		result, err := catalog(ctx, req)
		for i := range result.Types {
			typ := &result.Types[i]
			if typ.Type != "pods" {
				continue
			}
			typ.IdentityDimensions, typ.QueryDimensions = ingestDimensions([]string{"region", "zone"}), ingestDimensions([]string{"region", "zone"})
			for j := range typ.Capabilities {
				typ.Capabilities[j].Scope = resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeOneOf, Values: &regions}, {Dimension: "zone", Match: resourcev2.ScopeAny}}
			}
		}
		return result, err
	})
}

func TestATypeIsListedEverywhereOnlyWhereNoScopeOfItIsLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := newZonesRig(t, false)
		source := graphLinkSource{ingest: z.ingest}
		assert.False(t, source.ListsEverywhere("p1", "conn-1", "pods"), "some regions only")
		assert.True(t, source.ListsEverywhere("p1", "conn-1", "gadgets"))
		assert.False(t, source.ListsEverywhere("p1", "conn-1", "no-such-type"))
		assert.False(t, source.ListsEverywhere("p1", "no-such-connection", "gadgets"))
	})
}

// zonesRig is an ingest that follows pods by the zones that they name, in time that a test lets pass, with what a reader of their keys finds.
type zonesRig struct {
	*ingestRig

	t        *testing.T
	index    *links.Index
	recorded bool
	pods     scriptedSourceOpen
	// slept is how long the machine slept, in nanoseconds.
	slept *atomic.Int64
}

// sleepingClock is the clock of a machine that sleeps: the time of day goes on, and what waits does not.
type sleepingClock struct {
	ingestSystemClock

	slept *atomic.Int64
}

func (c sleepingClock) Now() time.Time { return time.Now().Round(0).Add(time.Duration(c.slept.Load())) }

func newZonesRig(t *testing.T, recorded bool) *zonesRig {
	t.Helper()
	rig, index := newLinksRig(t)
	slept := new(atomic.Int64)
	rig.ingest.clock = sleepingClock{slept: slept}
	regionsAndZones(rig, "east")
	rig.settings.enabled.Store(recorded)
	rig.ingest.connectionReady("p1", "conn-1")
	return &zonesRig{ingestRig: rig, t: t, index: index, recorded: recorded, pods: rig.open(t, "pods"), slept: slept}
}

func (z *zonesRig) pod(name, zone string) resourcev2.SourceObservation {
	return z.podIn(name, "east", zone)
}

func (z *zonesRig) podIn(name, region, zone string) resourcev2.SourceObservation {
	row := ingestObservation(z.pods, name, "uid-"+name, keyedBody(map[string]string{"groups": groupA}), nil)
	row.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "region", Value: region}, {Dimension: "zone", Value: zone}}
	return row
}

func (z *zonesRig) lists(enumeration string, pods ...resourcev2.SourceObservation) {
	ingestSnapshot(z.pods, enumeration, pods...)
	synctest.Wait()
}

// changes sends one frame, and gives the source time to list the type again when it is to.
func (z *zonesRig) changes(enumeration string, gone []resourcev2.SourceObservation, pods ...resourcev2.SourceObservation) {
	var changes []resourcev2.SourceChange
	for i := range gone {
		reference := gone[i].Record.Reference
		changes = append(changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &reference})
	}
	for i := range pods {
		changes = append(changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &pods[i]})
	}
	var coverage *resourcev2.SourceCoverage
	if enumeration != "" {
		coverage = &resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}
	}
	sourceSend(z.pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes, Coverage: coverage}})
	z.pass(time.Second)
}

func (z *zonesRig) pass(by time.Duration) {
	time.Sleep(by)
	synctest.Wait()
}

// loses ends the session as one that lost its server, and opened is the one that takes its place.
func (z *zonesRig) loses() {
	sourceSend(z.pods.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	synctest.Wait()
}

func (z *zonesRig) opened() { z.pods = z.open(z.t, "pods") }

// found is what a reader finds of the pods that carry the key, and whether it is told that they are all there are.
func (z *zonesRig) found() ([]string, bool) {
	state, _ := z.index.State("p1", "conn-1", "pods")
	source := z.ingest.connection("p1", "conn-1").sources["pods"]
	var names []string
	for _, hit := range groupHits(z.index, groupA) {
		units, observing := source.observing()
		read := !z.recorded && graphLinkSource{ingest: z.ingest}.LiveOnly("p1", "conn-1", "pods") || z.recorded && (!observing || slices.Contains(units, hit.Scope))
		if state.Shown() && read {
			names = append(names, hit.Name)
		}
	}
	slices.Sort(names)
	return names, state.Complete()
}

func (z *zonesRig) finds(all bool, names ...string) {
	z.t.Helper()
	found, complete := z.found()
	assert.Equal(z.t, names, found)
	assert.Equal(z.t, all, complete, "whether they are all")
}

// requireHistoryClosesNothing fails when a listing of the pods closed what it did not name in the history: the scopes are those the members name, so that none may.
func (z *zonesRig) requireHistoryClosesNothing() {
	z.t.Helper()
	for _, end := range z.sink.of("end", "pods") {
		require.False(z.t, end.complete)
	}
}

func bothWays(t *testing.T, run func(t *testing.T, recorded bool)) {
	t.Helper()
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded=%v", recorded), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { run(t, recorded) })
		})
	}
}

const (
	listedWhole = resourcev2.EnumerationExhausted
	listedPart  = resourcev2.EnumerationPartial
)

// A linked resource is found, or the reader is told that not all is known.
func TestALinkedResourceIsNeverMissingWithoutAWord(t *testing.T) {
	for name, tc := range map[string]struct {
		run  func(z *zonesRig)
		all  bool
		want []string
	}{
		"a zone that emptied, and was left out of a listing, is used again": {func(z *zonesRig) {
			two := z.pod("two", "b")
			z.lists(listedWhole, z.pod("one", "a"), two)
			z.changes("", []resourcev2.SourceObservation{two})
			z.changes("", nil, z.pod("three", "c"))
			z.changes("", nil, z.pod("four", "b"))
		}, true, []string{"four", "one", "three"}},
		"a pod goes as one comes in a zone that was never seen": {func(z *zonesRig) {
			one := z.pod("one", "a")
			z.lists(listedWhole, one, z.pod("two", "a"))
			z.changes("", []resourcev2.SourceObservation{one}, z.pod("three", "z"))
		}, true, []string{"three", "two"}},
		"a zone is empty when the session is back": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.loses()
			z.opened()
			z.lists(listedWhole, z.pod("one", "a"))
		}, true, []string{"one"}},
		"a pod went while the session was lost": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "a"))
			z.loses()
			z.opened()
			z.lists(listedWhole, z.pod("one", "a"))
		}, true, []string{"one"}},
		"the session lists only part from now on": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.changes(listedPart, nil, z.pod("three", "a"))
		}, false, []string{"one", "three", "two"}},
		"and then everything again": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.changes(listedPart, nil, z.pod("three", "a"))
			z.changes(listedWhole, nil, z.pod("four", "a"))
		}, true, []string{"four", "one", "three", "two"}},
		"the session is lost and not back": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.loses()
		}, false, []string{"one", "two"}},
		"the session that is back lists only part": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.loses()
			z.opened()
			z.lists(listedPart, z.pod("one", "a"))
		}, false, []string{"one", "two"}},
		"the first listing is of part": {func(z *zonesRig) {
			z.lists(listedPart, z.pod("one", "a"))
		}, false, []string{"one"}},
		"two sessions, the first lost in the middle of its listing": {func(z *zonesRig) {
			z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
			z.loses()
			z.opened()
			sourceSend(z.pods.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: z.pods.request.Mode}})
			sourceSend(z.pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{z.pod("three", "c")}}})
			z.loses()
			z.opened()
			z.lists(listedWhole, z.pod("two", "b"))
		}, true, []string{"two"}},
	} {
		t.Run(name, func(t *testing.T) {
			bothWays(t, func(t *testing.T, recorded bool) {
				z := newZonesRig(t, recorded)
				tc.run(z)
				z.finds(tc.all, tc.want...)
				z.requireHistoryClosesNothing()
			})
		})
	}
}

func TestAFirstListingShowsNoLinkedResource(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		sourceSend(z.pods.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: z.pods.request.Mode}})
		sourceSend(z.pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{z.pod("one", "a")}}})
		synctest.Wait()
		z.finds(false)
	})
}

// What a listing that was not whole left out stays for ten minutes from the first such listing, and no longer, however many follow.
func TestWhatAPartialListingLeftOutGoesTenMinutesAfterTheFirst(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
		again := func() {
			z.loses()
			z.opened()
			z.lists(listedPart, z.pod("one", "a"))
		}
		again()
		z.pass(graphKeysUnsureBound / 2)
		z.finds(false, "one", "two")
		again()
		z.pass(graphKeysUnsureBound/2 - time.Minute)
		z.finds(false, "one", "two")
		z.pass(time.Minute)
		z.finds(false, "one")

		// A whole listing in between ends the wait: the next one that is not whole starts another.
		z.loses()
		z.opened()
		z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
		z.pass(graphKeysUnsureBound)
		z.finds(true, "one", "two")
		again()
		z.pass(graphKeysUnsureBound - time.Minute)
		z.finds(false, "one", "two")
		z.pass(time.Minute)
		z.finds(false, "one")
		z.requireHistoryClosesNothing()
	})
}

func TestWhatWasSeenBeforeASessionThatNeverComesBackGoesAfterTenMinutes(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"))
		z.provider.refusing(func(resourcev2.SourceOpenRequest) error { return errors.New("the server does not answer") })
		z.loses()
		z.pass(graphKeysUnsureBound - time.Second)
		z.finds(false, "one")
		z.pass(time.Second)
		z.finds(false)
		assert.Empty(t, groupHits(z.index, groupA), "and the index holds none of it")
	})
}

// A plugin that refuses the type says that the person may not read it: what was seen goes with the refusal.
func TestWhatThePluginRefusesGoesAtOnce(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"))
		z.provider.refusing(func(resourcev2.SourceOpenRequest) error { return resourcev2.NewError("FORBIDDEN", "no") })
		z.loses()
		z.pass(5 * time.Second)
		assert.Empty(t, groupHits(z.index, groupA))
		z.finds(false)
	})
}

func TestWhatARemovedConnectionHeldGoesAtOnce(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"))
		z.loses()
		z.ingest.connectionRemoved("p1", "conn-1", "one")
		synctest.Wait()
		assert.Empty(t, z.index.States(nil))
	})
}

// A catalog that changed has another source follow the type. What it lists too stays until it has, and a region that it does not ask for goes at once.
func TestASourceThatTakesTheTypeOverKeepsWhatItAsksForToo(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded=%v", recorded), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, index := newLinksRig(t)
				rig.ingest.clock = ingestSystemClock{}
				plain := rig.provider.currentCatalog()
				regionsAndZones(rig, "east", "west")
				rig.settings.enabled.Store(recorded)
				rig.ingest.connectionReady("p1", "conn-1")
				z := &zonesRig{ingestRig: rig, t: t, index: index, recorded: recorded, pods: rig.open(t, "pods")}
				z.lists(listedWhole, z.podIn("one", "east", "a"), z.podIn("two", "west", "a"))
				z.finds(true, "one", "two")

				var seen [][]string
				index.OnChange(func(links.Change) {
					names := []string{}
					for _, hit := range groupHits(index, groupA) {
						names = append(names, hit.Name)
					}
					slices.Sort(names)
					seen = append(seen, names)
				})
				rig.provider.setCatalog(plain)
				regionsAndZones(rig, "east")
				rig.provider.mu.Lock()
				rig.provider.revision = "r2"
				rig.provider.mu.Unlock()
				rig.ctrl.Registry().Invalidate("p1", "conn-1")
				rig.ingest.catalogObserved("p1", resourcev2.AccessRoute{Connection: "conn-1"}, "r2")
				z.opened()
				synctest.Wait()

				z.finds(false, "one")
				require.NotEmpty(t, seen)
				for _, names := range seen {
					assert.Contains(t, names, "one", "at no moment did it go")
				}
				z.lists(listedWhole, z.podIn("three", "east", "b"))
				z.finds(true, "three")
			})
		})
	}
}

// cancelledFeed cancels the source as the last members of a listing are given.
type cancelledFeed struct {
	*links.Index
	at     string
	cancel func()
	ends   []bool
}

func (f *cancelledFeed) Part(source graphextract.KeySource, unit string, members []graphextract.KeyMember) {
	f.Index.Part(source, unit, members)
	if f.cancel != nil && slices.ContainsFunc(members, func(member graphextract.KeyMember) bool { return member.Name == f.at }) {
		f.cancel()
	}
}

func (f *cancelledFeed) End(source graphextract.KeySource, whole bool, listed time.Time) {
	f.ends = append(f.ends, whole)
	f.Index.End(source, whole, listed)
}

func TestAListingThatIsCancelledAtItsLastScopeClosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := newZonesRig(t, false)
		z.lists(listedWhole, z.pod("one", "a"), z.pod("two", "b"))
		feed := &cancelledFeed{Index: z.index, at: "three"}
		z.ingest.SetKeyFeed(feed)
		z.loses()
		z.opened()
		source := z.ingest.connection("p1", "conn-1").sources["pods"]
		var held []int
		feed.cancel = func() {
			source.cancel()
			z.index.OnChange(func(links.Change) { held = append(held, len(groupHits(z.index, groupA))) })
		}
		z.lists(listedWhole, z.pod("three", "z"))

		assert.NotContains(t, feed.ends, true)
		require.NotEmpty(t, held)
		assert.Equal(t, 3, held[0], "the listing ended, and what it did not name was there")
	})
}

// A scope that empties and is used again is followed from what the session holds, and lists nothing.
func TestThreeHundredScopesThatEmptyAndRefillAreNoStorm(t *testing.T) {
	const zones = 300
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		listings := &countedFeed{Index: z.index}
		z.ingest.SetKeyFeed(listings)
		pods := make([]resourcev2.SourceObservation, zones)
		names := make([]string, zones)
		for i := range pods {
			names[i] = fmt.Sprintf("pod-%03d", i)
			pods[i] = z.pod(names[i], fmt.Sprintf("z%03d", i))
		}
		// More than a frame holds.
		sourceSend(z.pods.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: z.pods.request.Mode}})
		for part := range slices.Chunk(pods, 100) {
			sourceSend(z.pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: part}})
			synctest.Wait()
		}
		sourceSend(z.pods.stream, sourceBoundary(listedWhole))
		synctest.Wait()
		require.Equal(t, 1, listings.ends)
		for i := range pods {
			z.changes("", pods[i:i+1])
			z.changes("", nil, pods[i])
		}
		z.finds(true, names...)
		assert.Equal(t, 1, listings.ends, "one for one, nothing is listed again")

		for part := range slices.Chunk(pods, 100) {
			z.changes("", part)
		}
		z.finds(true)
		z.changes("", nil, z.pod("new", "never-seen"))
		assert.Equal(t, 2, listings.ends, "a scope that was never seen has the type listed once")
		for part := range slices.Chunk(pods, 100) {
			z.changes("", nil, part...)
		}
		z.finds(true, append([]string{"new"}, names...)...)
		assert.Equal(t, 2, listings.ends, "and three hundred that the listing left out are used again at once with none")
		z.requireHistoryClosesNothing()
	})
}

type countedFeed struct {
	*links.Index
	ends int
}

func (f *countedFeed) End(source graphextract.KeySource, whole bool, listed time.Time) {
	if source.Type == "pods" {
		f.ends++
	}
	f.Index.End(source, whole, listed)
}

// What the session says of how much of the type it lists is told to the index of keys. The history is written what it was before: nothing for a part, and nothing for the whole after it.
func TestASessionThatListsAllAgainWritesNothingToTheHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := newZonesRig(t, true)
		z.lists(listedWhole, z.pod("one", "a"))
		before := len(z.sink.all())
		z.changes(listedPart, nil)
		z.changes(listedWhole, nil)
		z.finds(true, "one")
		assert.Len(t, z.sink.all(), before)
	})
}

// settledFeed looks at what the connection holds as the feed settles.
type settledFeed struct {
	*links.Index
	settling func()
}

func (f settledFeed) Settle(plugin, connection, typ string) {
	f.settling()
	f.Index.Settle(plugin, connection, typ)
}

// A whole listing and a loss that come as the wait is over begin another wait: neither ends in the middle of the one that settles.
func TestAWaitThatIsOverSettlesBeforeAnotherBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := newZonesRig(t, false)
		held := z.ingest.connection("p1", "conn-1")
		settled := 0
		z.ingest.SetKeyFeed(settledFeed{Index: z.index, settling: func() {
			settled++
			assert.False(t, held.unsureMu.TryLock())
		}})
		z.lists(listedPart, z.pod("one", "a"))
		z.pass(graphKeysUnsureBound)
		assert.Equal(t, 1, settled)
	})
}

// answersAs has the catalog of the connection name another environment, or say more or less of the same one, and waits for the source that follows the pods then.
func (z *zonesRig) answersAs(revision string, environment []resourcev2.EnvironmentIdentity) {
	z.t.Helper()
	catalog := z.provider.currentCatalog()
	z.provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		result, err := catalog(ctx, req)
		for i := range result.Types {
			result.Types[i].Environment = environment
		}
		return result, err
	})
	z.provider.mu.Lock()
	z.provider.revision = revision
	z.provider.mu.Unlock()
	z.ctrl.Registry().Invalidate("p1", "conn-1")
	z.ingest.catalogObserved("p1", resourcev2.AccessRoute{Connection: "conn-1"}, revision)
	z.opened()
	synctest.Wait()
}

// The same connection answers as another cluster or account: nothing of the one before is a resource of it, and a wait that ran for that one is none of the new one's.
func TestAnotherEnvironmentKeepsNothingOfTheOneBefore(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedPart, z.pod("old", "a"))
		z.pass(graphKeysUnsureBound - time.Minute)
		z.answersAs("r2", ingestTestEnvironment("uid-2"))
		assert.Empty(t, groupHits(z.index, groupA))

		z.lists(listedPart, z.pod("one", "a"), z.pod("two", "b"))
		z.loses()
		z.opened()
		z.lists(listedPart, z.pod("one", "a"))
		z.pass(graphKeysUnsureBound - time.Minute)
		z.finds(false, "one", "two")
		z.pass(time.Minute)
		z.finds(false, "one")
	})
}

// A cluster that says one more thing of what it is stays the same one, and one that shares the authority of another, as clusters made on one machine do, is another.
func TestTheSameEnvironmentThatSaysMoreOfItselfKeepsItsLinks(t *testing.T) {
	identities := func(cluster string) []resourcev2.EnvironmentIdentity {
		return []resourcev2.EnvironmentIdentity{
			{Scheme: "cluster", ID: cluster, Strength: resourcev2.EnvironmentStrong, Exclusive: true},
			{Scheme: "authority", ID: "shared", Strength: resourcev2.EnvironmentStrong},
		}
	}
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"))
		z.answersAs("r2", identities("uid-1"))
		z.finds(false, "one")
		z.lists(listedWhole, z.pod("one", "a"))
		z.finds(true, "one")
		z.answersAs("r3", identities("uid-2"))
		assert.Empty(t, groupHits(z.index, groupA))
	})
}

// Who opens the machine in the morning does not find what was there the evening before.
func TestTheTenMinutesGoOnWhileTheMachineSleeps(t *testing.T) {
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"))
		z.provider.refusing(func(resourcev2.SourceOpenRequest) error { return errors.New("the server does not answer") })
		z.loses()
		z.pass(time.Minute)
		z.finds(false, "one")
		z.slept.Store(int64(8 * time.Hour))
		z.pass(graphKeysUnsureLook)
		z.finds(false)
	})
}

// A session that goes on, and says that it lists only part from now on, does not name what it cannot read any more. What it said since says which scopes it still reads.
func TestAScopeThatARunningSessionSaysNothingOfAnyMoreGoesAfterTenMinutes(t *testing.T) {
	part := func(limitation string) *resourcev2.SourceCoverage {
		return &resourcev2.SourceCoverage{Enumeration: listedPart, Consistency: resourcev2.ConsistencyBestEffort, Limitations: []string{limitation}}
	}
	says := func(z *zonesRig, coverage *resourcev2.SourceCoverage, pod resourcev2.SourceObservation) {
		sourceSend(z.pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
			Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &pod}}, Coverage: coverage,
		}})
		z.pass(time.Second)
	}
	for name, tc := range map[string]struct {
		run  func(z *zonesRig)
		all  bool
		want []string
	}{
		"one that it named stays, with all that it holds of it": {func(*zonesRig) {}, false, []string{"one", "quiet"}},
		"one that it names later too": {func(z *zonesRig) {
			z.changes("", nil, z.pod("lost", "b"))
		}, false, []string{"lost", "lost-too", "one", "quiet"}},
		"a listing for a zone that was never seen names no other": {func(z *zonesRig) {
			z.changes("", nil, z.pod("new", "z"))
		}, false, []string{"new", "one", "quiet"}},
		"and then it says less again": {func(z *zonesRig) {
			z.changes("", nil, z.pod("lost", "b"))
			says(z, part("another reason"), z.pod("lost", "b"))
		}, false, []string{"lost", "lost-too"}},
		"and then everything": {func(z *zonesRig) {
			z.changes(listedWhole, nil)
		}, true, []string{"lost", "lost-too", "one", "quiet"}},
	} {
		t.Run(name, func(t *testing.T) {
			bothWays(t, func(t *testing.T, recorded bool) {
				z := newZonesRig(t, recorded)
				z.lists(listedWhole, z.pod("one", "a"), z.pod("quiet", "a"), z.pod("lost", "b"), z.pod("lost-too", "b"))
				says(z, part("a reason"), z.pod("one", "a"))
				z.finds(false, "lost", "lost-too", "one", "quiet")
				tc.run(z)
				z.pass(graphKeysUnsureBound + time.Minute)
				z.finds(tc.all, tc.want...)
				z.pass(30 * 24 * time.Hour)
				z.finds(tc.all, tc.want...)
				z.requireHistoryClosesNothing()
			})
		})
	}
	bothWays(t, func(t *testing.T, recorded bool) {
		z := newZonesRig(t, recorded)
		z.lists(listedWhole, z.pod("one", "a"), z.pod("lost", "b"), z.pod("lost-too", "b"))
		says(z, part("a reason"), z.pod("one", "a"))
		z.pass(graphKeysUnsureBound + time.Minute)
		z.finds(false, "one")
		z.changes("", nil, z.pod("lost", "b"))
		z.finds(false, "lost", "lost-too", "one")
	})
}

func TestALinkedResourceStaysWhileRecordingIsTurnedOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := newZonesRig(t, false)
		z.lists(listedWhole, z.pod("one", "a"))
		z.settings.enabled.Store(true)
		z.recorded = true
		z.ingest.SettingsChanged()
		z.opened()
		synctest.Wait()
		z.finds(false, "one")
	})
}
