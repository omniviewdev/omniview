package graphhistorytest

import (
	"reflect"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceLinkedBatch = "linked: fifty roots share one read, each with its own list limit and an independent count"
	sentenceLinkedAt    = "linked: the instant, kinds and relationships select the first hop and its projected facts"
)

func linkedQuery(allow []graphhistory.Population, roots []graphhistory.Ref, kinds ...string) graphhistory.LinkedQuery {
	return graphhistory.LinkedQuery{Roots: roots, At: "", Kinds: kinds, Relationships: nil, Attributes: nil, PerRoot: 0, Links: false, Weak: false, Allow: allow}
}

func (k *kit) linked(q graphhistory.LinkedQuery) graphhistory.LinkedResult {
	k.t.Helper()
	result, err := k.b.Linked(k.ctx, q)
	k.must("Linked", err)
	return result
}

const (
	sentenceLinkedOrder    = "linked: a hidden holder cannot change which admitted neighbour comes first"
	sentenceLinkedSnapshot = "linked: concurrent removal cannot split root presence from its sole edge"
)

func sentenceLinkedAdmittedOrder(t T, harness Harness) {
	// An early reference from the hidden holder may give "a" a different storage position.
	// In both histories "a" itself is created after every other target and sorts first.
	for _, withHidden := range []bool{false, true} {
		k := start(t, harness)
		widgets, gadgets, hidden := k.pop(typeWidgets), k.pop(typeGadgets), k.pop(leak)
		root, first := ref(widgets, nameW0), ref(gadgets, "a")
		if withHidden {
			k.list(hidden, linked("", leak, "1", edgeTo(first, relUses, graphhistory.SenseForward)))
			k.flush()
		}
		targets := make([]graphhistory.Upsert, fanoutPage)
		edges := make([]graphhistory.Edge, fanoutPage+1)
		for i := range targets {
			targets[i].Name = numbered("z", fanoutPage+i)
			edges[i] = edgeTo(ref(gadgets, targets[i].Name), relUses, graphhistory.SenseForward)
		}
		k.list(gadgets, targets...)
		k.flush()
		k.change(gadgets, first.Name, "1")
		edges[fanoutPage] = edgeTo(first, relUses, graphhistory.SenseForward)
		k.list(widgets, linked("", nameW0, "1", edges...))
		k.flush()
		q := linkedQuery([]graphhistory.Population{widgets, gadgets}, []graphhistory.Ref{root}, typeGadgets)
		q.PerRoot = 1
		got := k.linked(q)
		if len(got.Roots) != 1 || !got.Truncation.Truncated || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseNodes}) || trace(got) {
			t.Fatalf("hidden holder %t: expected one root and only the list cut, got %+v", withHidden, got)
		}
		row := got.Roots[0]
		if !row.Found || row.Count != exactCount(len(edges)) || len(row.Nodes) != 1 || row.Nodes[0].Ref != first || row.Nodes[0].Unresolved ||
			len(row.Links) != 1 || row.Links[0].Source != root || row.Links[0].Target != first {
			t.Errorf("hidden holder %t: first neighbour must be %v, got %+v", withHidden, first, row)
		}
	}
}

func sentenceConcurrentLinkedReads(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root, far := ref(widgets, nameW0), ref(gadgets, nameG0)
	present := []graphhistory.Upsert{linked("", root.Name, "1", edgeTo(far, relUses, graphhistory.SenseForward))}
	absent := []graphhistory.Remove{remove("", root.Name)}
	k.snapshot(gadgets, nameG0)
	k.list(widgets, present...)
	k.flush()
	q := linkedQuery([]graphhistory.Population{widgets, gadgets}, []graphhistory.Ref{root}, typeGadgets)
	// Overlap each commit with readers, then check its settled state. No particular scheduling
	// or fraction of reads seeing either side of a commit is required.
	const rounds, readers = 32, 2
	for i := range rounds {
		var answers [readers]graphhistory.LinkedResult
		var errs [readers]error
		var wg sync.WaitGroup
		startRead := make(chan struct{})
		for j := range readers {
			wg.Go(func() {
				<-startRead
				answers[j], errs[j] = k.b.Linked(k.ctx, q)
			})
		}
		var puts []graphhistory.Upsert
		var removes []graphhistory.Remove
		if i%2 == 0 {
			removes = absent
		} else {
			puts = present
		}
		close(startRead)
		writeErr := k.b.Update(widgets, puts, removes)
		flushErr := k.b.Flush(k.ctx)
		wg.Wait()
		k.must("Update", writeErr)
		k.must("Flush", flushErr)
		for j := range answers {
			k.must("concurrent Linked", errs[j])
			wantWholeLinked(t, answers[j], root, far)
		}
		if found := wantWholeLinked(t, k.linked(q), root, far); found != (puts != nil) {
			t.Fatalf("settled root presence %t, wanted %t", found, puts != nil)
		}
	}
}

