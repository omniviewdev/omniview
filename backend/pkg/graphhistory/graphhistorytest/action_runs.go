package graphhistorytest

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func (k *kit) actionRun(id, outcome string, links ...graphhistory.ActionLink) graphhistory.ActionRun {
	const digestHexBytes = 2 * sha256.Size
	stamp := k.b.Clock()
	return graphhistory.ActionRun{
		Environment: k.env, RunID: id, PluginID: "kubernetes", ActionID: "drain",
		DescriptorDigest: strings.Repeat("a", digestHexBytes), ParamsHash: strings.Repeat("b", digestHexBytes),
		ActorKind: "agent", SessionLabel: "a1234bcd", Origin: nil, Outcome: outcome, RetryOf: "", ParentID: "",
		Started: stamp, Finished: stamp, Admitted: "", Recorded: "", Incomplete: false, Links: links,
	}
}

func targetLink(population graphhistory.Population, name, uid string) graphhistory.ActionLink {
	return graphhistory.ActionLink{Node: ref(population, name), Incarnation: uid, Role: graphhistory.ActionRoleTarget, Disposition: ""}
}

func actionQuery(link graphhistory.ActionLink, allow ...graphhistory.Population) graphhistory.ActionRunsQuery {
	return graphhistory.ActionRunsQuery{Node: link.Node, Incarnation: link.Incarnation, From: "", To: "", Limit: 0, Cursor: "", Allow: allow}
}

func (k *kit) recordAction(run graphhistory.ActionRun) error {
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	return k.b.RecordActionRun(ctx, run)
}

func (k *kit) readActions(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	return k.b.ActionRuns(ctx, query)
}

func (k *kit) actionPage(query graphhistory.ActionRunsQuery) graphhistory.ActionRunsResult {
	k.t.Helper()
	page, err := k.readActions(query)
	k.must("ActionRuns", err)
	k.must("action page validation", page.Validate(query))
	return page
}

func (k *kit) wantActions(query graphhistory.ActionRunsQuery, ids ...string) graphhistory.ActionRunsResult {
	k.t.Helper()
	page := k.actionPage(query)
	got := make([]string, 0, len(page.Runs))
	for _, run := range page.Runs {
		got = append(got, run.RunID)
	}
	if !slices.Equal(got, ids) {
		k.t.Fatalf("ActionRuns: got IDs %v, want %v", got, ids)
	}
	return page
}

func (k *kit) rejectActionRead(query graphhistory.ActionRunsQuery, want error) {
	k.t.Helper()
	page, err := k.readActions(query)
	if !errors.Is(err, want) || len(page.Runs) != 0 || page.Next != "" {
		k.t.Fatalf("ActionRuns returned %d rows and error %v, want no page and %v", len(page.Runs), err, want)
	}
}

func sentenceActionAttempt(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("nodes")
	target := targetLink(pop, "worker", "node-uid")
	run := k.actionRun("denied-attempt", "denied", target)
	k.must("economy mode", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	mark := k.events.count()
	k.must("record denied attempt", k.recordAction(run))
	k.pass()
	query := actionQuery(target, pop)
	page := k.wantActions(query, run.RunID) // No flush: the record is synchronous, even in economy mode.
	if page.Runs[0].Outcome != "denied" || page.Runs[0].SessionLabel != run.SessionLabel {
		t.Fatalf("a denied attempt lost its outcome or actor attribution: %+v", page.Runs[0])
	}
	k.eventually("an action commit for its population", func() bool { return k.events.namedSince(mark, pop) })
	k.must("repeat the record", k.recordAction(run))
	conflict := run
	conflict.Outcome = "succeeded"
	if err := k.recordAction(conflict); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Fatalf("conflicting record: got %v, want ErrInvalid", err)
	}
	page = k.wantActions(query, run.RunID)
	if page.Runs[0].Outcome != run.Outcome {
		t.Fatalf("a conflicting record overwrote the first outcome")
	}

	wrong := targetLink(graphhistory.Population{Environment: "not-the-run-environment", Type: pop.Type, Scope: ""}, "other", "other-id")
	invalid := k.actionRun("invalid", "denied", target, wrong)
	if err := k.recordAction(invalid); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Fatalf("cross-environment record: got %v, want ErrInvalid", err)
	}
	unlinked := k.actionRun("unlinked", "skipped")
	unlinked.Environment = "never-ensured"
	if err := k.recordAction(unlinked); !errors.Is(err, graphhistory.ErrNotFound) {
		t.Fatalf("unlinked record without an ensured environment: got %v, want ErrNotFound", err)
	}
	unlinked.Environment = k.env
	k.must("record an unlinked attempt", k.recordAction(unlinked))
	k.pass()
	k.wantActions(query, run.RunID)
}

