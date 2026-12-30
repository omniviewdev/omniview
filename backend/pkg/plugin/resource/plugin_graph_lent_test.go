package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a plugin that owns no type is told, on the page of a resource of another plugin, of that plugin's types: p2 is on the page of the pod of the connection busy of p1, and owns nothing.

// lentManifests are the manifests that the lending of a test is made from, as they are at each call.
type lentManifests struct {
	mu      sync.Mutex
	stopped bool
	// asked counts how often the manifests of a pair of plugins were asked for.
	asked int
	owner config.PluginMeta
	// borrower is the manifest of p2; every other plugin asks nothing.
	borrower config.PluginMeta
}

func (m *lentManifests) of(contributor, owner string) PluginLending {
	m.mu.Lock()
	defer m.mu.Unlock()
	var lending PluginLending
	m.asked++
	if m.stopped || contributor != m.borrower.ID || owner != m.owner.ID {
		return lending
	}
	lending.Running = true
	if m.borrower.Requires != nil {
		lending.Requirement = m.borrower.Requires.Connections[0]
	}
	lending.Grant, _ = config.GrantConnections(m.borrower, m.owner, config.LendEveryType())
	lending.Offered = lending.Grant
	return lending
}

func (m *lentManifests) asks(operations []string, types ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.borrower.Requires = &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "p1", Operations: operations, ResourceTypes: types}}}
}

func (m *lentManifests) exports(types ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owner.Exports = &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "enumerate"}, ResourceTypes: types}}
}

func (m *lentManifests) edit(change func(*lentManifests)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(m)
}

type lentPage struct {
	rig       *graphArmRig
	reads     pageReads
	manifests *lentManifests
	// ctx is what the transport says of a call of the person's own window, and no identity of the host's.
	ctx    context.Context
	window application.Window
}

// vpcHeld is the key that the subject refers to.
func vpcHeld() graphhistory.Key {
	return graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}
}

// lentBoth are the types of p1. p2 asks for the pods, and p1 exports them, unless a test says otherwise.
func lentBoth() []string { return []string{"pods", "nodes"} }

// newLentPage is the page of the pod of busy, which a key joins to the pod `held` and the node `held-node` of the same connection, and to the pod of quiet.
func newLentPage(t *testing.T) lentPage {
	t.Helper()
	host := newHostWindowRealm()
	rig, reads := pluginGraphRigOver(t, host)
	manifests := &lentManifests{owner: config.PluginMeta{ID: "p1"}, borrower: config.PluginMeta{ID: "p2"}}
	manifests.exports("pods")
	manifests.asks([]string{"get"}, "pods")
	rig.mu.Lock()
	rig.lending = NewLenders(manifests.of, rig.ingest.ctrl)
	rig.mu.Unlock()
	indexOf(rig, "busy", "pods", "held", vpcHeld())
	index := rig.ingest.linkIndex.index.Load()
	nodes := graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "nodes", Session: 1, Polled: false}
	index.Follow(nodes, nil)
	index.Begin(nodes, "")
	index.End(nodes, true, time.Unix(1, 0))
	indexOf(rig, "busy", "nodes", "held-node", vpcHeld())
	ctx := invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, host.window), host.window.ID())
	return lentPage{rig: rig, reads: reads, manifests: manifests, ctx: ctx, window: host.window}
}

func indexOf(rig *graphArmRig, connection, typ, name string, keys ...graphhistory.Key) {
	rig.ingest.linkIndex.index.Load().Update(
		graphextract.KeySource{Plugin: "p1", Connection: connection, Type: typ, Session: 1, Polled: false}, "",
		[]graphextract.KeyMember{{Scope: "", Name: name, Incarnation: "uid-" + name, Keys: keys}}, nil)
}

func (p lentPage) ask(asks ...graphquery.LinkedAsk) (graphquery.Contribution, error) {
	caller := PluginGraphCaller{Plugin: "p2", Subject: &p.reads.busy}
	return p.reads.service.Contribution(p.ctx, caller, graphquery.ContributionRequest{Asks: asks})
}

func lentAsk(of string, kinds ...string) graphquery.LinkedAsk {
	return graphquery.LinkedAsk{ID: "a", Of: of, Kinds: kinds}
}

