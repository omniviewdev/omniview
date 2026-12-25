package hostgraph_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// facts is what the host knows of credentials, as a test sets it.
type facts struct {
	mu   sync.Mutex
	held hostgraph.Credentials
}

func (f *facts) set(held hostgraph.Credentials) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = held
}

func (f *facts) read(context.Context) hostgraph.Credentials {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held
}

// chain is a credential that was entered and four that are each made from the one before, by one issuer.
func chain() hostgraph.Credentials {
	recipe := func(id, input string) hostgraph.Credential {
		return hostgraph.Credential{ID: id, Unreadable: false, IssuerPlugin: "acme", Issuer: "mint", Inputs: []string{input}}
	}
	return hostgraph.Credentials{
		Known: true,
		Credentials: []hostgraph.Credential{
			{ID: "entered", Unreadable: false, IssuerPlugin: "", Issuer: "", Inputs: nil},
			recipe("one", "entered"), recipe("two", "one"), recipe("three", "two"), recipe("four", "three"),
		},
		Issuers:      []hostgraph.Issuer{{Plugin: "acme", Issuer: "mint"}},
		BoundPlugins: []string{"acme"},
	}
}

type credentialRig struct {
	*connectionRig
	facts *facts
}

func newCredentialRig(t *testing.T, sink *recordingSink) *credentialRig {
	t.Helper()
	gate, source, installed, held := newGate(), &connections{}, &plugins{}, &facts{}
	gate.history = sink
	host, err := hostgraph.New(sink, gate, logging.NewNop(), hostgraph.NewConnectionWriter(source.list, installed.installed),
		hostgraph.NewCredentialWriter(held.read), hostgraph.NewIssuerWriter(held.read, installed.installed))
	require.NoError(t, err)
	return &credentialRig{
		connectionRig: &connectionRig{
			rig:    &rig{sink: sink, gate: gate, host: host, writer: nil, cancel: func() {}, done: make(chan struct{})},
			source: source, installed: installed,
		},
		facts: held,
	}
}

// woken wakes the host and returns when the pass that it causes has ended.
func (r *credentialRig) woken(t *testing.T, wake func()) {
	t.Helper()
	for {
		select {
		case <-r.gate.passes:
			continue
		default:
		}
		break
	}
	wake()
	r.gate.pass(t)
	r.settle()
}

func (r *credentialRig) credentialsChanged(t *testing.T, held hostgraph.Credentials) {
	t.Helper()
	r.facts.set(held)
	r.woken(t, func() { r.host.WakeTopic(hostgraph.CredentialsTopic) })
}

// liveOf is the names of the live resources of a type of the host environment, sorted.
func (r *credentialRig) liveOf(t *testing.T, typ string) []string {
	t.Helper()
	environment := r.host.Environment()
	require.NotEmpty(t, environment)
	query := graphhistory.FindQuery{
		Environment: environment, Type: typ, Limit: graphhistory.MaxFindResults,
		Allow: []graphhistory.Population{{Environment: environment, Type: typ, Scope: ""}},
	}
	var names []string
	for {
		result, err := r.sink.Find(context.Background(), query)
		require.NoError(t, err)
		for _, match := range result.Matches {
			names = append(names, match.Ref.Name)
		}
		if result.Next == "" {
			break
		}
		query.Cursor = result.Next
	}
	slices.Sort(names)
	return names
}

// below is the edges the history holds under a credential, as "holder relationship target", sorted.
func (r *credentialRig) below(t *testing.T, id string) []string {
	t.Helper()
	environment := r.host.Environment()
	result, err := r.sink.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
		Root: graphhistory.Ref{Environment: environment, Type: hostgraph.CredentialType, Scope: hostgraph.CredentialScope(), Name: id},
		Down: graphhistory.MaxNeighbourhoodDepth,
		Allow: []graphhistory.Population{
			{Environment: environment, Type: hostgraph.CredentialType, Scope: ""}, {Environment: environment, Type: hostgraph.IssuerType, Scope: ""},
		},
	})
	require.NoError(t, err)
	var edges []string
	for _, link := range result.Links {
		edges = append(edges, link.Source.Name+" "+link.Relationship+" "+link.Target.Name)
	}
	slices.Sort(edges)
	return edges
}

