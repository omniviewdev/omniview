package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The credentials that a plugin issues, and the lease source that serves them. A user does not enter an issued credential: a
// recipe says which issuer of which plugin makes it, and which candidate of that issuer, and the host asks the issuer for a lease
// when a plugin first reads the credential (credentialhost.LeaseCache). Nothing of a lease is persisted. A recipe is bound to a
// slot as a credential that was entered is: the binding is the same record, and its credential ID is the recipe's.
//
// The recipe. A recipe is one record of kind credentialstore.KindCredential, the kind of the credentials that were entered, and not
// a kind of its own, and it is the host's as they are: its owner is credentialstore.HostOwner, no plugin's, and it names no plugin that
// reads it. Which plugins read it is the bindings' to say, one grant for each (credential_binding.go). Its meta, sealed at rest with the
// record, is nine entries, all text, ten for a recipe whose issuer takes typed parameters, and eleven for one whose issuer takes input
// credentials:
//
//	format         "2": the layout of the record. The credentials that were entered have "1". A recipe that has typed parameters and no input
//	               credential has "3", and one that has input credentials has "4"
//	source         "issued"
//	type           the type of the credential that comes out: what the issuer declares that it produces
//	label          the user's name for it: 1 to 256 bytes of printable UTF-8
//	created        when Create made it: RFC 3339 with nanoseconds, in UTC
//	issuer_plugin  the plugin whose issuer makes the credential
//	issuer         the issuer within it
//	key            the candidate that the issuer is asked for: 1 to 128 bytes of printable UTF-8
//	max_ttl        the longest that a lease of the recipe may live, in nanoseconds, or 0 for the host's default
//	params         in formats "3" and "4": how many typed parameters the secret holds, 1 to 16 in "3" and 0 to 16 in "4", with no leading zero
//	inputs         in format "4" only: how many input credentials the secret names, 1 to 16, with no leading zero
//
// Its secret in format "2" is the one byte of its layout (1). In formats "3" and "4" it is layout 2, which holds the typed parameters that
// the issuer is asked with, which are what the user gave, are not secret (the SDK's contract), and have no room in the meta (it holds
// 4 KiB, and a value is up to 2 KiB), and the credentials that the issuer reads as its inputs, each by the name of the input and the ID
// of the credential, which only the secret says:
//
//	u8 layout, 2 | u8 count, as params says | for each parameter, in byte order of the names: u8 name length | name | u16 value
//	length | value | u8 count of input credentials, as inputs says, and 0 in format "3" | for each, in byte order of the names of the inputs:
//	u8 name length | name | u8 ID length | ID
//
// A recipe that has no parameters and no input credential is written in format "2", byte for byte as it was before parameters existed, and
// one that has parameters and no input credential in format "3", byte for byte as it was before input credentials existed, so that a host
// that does not know a format reads what it knew as it always did, and reads the others as a record in a layout that it does not know: it
// lists it as unreadable, one record, which its user can delete, and refuses a start that is bound to it. Its ID is "issue-" and 26
// letters and digits from crypto/rand, which no credential that was entered has (theirs are 26 capitals and digits), so that the lease
// source tells a recipe from such a credential by its ID alone, with no read of the store.
//
// What is allowed. The consumer and the issuer are plugins that are bound now, so that their declarations are known: the issuer
// declares the issuer, which produces one type and asks no person, and whose leases end of themselves (ttl-bound) or are revoked by the
// host (explicit, and only on a bind that agreed to name a lease by its revocation handle), because those are what this host serves; a
// slot of the consumer accepts that type; the issuer offers the candidate; the values are of the parameters that the issuer
// declares, as the SDK holds both peers to it when the issuer is asked (each declared name is given or not, a required one is given, and
// each value is 1 to 2048 bytes of printable UTF-8 on one line), which the refusal says by the parameter and never by a value; and the
// cap is zero or between the least that the cache can serve (credentialhost.MinLeaseTTL) and the longest lease that it serves. An issuer
// that declares inputs (Requires) is served with a credential for each of them, and for no other name: it is a credential of the host,
// which a person picked for the input and let the issuer's plugin read (credential_grant.go), of a type that the input takes, whichever
// plugin it was entered through, and which is a stored credential in this version (a recipe that another recipe reads is not yet served),
// and the chain of recipes is at most maxChainDepth deep. A recipe is checked again, with what the plugins declare then, at every start that
// is bound to it (bindingsAdmitted) and when the cache first reads it.
//
// Its inputs. The issuer reads them through references that the host mints for one call (credentialhost.Operation), once it has read them
// itself, so that a credential that is gone, needs a sign-in or ends too soon is found before the issuer is asked, and the issuer is not
// asked for what cannot be made (credential_issued_inputs.go).
//
// The issuer's end. The recipes that name a plugin as their issuer are erased when the plugin is uninstalled, with its bindings, by the same
// erase and the same list of what is owed (CredentialRecords), so that a plugin installed later under its ID inherits none of them: where
// the erasure is owed, because the store could not be read, the door has it made before a recipe that names the plugin is read, listed,
// bound or written (HostView). A recipe that no uninstall ends is the host's, and outlives the plugins that read it: the uninstall of a
// consumer erases the grants that it had, and the recipe stays. A recipe that is deleted, whichever call deletes it
// (IssuedCredentials.Delete, or StoredCredentials.Delete, which deletes any credential that it is given), and a plugin and the store as a
// whole that are erased are forgotten by the cache as well.

const (
	// issuedFormat is the layout of the record of a recipe that takes no typed parameters and no input credential, in its meta and in its
	// secret, issuedFormatParameters the layout of one that takes parameters, and issuedFormatInputs the layout of one that takes input
	// credentials.
	issuedFormat           = "2"
	issuedFormatParameters = "3"
	issuedFormatInputs     = "4"
	// issuedSecretLayout is the first, and only, byte of the secret of a recipe in format "2", and issuedSecretParameters the first byte
	// of the secret of one in format "3" or "4".
	issuedSecretLayout     byte = 1
	issuedSecretParameters byte = 2
	// issuedIDPrefix begins the ID of every recipe.
	issuedIDPrefix = "issue-"
	// The keys of the meta of a recipe, beside the ones that the credentials that were entered have (storedMetaFormat,
	// storedMetaType, storedMetaLabel, storedMetaCreated): no others.
	issuedMetaSource       = "source"
	issuedMetaIssuerPlugin = "issuer_plugin"
	issuedMetaIssuer       = "issuer"
	issuedMetaKey          = "key"
	issuedMetaMaxTTL       = "max_ttl"
	issuedMetaParameters   = "params"
	issuedMetaInputs       = "inputs"
	issuedMetaEntries      = 9
	// issuedMetaEntriesParameters is the entries of the meta of a recipe in format "3": those of format "2" and params, and
	// issuedMetaEntriesInputs those of format "4": those of format "3" and inputs.
	issuedMetaEntriesParameters = 10
	issuedMetaEntriesInputs     = 11
	// issuedSource is the value of the source entry.
	issuedSource = "issued"
	// maxIssuedTextBytes is the longest candidate key and issuer name: the SDK's limit (credentialwire.MaxIDBytes).
	maxIssuedTextBytes = 128
	// maxIssuerParameters is the most typed parameters that a recipe has, and maxIssuerParameterBytes the most bytes that the value of one
	// has: the SDK's limits of the parameters of an issuer (credentialwire.MaxParameters and MaxParameterBytes).
	maxIssuerParameters     = 16
	maxIssuerParameterBytes = 2 << 10
	// maxIssuerInputs is the most input credentials that a recipe has: the SDK's limit of the references that a call of an issuer carries
	// (credentialwire.MaxParentLeases).
	maxIssuerInputs = 16
	// maxChainDepth is the most hops that a chain of recipes has: a recipe whose inputs are credentials that were entered is one, and a
	// recipe that reads another recipe is one more than that recipe.
	maxChainDepth = 4
	// issuedDiscoverTimeout bounds an ask of an issuer for its candidates, which the listing of them and the creation of a recipe make
	// (boundDiscovery).
	issuedDiscoverTimeout = 10 * time.Second
)

// IssuedReason is why a recipe was refused, as a fixed code and nothing more.
type IssuedReason string

const (
	// IssuedReasonIssuer: the plugin does not declare that issuer, or it is one that this host does not serve: it asks the user, or makes
	// leases that are revoked rather than left to end.
	IssuedReasonIssuer IssuedReason = "issuer"
	// IssuedReasonCandidate: the issuer does not offer that candidate, or offers it for another type.
	IssuedReasonCandidate IssuedReason = "candidate"
	// IssuedReasonKey: the candidate or the issuer is not text of the size that is admitted.
	IssuedReasonKey IssuedReason = "key"
	// IssuedReasonMaxTTL: the cap is not zero and not between the least that the cache can serve and the longest lease that the host
	// serves (credentialhost.MinLeaseTTL, credentialhost.MaxLeaseTTL).
	IssuedReasonMaxTTL IssuedReason = "max-ttl"
	// IssuedReasonParameterUnknown: a value was given for a name that the issuer does not declare as a parameter. The error does not
	// name it: it is a name that was entered.
	IssuedReasonParameterUnknown IssuedReason = "parameter-unknown"
	// IssuedReasonParameterMissing: the issuer declares a parameter as required, and no value was given for it. The error names it.
	IssuedReasonParameterMissing IssuedReason = "parameter-missing"
	// IssuedReasonParameterInvalid: the value of a parameter is empty, is longer than the SDK admits, or is not one line of printable
	// text. The error names the parameter, and never says the value.
	IssuedReasonParameterInvalid IssuedReason = "parameter-invalid"
	// IssuedReasonInputUnknown: a credential was given for a name that the issuer does not declare as an input. The error does not name
	// it: it is a name that was entered.
	IssuedReasonInputUnknown IssuedReason = "input-unknown"
	// IssuedReasonInputMissing: the issuer declares an input, and no credential was given for it. The error names it.
	IssuedReasonInputMissing IssuedReason = "input-missing"
	// IssuedReasonInputCredential: the credential that was given for an input is not one that the issuer's plugin entered: it is not
	// there, or is another plugin's, or cannot be read, or is a recipe, which this host does not read an input from. The error names the
	// input.
	IssuedReasonInputCredential IssuedReason = "input-credential" //nolint:gosec // G101: the name of a reason, not a credential.
	// IssuedReasonInputType: the credential that was given for an input is of a type that the input does not take. The error names the
	// input.
	IssuedReasonInputType IssuedReason = "input-type"
	// IssuedReasonInputDepth: the chain of recipes that the new recipe would make is longer than the host serves (maxChainDepth).
	IssuedReasonInputDepth IssuedReason = "input-depth"
)