func (p lentPage) one(t *testing.T, ask graphquery.LinkedAsk) graphquery.AskAnswer {
	t.Helper()
	got, err := p.ask(ask)
	require.NoError(t, err)
	require.Len(t, got.Asks, 1)
	return got.Asks[0]
}

func rowNames(answer graphquery.AskAnswer) []string {
	names := []string{}
	for _, node := range answer.Nodes {
		names = append(names, node.Resource.Reference.Address.ID)
	}
	slices.Sort(names)
	return names
}

// notLent is an answer that gives nothing of the types it names.
func notLent(t *testing.T, answer graphquery.AskAnswer, types ...string) {
	t.Helper()
	assert.Equal(t, types, answer.NotLent)
	assert.Equal(t, graphquery.LinkedNo, answer.Linked)
	assert.Empty(t, answer.Nodes)
	assert.Empty(t, answer.Edges)
	assert.False(t, answer.Truncated)
	assert.False(t, answer.Coverage.Partial)
	assert.Empty(t, answer.Coverage.Indexing)
	assert.Empty(t, answer.Coverage.Skipped)
}

func TestAPluginThatOwnsNoTypeIsToldTheLinkedResourcesOfALentType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)

		answer := page.one(t, lentAsk("p1", "pods"))

		assert.Equal(t, graphquery.LinkedYes, answer.Linked)
		assert.Empty(t, answer.NotLent)
		require.Equal(t, []string{"held"}, rowNames(answer), "the pod of busy, and not the pod of quiet nor the subject")
		row := answer.Nodes[0]
		assert.Equal(t, "p1", row.Resource.PluginID)
		assert.Equal(t, "busy", row.Resource.Route.Connection)
		assert.Empty(t, row.Attributes, "a row holds no field and no label")
		assert.False(t, answer.Coverage.Partial)

		opened, err := page.reads.service.Open(page.ctx, PluginGraphCaller{Plugin: "p2"}, row.Resource.Handle)
		require.NoError(t, err, "the person opens the row")
		assert.Equal(t, "held", opened.Reference.Address.ID)
		_, err = page.reads.service.Open(page.ctx, PluginGraphCaller{Plugin: "p1"}, row.Resource.Handle)
		assert.Equal(t, "NOT_FOUND", classOf(err), "a handle of one contributor opens for no other: %v", err)
	})
}

// A grant that is missing, one that does not cover the read, a type that is not exported and one that the person's window never gets: each gives nothing.
func TestNothingOfATypeThatIsNotLentIsTold(t *testing.T) {
	for name, change := range map[string]func(*lentManifests){
		"the manifest requires nothing": func(m *lentManifests) { m.borrower.Requires = nil },
		"the manifest asks for the catalog alone": func(m *lentManifests) {
			m.borrower.Requires.Connections[0].Operations = []string{"catalog"}
		},
		"the manifest asks for another type": func(m *lentManifests) {
			m.borrower.Requires.Connections[0].ResourceTypes = []string{"nodes"}
		},
		"the owner does not export it": func(m *lentManifests) {
			m.owner.Exports.Connections.ResourceTypes = []string{"nodes"}
		},
		"the owner does not run": func(m *lentManifests) { m.stopped = true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				page := newLentPage(t)
				page.manifests.edit(change)

				notLent(t, page.one(t, lentAsk("p1", "pods")), "pods")
			})
		})
	}
}

