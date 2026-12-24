package access

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// exportedKinds reads the Kind constants out of the sources of the invocation package, so that a kind added there is
// seen by the tables below whether or not anybody told them. It maps the name of each constant to its kind.
func exportedKinds(t *testing.T) map[string]invocation.Kind {
	t.Helper()
	dir := filepath.Join("..", "invocation")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	kinds := map[string]invocation.Kind{}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		require.NoError(t, parseErr)
		for constant, kind := range kindConstants(file) {
			kinds[constant] = kind
		}
	}
	return kinds
}

// kindConstants returns the exported constants of type Kind that a file declares, written as `Name Kind = "x"` or as
// `Name = Kind("x")`.
func kindConstants(file *ast.File) map[string]invocation.Kind {
	kinds := map[string]invocation.Kind{}
	for _, decl := range file.Decls {
		block, isDecl := decl.(*ast.GenDecl)
		if !isDecl || block.Tok != token.CONST {
			continue
		}
		for _, spec := range block.Specs {
			value, isValue := spec.(*ast.ValueSpec)
			if !isValue {
				continue
			}
			for index, name := range value.Names {
				if text, found := kindLiteral(value, index); found && name.IsExported() {
					kinds[name.Name] = invocation.Kind(text)
				}
			}
		}
	}
	return kinds
}

func kindLiteral(value *ast.ValueSpec, index int) (string, bool) {
	if index >= len(value.Values) {
		return "", false
	}
	expr := value.Values[index]
	typed := named(value.Type, "Kind")
	if call, isCall := expr.(*ast.CallExpr); isCall && len(call.Args) == 1 && named(call.Fun, "Kind") {
		typed, expr = true, call.Args[0]
	}
	literal, isLiteral := expr.(*ast.BasicLit)
	if !typed || !isLiteral || literal.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(literal.Value)
	return text, err == nil
}

func named(expr ast.Expr, name string) bool {
	ident, isIdent := expr.(*ast.Ident)
	return isIdent && ident.Name == name
}

// kindsOf returns every kind the invocation package exports, once each and sorted.
func kindsOf(t *testing.T) []invocation.Kind {
	t.Helper()
	exported := exportedKinds(t)
	require.NotEmpty(t, exported, "the kinds were not found in the invocation package")
	kinds := make([]invocation.Kind, 0, len(exported))
	for _, kind := range exported {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

// agentSession is the session of the agent that the tables call as.
const agentSession = "session-1"

// allowOnly is the policy of a relay that lets each session it names read the connections it names, and lets every other session, and the one that has no name, read nothing.
type allowOnly map[string]map[Key]bool

func (a allowOnly) SessionCurrent(session string) bool { return a[session] != nil }

func (a allowOnly) Reads(session, plugin, connection string) bool {
	return a[session][Key{Plugin: plugin, Connection: connection}]
}

// probes are the connections the rules are asked about: two of one plugin, one of another and one that the agents'
// policy does not allow.
func probes() []Key {
	return []Key{{"p1", "a"}, {"p1", "b"}, {"p2", "c"}, {"p3", "d"}}
}

// callerOfKind is a caller of the kind with the facts the rules ask of it: the plugin p1 for a plugin's UI and a plugin, the session of an agent, and the grant of
// the connection a of p1 for an automation. A kind that is exported and is not made here fails the test that walks the kinds: it has no row of facts either.
func callerOfKind(t *testing.T, kind invocation.Kind) invocation.Principal {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil).Principal()
	switch kind {
	case invocation.KindHost, invocation.KindWindow:
		return invocation.NewScope(kind).Principal()
	case invocation.KindPluginUI:
		return invocation.ForPluginUI("p1", window).Principal()
	case invocation.KindPlugin:
		return invocation.ForPlugin("p1").Principal()
	case invocation.KindAgent:
		return invocation.ForAgent(agentSession).Principal()
	case invocation.KindAutomation:
		return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "a")).Principal()
	}
	require.Failf(t, "a kind that this table cannot make", "kind %q: add it to callerOfKind with the facts its rule asks", kind)
	return invocation.Principal{}
}

