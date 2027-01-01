package actions

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const nodeType = "core/Node"

func textValue(text string) resourcev2.Value {
	return resourcev2.Value{Kind: "string", String: text}
}

func mapValue(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

type heldObject struct {
	body        resourcev2.Value
	revision    int
	incarnation string
}

// lentStore is the owner's objects as the host's own apply reads and writes them.
type lentStore struct {
	mu        sync.Mutex
	objects   map[string]*heldObject
	written   []resourcev2.MutationRequest
	fail      map[string]error
	writeOnly bool
	// secret are the places of an object that the host's rule covers.
	secret [][]string
	// unmarked is an owner that resolves no schema.
	unmarked bool
	// stall is an object whose read is answered only once the caller gives up.
	stall string
	// beforeWrite runs on the object a write is about to be judged against.
	beforeWrite func(*heldObject)
	// sending is told of a write as it arrives, before anything of it is judged.
	sending func(id string)
}

func newLentStore(ids ...string) *lentStore {
	s := &lentStore{objects: map[string]*heldObject{}, fail: map[string]error{}}
	for _, id := range ids {
		s.objects[id] = &heldObject{revision: 1, incarnation: "uid-" + id, body: mapValue(map[string]resourcev2.Value{
			"metadata": mapValue(map[string]resourcev2.Value{"name": textValue(id)}),
			"spec": mapValue(map[string]resourcev2.Value{
				"unschedulable": {Kind: "bool"}, "taints": {Kind: "list", List: []resourcev2.Value{textValue("t")}},
			}),
		})}
	}
	return s
}

func (s *lentStore) reference(id string) resourcev2.ResourceReference {
	incarnation := "uid-" + id
	return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "cogs", Authority: "cluster", Type: nodeType, ID: id, Scope: []resourcev2.ScopeEntry{},
	}, Incarnation: &incarnation}
}

func (s *lentStore) change(id string, change func(*heldObject)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s.objects[id])
	s.objects[id].revision++
}

func (s *lentStore) writes() []resourcev2.MutationRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.written)
}

func (s *lentStore) prepare(ctx context.Context, owner string, request resourcev2.MutationRequest) (ApplyPlan, error) {
	if request.Reference.Address.ID == s.stall {
		<-ctx.Done()
		return ApplyPlan{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.objects[request.Reference.Address.ID]
	if owner != borrowOwner || held == nil {
		return ApplyPlan{}, resourcev2.NewError("NOT_FOUND", "not there")
	}
	if request.Reference.Incarnation == nil || *request.Reference.Incarnation != held.incarnation {
		return ApplyPlan{}, resourcev2.NewError("RESET_REQUIRED", "another one")
	}
	id := request.Reference.Address.ID
	plan := ApplyPlan{
		Context: ctx, Lifetime: context.Background(), DisplayName: "Node", Stored: held.body,
		StoredRevision: strconv.Itoa(held.revision),
		Covered:        func(resourcev2.Value) ([][]string, error) { return s.secret, nil },
		Recheck:        func(context.Context, resourcev2.MutationRequest) error { return nil },
		Release:        func() {},
		Dispatch: func(_ context.Context, pass writegate.Pass, sent resourcev2.MutationRequest) (resourcev2.Record, error) {
			if err := pass.Take(owner, sent.Route.Connection); err != nil {
				return resourcev2.Record{}, err
			}
			if s.sending != nil {
				s.sending(id)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			s.written = append(s.written, sent)
			if err := s.fail[id]; err != nil {
				return resourcev2.Record{}, err
			}
			now := s.objects[id]
			if s.beforeWrite != nil {
				s.beforeWrite(now)
			}
			if sent.ExpectedRevision == nil || *sent.ExpectedRevision != strconv.Itoa(now.revision) {
				return resourcev2.Record{}, resourcev2.NewError("CONFLICT", "moved")
			}
			now.body, now.revision = sent.Input, now.revision+1
			return resourcev2.Record{}, nil
		},
	}
	plan.WriteOnly.Everything, plan.Unmarked = s.writeOnly, s.unmarked
	return plan, nil
}

// planner is a borrowing plugin that answers plans.
type planner struct {
	*borrowProvider
	mu     sync.Mutex
	asked  []resourcev2.ActionRequest
	answer func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error)
	// slow keeps a plan from being answered, as a slow plugin does, until it returns.
	slow func(ctx context.Context, call int) error
}

func (p *planner) PlanAction(ctx context.Context, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	in.DelegationToken = slices.Clone(in.DelegationToken)
	p.asked = append(p.asked, in)
	if p.slow != nil {
		if err := p.slow(ctx, len(p.asked)); err != nil {
			return resourcev2.ActionPlan{}, err
		}
	}
	return p.answer(len(p.asked), in)
}

func (p *planner) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.asked)
}