var (
	// ErrIssuedCredentialInvalid is what every IssuedCredentialError matches.
	ErrIssuedCredentialInvalid = errors.New("plugin: the issued credential is not valid")
	// ErrCredentialIssuerNotBound: the plugin that issues the credential has no credential bind now, because it is not loaded, was
	// lost, or declares nothing, so that its declarations are not known and it cannot be asked. A plugin that runs and does not give
	// its candidates is not this one (ErrCredentialIssuerFailed).
	ErrCredentialIssuerNotBound = errors.New("plugin: the plugin that issues the credential is not running")
	// ErrCredentialIssuerFailed: the plugin that issues the credential runs, and did not answer the ask for its candidates, or answered
	// it with an error. Nothing that it said is kept: the failure may end, or be a defect of the plugin.
	ErrCredentialIssuerFailed = errors.New("plugin: the plugin that issues the credential failed to answer")
	// ErrCredentialIssuerAccessRequired: the plugin that issues the credential wants a grant, a sign-in or a credential before it
	// answers, which the host cannot give it while it asks for the candidates.
	ErrCredentialIssuerAccessRequired = errors.New("plugin: the plugin that issues the credential needs access that the host cannot give")
	// ErrCredentialIssuerAnswerInvalid: the SDK refused the answer of the plugin that issues the credential, in the plugin or in the
	// host's client, as one that no issuer makes, which is a defect of the plugin.
	ErrCredentialIssuerAnswerInvalid = errors.New("plugin: the answer of the plugin that issues the credential was refused")
)

// IssuedCredentialError is the refusal of a recipe that the declarations of the plugins do not admit. It says which rule, as a
// fixed code: nothing of what a plugin said is in it.
type IssuedCredentialError struct {
	Reason IssuedReason
	// Parameter is the parameter or the input that the refusal is about, for a reason that is about one: always one that the issuer
	// declares, and never a name or a value that was entered.
	Parameter string
}

func (e *IssuedCredentialError) Error() string {
	if e.Parameter == "" {
		return "plugin: the issued credential is not valid: " + string(e.Reason)
	}
	return "plugin: the issued credential is not valid: " + string(e.Reason) + " (" + e.Parameter + ")"
}

// Is makes every IssuedCredentialError match ErrIssuedCredentialInvalid.
func (*IssuedCredentialError) Is(target error) bool { return target == ErrIssuedCredentialInvalid }

func invalidIssued(reason IssuedReason) error {
	return &IssuedCredentialError{Reason: reason, Parameter: ""}
}

// invalidIssuedParameter is the refusal of a recipe for a parameter or an input that the issuer declares.
func invalidIssuedParameter(reason IssuedReason, parameter string) error {
	return &IssuedCredentialError{Reason: reason, Parameter: parameter}
}

// NewIssuedCredential is what Create is given: the issuer, the candidate that it is asked for, the values of its typed parameters, the
// credentials that it reads as its inputs, the user's label and the cap of the leases. The type is the issuer's, which the caller does
// not choose.
type NewIssuedCredential struct {
	IssuerPlugin string
	Issuer       string
	Candidate    string
	Label        string
	// Parameters are the values of the parameters that the issuer declares, by name: none for an issuer that declares none, or whose
	// parameters are all optional and are left out. Create checks them against the declaration and does not keep the map.
	Parameters map[string]string
	// Inputs are the credentials that the issuer reads, by the name of the input that it declares: one for each, and none for an issuer
	// that declares none. Each is the ID of a credential of the host, of a type that the input takes, whichever plugin it was entered through.
	// Create checks them against the declaration and the host's credentials and does not keep the map.
	Inputs map[string]credentialhost.CredentialID
	// MaxTTL is the longest that a lease may live, or zero for credentialhost.DefaultLeaseTTL.
	MaxTTL time.Duration
}

// IssuedCredentialInfo is what is known of a recipe: it has no field that could hold a secret, and there is none to hold. The values of
// its typed parameters are settings, which the SDK holds to non-secret text, and are known as the candidate is, and the credentials that
// it reads as inputs are named by their IDs, which are metadata of the store as the ID of the recipe is.
type IssuedCredentialInfo struct {
	ID           credentialhost.CredentialID
	IssuerPlugin string
	Issuer       string
	Candidate    string
	// Parameters are the values of the typed parameters of the recipe, by name: nil for a recipe that has none, and for one whose values
	// cannot be read, which List shows all the same.
	Parameters map[string]string
	// Inputs are the credentials that the issuer reads, by the name of its input: nil for a recipe that has none, and for one whose
	// secret cannot be read, which List shows all the same.
	Inputs  map[string]credentialhost.CredentialID
	Type    string
	Label   string
	MaxTTL  time.Duration
	Created time.Time
	Updated time.Time
}

// issuedMeta is what the record of a recipe says.
type issuedMeta struct {
	typeID       string
	label        string
	created      time.Time
	issuerPlugin string
	issuer       string
	key          string
	maxTTL       time.Duration
	// parameterCount is how many typed parameters, and inputCount how many input credentials, the meta says that the recipe has, which
	// every read of the meta knows, and parameters and inputs are their values and IDs, which are in the secret of the record: they are
	// known of a recipe that was read whole (fetch) or is made (Create), and are nil for one that has none.
	parameterCount int
	parameters     map[string]string
	inputCount     int
	inputs         map[string]credentialhost.CredentialID
}

// recipe is what the lease cache is told of the recipe, but for the revocation class of the issuer, which only the issuer's declaration
// says (issuedBook.Recipe).
func (m issuedMeta) recipe() credentialhost.Recipe {
	return credentialhost.Recipe{
		Issuer: credential.IssuerRef{Plugin: m.issuerPlugin, Issuer: m.issuer}, Type: m.typeID, Candidate: m.key, Parameters: m.parameters,
		Inputs: m.inputs, MaxTTL: m.maxTTL, Revocation: "", Label: m.label,
	}
}

// issuerClient is what the host uses of the SDK's client of an issuer plugin (*credential.PluginClient): the candidates that
// the issuer offers, and the issue, the renewal and the revocation of a lease. A client that is not the SDK's, which is a fake of a test,
// may have none of it.
type issuerClient interface {
	Discover(ctx context.Context, issuer string) ([]credential.Candidate, error)
	Issue(ctx context.Context, r credential.IssueRequest) (credential.IssueResult, error)
	Renew(ctx context.Context, op credential.LeaseOperation) (credential.IssueResult, error)
	Revoke(ctx context.Context, op credential.LeaseOperation) (credential.Observation, error)
}

var _ issuerClient = (*credential.PluginClient)(nil)

// IssuedCredentials is the recipes of the credentials that plugins issue: the API that makes, lists and deletes them, and the lease
// cache that serves them (Cache), with the recipe book and the backend that the cache needs. The recipes are the host's, reached through
// the one door to the host's records (HostView), and nowhere else. Nothing here is a Wails method: this is the host-internal part, which the
// service of a later change calls.
type IssuedCredentials struct {
	records *CredentialRecords
	// processOf is the bind of a plugin's current process, which says no for a plugin that has none.
	processOf func(pluginID string) (credentialProcess, bool)
	cache     *credentialhost.LeaseCache
	// types is what the running plugins declare and take, which says whether a recipe has a slot to be bound to (credentialRegistry.takers).
	types func() credentialRegistry
	now   func() time.Time
	// bound makes the context of an ask of an issuer for its candidates, which ends at the host's deadline for the ask.
	bound func(ctx context.Context) (context.Context, context.CancelFunc)
	// asking guards asked, and the count of the callers that wait for each ask in it. It is a leaf: nothing is called and no other lock
	// is taken while it is held.
	asking sync.Mutex
	// asked is the asks of issuers for their candidates that are under way (credential_issued_discover.go).
	asked map[discoveryKey]*discovery
	// journal is the host's record of the leases of the issuers that revoke, and revoker the engine that revokes them from it
	// (credential_revoke.go).
	journal *leaseJournal
	revoker *revoker
	// fencing guards fenced, closedInputs and closedAll. It is a leaf: nothing is called and no other lock is taken while it is held. fenced is,
	// for each plugin whose removal is under way (drainIssuer), the generation of the bind that is being removed. closedInputs counts, for each
	// credential that a person is deleting (settleLogin), the deletes under way, and closedAll the resets of the store that are (settleAll):
	// no recipe that reads such a credential, or none at all, is issued or renewed meanwhile.
	fencing      sync.Mutex
	fenced       map[string]string
	closedInputs map[credentialhost.CredentialID]int
	closedAll    int
	// signing guards signIns and signInsOf: the sign-ins of plugins' connections that are under way (credential_signin.go), by the
	// operation ID of each and by its connection. It is a leaf: nothing is called and no other lock is taken while it is held.
	signing   sync.Mutex
	signIns   map[string]*signIn
	signInsOf map[signInKey]*signIn
}

func newIssuedCredentials(
	records *CredentialRecords, processOf func(pluginID string) (credentialProcess, bool), types func() credentialRegistry,
	source func() credentialhost.LeaseSource,
) *IssuedCredentials {
	journal := newLeaseJournal(records, time.Now)
	revoker := newRevoker(journal, processOf, source, records.logger, wallRevokeClock{})
	s := &IssuedCredentials{
		records: records, processOf: processOf, cache: nil, types: types, now: time.Now, bound: boundDiscovery, asking: sync.Mutex{},
		asked: make(map[discoveryKey]*discovery), journal: journal, revoker: revoker, fencing: sync.Mutex{}, fenced: make(map[string]string),
		closedInputs: make(map[credentialhost.CredentialID]int), closedAll: 0,
		signing: sync.Mutex{}, signIns: make(map[string]*signIn), signInsOf: make(map[signInKey]*signIn),
	}
	s.cache = credentialhost.NewLeaseCache(s.backendOver(source), issuedBook{issued: s})
	// The one way that the cache learns that a recipe was deleted, or that a credential that a recipe reads was: the door tells it of every
	// credential that it deletes, whichever call of the host deleted it (IssuedCredentials.Delete, or StoredCredentials.Delete, which
	// deletes any credential that it is given).
	records.deleted = s.forgetRecord
	return s
}

// Cache is the lease source of the recipes: the one lease cache of the host.
func (s *IssuedCredentials) Cache() *credentialhost.LeaseCache { return s.cache }

// backendOver is the backend of the lease cache, which reads the inputs of a recipe from source. Its calls see the plugins that issue as
// issuing shows them, and the recipes that are not issued now (closed) as ones that cannot be.
func (s *IssuedCredentials) backendOver(source func() credentialhost.LeaseSource) issuedBackend {
	return issuedBackend{processOf: s.issuing, closed: s.closed, source: source, logger: s.records.logger, journal: s.journal, revoker: s.revoker}
}

// issuing is the bind of the plugin's current process as the making of leases sees it: the recipe book and the backend's Issue and Renew. A
// plugin whose removal is under way (fence) is not there for them, so that nothing is issued or renewed for its issuers from then on, and a
// caller that asks is answered credentialhost.ErrUnavailable, as it is for a plugin that does not run. The engine reaches the plugin through
// processOf, which still finds it, to have what it made revoked. A bind that replaced the one that was fenced is not fenced.
func (s *IssuedCredentials) issuing(pluginID string) (credentialProcess, bool) {
	process, bound := s.processOf(pluginID)
	if !bound {
		return process, false
	}
	s.fencing.Lock()
	generation, fenced := s.fenced[pluginID]
	s.fencing.Unlock()
	if fenced && generation == process.generation {
		var none credentialProcess
		return none, false
	}
	return process, true
}