// What is not exported, what is sensitive and a plugin that is not the page's are answered in the same bytes.
func TestAReadDoesNotSayWhyATypeIsNotLent(t *testing.T) {
	read := func(t *testing.T, of string, change func(lentPage)) string {
		var text []byte
		synctest.Test(t, func(t *testing.T) {
			page := newLentPage(t)
			page.manifests.asks([]string{"get"}, lentBoth()...)
			change(page)
			answer := page.one(t, lentAsk(of, "nodes"))
			notLent(t, answer, "nodes")
			var err error
			text, err = json.Marshal(answer)
			require.NoError(t, err)
		})
		return string(text)
	}

	notExported := read(t, "p1", func(lentPage) {})
	sensitive := read(t, "p1", func(page lentPage) {
		page.manifests.exports(lentBoth()...)
		require.Equal(t, []string{"held-node", "node-1"}, rowNames(page.one(t, lentAsk("p1", "nodes"))), "lent until the catalog marks it: a key joins one, and the pod declares the other")
		provider := page.rig.provider
		provider.declare("nodes", nil, &resourcev2.HistoryPolicy{Sensitive: true})
		provider.mu.Lock()
		declarations := provider.declarations
		provider.mu.Unlock()
		provider.set("r2", declarations)
		for _, held := range page.rig.ingest.held() {
			held.wake()
		}
		synctest.Wait()
	})
	anotherPlugin := read(t, "p3", func(page lentPage) { page.manifests.exports(lentBoth()...) })

	assert.Equal(t, notExported, sensitive)
	assert.Equal(t, notExported, anotherPlugin, "`of` names the plugin of the page's connection and nothing else")
}

// The manifests are validated to make a grant: that is done for a pair of plugins at each check, and not for each type.
func TestTheManifestsAreAskedForOnceForAllTheTypesOfARead(t *testing.T) {
	asked := func(t *testing.T, kinds ...string) int {
		count := 0
		synctest.Test(t, func(t *testing.T) {
			page := newLentPage(t)
			page.manifests.exports("pods", "nodes")
			page.manifests.asks([]string{"get"}, "pods", "nodes")
			page.one(t, lentAsk("p1", kinds...))
			count = page.manifests.asked
		})
		return count
	}

	assert.Equal(t, asked(t, "pods"), asked(t, "pods", "nodes"))
}

func TestOfTwoKindsTheLentOneAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports(lentBoth()...)

		answer := page.one(t, lentAsk("p1", "pods", "nodes"))

		assert.Equal(t, []string{"held"}, rowNames(answer))
		assert.Equal(t, []string{"nodes"}, answer.NotLent)
		assert.Equal(t, graphquery.LinkedYes, answer.Linked)
	})
}

// The second connection of the owner holds more of the value than a read gives, in a type that is not listed to its end.
func TestALentReadIsOfThePagesConnectionAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		for i := range graphquery.DefaultLinkedPerRoot + 1 {
			indexOf(page.rig, "quiet", "pods", fmt.Sprintf("more-%d", i), vpcHeld())
		}
		page.rig.ingest.linkIndex.index.Load().Begin(graphextract.KeySource{Plugin: "p1", Connection: "quiet", Type: "pods", Session: 2, Polled: false}, "")

		answer := page.one(t, lentAsk("p1", "pods"))

		assert.Equal(t, []string{"held"}, rowNames(answer))
		assert.False(t, answer.Truncated)
		assert.False(t, answer.Coverage.Partial)
		text, err := json.Marshal(answer)
		require.NoError(t, err)
		assert.NotContains(t, strings.ReplaceAll(string(text), `"held`, ""), "quiet")
	})
}

func TestALentReadGoesOneHop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		// held refers on to far, which nothing joins to the subject.
		indexOf(page.rig, "busy", "pods", "far", graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: ""})
		indexOf(page.rig, "busy", "pods", "held", vpcHeld(), graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: "uses"})

		assert.Equal(t, []string{"held"}, rowNames(page.one(t, lentAsk("p1", "pods"))))
	})
}

func TestALentResourceThatThePersonsWindowMayNotReachIsNoRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.rig.mu.Lock()
		page.rig.refusedObject = "held"
		page.rig.mu.Unlock()

		answer := page.one(t, lentAsk("p1", "pods"))

		assert.Equal(t, graphquery.LinkedNo, answer.Linked)
		assert.Empty(t, answer.Nodes)
		assert.Empty(t, answer.NotLent)
		assert.False(t, answer.Truncated)
	})
}