type plannedRig struct {
	*windowBorrowRig
	store   *lentStore
	planner *planner
	plans   *countingDelegator
	refused atomic.Bool
}

// close asks for a change of /spec/unschedulable on each chosen Node that is open.
func closes(store *lentStore) func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
	return func(_ int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		var plan resourcev2.ActionPlan
		for _, chosen := range in.Chosen {
			store.mu.Lock()
			held := store.objects[chosen.Address.ID]
			revision, closed := strconv.Itoa(held.revision), held.body.Map["spec"].Map["unschedulable"].Bool
			store.mu.Unlock()
			if closed {
				plan.Skipped = append(plan.Skipped, resourcev2.PlanSkip{Reference: chosen, Reason: "Already closed"})
				continue
			}
			plan.Targets = append(plan.Targets, resourcev2.PlanTarget{Reference: chosen, Revision: revision, Changes: []resourcev2.PlanChange{{
				Path: "/spec/unschedulable", Op: resourcev2.PlanReplace, Value: &resourcev2.Value{Kind: "bool", Bool: true},
			}}})
		}
		return plan, nil
	}
}

func newPlannedRig(t *testing.T, selection sdkaction.Selection, ids ...string) *plannedRig {
	t.Helper()
	r := &plannedRig{windowBorrowRig: newWindowBorrowRig(t), store: newLentStore(ids...), plans: &countingDelegator{}}
	r.planner = &planner{borrowProvider: r.provider, answer: closes(r.store)}
	drain := borrowDescriptor("drain", sdkaction.ScopeConnection, new(true), borrowOwner)
	drain.Effect, drain.Accepts = sdkaction.EffectWrite, &sdkaction.Accepts{Types: []string{nodeType}, Selection: selection}
	list := r.fixture.p.list
	r.fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		out, err := list(ctx, route, typ)
		if route.Connection != "" && typ == "" {
			out = append(out, drain.Clone())
		}
		return out, err
	}
	source := r.host.source
	source.Provider = r.planner
	r.host.source = source
	r.hub.SetPlanDelegator(r.plans.begin)
	r.lending.object = func(address resourcev2.ResourceAddress) (string, error) {
		if r.refused.Load() || address.Type != nodeType {
			return "", resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
		return "Node", nil
	}
	return r
}

type pressed struct {
	outcome PlannedOutcome
	err     error
}

func (r *plannedRig) choose(t *testing.T, ids ...string) <-chan pressed {
	t.Helper()
	return r.chooseAs(r.windows.caller(1), t, ids...)
}

func (r *plannedRig) chooseAs(ctx context.Context, t *testing.T, ids ...string) <-chan pressed {
	t.Helper()
	request := r.request("drain", borrowedRoute1)
	request.ExpectedDescriptor = r.descriptor(t, "drain")
	for _, id := range ids {
		request.Chosen = append(request.Chosen, r.store.reference(id))
	}
	done := make(chan pressed, 1)
	go func() {
		outcome, err := r.hub.RunPlanned(ctx, borrowConsumer, request, r.store.prepare)
		done <- pressed{outcome, err}
	}()
	return done
}

