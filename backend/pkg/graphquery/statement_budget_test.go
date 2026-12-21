package graphquery

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a statement may cost the caller that runs it. The plan of every statement is asked for first and reads nothing, its cost is held to the budget of the caller's kind, and only a statement
// that fits is run. The history here is the reference of the kit, which costs a plan from its text alone, and a liar that says what a history that broke the seam would.

// guestRows is the rows that a request of these tests asks for, which is under the rows of the guest budget, so that what refuses a statement of a guest is what a test says and not the
// default of the request.
const guestRows = 100

// podStatement is a statement that fits the budget of every caller that runs statements: it names the resource it starts from, by its type, its scope and its name, so that its plan has
// one anchor, and it returns the relationships of the pod.
func podStatement() string {
	return "MATCH (p:pods {scope: '" + namespaceDefault + "', name: 'web-0'})-[r]->(d) RETURN p.name, r, d.name ORDER BY d.name"
}

// overRows is a number of rows that is one more than a guest may run, and a request may ask for.
const overRows = GuestStatementRows + 1

// statementCalls is a history that keeps the statements it is asked for, in the order it is asked.
type statementCalls struct {
	Reader
	mu      sync.Mutex
	queries []graphhistory.StatementQuery
}

func (s *statementCalls) Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	s.mu.Lock()
	s.queries = append(s.queries, query)
	s.mu.Unlock()
	return s.Reader.Statement(ctx, query)
}

// asked says, in order, whether each statement that reached the history was a request for its plan.
func (s *statementCalls) asked() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	explained := make([]bool, len(s.queries))
	for i, query := range s.queries {
		explained[i] = query.Explain
	}
	return explained
}

// watched puts a history that keeps the statements it is asked for between the hub of the fixture and its history.
func (f *fixture) watched() *statementCalls {
	f.t.Helper()
	calls := &statementCalls{Reader: f.reader}
	f.hub.reader = calls
	return calls
}

// admitted is the context of a call that the boundary admitted for a scope, as the transport left it.
func admitted(transport context.Context, t *testing.T, scope *invocation.Scope) context.Context {
	t.Helper()
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(admitAll).Admit(scope.Context(transport), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	return ctx
}

// messageOf is the words of an error of the hub, which are all that a window is told of it.
func messageOf(t *testing.T, err error) string {
	t.Helper()
	var operation *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &operation)
	return operation.Message
}

// asPerson makes the caller of the clusters the person's own window: a window of the host that the transport authenticated for each call.
func (c *clusters) asPerson() *clusters {
	c.t.Helper()
	windows, scope, transport := authenticatedWindow(c.t)
	c.windows, c.transport = windows, transport
	c.callerIn, c.caller = scope, scope.Principal()
	return c
}

// statementCtx is the context of the fixture's caller for a statement: the call of an agent is admitted for one operation, and the fixture's is not the statement's.
func (f *fixture) statementCtx() context.Context { return agentRead(f.ctx, f.t, OperationStatement) }

// refusesStatements says whether the hub refuses the statements of a caller for its kind, whatever it asks and whatever it may read.
func refusesStatements(principal invocation.Principal) bool {
	kind := principal.Kind()
	return kind == invocation.KindPlugin || kind == invocation.KindPluginUI || kind == invocation.KindAutomation
}

// askPodStatement is the read of a statement that fits every budget, made as the fixture's caller.
func askPodStatement(f *fixture) error {
	_, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})
	return err
}

// costing is the answer of the history to a statement, with the cost that a test says it has: what the reference answers, and a cost of its own, whichever way the statement is asked.
func costing(f *fixture, cost graphhistory.StatementCost) func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	return func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		out, err := f.ref.Statement(context.Background(), query)
		out.Cost = cost
		return out, err
	}
}