func permitted(permit rule) []Key {
	var keys []Key
	for _, key := range probes() {
		if permit.permits(key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// Every kind that the invocation package exports has one explicit answer here. A kind that is added there fails this test
// until it has a row, and the row says what it reads: nothing is the answer of a kind that has no rule, and it is never a
// default that a new kind falls into by being absent. The row says too whether the kind reads what the host records of itself.
func TestEveryCallerKindHasARow(t *testing.T) {
	agents := allowOnly{agentSession: {{"p1", "a"}: true, {"p2", "c"}: true}}
	everything := probes()
	rows := map[invocation.Kind]struct {
		denied bool
		reads  []Key
		// host says that the kind reads the host's own source.
		host bool
	}{
		invocation.KindHost:       {denied: false, reads: everything, host: true},
		invocation.KindWindow:     {denied: false, reads: everything, host: true},
		invocation.KindPluginUI:   {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}, host: false},
		invocation.KindPlugin:     {denied: false, reads: []Key{{"p1", "a"}, {"p1", "b"}}, host: false},
		invocation.KindAgent:      {denied: false, reads: []Key{{"p1", "a"}, {"p2", "c"}}, host: false},
		invocation.KindAutomation: {denied: false, reads: []Key{{"p1", "a"}}, host: false},
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		row, found := rows[kind]
		require.True(t, found, "kind %q has no row: give it a rule in rules.go and a row in this table", kind)
		permit, err := ruleOf(callerOfKind(t, kind), agents)
		if row.denied {
			require.ErrorIs(t, err, ErrDenied, "kind %q", kind)
			continue
		}
		require.NoError(t, err, "kind %q", kind)
		require.Equal(t, row.reads, permitted(permit), "kind %q", kind)
		require.Equal(t, row.host, permit.permits(HostKey()), "kind %q", kind)
	}
	for kind := range rows {
		require.Contains(t, declared, kind, "the row of %q is for a kind the invocation package does not export", kind)
	}
}

// The tables above are only as good as the list of kinds they walk, so the list is held to what a source declares.
func TestAKindDeclaredInASourceIsFound(t *testing.T) {
	source := `package invocation

const (
	KindHost Kind = "host"
	KindNew       = Kind("brand-new")
	kindHidden Kind = "hidden"
	Limit          = 5
	Name   string  = "text"
)`
	file, err := parser.ParseFile(token.NewFileSet(), "synthetic.go", source, 0)
	require.NoError(t, err)

	require.Equal(t, map[string]invocation.Kind{"KindHost": "host", "KindNew": "brand-new"}, kindConstants(file))
}

func TestAKindThatIsNotOneOfTheDeclaredReadsNothing(t *testing.T) {
	for _, kind := range []invocation.Kind{"", "Host", "window ", "root", "automation/grant"} {
		require.Equal(t, readsNothing, extentOf(kind), "kind %q", kind)
	}
	_, err := ruleOf(invocation.Principal{}, allowOnly{agentSession: {{"p1", "a"}: true}})
	require.ErrorIs(t, err, ErrDenied, "a principal that holds no kind")
}

func TestAPluginThatHasNoNameReadsNoConnectionAtAll(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil).Principal()
	for _, caller := range []invocation.Principal{invocation.ForPlugin("").Principal(), invocation.ForPluginUI("", window).Principal()} {
		permit, err := ruleOf(caller, allowOnly{})
		require.NoError(t, err)
		require.False(t, permit.permits(Key{Plugin: "", Connection: "a"}), "kind %q", caller.Kind())
		require.False(t, permit.permits(Key{Plugin: "p1", Connection: "a"}), "kind %q", caller.Kind())
	}
}

// A grant is for one connection: it reads that one among the probes, and neither another connection of its plugin, nor the same name of another plugin, nor
// what the policy for agents allows, which the grant is given no part of.
func TestAnAutomationReadsTheConnectionOfItsGrantAndNoOther(t *testing.T) {
	agents := allowOnly{agentSession: {{"p1", "a"}: true, {"p1", "b"}: true, {"p2", "c"}: true}}
	for _, tc := range []struct {
		name  string
		grant Key
		reads []Key
	}{
		{name: "a connection among the probes", grant: Key{"p1", "a"}, reads: []Key{{"p1", "a"}}},
		{name: "another connection of the same plugin", grant: Key{"p1", "b"}, reads: []Key{{"p1", "b"}}},
		{name: "the name of a probe's connection under another plugin", grant: Key{"p2", "a"}, reads: nil},
		{name: "a connection that no probe names", grant: Key{"p9", "z"}, reads: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := invocation.NewGrantHandle("grant-0001", tc.grant.Plugin, tc.grant.Connection)
			permit, err := ruleOf(invocation.ForAutomation(grant).Principal(), agents)
			require.NoError(t, err, "an automation always has a rule: its grant")
			require.Equal(t, tc.reads, permitted(permit))
		})
	}
}

func TestTheCountKeepsNothingForAPrincipalThatRunsNoCall(t *testing.T) {
	calls := NewCalls(nil)
	principal := invocation.ForAgent("session-1").Principal()
	release, err := calls.Take(t.Context(), principal, nil)
	require.NoError(t, err)
	require.Len(t, calls.running, 1)

	release()

	require.Empty(t, calls.running)
}

