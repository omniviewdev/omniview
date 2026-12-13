package plugin

import (
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credentials that plugins issue, as the frontend reaches them through the credential service (credential_service.go). A user does not
// enter such a credential: the host keeps a recipe of it (credential_issued.go), which says which issuer of which plugin makes it and what
// the issuer is asked for, and asks the issuer for a short-lived lease when a connection that is bound to it starts. The recipe is the
// credential: it is listed beside the credentials that were entered, is bound to a slot as one is, and is deleted as one is. The host
// keeps no material of it, and the service answers metadata only, as it does for any credential.
//
//  1. ListCredentialIssuers says which issuers the plugins that run declare, and whether the host serves them.
//  2. ListCredentialCandidates says what an issuer offers: the candidates that a recipe is made of.
//  3. CreateIssuedCredential makes a recipe of one of them, for a plugin whose connections use the credential, with the credentials that
//     the issuer reads when it declares inputs.
//  4. ListCredentials says where the lease of each recipe stands (CredentialInfo.Issued). EventCredentialLeaseChanged says when to read
//     that again.
//  5. ResetIssuedCredential makes the host ask the issuer again for a recipe that it stopped asking for.

// CredentialKind says how a credential comes to be.
type CredentialKind string

const (
	// CredentialKindStored: a user entered the credential, and the host keeps its material, encrypted.
	CredentialKindStored CredentialKind = "stored"
	// CredentialKindIssued: a plugin issues the credential. The host keeps a recipe, with no material, and asks the issuer for a lease
	// of it when a connection needs one.
	CredentialKindIssued CredentialKind = "issued"
)

// IssuedParameters are what the issuer is asked for each time that it makes a lease of an issued credential: the same until the
// credential is deleted.
type IssuedParameters struct {
	// Candidate is the key of one of the candidates that the issuer offers (ListCredentialCandidates).
	Candidate string `json:"candidate"`
	// MaxLeaseSeconds is the longest that a lease may live, from 2 to 86400 seconds, or 0 for the host's default of an hour. The issuer
	// is asked to make no lease that lives longer, and a lease that does is refused.
	MaxLeaseSeconds int64 `json:"maxLeaseSeconds"`
}

// CredentialIssuance is what is known of an issued credential beyond what every credential has: where it comes from, what the issuer is
// asked for, and where its lease stands.
type CredentialIssuance struct {
	// IssuerPlugin is the plugin whose issuer makes the credential, and Issuer the issuer within it.
	IssuerPlugin string           `json:"issuerPlugin"`
	Issuer       string           `json:"issuer"`
	Parameters   IssuedParameters `json:"parameters"`
	// IssuerParameters are the values of the typed parameters that the issuer declares (CredentialIssuer.Parameters), by name, as the
	// credential was made with them: the same until the credential is deleted, and none, never nil, for an issuer that declares none. They
	// are settings, which the SDK holds to printable text and never makes secret, so they are shown as the candidate is.
	IssuerParameters map[string]string `json:"issuerParameters"`
	// Inputs are the credentials that the issuer reads, by the name of the input that each fills, as the credential was made with them: the
	// same until the credential is deleted, and none, never nil, for an issuer that declares none. They are IDs of credentials that
	// ListCredentials lists for the issuer's plugin, and no material.
	Inputs map[string]string `json:"inputs"`
	// Lease is where the lease of the recipe stands as a whole: the one of the plugins that read it that needs a person most.
	Lease IssuedLease `json:"lease"`
	// Leases is where the lease stands for each plugin that reads the recipe, one each, and none while nothing has asked for one: the issuer
	// makes each without being told whose it is.
	Leases []IssuedConsumerLease `json:"leases"`
}

// IssuerReason says why the host does not serve an issuer that a plugin declares.
type IssuerReason string

const (
	// IssuerReasonNone: the host serves the issuer. The reason is empty.
	IssuerReasonNone IssuerReason = ""
	// IssuerReasonAsksAPerson: the issuer may ask the user to sign in or to answer, which this host has no surface for.
	IssuerReasonAsksAPerson IssuerReason = "asks-a-person"
	// IssuerReasonRevokes: the issuer makes leases that are revoked upstream rather than left to end, which this host does not do.
	IssuerReasonRevokes IssuerReason = "revokes"
)

// CredentialIssuerParameter is a typed parameter that an issuer declares: a value that the user gives when a credential is made of the
// issuer, which the host passes to the issuer with every lease that it asks for. It is the issuer's own text. Label, Help, Placeholder,
// Default, Order and Choices are its presentation, as a field of a type has it (CredentialFieldDeclaration), and are empty when the issuer
// states none; a parameter is never secret or multiline and has no group, so a form may start it from its Default and offer its Choices.
type CredentialIssuerParameter struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	// Format is the issuer's hint of what the value is like, such as a duration. It is not checked, and may be empty.
	Format string `json:"format"`
	// Label is what a form calls the parameter, of at most 64 bytes.
	Label string `json:"label"`
	// Help is one line that says what to enter, of at most 256 bytes.
	Help string `json:"help"`
	// Placeholder is an example of a value, of at most 128 bytes: never a value that a form submits.
	Placeholder string `json:"placeholder"`
	// Default is the value that a form starts the parameter with, of at most 256 bytes. The host does not supply it for a person who leaves
	// the parameter out.
	Default string `json:"default"`
	// Order, from 1 to 1000, puts the parameter before those that have none, lowest first; the others follow in the order in which they
	// are listed. Zero is none.
	Order uint32 `json:"order"`
	// Choices are the values that a form lets a person pick from, at most 32, or none. The list is never nil.
	Choices []CredentialChoice `json:"choices"`
}