func TestTheBudgetsOfStatementsAreTheNumbersOfTheLimits(t *testing.T) {
	assert.Equal(t, StatementBudget{Rounds: GuestStatementRounds, Operations: GuestStatementOperations, Anchors: GuestStatementAnchors, Rows: GuestStatementRows}, GuestStatementBudget())
	assert.True(t, OwnStatementBudget().Unbounded)
	assert.LessOrEqual(t, GuestStatementRows, MaxStatementRows, "a guest is held to no more rows than a request may ask for")
	assert.Positive(t, GuestStatementRounds)
	assert.Positive(t, GuestStatementOperations)
	assert.Positive(t, GuestStatementAnchors)
	assert.Positive(t, GuestStatementRows)
}

func TestStatementBudgetFailsClosed(t *testing.T) {
	var zero StatementBudget
	assert.False(t, zero.over(StatementCost{}))
	for _, cost := range []StatementCost{{Rounds: 1}, {Operations: 1}, {Anchors: 1}, {Rows: 1}} {
		assert.True(t, zero.over(cost), "a zero budget must refuse %+v", cost)
	}

	f := newFixture(t, false)
	other := invocation.NewScope(invocation.KindWindow)
	_, budget, err := f.hub.openStatement(f.ctx, other.Principal(), f.connection(), "", nil)
	require.Error(t, err)
	assert.Equal(t, GuestStatementBudget(), budget)

	plugin := invocation.ForPlugin("kubernetes")
	_, budget, err = f.hub.openStatement(admitted(t.Context(), t, plugin), plugin.Principal(), f.connection(), "", nil)
	require.Error(t, err)
	assert.Equal(t, GuestStatementBudget(), budget)

	f.gate.set(func(g *scriptedGate) { g.off = true })
	_, budget, err = f.hub.openStatement(f.statementCtx(), f.principal, f.connection(), "", nil)
	require.Error(t, err)
	assert.Equal(t, GuestStatementBudget(), budget)
}

// A plan is over a budget when it is over it in any one of the four numbers, and at it when it is at the number: each number is told apart from the others.
func TestAPlanIsOverABudgetWhenItIsOverInAnyOneOfTheFourNumbers(t *testing.T) {
	budget := GuestStatementBudget()
	within := StatementCost{Rounds: budget.Rounds, Operations: budget.Operations, Anchors: budget.Anchors, Rows: budget.Rows}
	assert.False(t, budget.over(within), "a plan at every number of the budget is within it")
	for name, over := range map[string]StatementCost{
		"rounds":     {Rounds: within.Rounds + 1, Operations: within.Operations, Anchors: within.Anchors, Rows: within.Rows},
		"operations": {Rounds: within.Rounds, Operations: within.Operations + 1, Anchors: within.Anchors, Rows: within.Rows},
		"anchors":    {Rounds: within.Rounds, Operations: within.Operations, Anchors: within.Anchors + 1, Rows: within.Rows},
		"rows":       {Rounds: within.Rounds, Operations: within.Operations, Anchors: within.Anchors, Rows: within.Rows + 1},
	} {
		assert.True(t, budget.over(over), name)
	}
	huge := StatementCost{Rounds: 1 << 20, Operations: 1 << 20, Anchors: 1 << 20, Rows: 1 << 20}
	assert.False(t, OwnStatementBudget().over(huge), "a budget that bounds nothing refuses nothing")
}