func TestAnAgentWithNoPolicyIsDenied(t *testing.T) {
	_, err := ruleOf(invocation.ForAgent(agentSession).Principal(), nil)
	require.ErrorIs(t, err, ErrDenied)
}

// The unit of an agent is its session: the policy for agents is asked of the session of the call and of nothing else, so one principal of a session reads what another principal of it reads, a
// session that the policy does not know reads nothing, and an agent that has no session reads nothing whatever the policy says of the session that has none.
func TestAnAgentReadsWhatThePolicyAllowsItsSessionAndNothingOfAnyOtherSession(t *testing.T) {
	agents := allowOnly{
		"session-1": {{"p1", "a"}: true, {"p2", "c"}: true},
		"session-2": {{"p1", "b"}: true},
		"":          {{"p1", "a"}: true, {"p1", "b"}: true, {"p2", "c"}: true, {"p3", "d"}: true},
	}
	for _, tc := range []struct {
		name    string
		session string
		reads   []Key
	}{
		{"a session that may read two connections", "session-1", []Key{{"p1", "a"}, {"p2", "c"}}},
		{"a second call of the same session", "session-1", []Key{{"p1", "a"}, {"p2", "c"}}},
		{"another session that may read one of the others", "session-2", []Key{{"p1", "b"}}},
		{"a session that the policy does not know", "session-3", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			permit, err := ruleOf(invocation.ForAgent(tc.session).Principal(), agents)

			require.NoError(t, err)
			require.Equal(t, tc.reads, permitted(permit))
			require.False(t, permit.permits(HostKey()), "the host's own source is not a connection the policy for agents decides")
		})
	}
	_, err := ruleOf(invocation.ForAgent("").Principal(), agents)
	require.ErrorIs(t, err, ErrDenied, "an agent with no session reads nothing, though the policy allows the empty session every probe")
}

// A policy that says yes to every connection there is, the host's own source included, widens nothing a rule of this package refuses: the host's own source is for the host and the windows the
// host made, and no agent reads it.
func TestAPolicyThatAllowsEveryConnectionGivesAnAgentNoHostSource(t *testing.T) {
	permit, err := ruleOf(invocation.ForAgent(agentSession).Principal(), allowEverything{})

	require.NoError(t, err)
	require.Equal(t, probes(), permitted(permit))
	require.False(t, permit.permits(HostKey()))
	require.False(t, permit.host)
}

type allowEverything struct{}

func (allowEverything) SessionCurrent(session string) bool { return session != "" }

func (allowEverything) Reads(string, string, string) bool { return true }

// Every kind is admitted or denied by its own rule alone, as the table says, and the policy for agents decides nothing of it: only an agent is refused for want of one, and an agent is refused
// for want of a session too. A kind that is not in the table fails the test that walks the kinds.
func TestEveryCallerKindIsAdmittedOrDeniedByItsOwnRule(t *testing.T) {
	rows := map[invocation.Kind]struct{ withoutAgents, withAgents bool }{
		invocation.KindHost:       {withoutAgents: true, withAgents: true},
		invocation.KindWindow:     {withoutAgents: true, withAgents: true},
		invocation.KindPluginUI:   {withoutAgents: true, withAgents: true},
		invocation.KindPlugin:     {withoutAgents: true, withAgents: true},
		invocation.KindAgent:      {withoutAgents: false, withAgents: true},
		invocation.KindAutomation: {withoutAgents: true, withAgents: true},
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		row, found := rows[kind]
		require.True(t, found, "kind %q has no admission row: give it a rule in rules.go and a row in this table", kind)
		caller := callerOfKind(t, kind)
		for name, policy := range map[string]*Policy{
			"without a policy for agents": New(nil),
			"with a policy for agents":    New(nil, WithAgents(allowOnly{})),
		} {
			want := row.withoutAgents
			if name == "with a policy for agents" {
				want = row.withAgents
			}
			if want {
				require.NoError(t, policy.Admits(caller), "kind %q %s", kind, name)
			} else {
				require.ErrorIs(t, policy.Admits(caller), ErrDenied, "kind %q %s", kind, name)
			}
		}
	}
	for kind := range rows {
		require.Contains(t, declared, kind, "the row of %q is for a kind the invocation package does not export", kind)
	}
	require.ErrorIs(t, New(nil, WithAgents(allowEverything{})).Admits(invocation.ForAgent("").Principal()), ErrDenied, "an agent with no session is refused, whatever the policy says")
}

