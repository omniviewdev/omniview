package hostgraph

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The types of the credentials the host holds and of what issues them, and the names of their writers.
const (
	CredentialType = Prefix + "credential"
	IssuerType     = Prefix + "issuer"
)

// CredentialsTopic is the topic of the writers of credentials and issuers: it is told when the facts changed. A plugin's
// identifier holds no "/", so no plugin's topic is this one.
const CredentialsTopic = Prefix + "credentials"

// The dimension and the value of the one scope of the credentials: they are the host's, in one store.
const (
	ScopeStore = "store"
	hostStore  = "host"
)

// MaxCredentials is the most credentials the writer records: what the store holds.
const MaxCredentials = 512

// recipeOrigin is the origin of the edges a credential declares: its issuer and its inputs.
const recipeOrigin = "credential/recipe"

// Credentials is what the host knows of its credentials and their issuers, with no label and nothing a credential is made
// of. The zero value is not known, which closes nothing.
type Credentials struct {
	// Known says that the rest is all the host holds. It is false while the credential store cannot be read.
	Known       bool
	Credentials []Credential
	// Issuers is each issuer a bound plugin declares, and BoundPlugins the plugins that run with credential declarations.
	Issuers      []Issuer
	BoundPlugins []string
}

// Credential is one credential of the host.
type Credential struct {
	ID string
	// Unreadable says that the record is there and nothing more of it is known: what it declared before is left as it was.
	Unreadable bool
	// IssuerPlugin and Issuer are of a credential a plugin issues, and Inputs the credentials it is made from.
	IssuerPlugin string
	Issuer       string
	Inputs       []string
}

// Issuer is one issuer of a plugin.
type Issuer struct {
	Plugin string
	Issuer string
}

// CredentialSource says what the host knows of its credentials.
type CredentialSource func(ctx context.Context) Credentials

// CredentialScope returns the scope key of the population of the credentials.
func CredentialScope() string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: ScopeStore, Value: hostStore}})
}

// CredentialWriter is the writer of the credentials the host holds: one node for each, named by its identifier, in one
// population, with no label. A credential that a plugin issues declares that issuer and the credentials it is made from.
// Its topic is [CredentialsTopic]. While the host does not know its credentials it vouches for none. A locked keychain that
// opens again tells nobody, so it is the source's to have the topic told again after a read it could not answer.
type CredentialWriter struct {
	source CredentialSource

	// mu guards the fields below and nothing else.
	mu sync.Mutex
	// listed says that the population was listed, in this run or an earlier one.
	listed bool
	over   int
}

// NewCredentialWriter returns the writer of the credentials over what the host knows of them.
func NewCredentialWriter(source CredentialSource) *CredentialWriter {
	return &CredentialWriter{source: source, mu: sync.Mutex{}, listed: false, over: 0}
}

// Name is the type of the credentials.
func (*CredentialWriter) Name() string { return CredentialType }

// Sensitivity is sensitive: a credential is its identity and its relationships, and nothing else.
func (*CredentialWriter) Sensitivity() Sensitivity { return Sensitive }

// Remembers takes in that the history holds live credentials, which the writer vouches for or ends from now on.
func (w *CredentialWriter) Remembers(scopes []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.listed = w.listed || len(scopes) > 0
}

// Marks counts the credentials left out for the bound.
func (w *CredentialWriter) Marks() Marks {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Marks{OverCap: w.over, Withheld: 0, Invalid: 0, KeysRefused: 0}
}

// Lists says what the host holds of credentials. It never fails: a failure would have the host lose its place with every
// writer, the connections' included.
func (w *CredentialWriter) Lists(ctx context.Context, topic string) ([]Listing, error) {
	if !readsFacts(topic) {
		return nil, nil
	}
	facts := w.source(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !facts.Known {
		if !w.listed {
			return nil, nil
		}
		return []Listing{{Scope: CredentialScope(), Members: nil, Fate: Unvouched, Owner: ""}}, nil
	}
	held := facts.Credentials[:min(len(facts.Credentials), MaxCredentials)]
	w.over, w.listed = len(facts.Credentials)-len(held), true
	members := make([]graphhistory.Upsert, 0, len(held))
	for _, credential := range held {
		members = append(members, credentialMember(credential))
	}
	return []Listing{{Scope: CredentialScope(), Members: members, Fate: Listed, Owner: ""}}, nil
}

// readsFacts says whether a topic has the writers of credentials and issuers read the facts: the whole, and their own.
func readsFacts(topic string) bool { return topic == "" || topic == CredentialsTopic }

// credentialMember is the node of a credential. Its edges name their targets in no environment: the host fills in its own.
func credentialMember(credential Credential) graphhistory.Upsert {
	member := graphhistory.Upsert{
		Scope: "", Name: credential.ID, Incarnation: "", Keys: nil, Labels: nil, WithheldLabels: nil,
		Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
	// What an unreadable record declared is not known, so its origin is not listed and the edges it had stay.
	if credential.Unreadable {
		return member
	}
	member.EdgeOrigins = []string{recipeOrigin}
	if credential.IssuerPlugin != "" && credential.Issuer != "" {
		member.Edges = append(member.Edges, recipeEdge(resourcev2.RelIssuedBy, IssuerType, IssuerScope(credential.IssuerPlugin),
			IssuerName(credential.IssuerPlugin, credential.Issuer)))
	}
	named := make(map[string]struct{}, len(credential.Inputs))
	for _, input := range credential.Inputs {
		if _, twice := named[input]; twice || input == "" {
			continue
		}
		named[input] = struct{}{}
		member.Edges = append(member.Edges, recipeEdge(resourcev2.RelUses, CredentialType, CredentialScope(), input))
	}
	return member
}

func recipeEdge(relationship resourcev2.RelationshipType, typ, scope, name string) graphhistory.Edge {
	return graphhistory.Edge{
		Relationship: string(relationship), Sense: graphhistory.SenseForward, Label: "",
		Target: graphhistory.Ref{Environment: "", Type: typ, Scope: scope, Name: name}, Origin: recipeOrigin, Attributes: nil,
	}
}
