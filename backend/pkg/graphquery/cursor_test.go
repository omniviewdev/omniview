package graphquery

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// caller is another caller of the hub: the call that a boundary admitted for a new scope of the kind, and the principal the scope issued.
func (f *fixture) caller(kind invocation.Kind) (context.Context, invocation.Principal) {
	f.t.Helper()
	scope := invocation.NewScope(kind)
	ctx, err := invocation.NewBoundary(nil).Admit(scope.Context(context.Background()), OperationFind, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(f.t, err)
	return ctx, scope.Principal()
}

// recordSecondRun records a second run of an action for the first pod, so that a page of one run has a page after it.
func (f *fixture) recordSecondRun() {
	f.t.Helper()
	f.ref.Advance(time.Second)
	stamp := f.ref.Clock()
	digest := strings.Repeat("a", 64)
	require.NoError(f.t, f.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: f.env, RunID: "run-2", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person",
		Outcome: "succeeded", Started: stamp, Finished: stamp,
		Links: []graphhistory.ActionLink{{Node: podRef(f.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}))
}

// answer is a page of a read, as the window is sent it, and the cursor of the page after it.
type answer struct {
	next string
	body string
}

// pagedRead is a read that pages, with the means to read a page of it as any caller, and to have the history give a cursor of its own for it.
type pagedRead struct {
	name string
	// read reads the page a cursor continues, a page of one, as the caller. other asks for another request of the same read: another resource, or another prefix.
	read func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error)
	// seam asks the history, and no hub, for the cursor of the page after the first.
	seam func(f *fixture) string
}

func answerOf(t *testing.T, next string, value any, err error) (answer, error) {
	t.Helper()
	if err != nil {
		return answer{}, err
	}
	body, marshalErr := json.Marshal(value)
	require.NoError(t, marshalErr)
	return answer{next: next, body: string(body)}, nil
}

func (f *fixture) podNamed(other bool) Target {
	if other {
		return f.pod("web-1")
	}
	return f.pod("web-0")
}

//nolint:gochecknoglobals // The reads that page, which the tests of a cursor loop over, and nothing writes.
var pagedReads = []pagedRead{
	{
		name: "find",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			request := FindRequest{Target: f.connection(), Type: "pods", Limit: 1, Cursor: cursor, IncludeRemoved: true}
			if other {
				request.Prefix = "web-1"
			}
			page, err := f.hub.Find(agentRead(ctx, f.t, OperationFind), principal, request)
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.Find(context.Background(), graphhistory.FindQuery{Environment: f.env, Type: "pods", Limit: 1, Allow: f.allow, IncludeRemoved: true})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "findFiltered",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			request := FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1, Cursor: cursor, IncludeRemoved: true}
			if other {
				request.Labels = map[string]string{"rev": "2"}
			}
			page, err := f.hub.Find(agentRead(ctx, f.t, OperationFind), principal, request)
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.Find(context.Background(), graphhistory.FindQuery{Labels: map[string]string{"rev": "1"}, Limit: 1, Allow: f.allow, IncludeRemoved: true})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "history",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			page, err := f.hub.History(agentRead(ctx, f.t, OperationHistory), principal, HistoryRequest{Target: f.podNamed(other), Limit: 1, Cursor: cursor})
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.History(context.Background(), graphhistory.HistoryQuery{Node: podRef(f.env, "web-0"), Limit: 1, Allow: f.allow})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "changes",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			page, err := f.hub.Changes(agentRead(ctx, f.t, OperationChanges), principal, ChangesRequest{Target: f.podNamed(other), Limit: 1, Cursor: cursor})
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.Changes(context.Background(), graphhistory.ChangesQuery{Root: podRef(f.env, "web-0"), Limit: 1, Allow: f.allow})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "changesOfPopulations",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			request := ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, Limit: 1, Cursor: cursor}
			if other {
				request.Connections[0].Types = []string{"pods"}
			}
			page, err := f.hub.Changes(agentRead(ctx, f.t, OperationChanges), principal, request)
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.PopulationChanges(context.Background(), graphhistory.PopulationChangesQuery{Populations: f.allow, Limit: 1, Allow: f.allow})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "actionRunsOfPopulations",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			request := ActionRunsRequest{Target: f.connection(), Limit: 1, Cursor: cursor}
			if other {
				request.Units = []Unit{{Type: "pods", Scope: nil}}
			}
			page, err := f.hub.ActionRuns(agentRead(ctx, f.t, OperationActionRuns), principal, request, DetailFull)
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.PopulationActionRuns(context.Background(), graphhistory.PopulationActionRunsQuery{Populations: f.allow, Limit: 1, Allow: f.allow})
			require.NoError(f.t, err)
			return out.Next
		},
	},
	{
		name: "actionRuns",
		read: func(f *fixture, ctx context.Context, principal invocation.Principal, cursor string, other bool) (answer, error) {
			page, err := f.hub.ActionRuns(agentRead(ctx, f.t, OperationActionRuns), principal, ActionRunsRequest{Target: f.podNamed(other), Limit: 1, Cursor: cursor}, DetailFull)
			return answerOf(f.t, page.Next, page, err)
		},
		seam: func(f *fixture) string {
			out, err := f.ref.ActionRuns(context.Background(), graphhistory.ActionRunsQuery{Node: podRef(f.env, "web-0"), Incarnation: "uid-web-0", Limit: 1, Allow: f.allow})
			require.NoError(f.t, err)
			return out.Next
		},
	},
}