// hostsOwnWindows is the realm of a host that made every window: none is a guest, so the table below counts the limit of each kind alone and not the share of the guests.
type hostsOwnWindows struct{}

func (hostsOwnWindows) HostWindow(invocation.Principal) bool { return true }

// over is a wait that is over: a place that is not free is refused with it at once.
func over() <-chan time.Time {
	ended := make(chan time.Time)
	close(ended)
	return ended
}

// The places of a kind are counted by the holder of its calls: a principal of every kind but an agent holds the places of its own, as it did when the places were counted by principal, so a second
// principal of the kind has the whole limit again (the two of a plugin's UI that this table makes are in two windows); the calls of one agent session are one holder, and a second call of the session finds
// the session's places taken.
func TestEveryCallerKindRunsTheMostCallsOfItsLimitForOneHolder(t *testing.T) {
	for _, kind := range kindsOf(t) {
		t.Run(string(kind), func(t *testing.T) {
			calls := NewCalls(hostsOwnWindows{})
			first, second := callerOfKind(t, kind), callerOfKind(t, kind)
			require.NotEqual(t, first, second, "the callers are two principals of the kind")
			for range CallLimit(kind) {
				_, err := calls.Take(t.Context(), first, over())
				require.NoError(t, err)
			}

			_, err := calls.Take(t.Context(), first, over())
			require.ErrorIs(t, err, ErrBusy, "a holder runs no more than the limit of its kind")
			_, err = calls.Take(t.Context(), second, over())
			if kind == invocation.KindAgent {
				require.ErrorIs(t, err, ErrBusy, "the second call of an agent session finds the places of the session taken")
			} else {
				require.NoError(t, err, "every other kind holds its places by principal: a second principal has places of its own")
			}
		})
	}
}

// The UI of a plugin holds its places with its window and its plugin: each of its calls is a principal of its own, and the calls of one plugin in one window run no more than the limit together, as the places of
// an agent are its session's. Another plugin in the same window, and the same plugin in another window, have the whole limit.
func TestThePlacesOfAPluginsUIAreHeldByItsWindowAndItsPluginAndByNoOther(t *testing.T) {
	calls := NewCalls(hostsOwnWindows{})
	window := invocation.ForWindow(nil, "", nil).Principal()
	first, second := invocation.ForPluginUI("p1", window).Principal(), invocation.ForPluginUI("p1", window).Principal()
	require.NotEqual(t, first, second, "two calls are two principals")
	for range CallLimit(invocation.KindPluginUI) {
		_, err := calls.Take(t.Context(), first, over())
		require.NoError(t, err)
	}

	_, err := calls.Take(t.Context(), second, over())
	require.ErrorIs(t, err, ErrBusy, "the next call of the plugin's UI in the window finds the places of the window and the plugin taken")
	for name, other := range map[string]invocation.Principal{
		"another plugin in the same window": invocation.ForPluginUI("p2", window).Principal(),
		"the same plugin in another window": invocation.ForPluginUI("p1", invocation.ForWindow(nil, "", nil).Principal()).Principal(),
		"the backend of the plugin":         invocation.ForPlugin("p1").Principal(),
	} {
		_, err = calls.Take(t.Context(), other, over())
		require.NoError(t, err, name)
	}
}

// A kind has a limit on the calls it runs at once, or none, and the limits are the table of the decision: a window keeps
// half of the pool, nobody else holds more than a quarter of it, and a kind that has no limit runs nothing.
func TestEveryCallerKindHasACallLimit(t *testing.T) {
	limits := map[invocation.Kind]int{
		invocation.KindHost:       16,
		invocation.KindWindow:     8,
		invocation.KindPluginUI:   4,
		invocation.KindPlugin:     4,
		invocation.KindAgent:      2,
		invocation.KindAutomation: 2,
	}
	declared := kindsOf(t)
	for _, kind := range declared {
		limit, found := limits[kind]
		require.True(t, found, "kind %q has no call limit: give it one in limits.go and a row in this table", kind)
		require.Equal(t, limit, CallLimit(kind), "kind %q", kind)
	}
	for kind := range limits {
		require.Contains(t, declared, kind, "the limit of %q is for a kind the invocation package does not export", kind)
	}
	require.Equal(t, 2, SessionWaits, "the follows of one agent session that wait at once, which take none of the places of its calls")
	require.Equal(t, CallPool, CallLimit(invocation.KindHost), "the host may hold the whole pool")
	for _, kind := range []invocation.Kind{"", "Host", "root"} {
		require.Zero(t, CallLimit(kind), "kind %q", kind)
	}
}