// The grant and the connection list can both include the west cluster while the invocation admits only the east.
func TestTargetlessStatementOmitsConnectionsDeniedByTheBoundary(t *testing.T) {
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindAgent, invocation.KindHost} {
		t.Run(string(kind), func(t *testing.T) {
			answer := func(west bool) StatementResult {
				c := newClusters(t)
				if !west {
					c.sources = c.sources[:2]
				}
				caller := invocation.NewScope(kind)
				if kind == invocation.KindAgent {
					caller = invocation.ForAgent("session-1")
					c.agents = accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "e1"}, access.Key{Plugin: "kubernetes", Connection: "w1"})
				}
				c.callerIn, c.caller = caller, caller.Principal()
				c.open()
				boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
					if target.Connection == "w1" {
						return historyForbidden()
					}
					return nil
				}))
				ctx, err := boundary.Admit(caller.Context(c.transport), OperationStatement, invocation.Target{})
				require.NoError(t, err)

				result, err := c.hub.Statement(ctx, c.caller, StatementRequest{Text: podStatement(), MaxRows: guestRows})

				require.NoError(t, err)
				require.Nil(t, result.Diagnostic)
				require.Len(t, rowsOf(t, result), 1)
				require.Len(t, c.seam.allows, 2, "both explain and run reached the history")
				for _, allow := range c.seam.allows {
					assert.ElementsMatch(t, []graphhistory.Population{{Environment: c.east, Type: "nodes"}, {Environment: c.east, Type: "pods"}}, allow)
				}
				return result
			}
			assert.Equal(t, answer(false), answer(true))
		})
	}
}

func TestAStatementIsExplainedFirstAndRunsOnlyWhatItsPlanSaid(t *testing.T) {
	f := newFixture(t, false)
	calls := f.watched()

	explained, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), Explain: true})
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, calls.asked(), "a request that asks for the plan reads it and nothing else")
	ran, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})
	require.NoError(t, err)

	assert.Equal(t, []bool{true, true, false}, calls.asked(), "a request that runs the statement asks for its plan first and then runs it")
	assert.Equal(t, StatementCost{Rounds: 2, Operations: 2, Anchors: 1, Rows: DefaultStatementRows}, explained.Cost, "a statement that names the pod it starts from has one anchor")
	assert.Equal(t, explained.Cost, ran.Cost, "what a plan may cost is the same whether it is explained or run")
	assert.Equal(t, OwnStatementBudget(), ran.Budget)
	assert.Equal(t, OwnStatementBudget(), explained.Budget)
	assert.Nil(t, ran.Diagnostic)
	assert.NotEmpty(t, ran.Envelope)
	assert.NotEmpty(t, explained.Envelope, "the plan is an envelope of rows")
}

func TestAStatementTheHistoryRefusesIsRefusedWhenItsPlanIsAskedForAndNeverRuns(t *testing.T) {
	f := newFixture(t, false)
	calls := f.watched()

	result, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: "MATCH ("})

	require.NoError(t, err)
	require.NotNil(t, result.Diagnostic, "a statement that does not compile is refused with its diagnostic")
	assert.Equal(t, []bool{true}, calls.asked(), "and the run that follows a plan that was refused is never asked for")
	assert.Equal(t, StatementCost{}, result.Cost, "a refusal has no plan to cost")
	assert.Equal(t, OwnStatementBudget(), result.Budget, "and the answer says the budget of its caller all the same")
	assert.Nil(t, result.Envelope)
	assert.Zero(t, result.EnvelopeVersion)
}

// A statement over the budget of its caller is refused before it runs: the history is asked for its plan and for nothing else, and what it answers to a request that asks for the plan is
// the cost with the budget to set it against.
func TestAStatementOverTheBudgetOfItsCallerIsRefusedBeforeItRuns(t *testing.T) {
	f := newAgentFixture(t, false)
	calls := f.watched()
	budget := GuestStatementBudget()
	request := StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: overRows}

	_, err := f.hub.Statement(f.statementCtx(), f.principal, request)

	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.Equal(t, "The statement costs more than this caller may run.", messageOf(t, err))
	assert.Equal(t, []bool{true}, calls.asked(), "the plan was asked for, and the run never reached the history")
	assert.Empty(t, f.reporter.broke, "a caller that asks for what it may not run is no fault of the history")

	request.Explain = true
	explained, err := f.hub.Statement(f.statementCtx(), f.principal, request)

	require.NoError(t, err, "a request for the plan is answered whatever the plan costs")
	assert.Equal(t, budget, explained.Budget)
	assert.Equal(t, StatementCost{Rounds: 2, Operations: 2, Anchors: 1, Rows: overRows}, explained.Cost, "so that the caller sees each number against its budget before it runs")
	assert.True(t, budget.over(explained.Cost))
	assert.Equal(t, []bool{true, true}, calls.asked())
}

