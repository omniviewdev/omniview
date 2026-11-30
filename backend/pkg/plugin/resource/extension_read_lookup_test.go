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

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// serviceNeighborPage is the page the owner of a Service returns for one with `pods` Pods behind one EndpointSlice and
// one Ingress, in the shape the Kubernetes plugin returns: the slice, the Ingress, then one row for each Pod that cites
// the slice that proves it and the Pod itself. Slices and Ingresses are the sibling family, Pods the related one.
func serviceNeighborPage(in extensionread.Request, pods int) extensionread.Page {
	related, sibling := in.Sources[1], in.Sources[2]
	ref := func(target resourcev2.ReadTarget, id string) resourcev2.ResourceReference {
		return sourceTestRecord(target, id, id+"-uid").Reference
	}
	slice, ingress := ref(sibling, "slice"), ref(sibling, "ingress")
	rows := []extensionread.Candidate{readCandidate("slice", slice, slice), readCandidate("ingress", ingress, ingress)}
	for i := range pods {
		name := "pod-" + strconv.Itoa(i)
		rows = append(rows, readCandidate(name, slice, ref(related, name)))
	}
	return extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType, brokerSiblingType}, Coverage: "complete", Rows: rows}
}

func serviceNeighbors(pods int, omitted ...string) func(extensionread.Request) extensionread.Page {
	return func(in extensionread.Request) extensionread.Page {
		page := serviceNeighborPage(in, pods)
		page.Rows = slices.DeleteFunc(page.Rows, func(row extensionread.Candidate) bool {
			label, _ := row.Row["label"].(string)
			return slices.Contains(omitted, label)
		})
		return page
	}
}

// newServiceFixture serves such pages. Its policy certifies every Get in a family's scope, as the local UI's policy does,
// so only the owner's own rights and the host's bounds can make a read partial.
func newServiceFixture(t *testing.T, page func(extensionread.Request) extensionread.Page) *brokerFixture {
	t.Helper()
	f := newBrokerFixture(t)
	f.policy.all.Store(true)
	f.provider.families = []string{brokerRootType, brokerRelatedType, brokerSiblingType}
	f.provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		return page(in), nil
	}
	return f
}

func rowLabels(page *ExtensionReadPage) []string {
	labels := make([]string, 0, len(page.Rows))
	for _, row := range page.Rows {
		label, _ := row["label"].(string)
		labels = append(labels, label)
	}
	return labels
}

func podLabels(from, to int) []string {
	labels := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		labels = append(labels, "pod-"+strconv.Itoa(i))
	}
	return labels
}

// together makes the first Gets of a read wait for each other, so that a read that settles its Gets one at a time is
// slow by the wait instead of passing by luck. It reports the most Gets that were in flight at once.
func together(f *brokerFixture) *atomic.Int64 {
	var inflight atomic.Int64
	var arrived atomic.Int32
	peak := new(atomic.Int64)
	gathered := make(chan struct{})
	f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		if get.Reference.Address.Type == brokerRootType { // the root's own Get is not a lookup
			return resourcev2.Record{}, false, nil
		}
		raise(peak, inflight.Add(1))
		defer inflight.Add(-1)
		if arrived.Add(1) == evidenceLookupWorkers {
			close(gathered)
		}
		select {
		case <-gathered:
		case <-time.After(300 * time.Millisecond):
		}
		return resourcev2.Record{}, false, nil
	}
	return peak
}

func TestExtensionReadVerifiesEveryNeighborOfAnOrdinaryRead(t *testing.T) {
	for _, pods := range []int{10, 60, 120} {
		t.Run(strconv.Itoa(pods)+" Pods", func(t *testing.T) {
			f := newServiceFixture(t, serviceNeighbors(pods))
			peak := together(f)
			result := f.read()
			require.Equal(t, "ready", result.State)
			require.NotNil(t, result.Page)
			require.Len(t, result.Page.Rows, pods+2)
			require.Equal(t, append([]string{"slice", "ingress"}, podLabels(0, pods)...), rowLabels(result.Page))
			require.Equal(t, "complete", result.Page.Coverage)
			require.False(t, result.Page.Truncated)
			require.Equal(t, pods, f.provider.getsOf(brokerRelatedType), "one Get for each Pod")
			require.Equal(t, 2, f.provider.getsOf(brokerSiblingType), "one Get for the slice and one for the Ingress, however many rows cite the slice")
			require.EqualValues(t, evidenceLookupWorkers, peak.Load(), "the Gets of a read run together, the workers at a time")
		})
	}
}