// With the recording of the page's connection off, the relationships that the page's plugin declares are read live, as the Relationships section reads them.
func TestALentReadWhereRecordingIsOffReadsTheDeclaredRelationshipsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports("nodes")
		page.manifests.asks([]string{"get"}, "nodes")
		require.Equal(t, []string{"held-node", "node-1"}, rowNames(page.one(t, lentAsk("p1", "nodes"))), "while it is recorded")
		page.rig.settings.silence("p1", "busy", true)
		page.rig.ingest.SettingsChanged()
		page.rig.settleState()

		got, err := page.ask(lentAsk("p1", "nodes"))

		require.NoError(t, err)
		assert.False(t, got.Unrecorded)
		require.Len(t, got.Asks, 1)
		assert.Equal(t, graphquery.LinkedYes, got.Asks[0].Linked)
		assert.Contains(t, rowNames(got.Asks[0]), "node-1")
	})
}

// A type that the owner's connection does not serve has nothing to link to: it is no, and not forever loading.
func TestALentTypeThatTheConnectionDoesNotServeIsNotLinked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports("pods", "cogs")
		page.manifests.asks([]string{"get"}, "pods", "cogs")

		answer := page.one(t, lentAsk("p1", "cogs"))

		assert.Equal(t, graphquery.LinkedNo, answer.Linked)
		assert.Empty(t, answer.NotLent)
		assert.False(t, answer.Coverage.Partial)
	})
}

func TestALentTypeOfAConnectionWhoseCatalogIsNotReadIsNotKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		ctrl := page.rig.ingest.ctrl
		ctrl.presentationMu.Lock()
		clear(ctrl.hintRoutes)
		ctrl.presentationMu.Unlock()

		answer := page.one(t, lentAsk("p1", "pods"))

		assert.Equal(t, graphquery.LinkedUnknown, answer.Linked)
		assert.Empty(t, answer.Nodes)
		assert.Empty(t, answer.NotLent)
		assert.True(t, answer.Coverage.Partial)
	})
}

// The grant ends, or the owner stops, while the row is shown: the next read gives nothing and the handle opens nothing.
func TestAccessThatEndsWhileARowIsShownTakesIt(t *testing.T) {
	for name, end := range map[string]func(*lentManifests){
		"the grant goes":      func(m *lentManifests) { m.borrower.Requires = nil },
		"the owner stops":     func(m *lentManifests) { m.stopped = true },
		"the export narrowed": func(m *lentManifests) { m.owner.Exports = nil },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				page := newLentPage(t)
				shown := page.one(t, lentAsk("p1", "pods"))
				require.Equal(t, []string{"held"}, rowNames(shown))

				page.manifests.edit(end)

				notLent(t, page.one(t, lentAsk("p1", "pods")), "pods")
				_, err := page.reads.service.Open(page.ctx, PluginGraphCaller{Plugin: "p2"}, shown.Nodes[0].Resource.Handle)
				assert.Equal(t, "NOT_FOUND", classOf(err), "%v", err)
			})
		})
	}
}

// readWhile reads an ask of a page made ready by prepare, and makes change happen while the admission number at of the read waits. It returns how many admissions waited.
func readWhile(t *testing.T, at int, ask graphquery.LinkedAsk, prepare, change func(lentPage)) (graphquery.AskAnswer, int) {
	t.Helper()
	var got graphquery.Contribution
	var readErr error
	held := 0
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		prepare(page)
		gate := make(chan struct{})
		page.rig.mu.Lock()
		page.rig.holds[graphquery.OperationLinked] = gate
		page.rig.mu.Unlock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			got, readErr = page.ask(ask)
		}()
		for finished := false; !finished; {
			synctest.Wait()
			select {
			case <-done:
				finished = true
			default:
				if held == at {
					change(page)
				}
				held++
				gate <- struct{}{}
			}
		}
	})
	require.NoError(t, readErr)
	require.Len(t, got.Asks, 1)
	return got.Asks[0], held
}

// The grant ends, or the owner is replaced, at any admission of a read on its way: the answer holds no row.
func TestAccessThatEndsDuringAReadWithdrawsIt(t *testing.T) {
	for name, end := range map[string]func(*lentManifests){
		"the grant goes":        func(m *lentManifests) { m.borrower.Requires = nil },
		"the owner is replaced": func(m *lentManifests) { m.stopped = true },
	} {
		t.Run(name, func(t *testing.T) {
			read := func(t *testing.T, at int) (graphquery.AskAnswer, int) {
				return readWhile(t, at, lentAsk("p1", "pods"), func(lentPage) {}, func(page lentPage) { page.manifests.edit(end) })
			}
			whole, total := read(t, -1)
			require.Equal(t, []string{"held"}, rowNames(whole))
			require.Greater(t, total, 1)
			for at := range total {
				got, _ := read(t, at)
				assert.Empty(t, got.Nodes, "ended at %d of %d", at, total)
			}
		})
	}
}