func TestAStatementThatFitsTheBudgetOfAGuestRunsWithItsCostAndItsBudget(t *testing.T) {
	f := newAgentFixture(t, false)
	calls := f.watched()

	ran, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})

	require.NoError(t, err)
	assert.Equal(t, []bool{true, false}, calls.asked())
	assert.Equal(t, GuestStatementBudget(), ran.Budget)
	assert.Equal(t, StatementCost{Rounds: 2, Operations: 2, Anchors: 1, Rows: guestRows}, ran.Cost)
	assert.False(t, ran.Budget.over(ran.Cost))
	assert.Len(t, rowsOf(t, ran), 2, "the two relationships of the pod")
	for _, asked := range calls.queries {
		assert.False(t, asked.Links || asked.Weak, "a statement follows no link that keys make until the language says so")
	}
}

// The plan says what a statement may cost, and the numbers that decide are the ones a history says: a history that says one of them over its budget refuses the statement, whatever it
// is, and one that says it at the budget runs it.
func TestAStatementIsHeldToEachNumberOfTheBudgetOfItsCaller(t *testing.T) {
	budget := GuestStatementBudget()
	at := graphhistory.StatementCost{Rounds: budget.Rounds, Operations: budget.Operations, Anchors: budget.Anchors, Rows: guestRows}
	for name, change := range map[string]func(*graphhistory.StatementCost){
		"rounds":     func(cost *graphhistory.StatementCost) { cost.Rounds = budget.Rounds + 1 },
		"operations": func(cost *graphhistory.StatementCost) { cost.Operations = budget.Operations + 1 },
		"anchors":    func(cost *graphhistory.StatementCost) { cost.Anchors = budget.Anchors + 1 },
	} {
		for _, over := range []bool{false, true} {
			t.Run(name+" over "+strconv.FormatBool(over), func(t *testing.T) {
				f := newAgentFixture(t, false)
				cost := at
				if over {
					change(&cost)
				}
				f.hub.reader = &liar{Reader: f.reader, statement: costing(f, cost)}

				_, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})

				if over {
					assert.Equal(t, "RESOURCE_LIMIT", codeOf(err), "a plan one over the %s of the budget is refused", name)
					return
				}
				require.NoError(t, err, "a plan at the %s of the budget runs", name)
			})
		}
	}
	f := newAgentFixture(t, false)
	_, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: budget.Rows})
	require.NoError(t, err, "a request for the rows of the budget runs")
	_, err = f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: overRows})
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err), "and one for a row more is refused, whatever the statement says")
	_, err = f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err), "and so is one that names no rows: it asks for the default of a request, which is more than a guest may run")
}

// The person's own window and the host are held to nothing of the hub's: a statement that costs what no guest may run is run for them, and the history refuses a plan over its own ceilings.
func TestAStatementOfThePersonsOwnWindowAndOfTheHostIsRunWhateverItsPlanCosts(t *testing.T) {
	f := newFixture(t, false)
	huge := graphhistory.StatementCost{Rounds: 64, Operations: 1 << 10, Anchors: 1 << 14, Rows: DefaultStatementRows}
	f.hub.reader = &liar{Reader: f.reader, statement: costing(f, huge)}

	ran, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})

	require.NoError(t, err)
	assert.Equal(t, statementCostOf(huge), ran.Cost)
	assert.Equal(t, OwnStatementBudget(), ran.Budget)

	host := invocation.NewScope(invocation.KindHost)
	ran, err = f.hub.Statement(admitted(context.Background(), t, host), host.Principal(), StatementRequest{Target: f.connection(), Text: podStatement()})
	require.NoError(t, err)
	assert.Equal(t, statementCostOf(huge), ran.Cost)
	assert.Equal(t, OwnStatementBudget(), ran.Budget, "the host's own calls have no budget either")
}