// fence ends the making of leases by the bind of the plugin that runs now, for the removal of the plugin: it is what the removal does
// before anything else (drainIssuer), so that what it retires and waits for is all that its issuers will have made. It lasts as long as the
// bind does, and until the plugin's records are erased (forgetPlugin).
func (s *IssuedCredentials) fence(pluginID string) {
	process, bound := s.processOf(pluginID)
	if !bound {
		return
	}
	s.fencing.Lock()
	s.fenced[pluginID] = process.generation
	s.fencing.Unlock()
}

// closed says whether the recipe is not issued now, because a credential that it reads is being deleted or the store is being reset: the recipe
// book and the backend's Issue and Renew answer credentialhost.ErrUnavailable for it, as for a plugin that does not run. The engine's
// revocations are not stopped by it: they read the logins that the delete or the reset is about to take away, which is what it waits for.
func (s *IssuedCredentials) closed(recipe credentialhost.Recipe) bool {
	s.fencing.Lock()
	defer s.fencing.Unlock()
	if s.closedAll > 0 {
		return true
	}
	for _, id := range recipe.Inputs {
		if s.closedInputs[id] > 0 {
			return true
		}
	}
	return false
}

// closeInput stops the issue of every recipe that reads the credential, for the delete of the credential that is about to be made
// (settleLogin), so that what the delete retires and waits for is all that those recipes will have made while the issuer can still sign in
// with it. It returns the function that opens them again, which is called once the delete is over, whatever came of it.
func (s *IssuedCredentials) closeInput(id credentialhost.CredentialID) func() {
	s.fencing.Lock()
	s.closedInputs[id]++
	s.fencing.Unlock()
	return sync.OnceFunc(func() {
		s.fencing.Lock()
		defer s.fencing.Unlock()
		if s.closedInputs[id]--; s.closedInputs[id] <= 0 {
			delete(s.closedInputs, id)
		}
	})
}

// closeAll stops the issue of every recipe, for the reset of the store that is about to be made (settleAll). It returns the function that opens
// them again, which is called once the reset is over, whatever came of it.
func (s *IssuedCredentials) closeAll() func() {
	s.fencing.Lock()
	s.closedAll++
	s.fencing.Unlock()
	return sync.OnceFunc(func() {
		s.fencing.Lock()
		s.closedAll--
		s.fencing.Unlock()
	})
}

// Reset ends the parking of a recipe that needs a person, and says whether it was parked (credentialhost.LeaseCache.Reset).
func (s *IssuedCredentials) Reset(pluginID string, id credentialhost.CredentialID) bool {
	return s.cache.Reset(pluginID, id)
}

// ResetAll is Reset for every plugin that reads the recipe: a recipe is the host's, and each plugin that reads it has a lease of its own that the
// host may have stopped asking for. It says whether the recipe was parked for any of them.
func (s *IssuedCredentials) ResetAll(id credentialhost.CredentialID) bool {
	return s.cache.ResetAll(id)
}

// issuerFor returns the bind of the plugin that issues a recipe, and nothing for a plugin that is not bound or does not declare
// the issuer as this host serves it for the type.
func (s *IssuedCredentials) issuerFor(issuerPlugin, issuer, typeID string) (credentialProcess, error) {
	process, bound := s.processOf(issuerPlugin)
	if !bound || process.issuer == nil {
		return credentialProcess{}, ErrCredentialIssuerNotBound
	}
	declared, ok := issuerDeclared(process.declarations, issuer)
	if !ok || !issuerServes(process, declared, typeID) {
		return credentialProcess{}, invalidIssued(IssuedReasonIssuer)
	}
	return process, nil
}

// issuerDeclared is the declaration of the issuer, in the declarations that a plugin pinned.
func issuerDeclared(inventory credential.Inventory, issuer string) (credential.IssuerDeclaration, bool) {
	i := slices.IndexFunc(inventory.Issuers, func(declared credential.IssuerDeclaration) bool { return declared.ID == issuer })
	if i < 0 {
		var none credential.IssuerDeclaration
		return none, false
	}
	return inventory.Issuers[i], true
}

// issuerServes says whether the declaration is one that this host serves for a recipe of the type on this bind: the issuer produces that
// type, asks no person, and its leases end of themselves or it revokes them (unservedReason). The inputs that it takes are not asked
// here: a recipe names a credential for each (declaresInputs).
func issuerServes(process credentialProcess, declared credential.IssuerDeclaration, typeID string) bool {
	return declared.Produces == typeID && process.unservedReason(declared) == IssuerReasonNone
}

// declaresInputs says whether the credentials that a recipe names are for the inputs that the issuer declares: one for each, by the name
// of the input, and none for another name.
func declaresInputs(declared credential.IssuerDeclaration, inputs map[string]credentialhost.CredentialID) bool {
	return len(inputs) == len(declared.Requires) && !slices.ContainsFunc(declared.Requires, func(slot credential.Slot) bool {
		_, named := inputs[slot.Name]
		return !named
	})
}

// recipeServed says whether the declaration is one that this host serves for the recipe that the metadata says: the issuer serves its
// type, and takes the inputs that the recipe names. The names are those of a recipe that was read whole; of one that was listed by its
// metadata only the count is known, which is what is compared, as the first check of a start, which reads the recipe whole when it has
// inputs (declaresRecipe).
func recipeServed(process credentialProcess, declared credential.IssuerDeclaration, m issuedMeta) bool {
	if !issuerServes(process, declared, m.typeID) {
		return false
	}
	if m.inputs == nil {
		return len(declared.Requires) == m.inputCount
	}
	return declaresInputs(declared, m.inputs)
}

// unservedReason is why this host does not serve the issuer that the declaration says on this bind, whatever it produces, and
// IssuerReasonNone for one that it serves: an issuer whose leases end of themselves, and one that revokes its leases (explicit) when it
// implements the revocation, agreed with the host to name a lease by the revocation handle that the issuer states with it
// (credential.revocation-handle.v1) and, where it takes inputs, agreed with the host to be given them for it. An issuer that revokes is
// served on no other bind: without the handle the host would have nothing to revoke a lease by but the private state that renews it,
// which it never writes down, and the lease would be left to end of itself with nothing said of it. One that also verifies the
// revocation (verified) is not served on any: this host does not ask the issuer for what it observes.
func (p credentialProcess) unservedReason(declared credential.IssuerDeclaration) IssuerReason {
	switch {
	case len(declared.Interaction) != 0:
		return IssuerReasonAsksAPerson
	case declared.Revocation == credential.TTLBound:
		return IssuerReasonNone
	case !p.agrees(protocol.FeatureRevocationHandle):
		return IssuerReasonRevokes
	case declared.Revocation == credential.Explicit && declared.Revokes && (len(declared.Requires) == 0 || p.agreesLeaseInputs()):
		return IssuerReasonNone
	}
	return IssuerReasonRevokes
}

// endsItsLeases says whether every lease of the issuer on this bind is ended: it ends of itself (ttl-bound, which is also what no class
// means), or this host revokes it, which takes an issuer that revokes by the handle its leases come with (explicit) on a bind that agreed to
// name a lease by it. It is what the sign-in asks of an issuer: it makes a lease that it serves to no one and drops, and an issuer that is not
// one of these would keep that lease alive at its service with nothing to end it. A person is not asked here (the sign-in asks one), so
// this is not unservedReason.
func (p credentialProcess) endsItsLeases(declared credential.IssuerDeclaration) bool {
	switch declared.Revocation {
	case credential.TTLBound:
		return true
	case credential.Explicit:
		return declared.Revokes && p.agrees(protocol.FeatureRevocationHandle)
	case credential.Verified:
		return false
	}
	return declared.Revocation == ""
}

// slotsAccept says whether any slot of the declarations takes a credential of the type.
func slotsAccept(inventory credential.Inventory, typeID string) bool {
	return slices.ContainsFunc(inventory.Slots, func(declared credential.Slot) bool { return slices.Contains(declared.Accepts, typeID) })
}

// validIssuedText says whether the text is a candidate key or an issuer name: printable UTF-8, 1 byte to maxIssuedTextBytes bytes.
func validIssuedText(text string) bool {
	return len(text) <= maxIssuedTextBytes && validCredentialLabel(text)
}

// validIssuedCap says whether the cap of the leases of a recipe is one: zero, which is the default, or from the least that the cache
// can serve (credentialhost.MinLeaseTTL) to the longest lease that the host serves.
func validIssuedCap(maxTTL time.Duration) bool {
	return maxTTL == 0 || (maxTTL >= credentialhost.MinLeaseTTL && maxTTL <= credentialhost.MaxLeaseTTL)
}

// validIssuerParameter says whether the text is the value of a parameter: 1 to maxIssuerParameterBytes bytes of printable UTF-8, which is
// one line, as the SDK admits one.
func validIssuerParameter(value string) bool {
	return value != "" && len(value) <= maxIssuerParameterBytes && utf8.ValidString(value) &&
		!strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) })
}

// checkedParameters checks the values that a recipe is made with against the parameters that its issuer declares, as the SDK holds both
// peers to when the issuer is asked to issue: every value is of a declared parameter, every required parameter has one, and a value is
// valid (validIssuerParameter). It says which parameter, when it is one that the issuer declares, and never a name that was entered or
// a value.
func checkedParameters(declared []credential.Field, values map[string]string) error {
	for name := range values {
		if !slices.ContainsFunc(declared, func(field credential.Field) bool { return field.Name == name }) {
			return invalidIssued(IssuedReasonParameterUnknown)
		}
	}
	for _, field := range declared {
		switch value, given := values[field.Name]; {
		case !given && field.Required:
			return invalidIssuedParameter(IssuedReasonParameterMissing, field.Name)
		case given && !validIssuerParameter(value):
			return invalidIssuedParameter(IssuedReasonParameterInvalid, field.Name)
		}
	}
	return nil
}

// checkedInputNames checks the credentials that a recipe is made with against the inputs that its issuer declares: every one is for a
// declared input, and every declared input has one. It says which input, when it is one that the issuer declares, and never a name that
// was entered.
func checkedInputNames(declared []credential.Slot, inputs map[string]credentialhost.CredentialID) error {
	for name := range inputs {
		if !slices.ContainsFunc(declared, func(slot credential.Slot) bool { return slot.Name == name }) {
			return invalidIssued(IssuedReasonInputUnknown)
		}
	}
	for _, slot := range declared {
		if _, given := inputs[slot.Name]; !given {
			return invalidIssuedParameter(IssuedReasonInputMissing, slot.Name)
		}
	}
	return nil
}