// CredentialIssuerInput is an input that an issuer declares: a credential of the issuer's plugin that the host reads for the issuer when it
// asks it for a lease, and that a credential of the issuer is made with one of for each input. Accepts are the types that the input takes,
// as the issuer declares them. Title and Description, when the issuer states them, say in its words what the input is for.
type CredentialIssuerInput struct {
	Name    string   `json:"name"`
	Accepts []string `json:"accepts"`
	// Title is what a person calls the input, of at most 64 bytes.
	Title string `json:"title"`
	// Description is one line that says what the input is for, of at most 256 bytes.
	Description string `json:"description"`
}

// CredentialIssuer is an issuer that a plugin that runs declares. Plugin is the plugin and Issuer the issuer within it, Produces the type
// of the credentials that it makes, and Serving says whether the host serves it, which is whether a credential can be made of it now: of an
// issuer that declares inputs, with a credential for each of them (Inputs, and CreateIssuedCredentialRequest.Inputs).
//
// Title, Description, Category and Icon are the issuer's presentation, in its plugin's words, as a type has it (CredentialTypeDeclaration),
// and are empty when the plugin states none.
type CredentialIssuer struct {
	Plugin   string `json:"plugin"`
	Issuer   string `json:"issuer"`
	Produces string `json:"produces"`
	Serving  bool   `json:"serving"`
	// Reason is why the host does not serve the issuer, and is empty when it does.
	Reason IssuerReason `json:"reason"`
	// Title is what a person calls the issuer, of at most 64 bytes.
	Title string `json:"title"`
	// Description is one line that says what the issuer does, of at most 256 bytes.
	Description string `json:"description"`
	// Category is one of the SDK's closed list, or empty (CredentialTypeDeclaration.Category).
	Category string `json:"category"`
	// Icon is the ID of a glyph, or empty (CredentialTypeDeclaration.Icon).
	Icon string `json:"icon"`
	// Parameters are the typed parameters that the issuer declares, in the order in which it declares them: a credential of the issuer is
	// made with a value for each that is required, and may be made with one for each of the others. The list is never nil.
	Parameters []CredentialIssuerParameter `json:"parameters"`
	// Inputs are the inputs that the issuer declares, in the order in which it declares them: a credential of the issuer is made with a
	// credential for each of them. The list is never nil.
	Inputs []CredentialIssuerInput `json:"inputs"`
}