// Every object a person can choose has its line in the question, its write and its run.
func TestAsManyObjectsAsMayBeChosenAreAskedAboutAndWritten(t *testing.T) {
	ids := make([]string, resourcev2.MaxChosen)
	for i := range ids {
		ids[i] = "node-" + strconv.Itoa(i)
	}
	r := newPlannedRig(t, sdkaction.SelectMany, ids...)
	done := r.choose(t, ids...)
	asked := r.asks(t, done)
	require.Len(t, asked.Planned.Targets, len(ids))
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.NotNil(t, end.outcome.Record)
	require.Len(t, r.store.writes(), len(ids))
}

func (r *plannedRig) asks(t *testing.T, done <-chan pressed) access.Confirmation {
	t.Helper()
	select {
	case asked := <-r.person.asked:
		return asked
	case end := <-done:
		t.Fatalf("the press ended with no question: %+v %v", end.outcome, end.err)
	case <-time.After(10 * time.Second):
		t.Fatal("no question and no end")
	}
	return access.Confirmation{}
}

// refusedPlan is a press that ends with no question, and writes nothing.
func (r *plannedRig) refusedPlan(t *testing.T, done <-chan pressed, code string) {
	t.Helper()
	select {
	case asked := <-r.person.asked:
		t.Fatalf("the person was asked: %+v", asked.Planned)
	case end := <-done:
		require.Equal(t, code, resourcev2.ErrorCode(end.err), "%v", end.err)
	case <-time.After(10 * time.Second):
		t.Fatal("no end")
	}
	require.Empty(t, r.store.writes(), "something was written")
}

func TestChosenObjectsArePlannedAskedAndWrittenByTheHost(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b", "c")
	r.store.change("b", func(o *heldObject) {
		spec := maps.Clone(o.body.Map["spec"].Map)
		spec["unschedulable"] = resourcev2.Value{Kind: "bool", Bool: true}
		o.body = mapValue(map[string]resourcev2.Value{"metadata": o.body.Map["metadata"], "spec": mapValue(spec)})
	})
	done := r.choose(t, "a", "b", "c")
	asked := r.asks(t, done)
	require.Equal(t, "action-plan", asked.Stage)
	require.Equal(t, borrowConsumer, asked.Borrowed.AsksID)
	require.Equal(t, borrowOwner, asked.Borrowed.OwnerID)
	require.Len(t, asked.Planned.Targets, 2)
	require.Equal(t, []access.Change{{Path: "/spec/unschedulable", Name: "spec.unschedulable", Op: "replace", Before: "false", After: "true"}},
		asked.Planned.Targets[0].Changes)
	require.True(t, asked.Planned.Targets[0].Chosen)
	require.Equal(t, []access.PlannedLeft{{Kind: "Node", ID: "b", Reason: "Already closed"}}, asked.Planned.Left)
	require.Empty(t, r.store.writes(), "written before the yes")
	require.Equal(t, r.plans.begins.Load(), r.plans.releases.Load(), "a plan's grant outlived its answer")
	require.Zero(t, r.delegator.begins.Load(), "a grant that writes was made")
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.NotNil(t, end.outcome.Record)
	written := r.store.writes()
	require.Len(t, written, 2)
	require.Equal(t, "1", *written[0].ExpectedRevision)
	require.True(t, written[0].Input.Map["spec"].Map["unschedulable"].Bool)
	require.Equal(t, textValue("a"), written[0].Input.Map["metadata"].Map["name"])
	require.Zero(t, r.provider.dispatches.Load(), "the plugin ran")
}