// checkedIssuer checks a new recipe against what the issuer pinned and what the running plugins take, and returns the declaration of the
// issuer, which says the type that the recipe is of. A recipe is the host's and is made for no plugin, so it needs a place to be bound: a slot of
// some running plugin that takes the type. It asks no plugin and reads no record, and says nothing of what it was given but which parameter or
// input is refused.
func (s *IssuedCredentials) checkedIssuer(in NewIssuedCredential) (credential.IssuerDeclaration, error) {
	var none credential.IssuerDeclaration
	if !validIssuedText(in.Issuer) || !validIssuedText(in.Candidate) || in.IssuerPlugin == "" ||
		!indexOwnerValid(in.IssuerPlugin) {
		return none, invalidIssued(IssuedReasonKey)
	}
	if !validIssuedCap(in.MaxTTL) {
		return none, invalidIssued(IssuedReasonMaxTTL)
	}
	_, err := s.issuerFor(in.IssuerPlugin, in.Issuer, "")
	if err != nil && !errors.Is(err, ErrIssuedCredentialInvalid) {
		return none, err
	}
	// issuerFor refuses a declaration whose type it was not told: the type is the issuer's own, so it is read from the declaration.
	process, _ := s.processOf(in.IssuerPlugin)
	declared, ok := issuerDeclared(process.declarations, in.Issuer)
	if !ok || !issuerServes(process, declared, declared.Produces) {
		return none, invalidIssued(IssuedReasonIssuer)
	}
	if !slices.ContainsFunc(s.types().takers(declared.Produces), func(taker credentialTaker) bool { return taker.Issuer == "" }) {
		return none, invalidCredential(StoredReasonType, "")
	}
	if err = checkedParameters(declared.Parameters, in.Parameters); err != nil {
		return none, err
	}
	if err = checkedInputNames(declared.Requires, in.Inputs); err != nil {
		return none, err
	}
	return declared, nil
}

// chainDepth is how many hops the chain of a recipe has, whose inputs are the credentials that have these depths: none for a recipe that
// reads no credential, and one more than the deepest of them for one that does. A credential that was entered is no hop, so that a recipe
// that reads only those is one.
func chainDepth(inputs []int) int {
	if len(inputs) == 0 {
		return 0
	}
	return 1 + slices.Max(inputs)
}

// checkedInputCredentials checks the credentials that a recipe is made with against what the host has: each is a credential of the
// host, whichever plugin it was entered through, which is no recipe (a recipe that another recipe reads is not yet served), of a type that
// its input takes, and the chain that the recipe makes is not longer than the host serves. It says which input, and nothing of the
// credential. It reads each by its id, and is made under the gate of the writes. That the issuer's plugin may read it, which is the
// person's grant, is asked before the recipe is made (credential_grant.go).
func (s *IssuedCredentials) checkedInputCredentials(
	ctx context.Context, inputs map[string]credentialhost.CredentialID, declared credential.IssuerDeclaration,
) error {
	if len(declared.Requires) == 0 {
		return nil
	}
	view, err := s.records.HostView(ctx)
	if err != nil {
		return storedFailure(err)
	}
	depths := make([]int, 0, len(declared.Requires))
	for _, slot := range declared.Requires {
		found, readErr := credentialAt(ctx, view, inputs[slot.Name])
		if readErr != nil {
			return storedFailure(readErr)
		}
		switch {
		case found.finding != credentialStored:
			return invalidIssuedParameter(IssuedReasonInputCredential, slot.Name)
		case !slices.Contains(slot.Accepts, found.typeID):
			return invalidIssuedParameter(IssuedReasonInputType, slot.Name)
		}
		depths = append(depths, 0)
	}
	if chainDepth(depths) > maxChainDepth {
		return invalidIssued(IssuedReasonInputDepth)
	}
	return nil
}

// Check says whether the recipe would be accepted as Create checks it before it asks the issuer for its candidates: the label, what the
// issuer pinned and what the running plugins take, the values of the parameters, the names of the inputs and the credentials that fill them,
// which are read by their ids. It asks no plugin and writes nothing, and what it says is one moment's: Create checks again, under the gate. The
// credential service asks it before it puts a grant to a person, so that nobody is asked for a recipe that the host would refuse.
func (s *IssuedCredentials) Check(ctx context.Context, in NewIssuedCredential) error {
	if !validCredentialLabel(in.Label) {
		return invalidCredential(StoredReasonLabel, "")
	}
	declared, err := s.checkedIssuer(in)
	if err != nil {
		return err
	}
	return s.checkedInputCredentials(ctx, in.Inputs, declared)
}

// Create stores a recipe, which is the host's and is made for no plugin, and returns its ID. The issuer must be one that the host serves (see
// the record above), a slot of some running plugin must accept the type that it produces, the values must be those of the parameters that the
// issuer declares, the credentials must be those that its inputs take, and the issuer must offer the candidate: the issuer is asked for its
// candidates, with no gate held, before anything is written, and what the plugins declare is checked again under the gate, where the issuer
// that is bound must be the one that answered: one that replaced it since has not said that it offers the candidate. The credentials that the
// inputs name are read under the gate as well, so that one that is deleted is not named by a recipe that is written after it. An issuer that
// has no bind now is refused before anything is written. The ID comes with ErrCredentialCommitIncomplete when the recipe was made and the
// store owes its last steps: the recipe exists.
func (s *IssuedCredentials) Create(ctx context.Context, in NewIssuedCredential) (credentialhost.CredentialID, error) {
	if !validCredentialLabel(in.Label) {
		return "", invalidCredential(StoredReasonLabel, "")
	}
	declared, err := s.checkedIssuer(in)
	if err != nil {
		return "", err
	}
	typeID := declared.Produces
	answered, err := s.offered(ctx, in, typeID)
	if err != nil {
		return "", err
	}
	view, err := s.records.HostView(ctx)
	if err != nil {
		return "", storedFailure(err)
	}
	if err = s.records.enterWrites(ctx); err != nil {
		return "", storedFailure(err)
	}
	defer s.records.leaveWrites()
	// The plugins' binds and declarations are checked again under the gate: the uninstall of either retires its bind, and then
	// erases its records, and those that name it, under the gate, so that a Create that waited for it finds a plugin that is not bound
	// and writes nothing: a recipe is never made for an issuer that its uninstall has already purged.
	checked, err := s.checkedIssuer(in)
	if err == nil && checked.Produces != typeID {
		err = invalidIssued(IssuedReasonIssuer)
	}
	if err != nil {
		return "", err
	}
	// What the issuer offered is what the issuer that answered offered: the one that is bound now may be another generation of the
	// plugin, and declares the issuer and its type all the same, with other candidates.
	if process, bound := s.processOf(in.IssuerPlugin); !bound || process.generation != answered {
		return "", invalidIssued(IssuedReasonCandidate)
	}
	if err = s.checkedInputCredentials(ctx, in.Inputs, checked); err != nil {
		return "", err
	}
	meta := issuedMeta{
		typeID: typeID, label: in.Label, created: s.now().UTC(), issuerPlugin: in.IssuerPlugin, issuer: in.Issuer, key: in.Candidate,
		maxTTL: in.MaxTTL, parameterCount: len(in.Parameters), parameters: in.Parameters, inputCount: len(in.Inputs), inputs: in.Inputs,
	}
	for range storedIDAttempts {
		id := credentialhost.CredentialID(issuedIDPrefix + rand.Text())
		taken, readErr := s.taken(ctx, view, id)
		if readErr != nil {
			return "", storedFailure(readErr)
		}
		if taken {
			continue
		}
		err = s.write(ctx, view, id, meta)
		if errors.Is(err, credentialstore.ErrConflict) {
			continue
		}
		if !made(err) {
			return "", storedFailure(err)
		}
		return id, err
	}
	return "", &CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""}
}

// offered asks the issuer for its candidates, with a deadline and no gate held, and requires that the recipe's is one, of the
// type that the issuer produces. It returns the generation of the bind of the issuer that answered.
func (s *IssuedCredentials) offered(ctx context.Context, in NewIssuedCredential, typeID string) (string, error) {
	process, err := s.issuerFor(in.IssuerPlugin, in.Issuer, typeID)
	if err != nil {
		return "", err
	}
	candidates, err := s.discover(ctx, in.IssuerPlugin, process, in.Issuer)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(candidates, func(candidate credential.Candidate) bool {
		return candidate.Key == in.Candidate && candidate.Metadata.Type == typeID
	}) {
		return "", invalidIssued(IssuedReasonCandidate)
	}
	return process.generation, nil
}

// Candidates asks the plugin's issuer for the candidates that it offers, which are what a recipe of it can be made of, with a deadline
// and no gate held; callers that ask the same issuer meanwhile share one ask (credential_issued_discover.go). The plugin must be running
// and declare an issuer that this host serves (ErrCredentialIssuerNotBound, and an IssuedCredentialError with the reason issuer,
// otherwise). A plugin that runs and does not give its candidates is told as ErrCredentialIssuerFailed, ErrCredentialIssuerAccessRequired
// or ErrCredentialIssuerAnswerInvalid, or as an IssuedCredentialError with the reason issuer when its client says that it does not
// declare the issuer; the host's deadline, and a caller that gave up, are told as the error of the context. The SDK's client has refused
// a candidate that is not of the type that the issuer produces, and text that is not printable or is longer than the wire admits, so
// that what comes back is bounded metadata.
func (s *IssuedCredentials) Candidates(ctx context.Context, issuerPlugin, issuer string) ([]credential.Candidate, error) {
	if !validIssuedText(issuer) || issuerPlugin == "" || !indexOwnerValid(issuerPlugin) {
		return nil, invalidIssued(IssuedReasonKey)
	}
	process, bound := s.processOf(issuerPlugin)
	if !bound || process.issuer == nil {
		return nil, ErrCredentialIssuerNotBound
	}
	if declared, ok := issuerDeclared(process.declarations, issuer); !ok || !issuerServes(process, declared, declared.Produces) {
		return nil, invalidIssued(IssuedReasonIssuer)
	}
	return s.discover(ctx, issuerPlugin, process, issuer)
}

// IssuedLeaseState says where the lease of an issued credential stands, as a fixed word.
type IssuedLeaseState string

const (
	// IssuedLeaseIdle: the host holds no lease of the credential. Nothing has asked for one since the host started, or the one it held
	// was dropped after ten minutes with no use. The issuer is asked when a connection that is bound to the credential starts.
	IssuedLeaseIdle IssuedLeaseState = "idle"
	// IssuedLeaseIssuing: the host holds no lease yet, and an attempt to make one is under way or waits for its backoff.
	IssuedLeaseIssuing IssuedLeaseState = "issuing"
	// IssuedLeaseActive: a lease is served, until it expires.
	IssuedLeaseActive IssuedLeaseState = "active"
	// IssuedLeaseRenewing: a lease is served, until it expires, and the host is extending it.
	IssuedLeaseRenewing IssuedLeaseState = "renewing"
	// IssuedLeaseExpired: the lease reached its expiry, and no other has been made yet.
	IssuedLeaseExpired IssuedLeaseState = "expired"
	// IssuedLeaseNeedsAttention: the host stopped asking the issuer. The issuer needs a person or refused what it was asked, or the
	// target rejected a lease and then its replacement, or the credential that an input reads was deleted. A lease that the host still
	// holds is served until it expires. Resetting the credential makes the host ask again.
	IssuedLeaseNeedsAttention IssuedLeaseState = "needs-attention"
	// IssuedLeaseIssuerUnavailable: the issuer cannot be asked, because its plugin is not running or no longer declares the issuer as
	// the credential was made for. A lease that the host still holds is served until it expires.
	IssuedLeaseIssuerUnavailable IssuedLeaseState = "issuer-unavailable"
)

// IssuedFailure is how the last attempt to make or renew a lease failed, or why the host stopped asking the issuer, as a fixed word and
// nothing of what the issuer said.
type IssuedFailure string

