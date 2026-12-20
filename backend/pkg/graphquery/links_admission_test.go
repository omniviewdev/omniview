package graphquery

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

func TestLinkModesRequireBothWindowProofsAtEveryRead(t *testing.T) {
	windows, native, stamp := authenticatedWindow(t)
	pages, page, browser := authenticatedWindow(t)
	for _, tc := range []struct {
		name    string
		windows access.Windows
		scope   *invocation.Scope
		ctx     context.Context
	}{
		{"browser", pages, page, browser},
		{"unstamped", windows, native, t.Context()},
		{"audit", windows, invocation.NewScope(invocation.KindWindow), stamp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, last, far := gadget(), secondGadget(), widget("far", farName, false, false)
			far.Keys = append(far.Keys, keyOf(groupKind, groupID, ""))
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{first, last, far}, 1,
				access.WithWindows(tc.windows), access.WithHostWindows(stateHostWindow{native: native.Principal()}))
			w.wholly()
			p := tc.scope.Principal()
			ctx := admitted(tc.ctx, t, tc.scope)
			from, to := w.target(&first), w.target(&last)
			answers := func(mode LinkMode) []any {
				hood, err := w.hub.Neighbourhood(ctx, p, NeighbourhoodRequest{Target: from, Down: 1, Links: mode}, WithPerson(), WithStubs())
				require.NoError(t, err)
				changes, err := w.hub.Changes(ctx, p, ChangesRequest{Target: from, Down: 1, Links: mode})
				require.NoError(t, err)
				path, err := w.hub.Path(ctx, p, PathRequest{From: from, To: to, Direction: PathAny, Links: mode})
				require.NoError(t, err)
				explain, err := w.hub.Explain(ctx, p, ExplainRequest{From: from, To: to, Hops: 2, Links: mode})
				require.NoError(t, err)
				diff, err := w.hub.Diff(ctx, p, DiffRequest{Target: from, From: "1", Down: 1, Links: mode})
				require.NoError(t, err)
				statement, err := w.hub.Statement(ctx, p, StatementRequest{Text: "MATCH (g:gadgets {scope:'',name:'gadget-1'})-[x:uses]->(w:widgets) RETURN x LIMIT 1", Links: mode})
				require.NoError(t, err)
				return []any{hood, changes, path, explain, diff, statement}
			}
			plain := answers(LinksOff)
			assert.Equal(t, plain, answers(LinksAll))
			_, err := w.hub.Path(ctx, p, PathRequest{From: from, To: w.target(&far), Direction: PathAny})
			assert.Equal(t, ValidateEnds(from, w.target(&far)), err)
			_, err = w.hub.Explain(ctx, p, ExplainRequest{From: from, To: w.target(&far)})
			assert.Equal(t, ValidateEnds(from, w.target(&far)), err)
			find := func() Matches {
				found, findErr := w.hub.Find(ctx, p, FindRequest{Target: w.connectionTarget(&first), Identifier: groupID})
				require.NoError(t, findErr)
				return found
			}
			got := find()
			w.hub.links = nil
			assert.Equal(t, find(), got)
		})
	}
}

func TestLinkModesAdmitEachReaderBeforeUnionAndBounds(t *testing.T) {
	read := func(t *testing.T, held int, alias, hidden bool) (Path, StatementResult) {
		root, far := gadget(), widget("far", farName, false, false)
		resources := []linktest.Resource{root, secondGadget(), far}
		for i := range held {
			name := fmt.Sprintf("blocked-%02d", i)
			holder := widget(name, name, false, false)
			holder.Environment = name
			// Keep the reference history's clock identical. Only the second
			// read has the extra index entries and connected readers.
			if !hidden {
				holder.Keys = nil
			}
			resources = append(resources, holder)
		}
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		connections := []accesstest.Connection{accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], root.Type)}
		for _, r := range resources[2:] {
			if !hidden && r.ID != far.ID {
				continue
			}
			environment := w.envs[r.Environment]
			if alias {
				environment = w.envs[globexEnv]
			}
			connections = append(connections, accesstest.Observing(r.Plugin, w.connectionOf(&r), environment, far.Type))
		}
		w.hub.policy = access.New(accesstest.NewSources(connections...))
		w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
			return location.PluginID == "acme" || !alias && location.Route.Connection == "c-"+globexEnv
		}
		host := invocation.NewScope(invocation.KindHost)
		path, err := w.path(host, "gadget", "gadget-two", PathRequest{Direction: PathAny})
		require.NoError(t, err)
		p, ctx := w.callerFor(OperationStatement, host, &root)
		result, err := w.hub.Statement(ctx, p, StatementRequest{Text: "MATCH (g:gadgets)-[x:uses]->(w:widgets) RETURN x", Links: LinksStrong})
		require.NoError(t, err)
		return path, result
	}
	for _, tc := range []struct {
		name  string
		count int
		alias bool
	}{{"aliases", 2, true}, {"connection cap", access.MaxConnections, false}} {
		t.Run(tc.name, func(t *testing.T) {
			plain, before := read(t, tc.count, tc.alias, false)
			assert.Equal(t, !tc.alias, plain.Found)
			path, after := read(t, tc.count, tc.alias, true)
			assert.Equal(t, answerText(t, plain), answerText(t, path))
			assert.Equal(t, answerText(t, before), answerText(t, after))
		})
	}
}