func TestTheHistoryHoldsAChainOfCredentialsThatNoConnectionIsBoundTo(t *testing.T) {
	r := newCredentialRig(t, newRecordingSink())
	r.facts.set(chain())
	r.start(t)
	r.settle()

	assert.Equal(t, []string{"entered", "four", "one", "three", "two"}, r.liveOf(t, hostgraph.CredentialType))
	assert.Equal(t, []string{"acme/mint"}, r.liveOf(t, hostgraph.IssuerType))
	assert.Equal(t, []string{
		"four issued_by acme/mint", "four uses three", "one issued_by acme/mint", "one uses entered", "three issued_by acme/mint", "three uses two",
		"two issued_by acme/mint", "two uses one",
	}, r.below(t, "four"))
	for _, frame := range r.sink.of("part") {
		for _, member := range frame.upserts {
			assert.Empty(t, member.Labels, "%s: a credential and an issuer hold no label", member.Name)
			assert.Empty(t, member.Attributes, member.Name)
		}
	}
}

func TestADeletedCredentialIsClosedAndAnUnreadableOneKeepsWhatItDeclared(t *testing.T) {
	r := newCredentialRig(t, newRecordingSink())
	held := chain()
	r.facts.set(held)
	r.start(t)
	r.settle()

	held.Credentials = held.Credentials[:4]
	held.Credentials[3] = hostgraph.Credential{ID: "three", Unreadable: true, IssuerPlugin: "", Issuer: "", Inputs: nil}
	r.credentialsChanged(t, held)

	assert.Equal(t, []string{"entered", "one", "three", "two"}, r.liveOf(t, hostgraph.CredentialType))
	assert.Contains(t, r.below(t, "three"), "three uses two", "what an unreadable record declared is not known to have ended")
}

func TestFactsThatAreNotKnownCloseNothing(t *testing.T) {
	r := newCredentialRig(t, newRecordingSink())
	r.facts.set(chain())
	r.start(t)
	r.settle()

	r.credentialsChanged(t, hostgraph.Credentials{Known: false, Credentials: nil, Issuers: nil, BoundPlugins: nil})

	assert.Len(t, r.liveOf(t, hostgraph.CredentialType), 5)
	assert.Equal(t, []string{"acme/mint"}, r.liveOf(t, hostgraph.IssuerType))
	_, observed := r.host.Observed()
	assert.Empty(t, observed, "nobody observes what the host cannot vouch for")
}

func TestAnUninstallEndsItsIssuersAndARestartEndsWhatNoRecordHolds(t *testing.T) {
	sink := newRecordingSink()
	first := newCredentialRig(t, sink)
	first.installed.set("acme")
	first.facts.set(chain())
	first.start(t)
	first.settle()

	// The plugin only stops: its issuers stay as they were seen.
	stopped := chain()
	stopped.BoundPlugins, stopped.Issuers = nil, nil
	first.credentialsChanged(t, stopped)
	assert.Equal(t, []string{"acme/mint"}, first.liveOf(t, hostgraph.IssuerType))

	first.installed.set()
	first.woken(t, func() { first.host.WakeTopic("acme") })
	assert.Empty(t, first.liveOf(t, hostgraph.IssuerType), "uninstalled")
	first.stop()

	second := newCredentialRig(t, sink)
	second.installed.set()
	left := chain()
	left.Credentials, left.Issuers, left.BoundPlugins = left.Credentials[:1], nil, nil
	second.facts.set(left)
	second.start(t)
	second.settle()

	assert.Equal(t, []string{"entered"}, second.liveOf(t, hostgraph.CredentialType))
}

func TestTheConnectionWriterAsksItsSourceNothingOfTheTopicOfCredentials(t *testing.T) {
	r := newCredentialRig(t, newRecordingSink())
	r.facts.set(chain())
	r.start(t)
	r.settle()
	before, _ := r.source.asked()

	r.credentialsChanged(t, chain())

	after, _ := r.source.asked()
	assert.Equal(t, before, after)
}