// A page that holds one row too many proves the cut only with a neighbor that was verified as well.
func TestExtensionReadProvesTheRowCapWithAVerifiedNeighbor(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(maxRelatedRows-1)) // the slice, the Ingress and 127 Pods: 129 candidates
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Len(t, result.Page.Rows, maxRelatedRows)
	require.True(t, result.Page.Truncated)
	require.Equal(t, "complete", result.Page.Coverage, "the cut is the row cap, not work that ran out")
	require.Equal(t, maxRelatedRows+1, f.provider.getsOf(brokerRelatedType)+f.provider.getsOf(brokerSiblingType))
}

func TestExtensionReadOmitsADeniedNeighborAmongMany(t *testing.T) {
	const pods = 60
	refused := []string{"pod-7", "pod-8", "pod-9"}
	control := newServiceFixture(t, serviceNeighbors(pods, refused...)).read()
	require.Equal(t, "ready", control.State)
	require.Len(t, control.Page.Rows, pods+2-len(refused))
	require.Equal(t, "complete", control.Page.Coverage)

	t.Run("the owner's own rights refuse it", func(t *testing.T) {
		f := newServiceFixture(t, serviceNeighbors(pods))
		f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
			a := get.Reference.Address
			switch a.ID {
			case "pod-7":
				return resourcev2.Record{}, true, resourcev2.NewError("PERMISSION_DENIED", "private denial reason")
			case "pod-8":
				return resourcev2.Record{}, true, resourcev2.NewError("NOT_FOUND", "gone")
			case "pod-9": // the name now belongs to another object
				replacement := "replacement"
				record := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
				record.Reference.Incarnation = &replacement
				return record, true, nil
			}
			return resourcev2.Record{}, false, nil
		}
		require.Equal(t, control, f.read(), "every other neighbor is returned, in order, with the coverage of a read that never saw them")
		require.Equal(t, pods, f.provider.getsOf(brokerRelatedType), "a refused neighbor was asked for like any other")
	})

	t.Run("the host's own policy refuses it", func(t *testing.T) {
		// Without a policy that covers the family, no read is complete: the denial changes nothing else a contributor sees.
		partial := newServiceFixture(t, serviceNeighbors(pods))
		partial.policy.all.Store(false)
		partialControl := partial.read()
		require.Equal(t, "partial", partialControl.Page.Coverage)

		f := newServiceFixture(t, func(in extensionread.Request) extensionread.Page {
			page := serviceNeighborPage(in, pods)
			secret := sourceTestRecord(in.Sources[1], "secret", "secret-uid").Reference
			page.Rows = slices.Insert(page.Rows, 30, readCandidate("secret", page.Rows[0].Evidence[0], secret))
			return page
		})
		f.policy.all.Store(false)
		require.Equal(t, partialControl, f.read())
		require.Zero(t, f.provider.deniedLookups.Load(), "an object the policy refuses is never asked for")
	})
}

// An answer that is not the cited object is acquisition that failed, not a denial: coverage says so.
func TestExtensionReadAnAnswerThatIsNotTheObjectLeavesCoveragePartial(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(60))
	f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		if get.Reference.Address.ID != "pod-11" {
			return resourcev2.Record{}, false, nil
		}
		record := canonicalTestRecord("another", "west", get.Reference.Address.Type, "pod-11")
		record.Reference.Incarnation = get.Reference.Incarnation
		return record, true, nil
	}
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, append([]string{"slice", "ingress"}, slices.Concat(podLabels(0, 11), podLabels(12, 60))...), rowLabels(result.Page))
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated)
}

func TestExtensionReadDeniedFamilyIsPartialAndNeverLookedUp(t *testing.T) {
	f := newBrokerFixture(t)
	f.policy.all.Store(true)
	f.provider.families = []string{brokerRootType, brokerSiblingType, brokerRestrictedType}
	f.provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		sibling := in.Sources[1]
		slice := sourceTestRecord(sibling, "slice", "slice-uid").Reference
		ingress := sourceTestRecord(sibling, "ingress", "ingress-uid").Reference
		rows := []extensionread.Candidate{readCandidate("slice", slice, slice), readCandidate("ingress", ingress, ingress)}
		// An owner that cites the family it was refused anyway, without declaring it as examined.
		for i := range 60 {
			uid := "uid"
			name := "pod-" + strconv.Itoa(i)
			pod := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: brokerOwnerID, Authority: "west", Type: brokerRestrictedType, ID: name, Scope: []resourcev2.ScopeEntry{}}, Incarnation: &uid}
			rows = append(rows, readCandidate(name, slice, pod))
		}
		return extensionread.Page{Sources: []string{brokerRootType, brokerSiblingType}, Coverage: "complete", Rows: rows}, nil
	}
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, []string{"slice", "ingress"}, rowLabels(result.Page))
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated)
	require.Zero(t, f.provider.getsOf(brokerRestrictedType))
}