func wantWholeLinked(t T, got graphhistory.LinkedResult, root, far graphhistory.Ref) bool {
	t.Helper()
	if len(got.Roots) != 1 || got.Truncation.Truncated {
		t.Fatalf("one complete root answer required: %+v", got)
	}
	row := got.Roots[0]
	if !row.Found {
		if row.Count != exactCount(0) || len(row.Nodes)+len(row.Links) != 0 {
			t.Fatalf("absent root with neighbours: %+v", row)
		}
		return false
	}
	if row.Count != exactCount(1) || len(row.Nodes) != 1 || row.Nodes[0].Ref != far || row.Nodes[0].Unresolved ||
		len(row.Links) != 1 || row.Links[0].Source != root || row.Links[0].Target != far || row.Links[0].To != "" {
		t.Fatalf("present root without its one live edge: %+v", row)
	}
	return true
}

func sentenceLinkedManyRoots(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	g0, g1 := ref(gadgets, nameG0), ref(gadgets, nameG1)
	k.snapshot(gadgets, nameG0, nameG1)
	roots := make([]graphhistory.Ref, graphhistory.MaxLinkedRoots)
	resources := make([]graphhistory.Upsert, len(roots))
	for i := range roots {
		name := numbered("w", len(roots)-i)
		roots[i] = ref(widgets, name)
		resources[i] = linked("", name, "1", edgeTo(g1, relUses, graphhistory.SenseForward), edgeTo(g0, relUses, graphhistory.SenseForward))
	}
	k.list(widgets, resources...)
	k.flush()
	q := linkedQuery(allow, roots, typeGadgets)
	q.PerRoot = 1
	// The reference counts snapshots at the common entry to all its reads, including neighbourhoods.
	r, counting := k.b.(*Reference)
	var before int
	if counting {
		before = r.readCount()
	}
	got := k.linked(q)
	if counting && r.readCount()-before != 1 {
		t.Errorf("Linked did not take one snapshot for all roots")
	}
	if len(got.Roots) != len(roots) || !got.Truncation.Truncated || !slices.Contains(got.Truncation.Causes, graphhistory.CauseNodes) {
		t.Fatalf("got %d root answers, cuts %v", len(got.Roots), got.Truncation)
	}
	for i, row := range got.Roots {
		if !row.Found || row.Count != exactCount(linksOfOwner) || len(row.Nodes) != 1 || len(row.Links) != 1 ||
			row.Nodes[0].Ref != g0 || row.Nodes[0].Depth != 1 || row.Links[0].Source != roots[i] || row.Links[0].Target != g0 {
			t.Errorf("root %v: want the first neighbour and the count of both, got %+v", roots[i], row)
		}
	}
}

func sentenceLinkedInstant(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, upsert("", nameW0, "1"), linked("", nameW1, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)))
	k.list(gadgets, withFacts(linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)), firstFacts),
		linked("", nameG1, "1", edgeTo(w0, relUses, graphhistory.SenseForward)))
	q := linkedQuery([]graphhistory.Population{widgets, gadgets}, []graphhistory.Ref{w0, w1}, typeGadgets)
	q.At, q.Relationships, q.Attributes = k.mark(), []string{relOwns}, []string{factReady}
	k.give(gadgets, []graphhistory.Upsert{withFacts(linked("", nameG0, "2"), lastFacts)})
	k.flush()
	got := k.linked(q)
	if len(got.Roots) != len(q.Roots) || got.Truncation.Truncated {
		t.Fatalf("expected one complete answer per root: %+v", got)
	}
	row := got.Roots[0]
	if !row.Found || row.Count != exactCount(1) || len(row.Nodes) != 1 || len(row.Links) != 1 || row.Nodes[0].Ref != ref(gadgets, nameG0) ||
		row.Nodes[0].Depth != 1 || row.Links[0].Source != row.Nodes[0].Ref || row.Links[0].Target != w0 || row.Links[0].Sense != graphhistory.SenseInverse {
		t.Fatalf("wrong neighbour or inverse edge at the earlier instant: %+v", row)
	}
	wantFacts(t, "linked neighbour", row.Nodes[0].Attributes, `{"ready":false}`)
	if empty := got.Roots[1]; !empty.Found || empty.Count != exactCount(0) || len(empty.Nodes)+len(empty.Links) != 0 {
		t.Errorf("a recorded root with no matches was not found empty: %+v", empty)
	}
	q.At, q.Relationships = "", nil
	got = k.linked(q)
	if len(got.Roots) != len(q.Roots) || len(got.Roots[0].Nodes) != 1 || got.Roots[0].Nodes[0].Depth != -1 || got.Roots[0].Nodes[0].Ref != ref(gadgets, nameG1) {
		t.Errorf("the current reverse neighbour was not the only one: %+v", got)
	}
}