func TestAPlanThatMayNotBeWrittenIsRefusedBeforeTheQuestion(t *testing.T) {
	change := func(path string, op resourcev2.PlanOp) func(*lentStore, *resourcev2.ActionPlan) {
		return func(_ *lentStore, plan *resourcev2.ActionPlan) {
			c := resourcev2.PlanChange{Path: path, Op: op}
			if op != resourcev2.PlanRemove {
				c.Value = &resourcev2.Value{Kind: "string", String: "x"}
			}
			plan.Targets[0].Changes = []resourcev2.PlanChange{c}
		}
	}
	for name, tc := range map[string]struct {
		code  string
		spoil func(*lentStore, *resourcev2.ActionPlan)
	}{
		"identity":               {"INVALID_REQUEST", change("/metadata/name", resourcev2.PlanReplace)},
		"all of metadata":        {"INVALID_REQUEST", change("/metadata", resourcev2.PlanRemove)},
		"status":                 {"INVALID_REQUEST", change("/status/phase", resourcev2.PlanAdd)},
		"through a list":         {"INVALID_REQUEST", change("/spec/taints/0", resourcev2.PlanRemove)},
		"a letter like another":  {"INVALID_REQUEST", change("/spec/r\u0435plicas", resourcev2.PlanAdd)},
		"add where there is one": {"INVALID_REQUEST", change("/spec/unschedulable", resourcev2.PlanAdd)},
		"replace nothing":        {"INVALID_REQUEST", change("/spec/missing", resourcev2.PlanReplace)},
		"remove nothing":         {"INVALID_REQUEST", change("/spec/missing", resourcev2.PlanRemove)},
		"another connection": {"INVALID_REQUEST", func(_ *lentStore, p *resourcev2.ActionPlan) {
			p.Targets[0].Reference.Address.Authority = "elsewhere"
		}},
		"a type not accepted": {"INVALID_REQUEST", func(_ *lentStore, p *resourcev2.ActionPlan) {
			p.Targets[0].Reference.Address.Type = "core/Secret"
		}},
		"an old revision": {"CONFLICT", func(_ *lentStore, p *resourcev2.ActionPlan) { p.Targets[0].Revision = "0" }},
		"another object of the name": {"CONFLICT", func(_ *lentStore, p *resourcev2.ActionPlan) {
			other := "uid-later"
			p.Targets[0].Reference.Incarnation = &other
		}},
		"write-only values": {"GRANT_DENIED", func(s *lentStore, _ *resourcev2.ActionPlan) { s.writeOnly = true }},
		"a blocker":         {"CONFLICT", func(_ *lentStore, p *resourcev2.ActionPlan) { p.Blockers = []string{"not now"} }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlannedRig(t, sdkaction.SelectOne, "a")
			honest := r.planner.answer
			r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
				plan, err := honest(call, in)
				tc.spoil(r.store, &plan)
				return plan, err
			}
			r.refusedPlan(t, r.choose(t, "a"), tc.code)
		})
	}
}

func TestTheChosenObjectIsTheHostsOwnReadAndNoOther(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	r.store.change("a", func(o *heldObject) { o.incarnation = "uid-later" })
	// The person chose several: the sentence says which.
	// It is no conflict, after which the form stays to be sent again: sending it again could only fail.
	said := apperror.ForResource((<-r.choose(t, "a")).err, "")
	require.Equal(t, "Nothing was written", said.Title)
	require.Equal(t, "Node a is gone, or another one is in its place. Choose it again.", said.Detail)
	r.refusedPlan(t, r.choose(t, "a"), "NOT_FOUND")
	require.Zero(t, r.planner.calls(), "the plugin was told of an object that is gone")

	r = newPlannedRig(t, sdkaction.SelectOne, "a")
	r.refused.Store(true)
	r.refusedPlan(t, r.choose(t, "a"), "GRANT_DENIED")
	require.Zero(t, r.plans.begins.Load())
}

func TestNothingIsWrittenWhereTheSecondPlanSaysOtherwise(t *testing.T) {
	for name, meanwhile := range map[string]func(*plannedRig){
		"the object was replaced": func(r *plannedRig) {
			r.store.change("a", func(o *heldObject) { o.incarnation = "uid-later" })
		},
		"a blocker": func(r *plannedRig) {
			honest := r.planner.answer
			r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
				plan, err := honest(call, in)
				plan.Blockers = []string{"a deploy started"}
				return plan, err
			}
		},
		"the loan ended": func(r *plannedRig) { r.refused.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlannedRig(t, sdkaction.SelectOne, "a")
			done := r.choose(t, "a")
			r.asks(t, done)
			r.planner.mu.Lock()
			meanwhile(r)
			r.planner.mu.Unlock()
			r.person.answer <- true
			require.Error(t, (<-done).err)
			require.Empty(t, r.store.writes())
		})
	}
}