// The bound holds however the owner cites: rows that each need two objects the window does not observe are verified in
// order until the budget is spent, and the read says it stopped.
func TestExtensionReadStopsVerifyingAtTheBudgetAndSaysSo(t *testing.T) {
	f := newServiceFixture(t, func(in extensionread.Request) extensionread.Page {
		related, sibling := in.Sources[1], in.Sources[2]
		rows := make([]extensionread.Candidate, 0, maxRelatedRows+1)
		for i := range maxRelatedRows + 1 {
			name := strconv.Itoa(i)
			rows = append(rows, readCandidate("row-"+name, sourceTestRecord(related, "pod-"+name, "uid").Reference, sourceTestRecord(sibling, "slice-"+name, "uid").Reference))
		}
		return extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType, brokerSiblingType}, Coverage: "complete", Rows: rows}
	})
	// The earlier a row, the later its Gets answer: the budget is spent in row order, never in the order the Gets complete.
	f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		_, index, _ := strings.Cut(get.Reference.Address.ID, "-")
		row, _ := strconv.Atoi(index)
		time.Sleep(time.Duration(maxRelatedRows+1-row) * 20 * time.Microsecond)
		return resourcev2.Record{}, false, nil
	}
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Equal(t, maxEvidenceLookups, f.provider.getsOf(brokerRelatedType)+f.provider.getsOf(brokerSiblingType), "no more Gets than the budget")
	require.Len(t, result.Page.Rows, maxEvidenceLookups/2, "a row whose second object was not verified is not disclosed")
	for i, row := range result.Page.Rows {
		require.Equal(t, map[string]any{"label": "row-" + strconv.Itoa(i)}, row, "the rows that fit are the first rows")
	}
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated, "work that ran out cannot prove an extra authorized row")
}

// A window that already observes a family has verified its members: a read that cites them asks for none.
func TestExtensionReadAsksOnlyForWhatTheWindowDoesNotObserve(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(60))
	f.follow(brokerSiblingType, "slice", "ingress")
	f.follow(brokerRelatedType, podLabels(0, 30)...)
	result := f.read()
	require.Equal(t, "ready", result.State)
	require.Len(t, result.Page.Rows, 62)
	require.Equal(t, "complete", result.Page.Coverage)
	require.Zero(t, f.provider.getsOf(brokerSiblingType))
	require.Equal(t, 30, f.provider.getsOf(brokerRelatedType), "the 30 Pods nothing observes")
}

// A plugin call must never wait behind a host lock, and no host lock may wait behind a plugin call.
func TestExtensionReadHoldsNoLockWhileItCallsThePlugin(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(40))
	free := func(try func() bool, unlock func()) bool {
		for range 20 {
			if try() {
				unlock()
				return true
			}
			time.Sleep(time.Millisecond)
		}
		return false
	}
	var held atomic.Int32
	f.provider.getHook = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		for _, mu := range []struct {
			try    func() bool
			unlock func()
		}{
			{f.service.mu.TryLock, f.service.mu.Unlock},
			{f.ctrl.pluginsMu.TryLock, f.ctrl.pluginsMu.Unlock},
			{f.ctrl.sources.stateMu.TryLock, f.ctrl.sources.stateMu.Unlock},
			{f.ctrl.finite.mu.TryLock, f.ctrl.finite.mu.Unlock},
		} {
			if !free(mu.try, mu.unlock) {
				held.Add(1)
			}
		}
		return resourcev2.Record{}, false, nil
	}
	result := f.read()
	require.Len(t, result.Page.Rows, 42)
	require.Equal(t, 40, f.provider.getsOf(brokerRelatedType))
	require.Zero(t, held.Load(), "a host lock was held while the plugin was called")
}

func TestExtensionReadCancelledWhileVerifyingStartsNoMoreGetsAndAnswersNothing(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(100))
	ctx, cancel := context.WithCancel(f.window)
	defer cancel()
	f.provider.getHook = func(call context.Context, _ resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		cancel()
		<-call.Done() // a transport stops a Get when its read is cancelled
		return resourcev2.Record{}, true, call.Err()
	}
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, f.run(ctx, f.key, f.proof))
	require.Eventually(t, func() bool {
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		return len(f.service.windows) == 0
	}, 5*time.Second, time.Millisecond, "the read's lane is released only after its last Get returned")
	require.LessOrEqual(t, f.provider.getsOf(brokerRelatedType)+f.provider.getsOf(brokerSiblingType), evidenceLookupWorkers)
}