func TestLinkModesLocalShortcutCannotChangeTheVisibleWalk(t *testing.T) {
	read := func(hidden bool) (Path, Explanation, Changes) {
		member := func(id, holds, refers string) linktest.Resource {
			r := gadget()
			r.ID, r.Name, r.Keys = id, id, nil
			if holds != "" {
				r.Keys = append(r.Keys, keyOf(serialKind, holds, ""))
			}
			if refers != "" {
				r.Keys = append(r.Keys, keyOf(serialKind, refers, "uses"))
			}
			return r
		}
		root := member("root", "", "first")
		root.Keys = append(root.Keys, keyOf(serialKind, "shortcut", "uses"))
		resources := []linktest.Resource{root, member("a", "first", "middle"), member("b", "middle", "end"), member("to", "end", "")}
		if hidden {
			other := member("hidden", "shortcut", "end")
			other.Outside = true
			resources = append(resources, other)
		}
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		w.hub.wholePopulation = func(context.Context, string, access.Location) bool { return false }
		host := invocation.NewScope(invocation.KindHost)
		path, err := w.path(host, "root", "to", PathRequest{Direction: PathDown})
		require.NoError(t, err)
		explanation, err := w.explain(host, "root", "to", ExplainRequest{Hops: 3})
		require.NoError(t, err)
		diff, err := w.diff(host, "root", DiffRequest{Down: 3})
		require.NoError(t, err)
		return path, explanation, diff
	}
	path, explained, diff := read(false)
	require.Len(t, path.Nodes, 4)
	require.True(t, explained.Related)
	assert.True(t, diff.Coverage.Partial)
	shorter, other, changes := read(true)
	assert.Equal(t, path, shorter)
	assert.Equal(t, explained, other)
	assert.Equal(t, diff, changes)
}

func TestLinkModesKeepDeclaredFanOut(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), secondGadget()}, 1)
	w.wholly()
	w.hub.reader = &liar{Reader: w.ref, path: func(graphhistory.PathQuery) (graphhistory.PathResult, error) {
		return graphhistory.PathResult{Truncation: graphhistory.Cut(graphhistory.CauseFanOut, graphhistory.CauseDepth)}, nil
	}}
	host := invocation.NewScope(invocation.KindHost)
	path, err := w.path(host, "gadget", "gadget-two", PathRequest{Direction: PathAny})
	require.NoError(t, err)
	assert.ElementsMatch(t, []Cause{CauseFanOut, CauseDepth}, path.Truncation.Causes)
	explanation, err := w.explain(host, "gadget", "gadget-two", ExplainRequest{})
	require.NoError(t, err)
	assert.Equal(t, path.Truncation, explanation.Truncation)

	// A holder cut can coincide with an independently verifiable limit on declared edges.
	w.hub.reader = &liar{Reader: w.ref, path: func(q graphhistory.PathQuery) (graphhistory.PathResult, error) {
		out := graphhistory.PathResult{Truncation: graphhistory.Cut(graphhistory.CauseFanOut, graphhistory.CauseDepth)}
		if q.Links {
			out.LinkCuts = []graphhistory.LinkCut{{Rule: usesSerialRule().Name, Count: 1}}
		}
		return out, nil
	}}
	mixed, err := w.path(host, "gadget", "gadget-two", PathRequest{Direction: PathAny})
	require.NoError(t, err)
	assert.Equal(t, path, mixed)
}