const (
	// IssuedFailureNone: the last attempt did not fail, or none was made.
	IssuedFailureNone IssuedFailure = ""
	// IssuedFailureUnavailable: the issuer failed or did not answer in time, or what it made was refused. The host tries again after a
	// wait.
	IssuedFailureUnavailable IssuedFailure = "unavailable"
	// IssuedFailureAccessRequired: the issuer needs a grant or an approval that a person gives elsewhere. The host tries again after a
	// wait, in case it was given.
	IssuedFailureAccessRequired IssuedFailure = "access-required"
	// IssuedFailureNotConfigured: the issuer says that it cannot make the credential, because it no longer has the candidate. The host
	// tries again after a wait.
	IssuedFailureNotConfigured IssuedFailure = "not-configured"
	// IssuedFailureSignIn: the host stopped asking the issuer, which needs a person. A reset makes it ask again.
	IssuedFailureSignIn IssuedFailure = "sign-in"
	// IssuedFailureRefused: the host stopped asking the issuer, which refused what it was asked, or what it made, for good: values of
	// the recipe that it does not take, or a lease that the SDK refused. A reset makes the host ask again, and it is refused again
	// unless the issuer changed.
	IssuedFailureRefused IssuedFailure = "refused"
	// IssuedFailureRejected: the host stopped asking the issuer, because the target rejected a lease and then its replacement. A reset
	// makes it ask again.
	IssuedFailureRejected IssuedFailure = "rejected"
	// IssuedFailureInputGone: the host stopped asking the issuer, because the credential that an input of the recipe reads was deleted,
	// and a recipe keeps its inputs for its life: only another recipe can be served. A reset asks again, and the recipe is stopped again.
	IssuedFailureInputGone IssuedFailure = "input-gone"
	// IssuedFailureInputSignIn: the credential that an input of the recipe reads cannot be used until a person acts: the service that it
	// is for rejected it, or the store that holds it is locked. The host tries again after a wait, and is served once it is replaced or
	// the store is unlocked.
	IssuedFailureInputSignIn IssuedFailure = "input-sign-in"
)

// IssuedLease is where the lease of an issued credential stands, as a person is told it. There is no material, handle or reference in
// it, and nothing that the issuer said.
type IssuedLease struct {
	State IssuedLeaseState `json:"state"`
	// Expires is when the lease that is served ends of itself, and is absent while none is served.
	Expires *time.Time `json:"expires,omitempty"`
	// Failure is how the last attempt to make or renew a lease failed, while the host keeps trying, and why it stopped when it did.
	Failure IssuedFailure `json:"failure"`
	// Input is the name of the input that Failure is about, when it is about one (IssuedFailureInputGone, IssuedFailureInputSignIn), and
	// is empty when it is not.
	Input string `json:"input"`
}

// LeaseOf says where the lease of the recipe stands for the plugin that reads it: what the cache holds of its entry, and whether the
// issuer can be asked now. It asks no plugin and starts no attempt, and what it says is one moment's: the cache's own timers move it on.
func (s *IssuedCredentials) LeaseOf(pluginID string, info IssuedCredentialInfo) IssuedLease {
	return leaseWords(s.cache.State(pluginID, info.ID), s.canAsk(info))
}

// IssuedConsumerLease is where the lease of a recipe stands for one plugin that reads it.
type IssuedConsumerLease struct {
	Plugin string      `json:"plugin"`
	Lease  IssuedLease `json:"lease"`
}

// LeasesOf says where the lease of the recipe stands for each plugin that has one, in the order of the plugins' IDs: a recipe is the host's, and
// each plugin that reads it holds a lease of its own, which the issuer makes without being told whose it is. A recipe that nothing has asked a
// lease of has none.
func (s *IssuedCredentials) LeasesOf(info IssuedCredentialInfo) []IssuedConsumerLease {
	states := s.cache.StatesOf(info.ID)
	canAsk := s.canAsk(info)
	leases := make([]IssuedConsumerLease, 0, len(states))
	for _, consumer := range states {
		leases = append(leases, IssuedConsumerLease{Plugin: consumer.Plugin, Lease: leaseWords(consumer.State, canAsk)})
	}
	return leases
}

// Standing says where the recipe stands as a whole: the lease of the plugins that read it that needs a person most, and, while none is read,
// where a lease would stand now.
func (s *IssuedCredentials) Standing(info IssuedCredentialInfo, leases []IssuedConsumerLease) IssuedLease {
	if len(leases) == 0 {
		var none credentialhost.LeaseState
		return leaseWords(none, s.canAsk(info))
	}
	worst := leases[0].Lease
	for _, held := range leases[1:] {
		if leaseRank(held.Lease.State) > leaseRank(worst.State) {
			worst = held.Lease
		}
	}
	return worst
}

// leaseRank orders the states by how much a person has to do about them: the later in the order, the worse.
func leaseRank(state IssuedLeaseState) int {
	return slices.Index([]IssuedLeaseState{
		IssuedLeaseIdle, IssuedLeaseActive, IssuedLeaseRenewing, IssuedLeaseIssuing, IssuedLeaseExpired, IssuedLeaseIssuerUnavailable,
		IssuedLeaseNeedsAttention,
	}, state)
}

// leaseWords is where the lease stands in words, for what the cache holds of it and whether the issuer can be asked. A credential that
// needs attention is told so before anything else, because only a person ends it; one whose issuer cannot be asked is told so next, and
// still says when the lease that the host holds ends; then the lease that is served, and the lack of one.
func leaseWords(held credentialhost.LeaseState, canAsk bool) IssuedLease {
	lease := IssuedLease{State: IssuedLeaseIssuing, Expires: nil, Failure: failureWords(held.Failure), Input: held.Input}
	if held.Served {
		expires := held.Expires.UTC()
		lease.Expires = &expires
	}
	switch {
	case held.Parked != credentialhost.ParkNone:
		lease.State, lease.Failure = IssuedLeaseNeedsAttention, parkWords(held.Parked)
	case !canAsk:
		lease.State = IssuedLeaseIssuerUnavailable
	case !held.Entry:
		lease.State = IssuedLeaseIdle
	case held.Served && held.Renewing:
		lease.State = IssuedLeaseRenewing
	case held.Served:
		lease.State = IssuedLeaseActive
	case held.Status == credential.StatusExpired:
		lease.State = IssuedLeaseExpired
	}
	return lease
}

// parkWords is the fixed word for why the lease cache stopped asking an issuer.
func parkWords(why credentialhost.ParkReason) IssuedFailure {
	switch why {
	case credentialhost.ParkSignIn:
		return IssuedFailureSignIn
	case credentialhost.ParkRefused:
		return IssuedFailureRefused
	case credentialhost.ParkRejected:
		return IssuedFailureRejected
	case credentialhost.ParkInputGone:
		return IssuedFailureInputGone
	case credentialhost.ParkNone:
	}
	return IssuedFailureNone
}

// canAsk says whether the issuer of the recipe can be asked now: its plugin is running and declares the issuer, as this host serves
// it, for the type that the recipe was made for. It is what the backend of the lease cache checks for each call.
func (s *IssuedCredentials) canAsk(info IssuedCredentialInfo) bool {
	process, bound := s.processOf(info.IssuerPlugin)
	if !bound || process.issuer == nil {
		return false
	}
	declared, declares := issuerDeclared(process.declarations, info.Issuer)
	return declares && issuerServes(process, declared, info.Type) && declaresInputs(declared, info.Inputs)
}

// failureWords is the fixed word for the answer that the lease cache kept of a failed attempt.
func failureWords(failure error) IssuedFailure {
	var input *credentialhost.InputError
	switch {
	case failure == nil:
		return IssuedFailureNone
	case errors.As(failure, &input) && input.Failure == credentialhost.InputGone:
		return IssuedFailureInputGone
	case input != nil:
		return IssuedFailureInputSignIn
	case errors.Is(failure, credentialhost.ErrAccessRequired):
		return IssuedFailureAccessRequired
	case errors.Is(failure, credentialhost.ErrNotConfigured):
		return IssuedFailureNotConfigured
	}
	return IssuedFailureUnavailable
}

// Info returns what is known of the recipe. A credential that is not there, one that is not a recipe, or one that was entered by hand is
// ErrCredentialNotFound.
func (s *IssuedCredentials) Info(ctx context.Context, id credentialhost.CredentialID) (IssuedCredentialInfo, error) {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return IssuedCredentialInfo{}, storedFailure(err)
	}
	record, meta, err := s.fetch(ctx, view, id)
	if err != nil {
		return IssuedCredentialInfo{}, storedFailure(err)
	}
	defer record.Wipe()
	return issuedInfoOf(id, meta, record.Updated), nil
}

// List returns the recipes, oldest first. A record that is not a recipe is not listed here: the credentials that were entered are
// StoredCredentials.List's, and what is neither is that list's to show as unreadable or damaged. It reads the record of each recipe that
// has typed parameters or inputs, for their values and the credentials that they name, which the list of records does not carry.
func (s *IssuedCredentials) List(ctx context.Context) ([]IssuedCredentialInfo, error) {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return nil, storedFailure(err)
	}
	summaries, err := view.ListWithDamaged(ctx)
	if err != nil {
		return nil, storedFailure(err)
	}
	infos := make([]IssuedCredentialInfo, 0, len(summaries))
	for _, summary := range summaries {
		if summary.Damaged {
			continue
		}
		meta, ok := decodeIssuedMeta(summary.Kind, summary.Meta)
		if !ok {
			continue
		}
		if meta.parameterCount > 0 || meta.inputCount > 0 {
			meta.parameters, meta.inputs, err = detailsOf(ctx, view, summary.ID, meta)
			if errors.Is(err, credentialstore.ErrNotFound) {
				continue // Deleted since it was listed.
			}
			if err != nil {
				return nil, storedFailure(err)
			}
		}
		infos = append(infos, issuedInfoOf(credentialhost.CredentialID(summary.ID), meta, summary.Updated))
	}
	slices.SortFunc(infos, func(a, b IssuedCredentialInfo) int {
		if c := a.Created.Compare(b.Created); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	return infos, nil
}

// detailsOf reads what only the secret of a recipe holds: the values of its typed parameters and the credentials that its inputs name. A
// secret that is not the one that the meta says is read as none of them, so that a recipe that cannot be shown whole is listed all the
// same, and a person can delete it.
func detailsOf(
	ctx context.Context, view *OwnerRecords, id string, meta issuedMeta,
) (map[string]string, map[string]credentialhost.CredentialID, error) {
	record, err := view.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	defer record.Wipe()
	parameters, inputs, _ := decodeIssuedSecret(record.Secret(), meta.parameterCount, meta.inputCount)
	return parameters, inputs, nil
}

func issuedInfoOf(id credentialhost.CredentialID, meta issuedMeta, updated time.Time) IssuedCredentialInfo {
	return IssuedCredentialInfo{
		ID: id, IssuerPlugin: meta.issuerPlugin, Issuer: meta.issuer, Candidate: meta.key, Parameters: meta.parameters,
		Inputs: meta.inputs, Type: meta.typeID, Label: meta.label, MaxTTL: meta.maxTTL, Created: meta.created, Updated: updated,
	}
}

// Delete removes the recipe. The cache forgets it (forgetRecord, which the door runs for every credential that is deleted, this one
// included): its subscribers are told that it is unbound, and the lease that it served is withdrawn. A lease of an issuer that
// revokes is revoked by the host when it stops using it; one that ends of itself leaves nothing to revoke. ErrCredentialCommitIncomplete says that it was deleted, and that the store owes its last steps: the
// cache forgets it all the same.
func (s *IssuedCredentials) Delete(ctx context.Context, id credentialhost.CredentialID) error {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return storedFailure(err)
	}
	if err = s.records.enterWrites(ctx); err != nil {
		return storedFailure(err)
	}
	defer s.records.leaveWrites()
	record, _, err := s.fetch(ctx, view, id)
	if err != nil {
		return storedFailure(err)
	}
	record.Wipe()
	err = owesSteps(view.Delete(ctx, string(id)))
	if !made(err) {
		return storedFailure(err)
	}
	return err
}