func sentenceActionOrigin(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("objects")
	target := targetLink(pop, "item", "item-uid")
	query := actionQuery(target, pop)
	run := k.actionRun("fix-run", "succeeded", target)
	run.PluginID, run.ActionID = "fixture-plugin", "repair"
	run.ActorKind, run.SessionLabel = "automation", "grant-00"
	want := graphhistory.ActionOrigin{
		Kind: "fix", CheckID: "fixture-check", CheckVersion: "1", FindingID: "finding-1", FixID: "repair",
		EvidenceHash: strings.Repeat("c", len(run.DescriptorDigest)), OfRun: "",
	}
	run.Origin = new(want)
	k.must("record a fix", k.recordAction(run))
	run.Origin.FixID = "changed"
	k.pass()
	got := k.wantActions(query, run.RunID).Runs[0]
	if got.Origin == nil || *got.Origin != want || got.ActorKind != run.ActorKind || got.SessionLabel != run.SessionLabel {
		t.Fatalf("a fix lost its origin or automation grant: %+v", got)
	}
	got.Origin.CheckID = "changed"
	run.Origin = &want
	k.must("repeat the original fix", k.recordAction(run))
	run.RunID = "bad-origin"
	run.Origin.Kind = "rollback" // A rollback must name the run it undoes.
	if err := k.recordAction(run); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Fatalf("record with an invalid origin: got %v, want ErrInvalid", err)
	}
	k.wantActions(query, "fix-run")
}

func sentenceActionIsolation(t T, harness Harness) {
	k := start(t, harness)
	nodes, pods := k.pop("nodes"), k.pop("pods")
	pods.Scope = "namespace=qa"
	target := targetLink(nodes, "worker", "node-uid")
	affected := graphhistory.ActionLink{
		Node: ref(pods, "web"), Incarnation: "old-uid",
		Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionUncertain,
	}
	run := k.actionRun("drain-attempt", "failed", target, affected)
	run.ActionID = "drain-" + strings.Repeat("x", graphhistory.MaxNameBytes)
	run.Incomplete = true
	k.must("record partial action evidence", k.recordAction(run))
	reordered := run
	reordered.Admitted = reordered.Started
	reordered.Links = []graphhistory.ActionLink{affected, target}
	k.must("repeat the same set of links in reverse order", k.recordAction(reordered))
	reordered.Links[0].Disposition = graphhistory.ActionDispositionAccepted
	if err := k.recordAction(reordered); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Fatalf("a repeat with different link evidence: got %v, want ErrInvalid", err)
	}
	noUID := target
	noUID.Incarnation = ""
	k.must("record an action on an identity without a UID", k.recordAction(k.actionRun("no-uid", "succeeded", noUID)))
	k.pass()

	for _, test := range []struct {
		link  graphhistory.ActionLink
		allow []graphhistory.Population
	}{
		{target, []graphhistory.Population{nodes}},
		{affected, []graphhistory.Population{pods}},
		{affected, []graphhistory.Population{nodes, pods}},
	} {
		page := k.wantActions(actionQuery(test.link, test.allow...), run.RunID)
		if page.Runs[0].ActionID != run.ActionID || !slices.Equal(page.Runs[0].Links, []graphhistory.ActionLink{test.link}) || !page.Runs[0].Incomplete {
			t.Fatalf("not the exact action projection: %+v", page.Runs[0])
		}
	}
	k.wantActions(actionQuery(noUID, nodes), "no-uid")
	query := actionQuery(affected, pods)
	query.Incarnation = "replacement-uid"
	k.wantActions(query)
	query.Incarnation = ""
	k.wantActions(query)
	wrongScope := pods
	wrongScope.Scope = "namespace=other"
	k.rejectActionRead(actionQuery(affected, wrongScope), graphhistory.ErrNotFound)
	k.rejectActionRead(actionQuery(affected, nodes), graphhistory.ErrNotFound)
	k.rejectActionRead(actionQuery(affected), graphhistory.ErrInvalid)
}