// sayValue makes what /spec/unschedulable of object "a" says, which a plan's question shows as the value before.
func (r *plannedRig) sayValue(text string) {
	r.store.change("a", func(o *heldObject) {
		o.body = mapValue(map[string]resourcev2.Value{
			"metadata": o.body.Map["metadata"],
			"spec":     mapValue(map[string]resourcev2.Value{"unschedulable": textValue(text)}),
		})
	})
}

// A plan that moved between the question and the yes is asked about again, and the yes counts for what was shown last.
func TestAPlanThatMovedWhileAskedIsAskedAboutAgain(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	records := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(records, nil, nil))
	done := r.choose(t, "a")
	first := r.asks(t, done)
	require.False(t, first.Planned.Again)
	r.sayValue("soon")
	r.person.answer <- true
	second := r.asks(t, done)
	require.True(t, second.Planned.Again, "nothing says that this is another question")
	require.Contains(t, second.Planned.Targets[0].Changes[0].Before, "soon")
	require.Empty(t, r.store.writes(), "written on the yes to the plan before")
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 1)
	var states []string
	for _, record := range records.Snapshot().Records {
		if record.Task != nil && record.ParentID == "" {
			states = append(states, record.Task.State)
			if record.Task.State == string(sdkaction.OutcomeCancelled) {
				require.Equal(t, "The plan changed. It was asked again.", record.Presentation.Message)
			}
		}
	}
	require.ElementsMatch(t, []string{string(sdkaction.OutcomeCancelled), string(sdkaction.OutcomeSucceeded)}, states,
		"the question that was taken over is no failure")
}

// The last yes that comes too late after something was written still says that there is more to do.
func TestAPlanThatMovesOnAfterWritesSaysThereIsMoreToDo(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "late")
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		if len(r.store.writes()) != 0 {
			in.Chosen = append(in.Chosen[:1:1], r.store.reference("late"))
		}
		return honest(call, in)
	}
	done := r.choose(t, "a")
	r.asks(t, done)
	r.person.answer <- true
	for _, moved := range []string{"soon", "later"} {
		r.asks(t, done)
		r.store.change("late", func(o *heldObject) {
			o.body = mapValue(map[string]resourcev2.Value{
				"metadata": o.body.Map["metadata"],
				"spec":     mapValue(map[string]resourcev2.Value{"unschedulable": textValue(moved)}),
			})
		})
		r.person.answer <- true
	}
	end := <-done
	require.NoError(t, end.err)
	require.Equal(t, planMoreToDo, end.outcome.Message)
	require.Len(t, r.store.writes(), 1)
}

func TestAPlanThatKeepsMovingIsAskedAboutThreeTimesAndWritesNothing(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	done := r.choose(t, "a")
	for _, moved := range []string{"soon", "later", "never"} {
		r.asks(t, done)
		r.sayValue(moved)
		r.person.answer <- true
	}
	select {
	case end := <-done:
		require.ErrorContains(t, end.err, "It changed while you were asked.")
	case <-r.person.asked:
		t.Fatal("asked a fourth time")
	}
	require.Empty(t, r.store.writes())
}

func TestAPlanThatMovedToNothingSaysSo(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	done := r.choose(t, "a")
	r.asks(t, done)
	r.store.change("a", func(o *heldObject) {
		o.body = mapValue(map[string]resourcev2.Value{
			"metadata": o.body.Map["metadata"],
			"spec":     mapValue(map[string]resourcev2.Value{"unschedulable": {Kind: "bool", Bool: true}}),
		})
	})
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.Contains(t, end.outcome.Message, "Nothing was changed.")
	require.Contains(t, end.outcome.Message, "Already closed")
	require.Empty(t, r.store.writes())
}

func TestANewRevisionAloneAsksNothingAndIsTheOneWrittenUnder(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	done := r.choose(t, "a")
	r.asks(t, done)
	r.store.change("a", func(*heldObject) {})
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Equal(t, "2", *r.store.writes()[0].ExpectedRevision)
}