// CredentialPrivilegeTier orders the candidates of one issuer, within the scale that the issuer names. It is for display and for order,
// and never a grant.
type CredentialPrivilegeTier struct {
	Scale   string `json:"scale"`
	Ordinal uint32 `json:"ordinal"`
}

// CredentialTargetClaim is a statement of the issuer about the target that a candidate is for, shown for review. It is not proof of
// anything.
type CredentialTargetClaim struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// CredentialCandidate is one thing that an issuer offers to make a credential of, as the issuer describes it: Key is what a recipe asks
// for, Type the type of the credential, and the rest says what it is. It is text of the plugin's, which the SDK has held to printable
// text of a bounded size, and it holds no material.
type CredentialCandidate struct {
	Key           string                   `json:"key"`
	Type          string                   `json:"type"`
	IdentityLabel string                   `json:"identityLabel"`
	Provenance    string                   `json:"provenance"`
	PrivilegeTier *CredentialPrivilegeTier `json:"privilegeTier,omitempty"`
	TargetClaims  []CredentialTargetClaim  `json:"targetClaims"`
}

// CreateIssuedCredentialRequest is what a user chooses to have a credential issued for a plugin's connections: the issuer, as
// ListCredentialIssuers lists it, what it is asked for, and the user's name for the credential.
type CreateIssuedCredentialRequest struct {
	IssuerPlugin string `json:"issuerPlugin"`
	Issuer       string `json:"issuer"`
	// Parameters are the static parameters of the issuer, as its discovery describes them: the candidate that ListCredentialCandidates
	// lists and the cap of the leases.
	Parameters IssuedParameters `json:"parameters"`
	// IssuerParameters are the values of the typed parameters that the issuer declares (CredentialIssuer.Parameters), by name: one for each
	// that is required, and for any of the others that the user chooses to give. A name that the issuer does not declare, a value that is
	// not one line of 1 to 2048 bytes of printable text, and a required parameter that has none are refused.
	IssuerParameters map[string]string `json:"issuerParameters"`
	// Inputs are the credentials that fill the inputs that the issuer declares (CredentialIssuer.Inputs), by the name of the input: the
	// IDs of credentials that ListCredentials lists for the issuer's plugin, which a person entered. Each input needs one. A name that the
	// issuer does not declare, an input that has none, a credential that is not there or is not one that a person entered for the issuer's
	// plugin, one of a type that the input does not take, and a chain of credentials that is too long are refused, and the refusal names
	// the input. The host reads each when it asks the issuer for a lease, and gives the issuer a reference to it that works for that call
	// and no other: the issuer reads the material of the credential through it, which it has to do to sign in with it, and is never given
	// the ID of the credential, a handle that outlives the call, or a way to watch or invalidate it.
	Inputs map[string]string `json:"inputs"`
	// Label is the user's name for the credential: 1 to 256 bytes of printable text.
	Label string `json:"label"`
}

// IssuedCredentialReset says what ResetIssuedCredential did.
type IssuedCredentialReset struct {
	// Reset says that the host had stopped asking the issuer for the credential, and asks again now. It is false for a credential that
	// the host had not stopped asking for, which is left as it was.
	Reset bool `json:"reset"`
}

// ListCredentialIssuers lists the issuers that the plugins that run declare, by plugin and issuer: the type of credential that each
// makes, the typed parameters that it declares, and whether the host serves it (an issuer that asks a person or revokes what it made is
// declared and not served). A plugin that is not running has no declarations known, and none of its issuers is listed.
func (s *CredentialService) ListCredentialIssuers() []CredentialIssuer {
	return s.manager.CredentialIssuers()
}