func sentenceActionReconnect(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("pods")
	link := targetLink(pop, "job", "job-uid")
	k.snapshot(pop, "job")
	k.flush()
	k.must("record action", k.recordAction(k.actionRun("job-run", "cancelled", link)))
	k.must("disconnect", k.b.Reset(pop, graphhistory.ResetStopped))
	k.flush()
	env, err := k.b.EnsureEnvironment(k.ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: kitUIDScheme, Value: kitEnvironmentName, Strong: true, Exclusive: false}}, DisplayName: "reconnected",
	})
	k.must("ensure reconnected environment", err)
	if env != k.env {
		t.Fatalf("reconnection did not keep the environment handle")
	}
	k.pass()
	k.wantActions(actionQuery(link, pop), "job-run")
}

func sentenceActionPages(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("nodes")
	link := targetLink(pop, "node", "uid")
	older := k.actionRun("r-9", "succeeded", link)
	k.must("older run", k.recordAction(older))
	k.pass()
	newer := k.actionRun("r-1", "unknown", link)
	tied := newer
	tied.RunID = "r-2"
	k.must("newer run", k.recordAction(newer))
	k.must("tied run", k.recordAction(tied))
	k.pass()
	query := actionQuery(link, pop)
	query.From, query.To, query.Limit = older.Finished, k.b.Clock(), 1
	ordered := []string{tied.RunID, newer.RunID, older.RunID}
	for i, id := range ordered {
		page := k.wantActions(query, id)
		if (page.Next == "") != (i == len(ordered)-1) {
			t.Fatalf("page %d has the wrong continuation: %q", i, page.Next)
		}
		if i == 0 {
			other := query
			other.Incarnation = "another-uid"
			other.Cursor = page.Next
			k.rejectActionRead(other, graphhistory.ErrInvalid)
		}
		query.Cursor = page.Next
	}
	query.To, query.Limit = newer.Finished, 0
	k.wantActions(query, older.RunID)
}

func sentenceActionBytePages(t T, harness Harness) {
	const largeActionIDBytes = graphhistory.MaxActionRunsPageBytes / 2
	k := start(t, harness)
	pop := k.pop("nodes")
	link := targetLink(pop, "node", "uid")
	small := k.actionRun("small", "succeeded", link)
	k.must("small run", k.recordAction(small))
	k.pass()
	large := k.actionRun("large-1", "succeeded", link)
	large.ActionID = strings.Repeat("x", largeActionIDBytes)
	k.must("large run", k.recordAction(large))
	newest := large
	newest.RunID = "large-2"
	k.must("another large run", k.recordAction(newest))
	k.pass()

	query := actionQuery(link, pop)
	query.To, query.Limit = k.b.Clock(), 3
	page := k.wantActions(query, newest.RunID)
	if page.Next == "" {
		t.Fatalf("a page truncated by bytes must have a continuation")
	}
	query.Cursor = page.Next
	page = k.wantActions(query, large.RunID, small.RunID)
	if page.Next != "" {
		t.Fatalf("the final byte-bounded page must not have a continuation")
	}
}

func sentenceActionExpire(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("pods")
	link := targetLink(pop, "pod", "pod-uid")
	k.snapshot(pop, "pod")
	k.flush()
	k.pass()
	old := k.actionRun("before-expiry-1", "succeeded", link)
	tied := old
	tied.RunID = "before-expiry-2"
	k.must("old run", k.recordAction(old))
	k.must("another old run at the same instant", k.recordAction(tied))
	k.pass()
	fresh := k.actionRun("after-expiry", "succeeded", link)
	k.must("fresh run", k.recordAction(fresh))
	k.pass()
	query := actionQuery(link, pop)
	k.wantActions(query, fresh.RunID, tied.RunID, old.RunID)
	request := graphhistory.ExpireRequest{Horizon: old.Finished, MaxRows: 1}
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	for range 32 {
		result, err := k.b.Expire(ctx, request)
		k.must("expire old actions", err)
		k.wantActions(query, fresh.RunID)
		if !result.More {
			// A retry may be rejected or ignored, but cannot make expired evidence readable again.
			_ = k.recordAction(old)
			k.wantActions(query, fresh.RunID)
			return
		}
	}
	t.Fatalf("action expiry did not finish")
}