func sentenceReachBeforeCounting(t T, harness Harness) {
	k := start(t, harness)
	visible, hidden, gadgets := k.pop(typeWidgets), k.pop(typeWidgets), k.pop(typeGadgets)
	// The hidden scope sorts first. It can neither take the one place in the list nor lead to the other gadget.
	visible.Scope, hidden.Scope = scopeOf("z"), scopeOf(leak)
	root, past := ref(gadgets, nameG0), ref(gadgets, nameG1)
	shown, outside := ref(visible, nameW0), ref(hidden, leak)
	k.list(gadgets, linked("", nameG0, "1", edgeTo(outside, relUses, graphhistory.SenseForward), edgeTo(shown, relUses, graphhistory.SenseForward)), upsert("", nameG1, "1"))
	k.list(visible, withFacts(upsert(visible.Scope, nameW0, "1"), lastFacts))
	k.list(hidden, withFacts(linked(hidden.Scope, leak, "1", edgeTo(past, relUses, graphhistory.SenseForward)), `{"ready":"LEAK"}`))
	k.must("Reset", k.b.Reset(hidden, graphhistory.ResetStopped))
	k.flush()
	allow := []graphhistory.Population{visible, gadgets}
	counts := k.counts(allow, "")
	const gadgetCount = 2
	want := []graphhistory.PopulationCount{populationWith(visible, 1), populationWith(gadgets, gadgetCount)}
	if !slices.Equal(counts.Populations, want) || counts.Coverage.Partial || counts.Truncation.Truncated || trace(counts) {
		t.Errorf("population counts reached outside the list: %+v", counts)
	}
	q := tallyQuery(allow, root)
	q.Down, q.Attribute = twoLevels, factReady
	tallied := k.tally(q)
	if tallied.Total != exactCount(1) || len(tallied.ByAttribute) != 1 || string(tallied.ByAttribute[0].Value) != "true" ||
		tallied.Coverage.Partial || tallied.Truncation.Truncated || trace(tallied) {
		t.Errorf("a tally counted or walked through a hidden resource: %+v", tallied)
	}
	missing := ref(visible, "missing")
	for _, q.Root = range []graphhistory.Ref{outside, missing} {
		if _, err := k.b.Tally(k.ctx, q); !notFound(err) {
			t.Errorf("a tally told of an absent or hidden root: %v", err)
		}
	}
	batch := linkedQuery(allow, []graphhistory.Ref{root, outside, missing}, typeWidgets)
	batch.PerRoot, batch.Attributes = 1, []string{factReady}
	got := k.linked(batch)
	if len(got.Roots) != len(batch.Roots) || got.Coverage.Partial || got.Truncation.Truncated || trace(got) {
		t.Fatalf("a hidden neighbour changed the linked answer: %+v", got)
	}
	row := got.Roots[0]
	if !row.Found || row.Count != exactCount(1) || len(row.Nodes) != 1 || row.Nodes[0].Ref != shown || len(row.Links) != 1 || row.Links[0].Target != shown {
		t.Errorf("the first visible neighbour did not get its place: %+v", row)
	}
	if absent := got.Roots[1]; absent.Found || absent.Count != exactCount(0) || len(absent.Nodes)+len(absent.Links) != 0 || !reflect.DeepEqual(absent, got.Roots[2]) {
		t.Errorf("hidden and missing roots must both answer not found: %+v", got.Roots[1:])
	}
}