func TestLinkedEndsLeaveReadableFarFailuresToTheRead(t *testing.T) {
	for _, state := range []string{"unobserved", "stalled", "never recorded"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root, far := gadget(), widget("far", farName, false, false)
				w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
				w.wholly()
				other := accesstest.Observing(far.Plugin, w.connectionOf(&far), w.envs[globexEnv])
				if state == "unobserved" {
					other.Unobserved = []access.Unobserved{{Type: far.Type, Reason: access.Pending}}
				}
				var sources access.Sources = accesstest.NewSources(accesstest.Observing(root.Plugin, w.connectionOf(&root), w.envs[acmeEnv], root.Type), other)
				if state == "stalled" {
					sources = &stalledLinkCatalog{Sources: sources}
				}
				w.hub.policy = access.New(sources)
				host := invocation.NewScope(invocation.KindHost)
				from, to := w.target(&root), w.target(&far)
				p, ctx := w.callerFor(OperationPath, host, &root)
				require.NoError(t, w.hub.CheckLinkedEnds(ctx, p, OperationPath, from, to, LinksStrong, nil))
				_, err := w.hub.Path(ctx, p, PathRequest{From: from, To: to, Direction: PathAny})
				require.Error(t, err)
				want := ExplainNotRecorded
				if state == "never recorded" {
					want = ExplainOutOfReach
				} else {
					assert.Equal(t, "UNAVAILABLE", codeOf(err))
				}
				p, ctx = w.callerFor(OperationExplain, host, &root)
				require.NoError(t, w.hub.CheckLinkedEnds(ctx, p, OperationExplain, from, to, LinksStrong, nil))
				answer, err := w.hub.Explain(ctx, p, ExplainRequest{From: from, To: to})
				require.NoError(t, err)
				assert.Equal(t, want, answer.Reason)
			})
		})
	}
}

func TestLinkModesReportStalledFarReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), secondGadget(), widget("far", farName, false, false)}, 1)
		w.wholly()
		w.hub.policy = access.New(&stalledLinkCatalog{Sources: accesstest.NewSources(
			accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], "gadgets"),
			accesstest.Observing("globex", "c-"+globexEnv, w.envs[globexEnv], "widgets"),
		)})
		host := invocation.NewScope(invocation.KindHost)
		explanation, err := w.explain(host, "gadget", "gadget-two", ExplainRequest{Hops: 2})
		require.NoError(t, err)
		assert.Equal(t, ExplainNotRecorded, explanation.Reason)
		skip := []Skipped{{Plugin: "globex", Connection: "c-" + globexEnv, Reason: SkipNotObserved}}
		assert.Equal(t, skip, explanation.Coverage.Skipped)
		p, ctx := w.callerFor(OperationStatement, host, w.byID("gadget"))
		statement, err := w.hub.Statement(ctx, p, StatementRequest{Text: "MATCH (g:gadgets) RETURN g", Links: LinksStrong})
		require.NoError(t, err)
		assert.Equal(t, skip, statement.Skipped)
	})
}

func TestLinkModesStatementValuesUseKeyBounds(t *testing.T) {
	root, far := gadget(), widget("far", farName, false, false)
	value := strings.Repeat("x", graphhistory.MaxKeyValueBytes)
	root.Keys[0].Value, far.Keys[0].Value = value, value
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
	w.wholly()
	p, ctx := w.callerFor(OperationStatement, invocation.NewScope(invocation.KindHost), &root)
	result, err := w.hub.Statement(ctx, p, StatementRequest{Text: "MATCH (g:gadgets)-[x:uses]->(w:widgets) RETURN x", Links: LinksStrong})
	require.NoError(t, err)
	envelope, err := ReadEnvelope(result.Envelope)
	require.NoError(t, err)
	require.Len(t, envelope.Graph.Edges, 1)
	assert.Equal(t, value, envelope.Graph.Edges[0].Via.Value)
}

type identifierPolicy struct {
	KeyPolicy
	*worldSource
}

func (p identifierPolicy) Sensitive(kind string) bool { return p.worldSource.Sensitive(kind) }
func (identifierPolicy) Hash(_ context.Context, _, value string) (string, bool) {
	return "h1:" + value, true
}

func groupHolder(name string, live bool) linktest.Resource {
	r := widget(name, name, live, false)
	r.Keys = []linktest.Key{keyOf(groupKind, groupID, "")}
	return r
}