// A kind of caller that runs no statement is refused before the reach is computed and before the history is asked anything, and is told the same whatever it names, so that what it is
// told depends on its kind alone.
func TestAStatementOfAKindOfCallerThatRunsNoneIsRefusedBeforeTheReachIsComputed(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil)
	grant := invocation.NewGrantHandle("grant-0001", "kubernetes", "c1")
	for name, caller := range map[string]*invocation.Scope{
		"a plugin":           invocation.ForPlugin("kubernetes"),
		"the UI of a plugin": invocation.ForPluginUI("kubernetes", window.Principal()),
		"an automation":      invocation.ForAutomation(grant),
		"another plugin":     invocation.ForPlugin("globex"),
	} {
		for _, explain := range []bool{false, true} {
			t.Run(name+" explaining "+strconv.FormatBool(explain), func(t *testing.T) {
				f := newFixture(t, false)
				ctx := admitted(context.Background(), t, caller)

				for _, target := range []Target{f.connection(), {}, {PluginID: "globex", Route: f.connection().Route}} {
					_, err := f.hub.Statement(ctx, caller.Principal(), StatementRequest{Target: target, Text: podStatement(), Explain: explain, MaxRows: guestRows})

					require.Error(t, err)
					assert.Equal(t, "FORBIDDEN", codeOf(err))
					assert.Equal(t, "Statements are not read by this kind of caller.", messageOf(t, err))
				}
				assert.Zero(t, f.reaches, "the host is asked nothing of the connection")
				assert.Zero(t, f.reader.callCount(), "and the history is asked nothing, not even whether it is on")
			})
		}
	}
}

// An agent runs a statement only in a call that was admitted for the statement: the relay's authority admits the operation to the one tool that declares it, and the hub holds the call of an agent
// to the operation it was admitted for, as it does for every read. A call admitted for another read is refused before the reach is computed and before the history is asked anything, and the one
// that was admitted for the statement runs under the guest budget, which is a limit in every number.
func TestAnAgentRunsAStatementOnlyInACallAdmittedForTheStatement(t *testing.T) {
	f := newAgentFixture(t, false)
	for _, operation := range []string{OperationActionRuns, OperationFind, OperationLinked, OperationCatalog, OperationNeighbourhood} {
		_, err := f.hub.Statement(agentRead(f.ctx, t, operation), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})
		require.EqualError(t, err, historyForbidden().Error(), operation)
	}
	assert.Zero(t, f.reaches, "the host is asked nothing of the connection")
	assert.Zero(t, f.reader.callCount(), "and the history is asked nothing")

	ran, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})
	require.NoError(t, err)
	assert.Equal(t, GuestStatementBudget(), ran.Budget)
	assert.False(t, ran.Budget.Unbounded)
}