// pagedFixture is a fixture with what every read that pages needs to have a second page.
func pagedFixture(t *testing.T, outside bool) *fixture {
	t.Helper()
	f := newFixture(t, outside)
	f.recordSecondRun()
	return f
}

// pagesOf reads every page of a read, a page of one, and fails when the read never ends.
func pagesOf(t *testing.T, f *fixture, read pagedRead) []answer {
	t.Helper()
	var pages []answer
	for cursor := ""; ; {
		page, err := read.read(f, f.ctx, f.principal, cursor, false)
		require.NoError(t, err, read.name)
		pages = append(pages, page)
		if page.next == "" {
			return pages
		}
		cursor = page.next
		require.Less(t, len(pages), 20, read.name)
	}
}

// The cursor of a page is the hub's own, and continues the answer for the caller it was given to.
func TestTheCursorOfAPageContinuesTheAnswerForTheCallerItWasGivenTo(t *testing.T) {
	for _, read := range pagedReads {
		t.Run(read.name, func(t *testing.T) {
			f := pagedFixture(t, false)

			first, err := read.read(f, f.ctx, f.principal, "", false)
			require.NoError(t, err)
			require.NotEmpty(t, first.next, "a page of one has a page after it")
			second, err := read.read(f, f.ctx, f.principal, first.next, false)

			require.NoError(t, err, "the cursor continues the answer for the caller it was given to")
			assert.NotEqual(t, first.body, second.body, "and the page it asks for is the next one")
			assert.LessOrEqual(t, len(first.next), MaxCursorBytes)
			assert.NotEqual(t, read.seam(f), first.next, "the window is never given the cursor of the history as it is")
		})
	}
}

// A cursor that this hub did not seal for this caller, this read and this request is not one this call gave, and the answer is one for every way it can fail: a window
// that is refused learns nothing of why, and the history is not asked.
func TestACursorIsRefusedForAnotherCallerAnotherKindAnotherReadAnotherRequestAndWhenItWasNotGiven(t *testing.T) {
	for _, read := range pagedReads {
		t.Run(read.name, func(t *testing.T) {
			f := pagedFixture(t, false)
			first, firstErr := read.read(f, f.ctx, f.principal, "", false)
			require.NoError(t, firstErr)
			cursor := first.next
			otherWindow, otherWindowPrincipal := f.caller(invocation.KindWindow)
			host, hostPrincipal := f.caller(invocation.KindHost)
			refusals := map[string]func() error{
				"another principal of the same kind": func() error { _, err := read.read(f, otherWindow, otherWindowPrincipal, cursor, false); return err },
				"another kind of caller":             func() error { _, err := read.read(f, host, hostPrincipal, cursor, false); return err },
				"another request of the same read":   func() error { _, err := read.read(f, f.ctx, f.principal, cursor, true); return err },
				"a cursor of the history as it is":   func() error { _, err := read.read(f, f.ctx, f.principal, read.seam(f), false); return err },
				"a cursor that was altered": func() error {
					altered := []byte(cursor)
					altered[len(altered)/2] ^= 1
					_, err := read.read(f, f.ctx, f.principal, string(altered), false)
					return err
				},
				"a cursor cut short":     func() error { _, err := read.read(f, f.ctx, f.principal, cursor[:len(cursor)/2], false); return err },
				"text that is no cursor": func() error { _, err := read.read(f, f.ctx, f.principal, "not a cursor", false); return err },
				"a cursor over the longest": func() error {
					_, err := read.read(f, f.ctx, f.principal, strings.Repeat("A", MaxCursorBytes+1), false)
					return err
				},
				"the handle of an environment": func() error { _, err := read.read(f, f.ctx, f.principal, string(f.env), false); return err },
			}
			for _, other := range pagedReads {
				if other.name != read.name {
					refusals["another read: "+other.name] = func() error { _, err := other.read(f, f.ctx, f.principal, cursor, false); return err }
				}
			}
			calls, computed := f.reader.callCount(), f.reaches

			words := make(map[string]bool)
			for name, refuse := range refusals {
				refusal := refuse()
				require.Error(t, refusal, name)
				assert.Equal(t, "INVALID_REQUEST", codeOf(refusal), name)
				words[refusal.Error()] = true
			}

			assert.Len(t, words, 1, "whether it was forged or another caller's, the words of the refusal are the same")
			assert.Equal(t, calls, f.reader.callCount(), "a cursor that does not open costs no call of the history of any kind, Info included")
			assert.Equal(t, computed, f.reaches, "and no computation of what the caller may read")
		})
	}
}