// forgetRecord tells the cache of a credential that the credential records deleted (CredentialRecords.deleted), by whichever call deleted
// it. A recipe: its subscribers are told that it is unbound, the lease that it served is withdrawn, and an attempt that is under way to
// issue one is ended, so that nothing is served or issued for it from then on, for any plugin that read it. A credential that a person
// entered, which recipes of any issuer may read as an input: the recipes that name it are stopped (credentialhost.LeaseCache.InputGone),
// and the ID tells which of the two it is (isIssuedID), so that the entries are not looked through for a recipe. A record of the lease
// journal is neither, and the cache has nothing of it.
func (s *IssuedCredentials) forgetRecord(id string) {
	if strings.HasPrefix(id, journalIDPrefix) {
		return
	}
	if !isIssuedID(credentialhost.CredentialID(id)) {
		s.cache.InputGone(credentialhost.CredentialID(id))
		return
	}
	s.cache.Forget(func(_ string, forgotten credentialhost.CredentialID, _ credential.IssuerRef) (credentialhost.RetireCause, bool) {
		return credentialhost.CauseRecipeDeleted, string(forgotten) == id
	})
}

// parentReplaced tells the cache that the material of a credential that a person entered was replaced: the recipes that read it as an
// input and that the issuer refused for good, or whose last attempt failed because it needed a sign-in, are attempted now
// (credentialhost.LeaseCache.InputReplaced).
func (s *IssuedCredentials) parentReplaced(id credentialhost.CredentialID) {
	s.cache.InputReplaced(id)
	// A revocation that waits for a person to sign in again can be asked now.
	s.revoker.wakeLogin(id)
}

// forgetPlugin makes the cache forget what the plugin held, and what its issuers made for any plugin: the entries that it had as a consumer
// of a recipe, whose grants were erased with it, and the recipes that name it as their issuer, which were erased. A lease of a recipe that
// the plugin issued is retired for the removal of the issuer, which no one is left to revoke it for, and one that the plugin held as a
// consumer for the removal of the consumer. A lease of the plugin's issuers that a caller still holds a copy of, and whose retirement the
// removal waited for (drainIssuer) as long as it could bear, is given up here (Abandon): the copy, given back later, tells nobody. The
// fence of the removal is lifted: a plugin installed under the same ID is not held by it.
func (s *IssuedCredentials) forgetPlugin(pluginID string) {
	s.cache.Forget(func(plugin string, _ credentialhost.CredentialID, issuer credential.IssuerRef) (credentialhost.RetireCause, bool) {
		switch {
		case issuer.Plugin == pluginID:
			return credentialhost.CauseIssuerRemoved, true
		case plugin == pluginID:
			return credentialhost.CauseConsumerRemoved, true
		}
		return "", false
	})
	underWay := s.cache.Abandon(pluginID)
	// What the engine holds for the plugin's issuer is given up with it: a plugin installed under its ID later is never asked to revoke
	// what it made, and nothing that it gave is kept for it. A retirement that was under way is refused when it comes.
	s.revoker.forgetIssuer(pluginID, underWay)
	s.fencing.Lock()
	delete(s.fenced, pluginID)
	s.fencing.Unlock()
}

// retireIssuer makes the cache retire the leases that the plugin's issuers made, for the removal of the plugin that is about to be stopped:
// the engine asks each issuer to revoke them while its process still runs. What a recipe is left with is erased with the plugin's records.
func (s *IssuedCredentials) retireIssuer(pluginID string) {
	s.cache.Forget(func(_ string, _ credentialhost.CredentialID, issuer credential.IssuerRef) (credentialhost.RetireCause, bool) {
		return credentialhost.CauseIssuerRemoved, issuer.Plugin == pluginID
	})
}

// forgetAll makes the cache forget every recipe: the credential store was reset.
func (s *IssuedCredentials) forgetAll() {
	s.cache.Forget(func(string, credentialhost.CredentialID, credential.IssuerRef) (credentialhost.RetireCause, bool) {
		return credentialhost.CauseStoreReset, true
	})
}

// taken says whether the host's store has a record under the id.
func (s *IssuedCredentials) taken(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID) (bool, error) {
	record, err := view.Get(ctx, string(id))
	if errors.Is(err, credentialstore.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record.Wipe()
	return true, nil
}

// fetch reads the host's record of a recipe, which the caller wipes. A record that is not a recipe is credentialstore.ErrNotFound,
// as a record that is not there is, and the caller tells the error as its own vocabulary has it.
func (s *IssuedCredentials) fetch(
	ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID,
) (credentialstore.Record, issuedMeta, error) {
	record, err := view.Get(ctx, string(id))
	if err != nil {
		return credentialstore.Record{}, issuedMeta{}, err
	}
	meta, ok := decodeIssuedMeta(record.Kind, record.Meta)
	if ok {
		meta.parameters, meta.inputs, ok = decodeIssuedSecret(record.Secret(), meta.parameterCount, meta.inputCount)
	}
	if !ok {
		record.Wipe()
		return credentialstore.Record{}, issuedMeta{}, credentialstore.ErrNotFound
	}
	return record, meta, nil
}

// write puts the record of a recipe in the store, and returns nil only when the store has it and owes nothing.
func (s *IssuedCredentials) write(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID, meta issuedMeta) error {
	record := credentialstore.Record{
		ID: string(id), Owner: "", Kind: credentialstore.KindCredential, Meta: encodeIssuedMeta(meta), Updated: time.Time{},
	}.WithSecret(encodeIssuedSecret(meta.parameters, meta.inputs))
	defer record.Wipe()
	return owesSteps(view.Put(ctx, record))
}

// encodeIssuedMeta is the meta of the record of a recipe: format "2", byte for byte as it was before parameters, for a recipe that has
// none, and format "3", byte for byte as it was before inputs, for one that has parameters and no input.
func encodeIssuedMeta(meta issuedMeta) map[string]string {
	encoded := map[string]string{
		storedMetaFormat:       issuedFormat,
		issuedMetaSource:       issuedSource,
		storedMetaType:         meta.typeID,
		storedMetaLabel:        meta.label,
		storedMetaCreated:      meta.created.UTC().Format(time.RFC3339Nano),
		issuedMetaIssuerPlugin: meta.issuerPlugin,
		issuedMetaIssuer:       meta.issuer,
		issuedMetaKey:          meta.key,
		issuedMetaMaxTTL:       strconv.FormatInt(int64(meta.maxTTL), 10),
	}
	switch {
	case len(meta.inputs) != 0:
		encoded[storedMetaFormat] = issuedFormatInputs
		encoded[issuedMetaParameters], encoded[issuedMetaInputs] = strconv.Itoa(len(meta.parameters)), strconv.Itoa(len(meta.inputs))
	case len(meta.parameters) != 0:
		encoded[storedMetaFormat], encoded[issuedMetaParameters] = issuedFormatParameters, strconv.Itoa(len(meta.parameters))
	}
	return encoded
}

// issuedCounts is how many typed parameters and how many input credentials the meta of a record says that the recipe has, and whether it
// is a meta that encodeIssuedMeta makes: none of either for the meta of format "2"; for that of format "3" the number of parameters in it,
// from 1 to maxIssuerParameters, and no input; for that of format "4" the number of both, from 0 to maxIssuerParameters and from 1 to
// maxIssuerInputs, as encodeIssuedMeta writes them, with no leading zero. A meta of another layout, or of another count of entries, is
// not known.
func issuedCounts(meta map[string]string) (int, int, bool) {
	switch {
	case meta[storedMetaFormat] == issuedFormat && len(meta) == issuedMetaEntries:
		return 0, 0, true
	case meta[storedMetaFormat] == issuedFormatParameters && len(meta) == issuedMetaEntriesParameters:
		parameters, ok := issuedCount(meta[issuedMetaParameters], 1, maxIssuerParameters)
		return parameters, 0, ok
	case meta[storedMetaFormat] == issuedFormatInputs && len(meta) == issuedMetaEntriesInputs:
		parameters, parametersOK := issuedCount(meta[issuedMetaParameters], 0, maxIssuerParameters)
		inputs, inputsOK := issuedCount(meta[issuedMetaInputs], 1, maxIssuerInputs)
		return parameters, inputs, parametersOK && inputsOK
	}
	return 0, 0, false
}

// issuedCount reads a count of a meta: a number from least to most, written as encodeIssuedMeta writes it.
func issuedCount(text string, least, most int) (int, bool) {
	count, err := strconv.Atoi(text)
	return count, err == nil && count >= least && count <= most && strconv.Itoa(count) == text
}

// decodeIssuedMeta reads the meta of a record, and is strict: it is the meta that encodeIssuedMeta makes, and nothing else is.
func decodeIssuedMeta(kind credentialstore.Kind, meta map[string]string) (issuedMeta, bool) {
	var none issuedMeta
	parameterCount, inputCount, known := issuedCounts(meta)
	if kind != credentialstore.KindCredential || !known || meta[issuedMetaSource] != issuedSource {
		return none, false
	}
	created, err := time.Parse(time.RFC3339Nano, meta[storedMetaCreated])
	if err != nil || created.UTC().Format(time.RFC3339Nano) != meta[storedMetaCreated] {
		return none, false
	}
	nanos, err := strconv.ParseInt(meta[issuedMetaMaxTTL], 10, 64)
	if err != nil || strconv.FormatInt(nanos, 10) != meta[issuedMetaMaxTTL] {
		return none, false
	}
	decoded := issuedMeta{
		typeID: meta[storedMetaType], label: meta[storedMetaLabel], created: created.UTC(), issuerPlugin: meta[issuedMetaIssuerPlugin],
		issuer: meta[issuedMetaIssuer], key: meta[issuedMetaKey], maxTTL: time.Duration(nanos), parameterCount: parameterCount,
		parameters: nil, inputCount: inputCount, inputs: nil,
	}
	if decoded.typeID == "" || len(decoded.typeID) > maxStoredTypeBytes || !validCredentialLabel(decoded.label) ||
		!indexOwnerValid(decoded.issuerPlugin) || !validIssuedText(decoded.issuer) ||
		!validIssuedText(decoded.key) || !validIssuedCap(decoded.maxTTL) {
		return none, false
	}
	return decoded, true
}

// validInputID says whether the text is the ID of a record of the store: 1 to credentialstore.MaxIDBytes of the characters that the store
// allows an ID and an owner (indexOwnerValid).
func validInputID(id string) bool {
	return len(id) <= credentialstore.MaxIDBytes && indexOwnerValid(id)
}

// encodeIssuedSecret is the secret of a recipe that has these typed parameters and input credentials, which decodeIssuedSecret reads: the
// one byte of format "2" for none of either.
func encodeIssuedSecret(parameters map[string]string, inputs map[string]credentialhost.CredentialID) []byte {
	if len(parameters) == 0 && len(inputs) == 0 {
		return []byte{issuedSecretLayout}
	}
	out := []byte{issuedSecretParameters, byte(len(parameters))} //nolint:gosec // G115: a recipe has at most maxIssuerParameters.
	for _, name := range slices.Sorted(maps.Keys(parameters)) {
		value := parameters[name]
		out = append(out, byte(len(name))) //nolint:gosec // G115: a name has at most maxIssuedTextBytes bytes.
		out = append(out, name...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(value))) //nolint:gosec // G115: a value has at most maxIssuerParameterBytes.
		out = append(out, value...)
	}
	out = append(out, byte(len(inputs))) //nolint:gosec // G115: a recipe has at most maxIssuerInputs.
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		id := inputs[name]
		out = append(out, byte(len(name))) //nolint:gosec // G115: a name has at most maxIssuedTextBytes bytes.
		out = append(out, name...)
		out = append(out, byte(len(id))) //nolint:gosec // G115: an ID has at most credentialstore.MaxIDBytes bytes.
		out = append(out, id...)
	}
	return out
}