// The statement of an agent follows no link that keys make, whatever mode its request names: only the host and the person's own window follow links, so the hub plans and runs it with none, asks the
// history for none, and answers what the mode off answers, for the plan as for the run. The host that names the same mode is answered the link, which is what makes the comparison prove something.
func TestAnAgentsStatementFollowsNoLinkWhateverItsRequestSays(t *testing.T) {
	// It names the gadget it starts from, so that its plan has one anchor and fits the budget of an agent.
	const text = "MATCH (g:gadgets {scope:'',name:'gadget-1'})-[x:uses]->(w:widgets) RETURN g.name, x, w.name"
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1, bothAgents())
	w.wholly()
	asked := &statementCalls{Reader: w.hub.reader}
	w.hub.reader = asked
	first := w.byID("gadget")
	read := func(scope *invocation.Scope, request StatementRequest) StatementResult {
		t.Helper()
		principal, ctx := w.callerFor(OperationStatement, scope, first)
		request.Text, request.MaxRows = text, guestRows
		result, err := w.hub.Statement(ctx, principal, request)
		require.NoError(t, err)
		return result
	}

	hosted, err := ReadEnvelope(read(invocation.NewScope(invocation.KindHost), StatementRequest{Links: LinksStrong}).Envelope)
	require.NoError(t, err)
	require.Len(t, hosted.Graph.Edges, 1, "the host follows the link, or what follows proves nothing")
	asked.mu.Lock()
	asked.queries = nil
	asked.mu.Unlock()

	agent := invocation.ForAgent("session-1")
	for _, explain := range []bool{false, true} {
		plain := read(agent, StatementRequest{Links: LinksOff, Explain: explain})
		for _, mode := range []LinkMode{"", LinksStrong, LinksAll} {
			assert.Equal(t, plain, read(agent, StatementRequest{Links: mode, Explain: explain}), "an agent is answered what the mode off answers, whatever mode it names: %q, explaining %v", mode, explain)
		}
		assert.Equal(t, GuestStatementBudget(), plain.Budget, "and it keeps the budget of a guest")
		if !explain {
			envelope, readErr := ReadEnvelope(plain.Envelope)
			require.NoError(t, readErr)
			assert.Empty(t, envelope.Graph.Edges, "an agent's statement crosses no link that keys make")
		}
	}
	asked.mu.Lock()
	defer asked.mu.Unlock()
	require.NotEmpty(t, asked.queries)
	for _, query := range asked.queries {
		assert.False(t, query.Links || query.Weak, "the history is asked for no link, for the plan or for the run")
	}
}

// The gate that states which kinds of caller run the operations that not every kind runs says it of a statement too: the host, a window and an agent run one, and a plugin, the UI of a plugin and an
// automation run none. Every other operation is unchanged by it.
func TestTheGateAdmitsAStatementToTheKindsThatRunOneAndToNoOther(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil)
	for name, tc := range map[string]struct {
		principal invocation.Principal
		runs      bool
	}{
		"host":       {invocation.NewScope(invocation.KindHost).Principal(), true},
		"window":     {window.Principal(), true},
		"agent":      {invocation.ForAgent("session-1").Principal(), true},
		"plugin UI":  {invocation.ForPluginUI("kubernetes", window.Principal()).Principal(), false},
		"plugin":     {invocation.ForPlugin("kubernetes").Principal(), false},
		"automation": {invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "kubernetes", "c1")).Principal(), false},
	} {
		statement := &call{operation: OperationStatement, principal: tc.principal}
		assert.Equal(t, tc.runs, statement.admitsOperation(), name)
		find := &call{operation: OperationFind, principal: tc.principal}
		assert.True(t, find.admitsOperation(), "an operation that the gate does not name is admitted for every kind: %s", name)
	}
}

// The refusal over budget is told apart from every other limit by the words of the hub, which carry no number.
func TestTheRefusalOverBudgetIsToldApartFromEveryOtherLimit(t *testing.T) {
	assert.True(t, OverBudget(overBudget()))
	assert.True(t, OverBudget(fmt.Errorf("wrapped: %w", overBudget())))
	assert.False(t, OverBudget(resourcev2.NewError("RESOURCE_LIMIT", "The graph history request is over a limit.")))
	assert.False(t, OverBudget(resourcev2.NewError("FORBIDDEN", overBudgetSentence)))
	assert.False(t, OverBudget(errors.New(overBudgetSentence)))
	assert.False(t, OverBudget(nil))
}