// ListCredentialCandidates asks the plugin's issuer for the candidates that it offers, which a credential of it can be made of, and says
// what each one is as the issuer describes it. The plugin must be running and the issuer one that the host serves. Nothing is changed or
// issued by it. Callers that ask the same issuer at once share one ask, which has a deadline of ten seconds. A plugin that does not run
// is told as CREDENTIAL_ISSUER_NOT_RUNNING; one that runs and does not answer, or answers with an error, as CREDENTIAL_ISSUER_FAILED;
// one that needs access that the host cannot give, as CREDENTIAL_ISSUER_ACCESS_REQUIRED; and one whose answer the SDK's client
// refuses, as CREDENTIAL_ISSUER_ANSWER_INVALID: none of them says anything that the issuer said.
func (s *CredentialService) ListCredentialCandidates(ctx context.Context, issuerPlugin, issuer string) ([]CredentialCandidate, error) {
	issued, err := s.issued()
	if err != nil {
		return nil, err
	}
	candidates, err := issued.Candidates(ctx, issuerPlugin, issuer)
	if err != nil {
		return nil, s.failure(err)
	}
	listed := make([]CredentialCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		listed = append(listed, candidateOf(candidate))
	}
	return listed, nil
}

// CreateIssuedCredential keeps a recipe of a credential that the issuer makes, which is the host's and is made for no plugin, and answers
// what is known of it. The plugin whose page asks must be running with credential support (CREDENTIAL_PLUGIN_NOT_BOUND), and a slot of some
// running plugin must take the type that the issuer produces, so that the credential has somewhere to be bound; the issuer must be one that
// ListCredentialIssuers lists as serving, its plugin must be running, and it must offer the candidate (it is asked, as
// ListCredentialCandidates asks, and its failures are told as that does); the label is 1 to 256 bytes of printable text, the cap of the
// leases is 0 or from 2 to 86400 seconds, and the values of the typed parameters are those that the issuer declares: a refusal of one names
// the parameter when the issuer declares it, and never says a value that was given. The host keeps the values with the recipe and passes
// them to the issuer with every lease that it asks for, but not with a renewal, which the SDK gives no field for.
// Nothing is issued: the issuer is asked for a lease when a connection that is bound to the credential starts (SetCredentialBinding),
// and the host renews the lease before it ends. A store that cannot be used refuses it with the code of its reason, and nothing is
// written. A credential of the host that the request names for an input, of any type that the input takes, whichever plugin it was entered
// through, and that the issuer's plugin has no grant of yet is put to a person first, as SetCredentialBinding puts a bind, and nothing is
// written unless the person allows it (CREDENTIAL_GRANT_DENIED, CREDENTIAL_GRANT_NO_WINDOW, CREDENTIAL_GRANT_UNANSWERED,
// CREDENTIAL_GRANT_BUSY and CREDENTIAL_GRANT_REFUSED_RECENTLY refuse it). Nobody is asked for a recipe that the host would refuse, for an input
// that is not there or is of a type that its input does not take.
func (s *CredentialService) CreateIssuedCredential(
	ctx context.Context, pluginID string, request CreateIssuedCredentialRequest,
) (CredentialInfo, error) {
	issued, err := s.issued()
	if err != nil {
		return CredentialInfo{}, err
	}
	if s.manager.CredentialDeclarations(pluginID).Reason != DeclarationsKnown {
		return CredentialInfo{}, s.failure(ErrCredentialPluginNotBound)
	}
	maxTTL, valid := leaseCap(request.Parameters.MaxLeaseSeconds)
	if !valid {
		return CredentialInfo{}, s.failure(invalidIssued(IssuedReasonMaxTTL))
	}
	recipe := NewIssuedCredential{
		IssuerPlugin: request.IssuerPlugin, Issuer: request.Issuer, Candidate: request.Parameters.Candidate, Label: request.Label,
		Parameters: request.IssuerParameters, Inputs: inputCredentials(request.Inputs), MaxTTL: maxTTL,
	}
	if err = issued.Check(ctx, recipe); err != nil {
		return CredentialInfo{}, s.failure(err)
	}
	if err = s.grantedInputs(ctx, request.IssuerPlugin, request.Inputs); err != nil {
		return CredentialInfo{}, s.failure(err)
	}
	id, err := issued.Create(ctx, recipe)
	s.refreshStatus(ctx)
	if !made(err) {
		return CredentialInfo{}, s.failure(err)
	}
	s.credentialChanged(CredentialChangedPayload{PluginID: "", CredentialID: id, Change: CredentialChangeCreated})
	now := time.Now().UTC()
	known := IssuedCredentialInfo{
		ID: id, IssuerPlugin: request.IssuerPlugin, Issuer: request.Issuer, Candidate: request.Parameters.Candidate,
		Parameters: request.IssuerParameters, Inputs: inputCredentials(request.Inputs), Type: "", Label: request.Label, MaxTTL: maxTTL,
		Created: now, Updated: now,
	}
	if info, infoErr := issued.Info(ctx, id); infoErr == nil {
		known = info
	}
	return issuedInfo(issued, pluginID, known), nil
}