func TestLinkModesIdentifierDoesNotTestSensitiveGuesses(t *testing.T) {
	for _, live := range []bool{true, false} {
		w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, []string{groupKind}, []linktest.Resource{gadget(), groupHolder("a", live), groupHolder("b", live)}, 1)
		w.wholly()
		w.hub.keys = identifierPolicy{worldSource: w.src}
		root := w.byID("gadget")
		p, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindHost), root)
		find := func(value string) Matches {
			found, err := w.hub.Find(ctx, p, FindRequest{Target: w.connectionTarget(root), Identifier: value, Limit: 1})
			require.NoError(t, err)
			return found
		}
		assert.Equal(t, find("sg-0aaa1111bbbb2222d"), find(groupID))
	}
}

func TestLinkModesIdentifierOnlySpendsSlotsOnAdmittedHolders(t *testing.T) {
	read := func(t *testing.T, hidden, live, removed bool) Matches {
		first := groupHolder("b", live)
		root := gadget()
		if !live {
			root.Plugin, root.Environment = first.Plugin, first.Environment
		}
		resources := []linktest.Resource{root, first}
		if hidden {
			other := groupHolder("a", live)
			other.Outside = true
			resources = append(resources, other)
		}
		w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, resources, 1)
		w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
			return location.Reference.Address.Type != first.Type
		}
		p, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindHost), &root)
		request := FindRequest{Target: w.connectionTarget(&root), Type: first.Type, Identifier: groupID, Limit: 1, IncludeRemoved: removed}
		got, err := w.hub.Find(ctx, p, request)
		require.NoError(t, err)
		return got
	}
	for _, live := range []bool{false, true} {
		for _, removed := range []bool{false, true} {
			t.Run(fmt.Sprintf("live=%v/removed=%v", live, removed), func(t *testing.T) {
				want := read(t, false, live, removed)
				require.Len(t, want.Matches, 1)
				assert.Equal(t, "b", want.Matches[0].Resource.Reference.Address.ID)
				assert.Equal(t, want, read(t, true, live, removed))
			})
		}
	}
}

func TestLinkModesIdentifierAtALiveOnlyTarget(t *testing.T) {
	holder := groupHolder("one", true)
	w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, []linktest.Resource{holder}, 1)
	p, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindHost), &holder)
	req := FindRequest{Target: w.connectionTarget(&holder), Type: holder.Type, Identifier: groupID}
	found, err := w.hub.Find(ctx, p, req)
	require.NoError(t, err)
	require.Len(t, found.Matches, 1)
	assert.Equal(t, holder.Name, found.Matches[0].Resource.Reference.Address.ID)
	assert.Empty(t, found.Settled)
	assert.True(t, found.Live)
}

func TestLinkModesIdentifierBoundsTheLiveScan(t *testing.T) {
	root := gadget()
	resources := []linktest.Resource{root}
	for i := range graphhistory.DefaultFindResults*maxFeedReads + 1 {
		resources = append(resources, groupHolder(fmt.Sprintf("holder-%04d", i), true))
	}
	w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, resources, 1)
	p, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindHost), &root)
	found, err := w.hub.Find(ctx, p, FindRequest{Target: w.connectionTarget(&root), Limit: 1, Identifier: groupID})
	require.NoError(t, err)
	require.Len(t, found.Matches, 1)
	assert.ElementsMatch(t, []Cause{CauseRows, CauseScan}, found.Truncation.Causes)
}

type scopedHolders struct {
	LinkSource
	t *testing.T
}

func (s scopedHolders) Lookup(links.Digest, []links.Hit) []links.Hit {
	s.t.Fatal("an identifier read must not copy the postings of every connection")
	return nil
}

func TestLinkModesLiveIdentifierBoundsAndCancellation(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesGroupIDRule()}, nil, []linktest.Resource{gadget(), groupHolder("b", true), groupHolder("a", true), groupHolder("c", true)}, 1)
	w.wholly()
	root := w.byID("gadget")
	p, ctx := w.callerFor(OperationFind, invocation.NewScope(invocation.KindHost), root)
	req := FindRequest{Target: w.connectionTarget(root), Identifier: groupID, Limit: 1}
	t.Run("bounded", func(t *testing.T) {
		w.hub.links = scopedHolders{LinkSource: w.src, t: t}
		found, err := w.hub.Find(ctx, p, req)
		require.NoError(t, err)
		require.Len(t, found.Matches, 1)
		assert.Equal(t, "a", found.Matches[0].Resource.Reference.Address.ID)
		assert.True(t, found.Truncation.Truncated)
	})
	w.hub.links = w.src
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w.hub.admit = func(context.Context, string, access.Location) error {
		cancel()
		return context.Canceled
	}
	found, err := w.hub.Find(ctx, p, req)
	require.Error(t, err)
	assert.Empty(t, found)
}