// A cursor of the history holds what the history keeps: a find's names the environment. The cursor a window is given holds none of it, in any form, on any page.
func TestNoCursorTheHubGivesHoldsAnEnvironmentHandle(t *testing.T) {
	f := pagedFixture(t, true)
	handles := []string{string(f.env), string(f.other)}
	require.Contains(t, pagedReads[0].seam(f), handles[0], "the cursor of the history names the environment: what the hub gives instead is held to it")

	for _, read := range pagedReads {
		pages := pagesOf(t, f, read)
		require.Greater(t, len(pages), 1, "%s: the read paged", read.name)
		for _, page := range pages[:len(pages)-1] {
			decoded, err := cursorEncoding.DecodeString(page.next)
			require.NoError(t, err, "a cursor is the text of the one encoding the hub writes: "+read.name)
			for _, handle := range handles {
				assert.NotContains(t, page.next, handle, read.name)
				assert.NotContains(t, string(decoded), handle, "nor do the bytes it encodes: "+read.name)
			}
		}
	}
}

// What a cursor is sealed to is the caller, the read and the request, and its length is bounded before anything is decoded.
func TestACursorIsSealedWithinABoundAndOpensOnlyForTheBindingItWasSealedFor(t *testing.T) {
	sealer := newCursors()
	var bound, other binding
	bound[0], other[0] = 1, 2
	longest := strings.Repeat("a", graphhistory.MaxCursorBytes)

	sealed, err := sealer.seal(longest, &bound)
	require.NoError(t, err)
	assert.Len(t, sealed, MaxCursorBytes, "the longest cursor of the history, sealed, is the longest a window is given")
	opened, ok := sealer.open(sealed, &bound)
	assert.True(t, ok)
	assert.Equal(t, longest, opened)
	_, ok = sealer.open(sealed, &other)
	assert.False(t, ok, "a cursor opens for the binding it was sealed for")
	_, ok = sealer.open(sealed+"A", &bound)
	assert.False(t, ok, "a cursor over the longest is not decoded")
	_, ok = newCursors().open(sealed, &bound)
	assert.False(t, ok, "a cursor of another hub is nothing to this one")
	again, err := sealer.seal(longest, &bound)
	require.NoError(t, err)
	assert.NotEqual(t, sealed, again, "the same cursor is sealed with a nonce of its own each time")

	_, err = sealer.seal(longest+"a", &bound)
	assert.Equal(t, "INTERNAL", codeOf(err), "a cursor longer than the history allows is its fault, and is never shown")
	_, err = sealer.seal("\xff\xfe", &bound)
	assert.Equal(t, "INTERNAL", codeOf(err), "and one that is not text")
	empty, err := sealer.seal("", &bound)
	require.NoError(t, err)
	opened, ok = sealer.open(empty, &bound)
	assert.True(t, ok)
	assert.Empty(t, opened)
	_, ok = sealer.open("", &bound)
	assert.False(t, ok, "no text is no sealed cursor: the empty cursor of a first page never reaches it")
}

