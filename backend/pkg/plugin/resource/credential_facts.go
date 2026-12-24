package resource

import "context"

// CredentialFacts is what the host holds of credentials, with no material, lease, handle, parameter or label: what the
// writers of the host graph read. The zero value is "not known", which closes no node and no edge.
type CredentialFacts struct {
	// Known says that the rest is the whole of what the host holds. It is false while the credential store cannot be read
	// (locked, being reset, or slower than the read allows), and then the rest is empty.
	Known       bool
	Credentials []CredentialFact
	Bindings    []CredentialBindingFact
	// Issuers is each issuer that a bound plugin declares, and BoundPlugins the plugins that run with credential declarations.
	Issuers      []CredentialIssuerFact
	BoundPlugins []string
	// Damaged says that the record of the bindings of the connection is there and cannot be read, so that what it is bound
	// to is not known. It can be called when the facts are not known, and then says no.
	Damaged func(plugin, connection string) bool
}

// CredentialFact is one credential of the host.
type CredentialFact struct {
	ID string
	// Issued says that a plugin issues it; otherwise a person entered it. An unreadable record says neither.
	Issued     bool
	Unreadable bool
	// IssuerPlugin, Issuer and Inputs are of an issued credential: who makes it, and the credentials it is made from.
	IssuerPlugin string
	Issuer       string
	Inputs       []string
}

// CredentialBindingFact is one slot of one connection that is bound to a credential.
type CredentialBindingFact struct {
	Plugin     string
	Connection string
	Slot       string
	Credential string
}

// CredentialIssuerFact is one issuer of a plugin.
type CredentialIssuerFact struct {
	Plugin string
	Issuer string
}

// CredentialFactsSource answers the facts, and tells of their changes.
type CredentialFactsSource interface {
	// CredentialFacts reads the facts. It never prompts a person and never reads the material of a credential.
	CredentialFacts(ctx context.Context) CredentialFacts
	// OnCredentialChange installs the hook that is told after a change of the credential records, and after a plugin's
	// declarations are bound or unbound. It runs on a goroutine of its own, with no lock held. One call may stand for several
	// changes, and a call may find nothing different. It is set once, before plugin operations begin.
	OnCredentialChange(hook func())
}