// ResetIssuedCredential makes the host ask the issuer again for a credential that it stopped asking for, which is one whose
// state says that it needs attention: the issuer needed a person or refused what it was asked, or the target rejected a lease and then
// its replacement. Whatever stopped it was dealt with elsewhere, by the user: this only tells the host to try again, for every plugin that
// reads it, and the credential is parked again if the same thing happens. A credential that the host had not stopped asking for is left as it
// is. The credential must be a recipe.
func (s *CredentialService) ResetIssuedCredential(ctx context.Context, pluginID, credentialID string) (IssuedCredentialReset, error) {
	issued, err := s.issued()
	if err != nil {
		return IssuedCredentialReset{Reset: false}, err
	}
	id := credentialhost.CredentialID(credentialID)
	if _, err = issued.Info(ctx, id); err != nil {
		return IssuedCredentialReset{Reset: false}, s.failure(err)
	}
	return IssuedCredentialReset{Reset: issued.ResetAll(id)}, nil
}

// issued is the manager's issued credentials, or the refusal of a host that has not wired its credential records, which no host the
// application starts is.
func (s *CredentialService) issued() (*IssuedCredentials, error) {
	if issued := s.manager.IssuedCredentials(); issued != nil {
		return issued, nil
	}
	return nil, frontendError(&CredentialsUnavailableError{Reason: StoredReasonUnavailable})
}

// leaseChanged tells the windows that the lease of an issued credential stands elsewhere than it did: ids only.
func (s *CredentialService) leaseChanged(pluginID string, id credentialhost.CredentialID) {
	s.emitter.Emit(EventCredentialLeaseChanged, CredentialLeaseChangedPayload{PluginID: pluginID, CredentialID: id})
}

// listed is the credentials that the plugin's forms are for, the ones that a person entered and the ones that plugins issue, oldest first:
// the host's credentials of the types that a slot of the plugin, or an input of one of its issuers, takes (credentialRegistry.takes), with the
// records that cannot be read, which have no type to place and which every plugin's list shows, so that they can be deleted.
func (s *CredentialService) listed(ctx context.Context, stored *StoredCredentials, pluginID string) ([]CredentialInfo, error) {
	infos, err := s.hostCredentials(ctx, stored, pluginID)
	if err != nil {
		return nil, err
	}
	registry := stored.types()
	return slices.DeleteFunc(infos, func(info CredentialInfo) bool { return info.Type != "" && !registry.shownTo(pluginID, info.Type) }), nil
}

// hostCredentials is every credential of the host, the ones that a person entered and the ones that plugins issue, oldest first, each
// told as the plugin's page shows it: a recipe says where its lease stands for the plugin.
func (s *CredentialService) hostCredentials(ctx context.Context, stored *StoredCredentials, pluginID string) ([]CredentialInfo, error) {
	infos, err := stored.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range infos {
		infos[i].Plugin = pluginID
		if infos[i].Status == CredentialReady && stored.Rejected(pluginID, infos[i].ID) {
			infos[i].Status = CredentialNeedsAttention
		}
	}
	issued := s.manager.IssuedCredentials()
	if issued == nil {
		return infos, nil
	}
	recipes, err := issued.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(recipes) == 0 {
		return infos, nil
	}
	for _, recipe := range recipes {
		infos = append(infos, issuedInfo(issued, pluginID, recipe))
	}
	slices.SortFunc(infos, compareInfos)
	return infos, nil
}

