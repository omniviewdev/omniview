package hostgraph_test

import (
	"context"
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
	result, err := r.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: environment, Type: typ, Allow: []graphhistory.Population{{Environment: environment, Type: typ, Scope: ""}},
	})
	require.NoError(t, err)
	var names []string
	for _, match := range result.Matches {
		names = append(names, match.Ref.Name)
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