// recatalog gives the plugin of the page another catalog, at a new revision: what change makes of the one it has. The host has read it, and the ingest has not planned from it.
func (p lentPage) recatalog(t *testing.T, revision string, change func(*resourcev2.Catalog)) {
	t.Helper()
	provider := p.rig.provider
	read := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := read(ctx, request)
		change(&catalog)
		return catalog, err
	})
	provider.mu.Lock()
	declarations := provider.declarations
	provider.mu.Unlock()
	provider.set(revision, declarations)
	// As a window's read of a type does, this binds the connection to the catalog.
	_, _, err := p.rig.ingest.ctrl.ObserveCatalog(invocation.HostContext(t.Context()), "p1", p.reads.busy.Route)
	require.NoError(t, err)
}

// replan has the ingest plan from the catalog that the plugin has now.
func (p lentPage) replan() {
	for _, held := range p.rig.ingest.held() {
		held.wake()
	}
	synctest.Wait()
}

func addType(name string) func(*resourcev2.Catalog) {
	return func(catalog *resourcev2.Catalog) {
		added := catalog.Types[0]
		added.Type, added.DisplayName = name, name
		catalog.Types = append(slices.Clip(catalog.Types), added)
	}
}

// The catalog of an open connection gains a type. Until the ingest has planned from it, whether the subject is linked to the type is not known: for a contributor that is lent it, and for the owner. The read that
// kept the catalog is what the ingest plans again from: no session has to read it.
func TestATypeThatTheIngestHasNotPlannedYetIsNotSaidToBeUnlinked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports("cogs")
		page.manifests.asks([]string{"get"}, "cogs")
		// The ingest's plan is held at what it asks of the plugin, so that the asks are made while there is none of the new catalog.
		planning := make(chan struct{})
		declared := page.rig.provider.GetRelationshipsFunc
		page.rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			<-planning
			if declared == nil {
				return nil, nil
			}
			return declared(ctx, route, typ)
		}
		page.recatalog(t, "r2", addType("cogs"))

		lent := page.one(t, lentAsk("p1", "cogs"))

		assert.Equal(t, graphquery.LinkedUnknown, lent.Linked)
		if assert.Len(t, lent.Coverage.Skipped, 1) {
			assert.Empty(t, lent.Coverage.Skipped[0].Connection, "a lent answer names no connection")
		}

		got, err := page.reads.service.Contribution(page.ctx, PluginGraphCaller{Plugin: "p1", Subject: &page.reads.busy},
			graphquery.ContributionRequest{Asks: []graphquery.LinkedAsk{{ID: "a", Kinds: []string{"cogs"}}}})
		require.NoError(t, err)
		assert.Equal(t, graphquery.LinkedUnknown, got.Asks[0].Linked, "the owner's own ask")
		assert.Empty(t, got.Asks[0].Refused)

		close(planning)
		synctest.Wait()
		assert.Equal(t, graphquery.LinkedNo, page.one(t, lentAsk("p1", "cogs")).Linked, "planned, and nothing of it is linked")
	})
}

// A plugin that answers another revision at every read: the ingest plans from what another read kept, and does not wake itself with its own.
func TestACatalogOfAnotherRevisionAtEveryReadDoesNotKeepTheIngestPlanning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		provider := page.rig.provider
		serve := provider.currentCatalog()
		var reads atomic.Int32
		provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := serve(ctx, request)
			// The twentieth revision is the last, so that a host that does not stop by itself fails here and does not hang.
			catalog.Revision = fmt.Sprintf("another-%d", min(reads.Add(1), 20))
			return catalog, err
		})

		_, _, err := page.rig.ingest.ctrl.ObserveCatalog(invocation.HostContext(t.Context()), "p1", page.reads.busy.Route)
		require.NoError(t, err)
		synctest.Wait()

		assert.Less(t, reads.Load(), int32(10))
	})
}