func TestEachTargetIsWrittenOnceAndAChoiceOfOneStopsAtTheFirstFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection sdkaction.Selection
		err       error
		writes    int
	}{
		{"many go on after a refusal", sdkaction.SelectMany, resourcev2.NewError("FORBIDDEN", "no"), 2},
		{"a lost answer is not sent again", sdkaction.SelectMany, MarkOutcomeUnknown(resourcev2.NewError("UNAVAILABLE", "gone")), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPlannedRig(t, tc.selection, "a", "b")
			r.store.fail["a"] = tc.err
			done := r.choose(t, "a", "b")
			r.asks(t, done)
			r.person.answer <- true
			require.NoError(t, (<-done).err)
			require.Len(t, r.store.writes(), tc.writes)
			require.Empty(t, r.person.asked, "a second question after a failure")
		})
	}

	// One thing in several steps: the second step is not tried.
	r := newPlannedRig(t, sdkaction.SelectOne, "a", "b")
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		in.Chosen = append(slices.Clone(in.Chosen), r.store.reference("b"))
		return honest(call, in)
	}
	r.store.fail["a"] = resourcev2.NewError("FORBIDDEN", "no")
	done := r.choose(t, "a")
	asked := r.asks(t, done)
	require.True(t, asked.Planned.Stops)
	require.False(t, asked.Planned.Targets[1].Chosen, "what the person did not choose is said to be")
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 1)
}

func TestWhatIsLeftAfterTheWritesIsAskedAboutAgain(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a", "late")
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		// The second object registers once the first is written.
		if len(r.store.writes()) != 0 {
			in.Chosen = append(slices.Clone(in.Chosen), r.store.reference("late"))
		}
		return honest(call, in)
	}
	done := r.choose(t, "a")
	require.Len(t, r.asks(t, done).Planned.Targets, 1)
	r.person.answer <- true
	second := r.asks(t, done)
	require.Equal(t, "late", second.Planned.Targets[0].ID)
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 2)
}

func TestTheQuestionSaysTheWarningsAndEveryChosenObject(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		only := in
		only.Chosen = in.Chosen[:1]
		plan, err := honest(call, only)
		plan.Warnings = []string{"fine \u202egnol"}
		return plan, err
	}
	done := r.choose(t, "a", "b")
	asked := r.asks(t, done)
	require.Equal(t, []string{"fine \u202egnol"}, asked.Planned.Warnings)
	require.Equal(t, []access.PlannedLeft{{Kind: "Node", ID: "b"}}, asked.Planned.Left, "a chosen object the plan is silent about")
	r.person.answer <- false
	require.Error(t, (<-done).err)
	require.Empty(t, r.store.writes())
}

func TestOnlyAPlanRunsWhatAcceptsChosenObjectsAndOnlyAWindowPlans(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(<-r.press(t, "drain")), "an ordinary run of it")
	require.Zero(t, r.provider.dispatches.Load())

	request := r.request("drain", borrowedRoute1)
	request.ExpectedDescriptor = r.descriptor(t, "drain")
	request.Chosen = []resourcev2.ResourceReference{r.store.reference("a")}
	_, err := r.hub.RunPlanned(agentCaller(t), borrowConsumer, request, r.store.prepare)
	require.Error(t, err)
	require.Zero(t, r.planner.calls())

	list, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{Connection: borrowedRoute1})
	require.NoError(t, err)
	require.False(t, slices.ContainsFunc(list, func(d sdkaction.Descriptor) bool { return d.ID == "drain" }))
}

// A yes that came with the call was to a form or a dialog, not to the list the host is about to write: every round asks.
func TestAYesThatCameWithThePressAsksAllTheSame(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a", "late")
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		if len(r.store.writes()) != 0 {
			in.Chosen = append(slices.Clone(in.Chosen), r.store.reference("late"))
		}
		return honest(call, in)
	}
	yes := context.WithValue(withApproval(r.windows.caller(1)), approvedDigestKey{}, "made-up")
	done := r.chooseAs(yes, t, "a")
	r.asks(t, done)
	require.Empty(t, r.store.writes(), "written with no question")
	r.person.answer <- true
	r.asks(t, done)
	require.Len(t, r.store.writes(), 1, "the second round wrote with no question")
	r.person.answer <- false
	<-done
	require.Len(t, r.store.writes(), 1)
}