// issuedInfo is what is known of a recipe as a credential is listed for the plugin: where its lease stands for each plugin that reads it, and as
// a whole, which is the one that needs a person most. A credential that needs attention is not served, as one that was entered and was
// rejected is not, and is told as the same status.
func issuedInfo(issued *IssuedCredentials, pluginID string, info IssuedCredentialInfo) CredentialInfo {
	leases := issued.LeasesOf(info)
	lease := issued.Standing(info, leases)
	status := CredentialReady
	if lease.State == IssuedLeaseNeedsAttention {
		status = CredentialNeedsAttention
	}
	return CredentialInfo{
		ID: info.ID, Plugin: pluginID, Type: info.Type, Label: info.Label, Created: info.Created, Updated: info.Updated,
		Revision: 0, Status: status, Kind: CredentialKindIssued,
		Issued: &CredentialIssuance{
			IssuerPlugin: info.IssuerPlugin, Issuer: info.Issuer,
			Parameters:       IssuedParameters{Candidate: info.Candidate, MaxLeaseSeconds: int64(info.MaxTTL / time.Second)},
			IssuerParameters: issuerParameterValues(info.Parameters),
			Inputs:           issuerInputValues(info.Inputs),
			Lease:            lease,
			Leases:           leases,
		},
	}
}

// issuerParameterValues is the values of the typed parameters of a recipe as the frontend is given them: a map, which is empty when the
// recipe has none.
func issuerParameterValues(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	return values
}

// issuerInputValues is the credentials that a recipe reads as the frontend is given them: IDs, by the name of the input, in a map that is
// empty when the recipe has none.
func issuerInputValues(inputs map[string]credentialhost.CredentialID) map[string]string {
	values := make(map[string]string, len(inputs))
	for name, id := range inputs {
		values[name] = string(id)
	}
	return values
}

// inputCredentials is the credentials that a request names for the inputs of an issuer, as the recipe keeps them.
func inputCredentials(inputs map[string]string) map[string]credentialhost.CredentialID {
	if len(inputs) == 0 {
		return nil
	}
	credentials := make(map[string]credentialhost.CredentialID, len(inputs))
	for name, id := range inputs {
		credentials[name] = credentialhost.CredentialID(id)
	}
	return credentials
}

// leaseCap is the cap of the leases of a recipe that the seconds say, and whether they say one that can be: the bounds themselves are
// the recipe's (validIssuedCap), and this only keeps a count of seconds from overflowing the duration.
func leaseCap(seconds int64) (time.Duration, bool) {
	if seconds < 0 || seconds > int64(credentialhost.MaxLeaseTTL/time.Second) {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}

// candidateOf is a candidate as the frontend is given it.
func candidateOf(candidate credential.Candidate) CredentialCandidate {
	listed := CredentialCandidate{
		Key: candidate.Key, Type: candidate.Metadata.Type, IdentityLabel: candidate.Metadata.IdentityLabel,
		Provenance: candidate.Metadata.Provenance, PrivilegeTier: nil,
		TargetClaims: make([]CredentialTargetClaim, 0, len(candidate.Metadata.TargetClaims)),
	}
	if tier := candidate.Metadata.PrivilegeTier; tier != nil {
		listed.PrivilegeTier = &CredentialPrivilegeTier{Scale: tier.Scale, Ordinal: tier.Ordinal}
	}
	for _, claim := range candidate.Metadata.TargetClaims {
		listed.TargetClaims = append(listed.TargetClaims, CredentialTargetClaim{Kind: claim.Kind, Value: claim.Value})
	}
	return listed
}