// decodeIssuedSecret reads the secret of a recipe whose meta says that it has these numbers of typed parameters and input credentials (none
// of either for format "2"), and is strict: it is a secret that encodeIssuedSecret could have made, and nothing else is. What it returns
// is copies, and nil for what the recipe has none of.
func decodeIssuedSecret(
	secret []byte, parameterCount, inputCount int,
) (map[string]string, map[string]credentialhost.CredentialID, bool) {
	if parameterCount == 0 && inputCount == 0 {
		return nil, nil, bytes.Equal(secret, []byte{issuedSecretLayout})
	}
	cur := storedCursor{b: secret, bad: false}
	if cur.u8() != int(issuedSecretParameters) || cur.u8() != parameterCount {
		return nil, nil, false
	}
	parameters, ok := decodeIssuedParameters(&cur, parameterCount)
	if !ok || cur.u8() != inputCount {
		return nil, nil, false
	}
	inputs, ok := decodeIssuedInputs(&cur, inputCount)
	if !ok || cur.bad || len(cur.b) != 0 {
		return nil, nil, false
	}
	return parameters, inputs, true
}

// decodeIssuedParameters reads the typed parameters of a secret: names in byte order, each valid, with a valid value.
func decodeIssuedParameters(cur *storedCursor, count int) (map[string]string, bool) {
	if count == 0 {
		return nil, true
	}
	parameters := make(map[string]string, count)
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		value := string(cur.take(bindingU16(cur)))
		if cur.bad || !validIssuedText(name) || (len(parameters) > 0 && name <= previous) || !validIssuerParameter(value) {
			return nil, false
		}
		previous = name
		parameters[name] = value
	}
	return parameters, true
}

// decodeIssuedInputs reads the input credentials of a secret: names in byte order, each valid, with the ID of a record.
func decodeIssuedInputs(cur *storedCursor, count int) (map[string]credentialhost.CredentialID, bool) {
	if count == 0 {
		return nil, true
	}
	inputs := make(map[string]credentialhost.CredentialID, count)
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		id := string(cur.take(cur.u8()))
		if cur.bad || !validIssuedText(name) || (len(inputs) > 0 && name <= previous) || !validInputID(id) {
			return nil, false
		}
		previous = name
		inputs[name] = credentialhost.CredentialID(id)
	}
	return inputs, true
}

// isIssuedSummary says whether the listed record is a recipe of a credential that a plugin issues.
func isIssuedSummary(summary credentialstore.Summary) bool {
	if summary.Damaged {
		return false
	}
	_, issued := decodeIssuedMeta(summary.Kind, summary.Meta)
	return issued
}

// eraseIssuedBy removes the recipes of every plugin that name the plugin as their issuer, once the plugin's own records are erased, and
// settles the leases of the lease journal that the plugin's issuers made, so that none of what they gave is left for a plugin that is
// installed under the ID later (settleJournalIn). It reads and removes only what a record that this host reads says: a record that
// fails authentication or is in a layout that it does not read is not known to name anybody, and is nothing that could be served. It
// answers the first failure of the store, which the caller treats as it does one of the erase of the owner's records.
func eraseIssuedBy(ctx context.Context, store recordStore, issuer string) error {
	summaries, err := store.ListWithDamaged(ctx, "", credentialstore.KindCredential)
	if err != nil {
		return err
	}
	for _, summary := range summaries {
		if summary.Damaged {
			continue
		}
		if meta, ok := decodeIssuedMeta(summary.Kind, summary.Meta); !ok || meta.issuerPlugin != issuer {
			continue
		}
		if err = store.Delete(ctx, summary.ID); err != nil && !errors.Is(err, credentialstore.ErrNotFound) {
			return err
		}
	}
	return settleJournalIn(ctx, store, summaries, issuer, time.Now())
}

// issuedBook is the recipe book of the lease cache: what a credential ID is a recipe of, read from the host's records, with the plugin that
// issues it checked as the start of a connection checks it. Whether the plugin that asks may read the recipe is not asked of the book: it
// asks for a recipe through a reference that the host minted for a binding that a person made, which is the grant, and the registry
// serves nothing else.
type issuedBook struct{ issued *IssuedCredentials }

// Recipe returns the recipe that the ID names. An ID that is not a recipe is credentialhost.ErrNotConfigured, and so is a recipe whose
// issuer no longer declares what it was made for, the inputs that it names included; an issuer that is not running is
// credentialhost.ErrUnavailable; and what the store says is told as the stored source tells it (leaseFailure).
func (b issuedBook) Recipe(
	ctx context.Context, _ credentialhost.Requester, id credentialhost.CredentialID,
) (credentialhost.Recipe, error) {
	// A plugin's call is not a person's request: it never prompts, and a keychain that would have is a custody that is locked.
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := b.issued.records.HostView(ctx)
	if err != nil {
		return credentialhost.Recipe{}, leaseFailure(err)
	}
	record, meta, err := b.issued.fetch(ctx, view, id)
	if err != nil {
		return credentialhost.Recipe{}, leaseFailure(err)
	}
	record.Wipe()
	process, bound := b.issued.issuing(meta.issuerPlugin)
	if !bound {
		return credentialhost.Recipe{}, credentialhost.ErrUnavailable
	}
	declared, ok := issuerDeclared(process.declarations, meta.issuer)
	if !ok || !recipeServed(process, declared, meta) {
		return credentialhost.Recipe{}, credentialhost.ErrNotConfigured
	}
	recipe := meta.recipe()
	if b.issued.closed(recipe) {
		return credentialhost.Recipe{}, credentialhost.ErrUnavailable
	}
	recipe.Revocation = declared.Revocation
	return recipe, nil
}

// issuerPanicked is the log line of a call to an issuer plugin that panicked, which the host recovered and told the cache as a failure
// that may end: its fields are the call, the issuer plugin and a fixed reason, never what was raised, which may hold what the issuer
// made.
const issuerPanicked = "a call to an issuer plugin panicked, and is told as a failure that may end"

// issuedBackend is the backend of the lease cache: the host's side of the issuer plugins, which it reaches through the client that
// the plugin's bind holds, so that a plugin that was reloaded is the one that is asked. It never prompts, and every call is silent. The
// inputs of a recipe are read from source, which is the lease source of every bind, once for the call and as the issuer is served them
// (credential_issued_inputs.go).
type issuedBackend struct {
	processOf func(pluginID string) (credentialProcess, bool)
	// closed says that a recipe is not issued now (IssuedCredentials.closed), and is nil for a backend that has no recipe closed.
	closed func(credentialhost.Recipe) bool
	source func() credentialhost.LeaseSource
	// logger is told of a call that panicked (guarded).
	logger logging.Logger
	// journal and revoker are where the leases of the issuers that revoke are written down and revoked from (credential_revoke.go).
	journal *leaseJournal
	revoker *revoker
}

// issuer is the bind and the declaration of the issuer that a recipe names, as the issuer's current bind has them.
func (b issuedBackend) issuer(recipe credentialhost.Recipe) (credentialProcess, credential.IssuerDeclaration, error) {
	process, bound := b.processOf(recipe.Issuer.Plugin)
	if !bound || process.issuer == nil || (b.closed != nil && b.closed(recipe)) {
		return credentialProcess{}, credential.IssuerDeclaration{}, credentialhost.ErrUnavailable
	}
	declared, ok := issuerDeclared(process.declarations, recipe.Issuer.Issuer)
	if !ok || !issuerServes(process, declared, recipe.Type) || !declaresInputs(declared, recipe.Inputs) {
		return credentialProcess{}, credential.IssuerDeclaration{}, credentialhost.ErrNotConfigured
	}
	return process, declared, nil
}

// Issue asks the issuer for a lease. The lease of an issuer that revokes is written down before the cache is given it (noted), and an
// attempt that ended in a way that may have made a lease that the host never learned of is recorded as such (mayHaveMade).
func (b issuedBackend) Issue(ctx context.Context, call credentialhost.IssueCall) (credentialhost.Issued, error) {
	return b.guarded(ctx, "issue", call.Recipe, func() (credentialhost.Issued, error) {
		process, declared, err := b.issuer(call.Recipe)
		if err != nil {
			return credentialhost.Issued{}, err
		}
		if declared.Revocation == credential.Explicit && !b.revoker.hasRoom() {
			// The engine holds as many leases as it can: a lease that is made now could not be revoked if it could not be written down.
			return credentialhost.Issued{}, credentialhost.ErrUnavailable
		}
		inputs, err := b.begin(ctx, process, declared, call.Recipe, call.MaxTTL)
		if err != nil {
			return credentialhost.Issued{}, err
		}
		defer inputs.end()
		result, err := process.issuer.Issue(ctx, credential.IssueRequest{
			IssuerID: declared.ID, CandidateKey: call.Recipe.Candidate, OperationID: call.Operation, Silent: true, PendingHandle: nil,
			Target: nil, Parameters: call.Recipe.Parameters, MaxTTL: inputs.maxTTL, Inputs: inputs.sources(), ProtectedPromptAnswer: nil,
		})
		issued, err := inputs.answered(ctx, declared, result, err)
		switch {
		case declared.Revocation != credential.Explicit:
			return issued, err
		case err != nil:
			b.mayHaveMade(call, err)
			return issued, err
		}
		return b.noted(ctx, call, issued)
	})
}