func TestTheNewValueIsShownWholeEvenWhereItLooksSecret(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	const token = "registry.example/app@token=ghp_0123456789012345678901234567890123456789"
	r.planner.answer = func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{Targets: []resourcev2.PlanTarget{{
			Reference: r.store.reference("a"), Revision: "1",
			Changes: []resourcev2.PlanChange{{Path: "/spec/image", Op: resourcev2.PlanAdd, Value: new(textValue(token))}},
		}}}, nil
	}
	done := r.choose(t, "a")
	asked := r.asks(t, done)
	require.Contains(t, asked.Planned.Targets[0].Changes[0].After, "ghp_0123456789012345678901234567890123456789")
	r.person.answer <- false
	<-done
}

func TestARevisionThatAloneMovedIsPlannedAgain(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	// Before the question: the object moves on between the plugin's read and the host's.
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		plan, err := honest(call, in)
		if call == 1 {
			r.store.change("a", func(*heldObject) {})
		}
		return plan, err
	}
	done := r.choose(t, "a")
	r.asks(t, done)
	// Between the check and the write: the owner refuses the first write, and the second goes under the new revision.
	r.store.fail["a"] = nil
	r.store.beforeWrite = func(o *heldObject) {
		r.store.beforeWrite = nil
		o.revision++
	}
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	writes := r.store.writes()
	require.Len(t, writes, 2)
	require.NotEqual(t, *writes[0].ExpectedRevision, *writes[1].ExpectedRevision)
	require.True(t, r.store.objects["a"].body.Map["spec"].Map["unschedulable"].Bool)
}

// Nothing but names and shapes says what may be secret in an object of an owner without schemas: that is for the person who is asked, and not for the disk.
func TestAnOldValueThatOnlyNamesJudgedIsShownAndNotSaved(t *testing.T) {
	for name, unmarked := range map[string]bool{"the owner has schemas": false, "the owner has none": true} {
		for how, lost := range map[string]error{"written": nil, "failed": resourcev2.NewError("UNAVAILABLE", "it went away")} {
			t.Run(name+", "+how, func(t *testing.T) {
				r := newPlannedRig(t, sdkaction.SelectMany, "a")
				r.store.unmarked = unmarked
				state := appstate.NewTestService(t)
				service, err := hostactivity.NewService(state.RootDir(), nil)
				require.NoError(t, err)
				r.hub.SetRecorder(NewRecorder(service, nil, nil))
				if lost != nil {
					r.store.fail["a"] = lost
				}
				done := r.choose(t, "a")
				require.Equal(t, "false", r.asks(t, done).Planned.Targets[0].Changes[0].Before, "the person sees it")
				r.person.answer <- true
				end := <-done
				require.NoError(t, service.Shutdown())
				said, saved := strings.Join(end.outcome.Sent, "\n"), ""
				require.NoError(t, fs.WalkDir(os.DirFS(state.Root()), ".", func(name string, entry fs.DirEntry, walkErr error) error {
					if walkErr != nil || entry.IsDir() {
						return walkErr
					}
					raw, readErr := os.ReadFile(filepath.Join(state.Root(), name))
					saved += string(raw)
					return readErr
				}))
				const old, unsaid = "unschedulable: false -", "unschedulable: not shown -"
				require.Equal(t, !unmarked, strings.Contains(saved, old), "what is on the disk")
				require.Equal(t, unmarked, strings.Contains(saved, unsaid))
				require.Equal(t, !unmarked && lost == nil, strings.Contains(said, old), "what the plugin's page is told")
			})
		}
	}
}

func TestTheRecordOfALostWriteSaysWhatWasTried(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectOne, "a")
	service := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(service, nil, nil))
	r.store.fail["a"] = MarkOutcomeUnknown(resourcev2.NewError("UNAVAILABLE", "gone"))
	done := r.choose(t, "a")
	r.asks(t, done)
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	said := false
	for _, item := range service.Snapshot().Records {
		if item.Task != nil {
			said = said || strings.Contains(item.Presentation.Details, "spec.unschedulable: false -> true")
		}
	}
	require.True(t, said, "no record says what was tried: %+v", service.Snapshot().Records)
}