// A call made for another caller is refused before the kind of the caller it names is looked at.
func TestAStatementIsRefusedForTheCallerThatMadeTheCallAndNoOther(t *testing.T) {
	f := newFixture(t, false)
	other := invocation.NewScope(invocation.KindWindow)
	plugin := invocation.ForPlugin("kubernetes")

	for _, principal := range []invocation.Principal{other.Principal(), plugin.Principal()} {
		_, err := f.hub.Statement(f.ctx, principal, StatementRequest{Target: f.connection(), Text: podStatement()})

		require.Error(t, err)
		assert.Equal(t, "FORBIDDEN", codeOf(err))
		assert.Equal(t, "The graph is read for the caller that made the call, and for no other.", messageOf(t, err))
	}
	assert.Zero(t, f.reaches)
}

// Which budget a caller runs under is its kind's, and for a window it is whether it is the person's own: a window of the host that the transport authenticated for the call. A page of a
// browser, which the transport authenticates, a window that the transport did not stamp, an agent and every other window run under the guest budget.
func TestAStatementRunsUnderTheGuestBudgetForACallerThatIsNotThePersonsOwnWindow(t *testing.T) {
	windows, native, nativeStamp := authenticatedWindow(t)
	// The transport of a page of a browser authenticates its window, which the host did not create, so that the policy does not say it is the person's own.
	pageWindows, page, pageStamp := authenticatedWindow(t)
	agent := invocation.ForAgent("session-1")
	host := invocation.NewScope(invocation.KindHost)
	agents := access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "c1"}))
	person := access.WithHostWindows(stateHostWindow{native: native.Principal()})

	for name, tc := range map[string]struct {
		scope   *invocation.Scope
		stamp   context.Context
		options []access.Option
		budget  StatementBudget
	}{
		"the person's own window": {native, nativeStamp, []access.Option{access.WithWindows(windows), person, agents}, OwnStatementBudget()},
		"the host":                {host, context.Background(), []access.Option{access.WithWindows(windows), person, agents}, OwnStatementBudget()},
		"a page of a browser":     {page, pageStamp, []access.Option{access.WithWindows(pageWindows), person, agents}, GuestStatementBudget()},
		"an unstamped window":     {native, context.Background(), []access.Option{access.WithWindows(windows), person, agents}, GuestStatementBudget()},
		"an agent":                {agent, context.Background(), []access.Option{access.WithWindows(windows), person, agents}, GuestStatementBudget()},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			f.hub.policy = access.New(f, tc.options...)
			ctx := admitted(tc.stamp, t, tc.scope)

			explained, askErr := f.hub.Statement(ctx, tc.scope.Principal(), StatementRequest{Target: f.connection(), Text: podStatement(), Explain: true, MaxRows: overRows})

			require.NoError(t, askErr)
			assert.Equal(t, tc.budget, explained.Budget)
			_, askErr = f.hub.Statement(ctx, tc.scope.Principal(), StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: overRows})
			if tc.budget == OwnStatementBudget() {
				require.NoError(t, askErr, "a statement of more rows than a guest may run is the person's to run")
				return
			}
			assert.Equal(t, "RESOURCE_LIMIT", codeOf(askErr), "and a guest's to be refused")
		})
	}
}

// A history that runs a statement for more than its plan said has broken the seam, and what it answered is never shown.
func TestAStatementThatRunsForMoreThanItsPlanSaidIsTheFaultOfTheHistory(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{Reader: f.reader, statement: func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		out, askErr := f.ref.Statement(context.Background(), query)
		if !query.Explain {
			out.Cost.Anchors++
		}
		return out, askErr
	}}

	result, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})

	require.Error(t, err)
	assert.Equal(t, internalFault, codeOf(err))
	assert.Equal(t, "Graph history ran a statement for more than its plan said.", messageOf(t, err))
	assert.Nil(t, result.Envelope)
	assert.Len(t, f.reporter.broke, 1, "the host is told that the history broke a rule")

	f.hub.reader = &liar{Reader: f.reader, statement: func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		out, askErr := f.ref.Statement(context.Background(), query)
		if !query.Explain {
			out.Cost.Rows--
			out.Cost.Operations--
		}
		return out, askErr
	}}
	result, err = f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})
	require.NoError(t, err, "a run that costs less than its plan said is within it")
	assert.Equal(t, StatementCost{Rounds: 2, Operations: 2, Anchors: 1, Rows: DefaultStatementRows}, result.Cost, "the answer still advertises the admitted plan")
	assert.Len(t, rowsOf(t, result), 2)
}