// The generation fence stands after the Gets, not before them: an owner reloaded while they run delivers nothing.
func TestExtensionReadReplacedGenerationDeliversNothingWhileItsGetsAreInFlight(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(20))
	var once sync.Once
	f.provider.getHook = func(_ context.Context, get resourcev2.GetRequest) (resourcev2.Record, bool, error) {
		if get.Reference.Address.Type == brokerRelatedType { // not the root's own Get, which comes first
			once.Do(func() {
				f.ctrl.pluginsMu.Lock()
				f.ctrl.plugins[brokerOwnerID] = &pluginState{provider: f.provider, version: 1, cancel: func() {}, ctx: context.Background(), generationID: "replacement"}
				f.ctrl.pluginsMu.Unlock()
			})
		}
		return resourcev2.Record{}, false, nil
	}
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, f.read())
	require.Equal(t, 20, f.provider.getsOf(brokerRelatedType), "the Gets ran: it is the answer that is withheld")
}

// raise lifts a high-water mark without losing a concurrent update.
func raise(mark *atomic.Int64, value int64) {
	for {
		seen := mark.Load()
		if value <= seen || mark.CompareAndSwap(seen, value) {
			return
		}
	}
}

type getterFunc func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error)

func (g getterFunc) Get(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	return g(ctx, request)
}

// objectRecord is the answer of an owner that serves exactly the object asked for.
func objectRecord(request resourcev2.GetRequest) resourcev2.Record {
	a := request.Reference.Address
	record := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
	record.Reference.Incarnation = request.Reference.Incarnation
	return record
}

// slowGetter answers after d, or stops with the context of its read.
func slowGetter(started *atomic.Int32, d time.Duration) getterFunc {
	return func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		started.Add(1)
		select {
		case <-time.After(d):
			return objectRecord(request), nil
		case <-ctx.Done():
			return resourcev2.Record{}, ctx.Err()
		}
	}
}

// newLookupHarness settles owed Gets without a controller: all lookup needs is a getter, a principal and the read's context.
func newLookupHarness(ctx context.Context, get getterFunc) *relatedEvidence {
	return &relatedEvidence{ctx: ctx, principal: "principal", getter: get, replies: evidenceReplies{remaining: maxEvidenceTotalReplyBytes}}
}

// owedJobs are n objects of one family that nothing observes.
func owedJobs(ctx context.Context, n int) []*lookupJob {
	family := &evidenceFamily{descriptor: canonicalTestCatalog("owner", "kind").Types[0]}
	jobs := make([]*lookupJob, n)
	for i := range jobs {
		uid := "uid"
		ref := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "owner", Authority: "west", Type: "kind", ID: "object-" + strconv.Itoa(i), Scope: []resourcev2.ScopeEntry{}}, Incarnation: &uid}
		jobs[i] = &lookupJob{
			entry:  &checkedEvidence{ref: ref, pending: true},
			ctx:    ctx,
			get:    resourcev2.GetRequest{Route: resourcev2.AccessRoute{Connection: "west"}, Reference: ref, Representation: "native"},
			family: family,
		}
	}
	return jobs
}

// settled counts the jobs allowed and the jobs refused, and fails for a job that is still pending.
func settled(t *testing.T, jobs []*lookupJob) (int, int) {
	t.Helper()
	allowed, refused := 0, 0
	for _, job := range jobs {
		require.False(t, job.entry.pending, "every owed Get is settled")
		if job.entry.allowed {
			allowed++
		} else {
			refused++
		}
	}
	return allowed, refused
}

func TestExtensionReadLookupRunsTheWorkersTogetherAndNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inflight, peak atomic.Int64
		e := newLookupHarness(context.Background(), func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			raise(&peak, inflight.Add(1))
			defer inflight.Add(-1)
			time.Sleep(time.Second)
			return objectRecord(request), nil
		})
		jobs := owedJobs(context.Background(), 5*evidenceLookupWorkers)
		start := time.Now()
		e.lookup(jobs)
		require.Equal(t, 5*time.Second, time.Since(start), "five rounds: the Gets overlap, and no more than the workers run at once")
		require.EqualValues(t, evidenceLookupWorkers, peak.Load())
		allowed, refused := settled(t, jobs)
		require.Equal(t, 5*evidenceLookupWorkers, allowed)
		require.Zero(t, refused)
		require.False(t, e.limited)
	})
}