// Every read of the hub is made for a principal that the call it is made in admitted. The reach of the host is computed from the call, and an answer, a cursor and the name
// of a run are made for the principal the read names: a read that names one caller in the call of another is refused before anything is computed or asked.
func TestAReadIsMadeForTheCallerThatMadeTheCallAndForNoOther(t *testing.T) {
	f := newFixture(t, false)
	_, other := f.caller(invocation.KindWindow)
	unadmitted := invocation.NewScope(invocation.KindWindow).Principal()
	for name := range calls(f) {
		for who, ask := range map[string]func() error{
			"the principal of another caller": func() error { return callsAs(f.ctx, f, other)[name]() },
			"a principal no call admitted":    func() error { return callsAs(context.Background(), f, unadmitted)[name]() },
			"the principal of the call, in a call that admitted none": func() error {
				return callsAs(context.Background(), f, f.principal)[name]()
			},
		} {
			t.Run(name+" for "+who, func(t *testing.T) {
				assert.Equal(t, "FORBIDDEN", codeOf(ask()))
			})
		}
	}
	assert.Zero(t, f.reader.readCount(), "the history is asked nothing")
	assert.Zero(t, f.reaches, "and the reach is computed for no one")

	for name, call := range calls(f) {
		require.NoError(t, call(), "the principal of the call reads: "+name)
	}
}

// The hub has no read without a principal: every exported method of it names the caller it reads for, but the one that turns the words of an error. What the host asks of
// the history for its own upkeep is a type of its own, which no service that reads for a window is given.
func TestEveryExportedReadOfTheHubNamesAPrincipal(t *testing.T) {
	principal := reflect.TypeFor[invocation.Principal]()
	hub := reflect.TypeFor[*Hub]()
	for i := range hub.NumMethod() {
		method := hub.Method(i)
		if method.Name == "Words" {
			continue
		}
		named := false
		for in := 1; in < method.Type.NumIn(); in++ {
			named = named || method.Type.In(in) == principal
		}
		assert.True(t, named, "%s reads the history and names no principal", method.Name)
	}
	for _, host := range []string{"Holds"} {
		_, onHub := hub.MethodByName(host)
		assert.False(t, onHub, "%s is the host's own question, and is not on the hub", host)
	}
}

// The name that a caller who is not shown the whole of a run is given for it is a keyed digest of its identifier: the same for the same run in every read of the hub, so
// that a list keeps its rows when it pages, and unlike the identifier of the record the host keeps of the run, which says who made it, and unlike a plain hash of it.
func TestARunIsNamedByAKeyedDigestForACallerThatIsNotShownTheWholeOfIt(t *testing.T) {
	f := newFixture(t, false)
	request := ActionRunsRequest{Target: f.pod("web-0")}

	trimmed, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	again, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)
	full, err := f.hub.ActionRuns(f.ctx, f.principal, request, DetailFull)
	require.NoError(t, err)
	stranger, err := newFixture(t, false).hub.ActionRuns(f.ctx, f.principal, request, DetailTrimmed)
	require.NoError(t, err)

	require.Len(t, trimmed.Runs, 1)
	assert.Equal(t, "run-1", full.Runs[0].RunID, "the window of the host is shown the identifier of the run")
	name := trimmed.Runs[0].RunID
	assert.NotEqual(t, "run-1", name, "a caller that is not is not")
	assert.Regexp(t, "^[0-9a-f]{32}$", name)
	assert.Equal(t, name, again.Runs[0].RunID, "the same run is the same name in every read")
	assert.NotEqual(t, name, stranger.Runs[0].RunID, "and a name of one hub is not of another: it is a keyed digest, and not a hash that can be computed")
	encoded, err := json.Marshal(trimmed)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "run-1")
	assert.NotContains(t, string(encoded), "a1b2c3d4")
}

// errorsOf is the refusals of a hub that a window could be shown, each as the words of the error and as the JSON the window is sent, and the errors a history makes that
// name an environment handle in their own text.
func errorsOf(f *fixture) map[string]string {
	f.t.Helper()
	failing := fmt.Errorf("open %s/%s: %w", f.env, f.other, context.DeadlineExceeded)
	words := make(map[string]string)
	put := func(name string, err error) {
		f.t.Helper()
		require.Error(f.t, err, name)
		encoded, marshalErr := json.Marshal(err)
		require.NoError(f.t, marshalErr, name)
		words[name] = err.Error() + string(encoded)
	}
	ctx, p := f.ctx, f.principal
	_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Type: "pods", Cursor: "f1." + string(f.env) + ".pods"})
	put("a cursor that names a handle", err)
	_, err = f.hub.History(ctx, p, HistoryRequest{Target: f.pod("ghost")})
	put("a resource that was never recorded", err)
	f.hub.reader = &liar{Reader: f.reader, history: func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{}, &handleError{err: failing}
	}}
	_, err = f.hub.History(ctx, p, HistoryRequest{Target: f.pod("web-0")})
	put("a history that fails with the handles in its words", err)
	f.hub.reader = f.reader
	return words
}

// handleError is an error of a history whose words name the environments.
type handleError struct{ err error }

func (e *handleError) Error() string { return "environment " + e.err.Error() }