// A type that the catalog could not read is not known, and so is the ask that names it beside a lent kind that has nothing linked.
func TestALentAskOfATypeTheCatalogCouldNotReadIsNotKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports("pods", "cogs")
		page.manifests.asks([]string{"get"}, "pods", "cogs")
		indexOf(page.rig, "busy", "pods", "held")
		page.recatalog(t, "r2", func(catalog *resourcev2.Catalog) {
			catalog.Unread = []string{"cogs"}
		})
		page.replan()

		alone := page.one(t, lentAsk("p1", "cogs"))
		beside := page.one(t, lentAsk("p1", "pods", "cogs"))

		for name, answer := range map[string]graphquery.AskAnswer{"alone": alone, "beside a lent kind": beside} {
			assert.Equal(t, graphquery.LinkedUnknown, answer.Linked, name)
			assert.True(t, answer.Coverage.Partial, name)
			assert.Empty(t, answer.NotLent, name)
		}
	})
}

// The history's mark alone holds a type back, also one that its plugin lets agents read.
func TestATypeWithASensitiveHistoryIsNotLentThoughAgentsMayReadIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports(lentBoth()...)
		page.manifests.asks([]string{"get"}, lentBoth()...)
		page.rig.provider.declare("nodes", nil, &resourcev2.HistoryPolicy{Sensitive: true})
		page.recatalog(t, "r2", func(catalog *resourcev2.Catalog) {
			for i := range catalog.Types {
				if catalog.Types[i].Type == "nodes" {
					catalog.Types[i].AgentValues = resourcev2.AgentValuesReadable
				}
			}
		})
		page.replan()

		notLent(t, page.one(t, lentAsk("p1", "nodes")), "nodes")
	})
}

// hiddenSinceItsWindowRead is a page whose window holds the catalog of busy, and a plugin that has since hidden the pods from agents in another revision that nothing has read.
func hiddenSinceItsWindowRead(t *testing.T) lentPage {
	t.Helper()
	page := newLentPage(t)
	// The window holds the catalog of the connection, as one that read it does.
	asking := context.WithValue(windowContext(newWindow()), catalogAnswerKey{}, &catalogAnswer{window: page.window, writeOnly: nil})
	_, err := page.rig.ingest.ctrl.Catalog(asking, "p1", resourcev2.CatalogRequest{Route: page.reads.busy.Route})
	require.NoError(t, err)
	require.Equal(t, []string{"held"}, rowNames(page.one(t, lentAsk("p1", "pods"))))
	provider := page.rig.provider
	read := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, readErr := read(ctx, request)
		for i := range catalog.Types {
			if catalog.Types[i].Type == "pods" {
				catalog.Types[i].AgentValues = resourcev2.AgentValuesHidden
			}
		}
		return catalog, readErr
	})
	provider.mu.Lock()
	declarations := provider.declarations
	provider.mu.Unlock()
	provider.set("r2", declarations)
	return page
}

// Nothing else reads the connection: the recheck that tells the window of another revision binds the connection to it, so that a type that is newly hidden is lent no longer at once.
func TestATypeThatARecheckFindsHiddenFromAgentsIsNotLent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := hiddenSinceItsWindowRead(t)
		// What was told of the connection while it was first listed is over.
		time.Sleep(time.Second)
		synctest.Wait()
		told := linkedNoticesOf(t, declaredCluster{lentPage: page, members: nil})

		page.rig.ingest.ctrl.recheckCatalog(t.Context(), "p1", page.reads.busy.Route.Connection)
		time.Sleep(time.Second)
		synctest.Wait()

		// The card is asked to read again, and is answered that the type is not lent.
		assert.Greater(t, linkedNoticesOf(t, declaredCluster{lentPage: page, members: nil}), told)
		notLent(t, page.one(t, lentAsk("p1", "pods")), "pods")
	})
}