func TestExtensionReadLookupStopsBeforeTheReadsDeadlineAndLeavesItPartial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), extensionReadTimeout)
		defer cancel()
		var started atomic.Int32
		e := newLookupHarness(ctx, slowGetter(&started, time.Second))
		jobs := owedJobs(ctx, 5*evidenceLookupWorkers)
		start := time.Now()
		e.lookup(jobs)
		require.Equal(t, extensionReadTimeout-evidenceDeadlineMargin, time.Since(start))
		require.NoError(t, ctx.Err(), "the read is still inside its own deadline, so it answers")
		require.True(t, e.limited)
		allowed, refused := settled(t, jobs)
		require.Equal(t, 4*evidenceLookupWorkers, allowed, "the Gets that finished before the margin count")
		require.Equal(t, evidenceLookupWorkers, refused, "the round cut by the margin does not")
	})
}

func TestExtensionReadLookupStopsEveryWorkerWhenTheReadIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var started atomic.Int32
		e := newLookupHarness(ctx, slowGetter(&started, time.Second))
		jobs := owedJobs(ctx, 5*evidenceLookupWorkers)
		time.AfterFunc(1500*time.Millisecond, cancel)
		start := time.Now()
		e.lookup(jobs)
		require.Equal(t, 1500*time.Millisecond, time.Since(start), "the Gets in flight stop with the read")
		require.EqualValues(t, 2*evidenceLookupWorkers, started.Load(), "and none starts after it")
		allowed, refused := settled(t, jobs)
		require.Equal(t, evidenceLookupWorkers, allowed)
		require.Equal(t, 4*evidenceLookupWorkers, refused)
	})
}

// The transport enforces the ceiling a Get reserved, so a reply over it is never delivered. What one read receives is
// then at most what it reserved, and it reserves at most the budget.
func TestExtensionReadLookupBoundsWhatOneReadReceives(t *testing.T) {
	body := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strings.Repeat("x", 200<<10)}}}
	var received, widest atomic.Int64
	e := newLookupHarness(context.Background(), func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := objectRecord(request)
		record.Body = body
		size, err := resourcev2.RecordWireSize(record)
		limit, reserved := extensionread.ReplyLimit(ctx)
		if err != nil || !reserved || size > limit {
			return resourcev2.Record{}, resourcev2.NewError("RESOURCE_LIMIT", "reply larger than its limit")
		}
		received.Add(int64(size))
		widest.Store(max(widest.Load(), int64(limit)))
		return record, nil
	})
	jobs := owedJobs(context.Background(), maxEvidenceLookups)
	e.lookup(jobs)
	allowed, refused := settled(t, jobs)
	require.LessOrEqual(t, received.Load(), int64(maxEvidenceTotalReplyBytes))
	require.LessOrEqual(t, widest.Load(), int64(maxEvidenceReplyBytes), "no Get may reserve more than its ceiling")
	require.Greater(t, allowed, maxEvidenceTotalReplyBytes/(250<<10), "the budget is spent on replies, not wasted on reservations")
	require.Positive(t, refused, "the objects that no longer fit are not verified")
	require.True(t, e.limited, "and the read says so")
}

func TestExtensionReadLookupRefusesAReplyOverItsCeiling(t *testing.T) {
	body := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strings.Repeat("x", maxEvidenceReplyBytes)}}}
	e := newLookupHarness(context.Background(), func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := objectRecord(request)
		record.Body = body
		return record, nil
	})
	jobs := owedJobs(context.Background(), 1)
	e.lookup(jobs)
	allowed, refused := settled(t, jobs)
	require.Zero(t, allowed)
	require.Equal(t, 1, refused)
	require.True(t, e.limited)
}

// Only the owner's refusal of an object is invisible in coverage. A failure of any other kind is not a refusal.
func TestExtensionReadLookupSeparatesRefusalFromFailure(t *testing.T) {
	for code, limited := range map[string]bool{
		"PERMISSION_DENIED": false, "NOT_FOUND": false,
		"UNAVAILABLE": true, "INTERNAL": true, "RESET_REQUIRED": true, "TIMEOUT": true, "RESOURCE_LIMIT": true,
	} {
		t.Run(code, func(t *testing.T) {
			e := newLookupHarness(context.Background(), func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError(code, "private reason")
			})
			jobs := owedJobs(context.Background(), 3)
			e.lookup(jobs)
			allowed, refused := settled(t, jobs)
			require.Zero(t, allowed)
			require.Equal(t, 3, refused)
			require.Equal(t, limited, e.limited)
		})
	}
}