// Renew asks the issuer to renew a lease. For an issuer that revokes, the journal's last instant for the lease grows first, so that no
// attempt to revoke gives up on a lease that the renewal made live longer, and the revocation handle that the renewal came back with is
// written down after. The renewal is given the private state of the lease, which is in memory only, and never a revocation handle.
func (b issuedBackend) Renew(ctx context.Context, call credentialhost.RenewCall) (credentialhost.Issued, error) {
	return b.guarded(ctx, "renew", call.Recipe, func() (credentialhost.Issued, error) {
		process, declared, err := b.issuer(call.Recipe)
		if err != nil {
			return credentialhost.Issued{}, err
		}
		explicit := declared.Revocation == credential.Explicit
		if explicit && b.raise(ctx, call) != nil {
			return credentialhost.Issued{}, credentialhost.ErrUnavailable
		}
		inputs, err := b.begin(ctx, process, declared, call.Recipe, call.MaxTTL)
		if err != nil {
			return credentialhost.Issued{}, err
		}
		defer inputs.end()
		result, err := process.issuer.Renew(ctx, credential.LeaseOperation{
			IssuerID: declared.ID, OperationID: call.Operation, LeaseHandle: call.Handle, IssuerPrivateState: call.State, RevocationHandle: nil,
			PendingHandle: nil, Revision: call.Revision, Silent: true, MaxTTL: inputs.maxTTL, Inputs: inputs.sources(), ProtectedPromptAnswer: nil,
		})
		issued, err := inputs.answered(ctx, declared, result, err)
		if explicit && err == nil {
			b.renewed(ctx, call, issued)
		}
		return issued, err
	})
}

// guarded runs a call to an issuer plugin and returns what it returns. A call that panics is the failure that the cache tells for a call
// that did not finish (credentialhost.ErrUnavailable), and the host says so in its log, with the call, the issuer plugin and a fixed
// reason and nothing of what was raised: a panic is a defect of the host or of the SDK that nobody would otherwise see. The cache
// recovers a backend that panics as well, and says nothing of it.
func (b issuedBackend) guarded(
	ctx context.Context, call string, recipe credentialhost.Recipe, run func() (credentialhost.Issued, error),
) (credentialhost.Issued, error) {
	var issued credentialhost.Issued
	err := credentialhost.ErrUnavailable // what is left of a call that panicked
	func() {
		defer func() {
			if recover() != nil {
				b.logger.Warnw(ctx, issuerPanicked, "call", call, "pluginID", recipe.Issuer.Plugin, "reason", "panic")
			}
		}()
		issued, err = run()
	}()
	return issued, err
}

// Retire hands a lease of an issuer that revokes to the engine, which owes the issuer a revocation of it. A lease that ends of itself
// (ttl-bound) leaves nothing to revoke upstream.
func (b issuedBackend) Retire(call credentialhost.RetireCall) {
	// A lease that was written down as served is the engine's whatever class the entry of the cache pinned: an issuer that was bound again
	// with another declaration made it after the entry was made.
	if call.Recipe.Revocation == credential.Explicit || b.revoker.isServing(call.Operation) {
		b.revoker.retired(call)
	}
}

var _ credentialhost.IssuerBackend = issuedBackend{processOf: nil, closed: nil, source: nil, logger: nil, journal: nil, revoker: nil}

// errIssuedPending is the failure of an attempt that the issuer answered with a continuation: this host serves issuers that do
// not ask a person, and a silent attempt that is not finished is not one that it can wait for.
var errIssuedPending = errors.New("plugin: the issuer did not finish")

// issuedOf is what the cache is told of the answer of an issuer: the lease, with the audience that the issuer attested for it, as the
// issuer's declaration says what it is of, or the failure as one of the answers that the cache knows (credentialhost.ErrSignInRequired,
// ErrAccessRequired, ErrNotConfigured), and credentialhost.ErrUnavailable for any other, so that no text of the issuer's goes any further.
func issuedOf(declared credential.IssuerDeclaration, result credential.IssueResult, err error) (credentialhost.Issued, error) {
	switch {
	case err != nil:
		return credentialhost.Issued{}, issuerFailure(err)
	case result == nil:
		return credentialhost.Issued{}, credentialhost.ErrUnavailable
	}
	switch lease := result.(type) {
	case credential.IssuedLease:
		return credentialhost.Issued{
			Type: declared.Produces, Material: lease.Material, Expiry: lease.Expiry, RenewAfter: lease.RenewAfter,
			Renewable: lease.Renewable, State: lease.IssuerPrivateState, RevocationHandle: lease.RevocationHandle, Unrevocable: lease.Unrevocable,
			Audience: slices.Clone(lease.Target),
		}, nil
	case credential.Pending:
		clear(lease.Handle)
	case *credential.Pending:
		clear(lease.Handle)
	}
	return credentialhost.Issued{}, errIssuedPending
}

// issuerFailure is the answer of the cache's vocabulary that stands for the failure of an issuer, read from the reason or the class
// that the SDK's client reduced it to, and never from any text:
//
//	a person is needed, access is to be granted, or a credential is required   the answers of the cache that say so
//	data loss, invalid argument                what the issuer made, or what it was asked, is refused for good (ErrPermanent): the
//	                                           SDK refuses a result that does not conform to what the issuer declared, that has no
//	                                           expiry, or whose life is not within the bound that was asked for, and every attempt
//	                                           that the issuer carries out before that makes a lease upstream that nothing serves,
//	                                           so that attempting again is no help and the recipe is parked at the first
//	not found, unimplemented                   the issuer does not declare what it was asked (credentialhost.ErrNotConfigured)
//	any other class                            a failure that may end: unavailable, a bind that is lost or not yet made, a deadline
//	                                           (credentialhost.ErrUnavailable, which the cache attempts again after a backoff)
func issuerFailure(err error) error {
	switch {
	case errors.Is(err, credential.ErrInteractionRequired):
		return credentialhost.ErrSignInRequired
	case errors.Is(err, credential.ErrAccessRequired):
		return credentialhost.ErrAccessRequired
	case errors.Is(err, credential.ErrCredentialRequired):
		return credentialhost.ErrNotConfigured
	}
	code := status.Code(err)
	if code == codes.DataLoss || code == codes.InvalidArgument {
		return credentialhost.ErrPermanent
	}
	if code == codes.NotFound || code == codes.Unimplemented {
		return credentialhost.ErrNotConfigured
	}
	return credentialhost.ErrUnavailable
}

// credentialRouter is the lease source of every registry of a bind: the credentials that a user entered are the stored
// source's, and the recipes are the one lease cache's. It tells them apart by the ID alone, so that there is no read of the store on
// the way to a lease, and it gives a lease back to the source that made it, which it tells by the issuer that the lease names: the
// reserved name (storedLeaseIssuer) is the stored source's, and no plugin can declare it (declaresReservedIssuer). It is also where a
// use of a binding is held to the target that the binding was approved for, whichever source the credential comes from (credential_pin.go),
// and to the type that its slot takes: a credential is the host's and any plugin's slot may be bound to it, so what keeps a plugin from a
// credential of a type that its slot does not take, besides the binding that is refused for it and the start that is refused for it, is that
// no lease of another type leaves here (slotTakes), whatever the source made. An issuer plugin's read of an input of its operation
// (Requester.Input) is no use of a binding, and is held to none of that: it has no connection, no slot of one and no target to hold, and
// what is served is the credential that a person picked for the input, whose type the recipe was made with and the host checked again before
// the issuer was asked (credential_issued_inputs.go).
type credentialRouter struct {
	stored *StoredCredentials
	issued *credentialhost.LeaseCache
	// pins decides what a Get or a Watch that reports a target comes to. It is nil for a router that a test makes of two sources, which
	// serves as it always did.
	pins *credentialBinds
}

var _ credentialhost.LeaseSource = (*credentialRouter)(nil)

// isIssuedID says whether the credential ID is a recipe's.
func isIssuedID(id credentialhost.CredentialID) bool {
	return strings.HasPrefix(string(id), issuedIDPrefix)
}

// sourceOf is the lease source of the credential.
func (r *credentialRouter) sourceOf(id credentialhost.CredentialID) credentialhost.LeaseSource {
	if isIssuedID(id) {
		return r.issued
	}
	return r.stored
}

// audienceOf is the audience that the issuer attested for the lease of the credential and whether anything is known of it: a credential
// that a user entered has no issuer to attest one, which is known to be none, and one that a plugin issues has an audience once a lease of
// it is served. A revision other than zero names the lease that was handed out, which the audience is known for only while it is the one
// that is served (credentialhost.LeaseCache.AudienceOf).
func (r *credentialRouter) audienceOf(who credentialhost.Requester, id credentialhost.CredentialID, revision uint64) ([]credential.Claim, bool) {
	if !isIssuedID(id) {
		return nil, true
	}
	return r.issued.AudienceOf(who.Plugin, id, revision)
}

// Lease returns the credential's lease if the use is approved for the target that it reported, which is decided once the source has
// answered, because the audience that the issuer attests is the lease's: a lease that the use is not approved for is given back, and
// nothing of it is served. A lease that is no longer the one that is served when the audience is read (it was replaced or rejected while
// the call finished) has no audience that can be told, and is given back as well: the plugin's next call finds the lease that is served.
func (r *credentialRouter) Lease(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	lease, err := r.sourceOf(id).Lease(ctx, who, id)
	if err != nil {
		r.noteUnusable(who, err)
		return lease, err
	}
	if r.pins == nil || who.Input {
		return lease, err
	}
	if !r.pins.slotTakes(who, lease.Type) {
		// Indistinguishable from a credential that is not configured, as a credential that is not the plugin's is: nothing says that another
		// type exists.
		r.Release(lease)
		r.noteUnusable(who, credentialhost.ErrNotConfigured)
		return credential.Lease{}, credentialhost.ErrNotConfigured
	}
	audience, known := r.audienceOf(who, id, lease.Revision)
	if !known && isIssuedID(id) {
		r.Release(lease)
		return credential.Lease{}, credentialhost.ErrUnavailable
	}
	if err = r.pins.admitTarget(ctx, who, id, audience, known); err != nil {
		r.Release(lease)
		return credential.Lease{}, err
	}
	return lease, nil
}

// Release gives the lease back to the source that made it. A lease that names no issuer, which a call that failed returns, has no
// bytes of the cache's and is the stored source's to wipe, as it was.
func (r *credentialRouter) Release(lease credential.Lease) {
	if lease.Issuer.Issuer != "" && lease.Issuer.Issuer != storedLeaseIssuer {
		r.issued.Release(lease)
		return
	}
	r.stored.Release(lease)
}

func (r *credentialRouter) Current(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credentialhost.LeaseIdentity, bool) {
	return r.sourceOf(id).Current(ctx, who, id)
}

func (r *credentialRouter) Reject(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, handle []byte, revision uint64,
) error {
	return r.sourceOf(id).Reject(ctx, who, id, handle, revision)
}

// Subscribe registers the watch if the use is approved for the target that it reported, which is decided before the source is asked, so
// that a watch that is refused is never registered.
func (r *credentialRouter) Subscribe(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	if r.pins != nil {
		audience, known := r.audienceOf(who, id, 0)
		if err := r.pins.admitTarget(ctx, who, id, audience, known); err != nil {
			return credential.Replacement{}, nil, err
		}
	}
	replacement, stop, err := r.sourceOf(id).Subscribe(ctx, who, id, notify)
	if err != nil {
		r.noteUnusable(who, err)
	}
	return replacement, stop, err
}

// noteUnusable notes, for the start that the use fails, that the credential could not be served for a reason that no start of the plugin
// ends (credential_unusable.go). An input's read is no use of a binding, and a router with no table has none to note it in.
func (r *credentialRouter) noteUnusable(who credentialhost.Requester, err error) {
	if r.pins != nil && !who.Input && unusableLeaseFailure(err) {
		r.pins.noteUnusable(who)
	}
}