func sentenceActionClearFence(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("nodes")
	link := targetLink(pop, "node", "uid")
	old := k.actionRun("recorded-before-fence", "succeeded", link)
	k.must("record before the fence", k.recordAction(old))
	k.pass()
	fence := k.b.Clock()
	k.pass()
	late := old
	late.RunID = "recorded-after-fence"
	k.must("record an earlier finish after the proposed fence", k.recordAction(late))
	k.pass()

	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	query := actionQuery(link, pop)
	k.wantActions(query, old.RunID, late.RunID)
	request := graphhistory.ClearRequest{Environment: k.env, Before: fence, MaxRows: 0, Abandon: false}
	rejected, rejectErr := k.b.Clear(ctx, request)
	if !errors.Is(rejectErr, graphhistory.ErrInvalid) || rejected.Removed != 0 || rejected.More {
		t.Fatalf("new clear fence before a durable record: got %+v, %v; want ErrInvalid and no progress", rejected, rejectErr)
	}
	k.wantActions(query, old.RunID, late.RunID)

	request.Before = k.b.Clock()
	for range 32 {
		result, err := k.b.Clear(ctx, request)
		k.must("clear with a new fence after both durable records", err)
		if !result.More {
			k.wantActions(query)
			return
		}
		request.Before = result.Before
	}
	t.Fatalf("clearing up to the new fence did not finish")
}

func sentenceActionClearAdmission(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("nodes")
	link := targetLink(pop, "node", "uid")
	old := k.actionRun("before-clear", "succeeded", link)
	old.Admitted = old.Started
	k.must("record pre-clear attempt", k.recordAction(old))
	k.pass()

	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	request := graphhistory.ClearRequest{Environment: k.env, Before: "", MaxRows: 0, Abandon: false}
	for range 32 {
		result, err := k.b.Clear(ctx, request)
		k.must("clear pre-admission history", err)
		if !result.More {
			query := actionQuery(link, pop)
			k.wantActions(query)
			k.pass()

			delayed := k.actionRun("delayed-pre-clear-attempt", "succeeded", link)
			delayed.Admitted = old.Admitted
			if recordErr := k.recordAction(delayed); !errors.Is(recordErr, graphhistory.ErrInvalid) {
				t.Fatalf("a later wall-clock start cannot admit a pre-clear attempt: %v", recordErr)
			}

			fresh := old
			fresh.RunID = "admitted-after-clear"
			fresh.Admitted = k.b.Clock()
			k.must("record a post-clear admission despite wall clock rollback", k.recordAction(fresh))
			k.must("repeat a post-clear admission", k.recordAction(fresh))
			got := k.wantActions(query, fresh.RunID).Runs[0]
			if got.Started != fresh.Started || got.Finished != fresh.Finished {
				t.Fatalf("a logical admission stamp replaced the action's wall-clock times")
			}
			return
		}
		request.Before = result.Before
	}
	t.Fatalf("clearing before a new admission did not finish")
}

func sentenceActionClear(t T, harness Harness) {
	k := start(t, harness)
	pop := k.pop("nodes")
	link := targetLink(pop, "same-name", "same-uid")
	otherEnv := k.otherEnvironment()
	if otherEnv == k.env {
		t.Fatalf("the two independent environments share a handle")
	}
	otherPop := pop
	otherPop.Environment = otherEnv
	otherLink := targetLink(otherPop, link.Node.Name, link.Incarnation)
	otherRun := k.actionRun("other-run", "succeeded", otherLink)
	otherRun.Environment = otherEnv
	k.must("record other run", k.recordAction(otherRun))
	old := k.actionRun("clear-1", "denied", link)
	k.must("record run to clear", k.recordAction(old))
	k.must("record second run to clear", k.recordAction(k.actionRun("clear-2", "succeeded", link)))
	k.pass()
	query := actionQuery(link, pop, otherPop)
	otherQuery := actionQuery(otherLink, pop, otherPop)
	k.wantActions(query, "clear-2", "clear-1")
	k.wantActions(otherQuery, otherRun.RunID)
	request := graphhistory.ClearRequest{Environment: k.env, Before: "", MaxRows: 1, Abandon: false}
	ctx, cancel := context.WithTimeout(k.ctx, cmpOr(k.h.Timeout, eventuallyTimeout))
	defer cancel()
	for range 32 {
		result, err := k.b.Clear(ctx, request)
		k.must("clear the environment", err)
		k.wantActions(otherQuery, otherRun.RunID)
		if !result.More {
			k.wantActions(query)
			_ = k.recordAction(old)
			k.pass()
			fresh := k.actionRun("after-clear", "succeeded", link)
			k.must("record after clear", k.recordAction(fresh))
			k.pass()
			k.wantActions(query, fresh.RunID)
			return
		}
		k.rejectActionRead(query, graphhistory.ErrNotFound)
		request.Before = result.Before
	}
	t.Fatalf("action clear did not finish")
}