func TestStatementMayCostNoReads(t *testing.T) {
	for _, cost := range []graphhistory.StatementCost{{}, {Rounds: 1}, {Operations: 1}} {
		f := newAgentFixture(t, false)
		f.hub.reader = &liar{Reader: f.reader, statement: func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
			out := scriptedStatementOf("[]", 0)
			if query.Explain {
				out = scriptedStatementOf(`[[{"string":"plan"}]]`, 1)
			}
			out.Cost = cost
			return out, nil
		}}

		got, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})

		require.NoError(t, err)
		assert.Equal(t, statementCostOf(cost), got.Cost)
		assert.Equal(t, GuestStatementBudget(), got.Budget)
		assert.Empty(t, rowsOf(t, got))
		assert.Empty(t, f.reporter.broke)
	}
}

// A cost that no plan has holds the hub to no budget, and an answer that says one is the fault of the history, whether it is the plan or the run that says it.
func TestAStatementAnswerWhoseCostNoPlanHasIsTheFaultOfTheHistory(t *testing.T) {
	for name, cost := range map[string]graphhistory.StatementCost{
		"a negative operation": {Rounds: 1, Operations: -1, Anchors: 1, Rows: 1},
		"a negative anchor":    {Rounds: 1, Operations: 1, Anchors: -1, Rows: 1},
		"a negative row":       {Rounds: 1, Operations: 1, Anchors: 1, Rows: -1},
		"a negative round":     {Rounds: -1, Operations: 1, Anchors: 1, Rows: 1},
	} {
		for _, explain := range []bool{false, true} {
			t.Run(name+" explaining "+strconv.FormatBool(explain), func(t *testing.T) {
				f := newFixture(t, false)
				f.hub.reader = &liar{Reader: f.reader, statement: costing(f, cost)}

				result, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), Explain: explain})

				require.Error(t, err)
				assert.Equal(t, internalFault, codeOf(err))
				assert.Equal(t, "Graph history returned a cost that no plan has.", messageOf(t, err))
				assert.Nil(t, result.Envelope)
				assert.Len(t, f.reporter.broke, 1)
			})
		}
	}
}

// The rows of a plan are held to the bound of the request as the rows of a run are, so that a budget is never set against a number that the request did not allow.
func TestAStatementPlanThatMayReturnMoreRowsThanTheRequestAllowsIsTheFaultOfTheHistory(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{Reader: f.reader, statement: costing(f, graphhistory.StatementCost{Rounds: 1, Operations: 1, Anchors: 1, Rows: guestRows + 1})}

	_, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})

	assert.Equal(t, internalFault, codeOf(err))
	assert.Equal(t, "Graph history returned more than the request allows.", messageOf(t, err))
}

// A statement over the budget of its caller is refused as it is with and without what the caller may not read: the same refusal, in the same words, for the same statements, so that a
// refusal is no way to learn what exists.
func TestAStatementOverBudgetIsRefusedAsItIsWithAndWithoutWhatTheCallerMayNotRead(t *testing.T) {
	answers := func(withOutside bool) []string {
		f := newAgentFixture(t, withOutside)
		var said []string
		for _, text := range []string{podStatement(), "MATCH (s:secrets) RETURN s.name"} {
			_, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: text, MaxRows: overRows})
			require.Error(t, err)
			said = append(said, codeOf(err)+": "+messageOf(t, err))
		}
		return said
	}

	assert.Equal(t, answers(false), answers(true))
}