// The windows are told of a revision also when the bind of it fails: the next recheck binds it.
func TestABindThatFailedIsMadeAtTheNextRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := hiddenSinceItsWindowRead(t)
		ctrl, connection := page.rig.ingest.ctrl, page.reads.busy.Route.Connection
		ctrl.finite.mu.Lock()
		resolver := ctrl.catalogAuthorityResolverLocked("p1")
		ctrl.finite.mu.Unlock()
		route, err := resolver.route(t.Context(), authorityConnection{plugin: "p1", connection: connection})
		require.NoError(t, err)
		defer resolver.releaseRoute(route)
		bound := func() string {
			ctrl.pluginsMu.RLock()
			defer ctrl.pluginsMu.RUnlock()
			return ctrl.plugins["p1"].catalogBindings[connection].revision
		}
		first := bound()
		// The bind waits for another commit of the route, and gives up.
		require.NoError(t, route.catalogCommitMu.LockContext(t.Context()))
		life, end := context.WithCancel(t.Context())
		go ctrl.recheckCatalog(life, "p1", connection)
		synctest.Wait()
		end()
		synctest.Wait()
		route.catalogCommitMu.Unlock()
		require.Equal(t, first, bound(), "the first bind failed")

		ctrl.recheckCatalog(t.Context(), "p1", connection)

		assert.NotEqual(t, first, bound())
		notLent(t, page.one(t, lentAsk("p1", "pods")), "pods")
	})
}

// keyedNodes asks of the nodes that a key joins the pod to, and of none that it declares.
func keyedNodes() graphquery.LinkedAsk {
	ask := lentAsk("p1", "nodes")
	ask.Relationships = []string{"uses"}
	return ask
}

// lentNodes is the source that the index follows the nodes of busy from.
func lentNodes() graphextract.KeySource {
	return graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "nodes", Session: 2, Polled: false}
}

// listNodes has the plan say that the nodes of busy bear keys, and begins to list them again.
func (p lentPage) listNodes() {
	held := p.rig.ingest.connection("p1", "busy")
	held.mu.Lock()
	for i := range held.plan.types {
		if held.plan.types[i].typ == "nodes" {
			held.plan.types[i].keys = ingestKeys{owner: "p1", fields: []link.KeyField{{Kind: link.KindAWSVPCID, Path: "spec.vpc"}}}
		}
	}
	held.mu.Unlock()
	index := p.rig.ingest.linkIndex.index.Load()
	index.Follow(lentNodes(), nil)
	index.Begin(lentNodes(), "")
}

func TestALentTypeThatIsStillBeingListedIsNotKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		page := newLentPage(t)
		page.manifests.exports("nodes")
		page.manifests.asks([]string{"get"}, "nodes")
		page.listNodes()

		answer := page.one(t, keyedNodes())

		assert.Equal(t, graphquery.LinkedUnknown, answer.Linked)
		require.Len(t, answer.Coverage.Indexing, 1)
		assert.Equal(t, "nodes", answer.Coverage.Indexing[0].Type)
		assert.Empty(t, answer.Coverage.Indexing[0].Connection, "a lent answer names no connection")
	})
}

// The listing of a lent type ends while the read is on its way: the answer is of the listing as it is when it goes out.
func TestALentAnswerRestsOnTheListingOfTheLentType(t *testing.T) {
	end := func(page lentPage) {
		index := page.rig.ingest.linkIndex.index.Load()
		index.Part(lentNodes(), "", []graphextract.KeyMember{{Scope: "", Name: "held-node", Incarnation: "uid-held-node", Keys: []graphhistory.Key{vpcHeld()}}})
		index.End(lentNodes(), true, time.Unix(2, 0))
	}
	read := func(t *testing.T, at int) (graphquery.AskAnswer, int) {
		return readWhile(t, at, keyedNodes(), func(page lentPage) {
			page.manifests.exports("nodes")
			page.manifests.asks([]string{"get"}, "nodes")
			page.listNodes()
		}, end)
	}
	waiting, total := read(t, -1)
	require.Equal(t, graphquery.LinkedUnknown, waiting.Linked)
	require.Greater(t, total, 1)
	for at := range total {
		got, _ := read(t, at)
		assert.Equal(t, []string{"held-node"}, rowNames(got), "listed at %d of %d", at, total)
		assert.False(t, got.Coverage.Partial, "listed at %d of %d", at, total)
	}
}