// many is facts of the count of credentials, and of the issuers of two plugins, the first in order with as many as it says.
func many(credentials, first, second int) hostgraph.Credentials {
	held := hostgraph.Credentials{Known: true, Credentials: nil, Issuers: nil, BoundPlugins: []string{"aaa", "zzz"}}
	for i := range credentials {
		held.Credentials = append(held.Credentials, hostgraph.Credential{
			ID: fmt.Sprintf("crd-%03d", i), Unreadable: false, IssuerPlugin: "", Issuer: "", Inputs: nil,
		})
	}
	for plugin, count := range map[string]int{"aaa": first, "zzz": second} {
		for i := range count {
			held.Issuers = append(held.Issuers, hostgraph.Issuer{Plugin: plugin, Issuer: fmt.Sprintf("i%03d", i)})
		}
	}
	return held
}

func TestThePluginWhoseIssuersDoNotFitIsNotSaidToHaveNone(t *testing.T) {
	r := newCredentialRig(t, newRecordingSink())
	r.facts.set(many(600, 0, 100))
	r.start(t)
	r.settle()
	assert.Len(t, r.liveOf(t, hostgraph.CredentialType), hostgraph.MaxCredentials)
	assert.Equal(t, 600-hostgraph.MaxCredentials, r.host.Marks().OverCap)

	r.credentialsChanged(t, many(1, 200, 100))

	assert.Len(t, r.liveOf(t, hostgraph.IssuerType), 300, "what was seen of the plugin that is left out stays")
	assert.Equal(t, 100, r.host.Marks().OverCap)
	_, observed := r.host.Observed()
	for _, typ := range observed {
		if typ.Type == hostgraph.IssuerType {
			assert.Equal(t, []string{hostgraph.IssuerScope("aaa")}, typ.Scopes, "and nobody vouches for it")
		}
	}
}

func TestWhatAnEarlierRunLeftIsVouchedForOrEnded(t *testing.T) {
	unknown := func(context.Context) hostgraph.Credentials {
		return hostgraph.Credentials{Known: false, Credentials: nil, Issuers: nil, BoundPlugins: nil}
	}
	nothing := func() (map[string]struct{}, bool) { return map[string]struct{}{}, true }

	credentials := hostgraph.NewCredentialWriter(unknown)
	listings, err := credentials.Lists(t.Context(), "")
	require.NoError(t, err)
	assert.Empty(t, listings, "not known and never listed: nothing is said")
	credentials.Remembers([]string{hostgraph.CredentialScope()})
	listings, err = credentials.Lists(t.Context(), "")
	require.NoError(t, err)
	require.Len(t, listings, 1)
	assert.Equal(t, hostgraph.Unvouched, listings[0].Fate)

	issuers := hostgraph.NewIssuerWriter(unknown, nothing)
	issuers.Remembers([]string{hostgraph.IssuerScope("acme")})
	listings, err = issuers.Lists(t.Context(), "")
	require.NoError(t, err)
	require.Len(t, listings, 1)
	assert.Equal(t, hostgraph.Ended, listings[0].Fate)
}

func TestTheHostNamesItsOwnEnvironmentOnAnEdgeToItsOwnAndOnNoOther(t *testing.T) {
	r := newRig(t, hostgraph.Sensitive)
	edge := func(typ string) graphhistory.Edge {
		return graphhistory.Edge{
			Relationship: "uses", Sense: graphhistory.SenseForward, Label: "",
			Target: graphhistory.Ref{Environment: "", Type: typ, Scope: "", Name: "other"}, Origin: "test", Attributes: nil,
		}
	}
	own, foreign := gadget("own"), gadget("foreign")
	own.Edges, own.EdgeOrigins = []graphhistory.Edge{edge("omniview/gadget")}, []string{"test"}
	foreign.Edges, foreign.EdgeOrigins = []graphhistory.Edge{edge("widgets")}, []string{"test"}
	r.writer.set(hostgraph.Listing{Scope: scopeOf("acme"), Members: []graphhistory.Upsert{own, foreign}, Fate: hostgraph.Listed, Owner: ""})
	r.start(t)
	r.settle()

	recorded := make(map[string]graphhistory.Environment)
	for _, frame := range r.sink.of("part") {
		for _, member := range frame.upserts {
			for _, held := range member.Edges {
				recorded[member.Name] = held.Target.Environment
			}
		}
	}
	assert.Equal(t, r.host.Environment(), recorded["own"])
	assert.Empty(t, recorded["foreign"], "a writer that forgot the environment of a plugin's resource is not covered for")
	assert.Empty(t, own.Edges[0].Target.Environment, "what the writer holds is not written into")
}