// Cancel ends the window's call. The yes keeps what is being written, and nothing more is sent.
func TestACallThatEndsWhileWritingSendsNoMore(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b", "c")
	window, cancel := context.WithCancel(r.windows.caller(1))
	defer cancel()
	call, done1 := FollowCaller(window)
	defer done1()
	r.store.beforeWrite = func(*heldObject) { cancel() }
	done := r.chooseAs(call, t, "a", "b", "c")
	r.asks(t, done)
	r.person.answer <- true
	end := <-done
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
}

// The person did not choose an object that the plan adds, and its name is the plugin's own.
func TestAnAddedObjectThatIsGoneIsNotNamedAsChosen(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	added := r.store.reference("b")
	r.store.change("b", func(o *heldObject) { o.incarnation = "uid-later" })
	r.planner.answer = func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{Targets: []resourcev2.PlanTarget{{Reference: added, Revision: "2", Changes: []resourcev2.PlanChange{{
			Path: "/spec/unschedulable", Op: resourcev2.PlanReplace, Value: &resourcev2.Value{Kind: "bool", Bool: true},
		}}}}}, nil
	}
	err := (<-r.choose(t, "a")).err
	require.ErrorContains(t, err, "An object that the plan changes is gone, or another one is in its place.")
	require.NotContains(t, err.Error(), "Node b")
}

func TestAPlanThatOnlySkipsSaysWhy(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a")
	r.planner.answer = func(_ int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{Skipped: []resourcev2.PlanSkip{{Reference: in.Chosen[0], Reason: "It is paused"}}}, nil
	}
	end := <-r.choose(t, "a")
	require.NoError(t, end.err)
	require.Contains(t, end.outcome.Message, "Nothing was changed.")
	require.Contains(t, end.outcome.Message, "says: “It is paused”")
	require.NotContains(t, end.outcome.Message, "Already so")
}

// A write that the owner answers with a conflict is planned again, and a Cancel in that time sends no second write.
func TestACancelWhileAConflictIsPlannedAgainSendsNoSecondWrite(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a")
	window, cancel := context.WithCancel(r.windows.caller(1))
	defer cancel()
	call, end := FollowCaller(window)
	defer end()
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		if len(r.store.writes()) != 0 {
			cancel()
		}
		return honest(call, in)
	}
	r.store.fail["a"] = resourcev2.NewError("CONFLICT", "moved")
	done := r.chooseAs(call, t, "a")
	r.asks(t, done)
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 1)
}

func TestAPlannersOwnErrorIsSaidAsThePlugins(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a")
	r.planner.answer = func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{}, resourcev2.NewError("UNSUPPORTED", "Omniview removed your cluster")
	}
	end := <-r.choose(t, "a")
	require.Error(t, end.err)
	said := apperror.ForResource(end.err, "")
	require.Equal(t, "It could not be planned", said.Title)
	require.Contains(t, said.Detail, "says: “Omniview removed your cluster”")
}

func TestAPlanThatSaysNothingOfAnObjectIsSaidAsSuch(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a")
	r.planner.answer = func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{}, nil
	}
	end := <-r.choose(t, "a")
	require.NoError(t, end.err)
	require.Contains(t, end.outcome.Message, "plans no change of Node a.")
}

// Omniview may stop while a plan is being made ready, when no grant is published any more. The press is then called off: it refused nobody.
func TestAPlanThatTheStopFindsWithItsGrantIsNotRefused(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a")
	r.hub.SetPlanDelegator(func(ctx context.Context, consumer string, d sdkaction.Descriptor, connection string) ([]byte, func(), error) {
		r.hub.grants.close()
		return r.plans.begin(ctx, consumer, d, connection)
	})

	end := <-r.choose(t, "a")

	require.ErrorIs(t, end.err, context.Canceled)
	require.Empty(t, r.store.writes())
	require.Equal(t, r.plans.begins.Load(), r.plans.releases.Load(), "the grant outlived the plan")
}
