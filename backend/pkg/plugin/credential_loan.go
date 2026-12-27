package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The sign-ins of the datasources of a built-in that are not bound: a source that is tried before it is saved is lent one for a single test, and one
// whose set-up is not finished is given none.

// signInLoans is what a built-in's port answers beside the bindings.
type signInLoans struct {
	mu sync.Mutex
	// lent is the loan of each datasource that a test is running for. Its material is read and wiped under mu.
	lent map[loanedTo]*signInLoan
	// withheld says which datasources are given no lease, and is nil for none.
	withheld func(plugin, datasource string) bool
}

type loanedTo struct{ plugin, datasource string }

// signInLoan lends one datasource's slot a saved sign-in, by id, or a typed one, for requests to one origin.
type signInLoan struct {
	slot, origin string
	id           credentialhost.CredentialID
	typeID       string
	material     credential.Material
}

func (l *signInLoans) of(plugin, datasource string) *signInLoan {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lent[loanedTo{plugin, datasource}]
}

func (l *signInLoans) isWithheld(plugin, datasource string) bool {
	l.mu.Lock()
	withheld := l.withheld
	l.mu.Unlock()
	return withheld != nil && withheld(plugin, datasource)
}

// copyOf is the material of a typed loan, which the caller wipes.
func (l *signInLoans) copyOf(loan *signInLoan) credential.Material {
	l.mu.Lock()
	defer l.mu.Unlock()
	return clonedMaterial(loan.material)
}

func clonedMaterial(material credential.Material) credential.Material {
	out := make(credential.Material, len(material))
	for name, value := range material {
		out[name] = slices.Clone(value)
	}
	return out
}

// lentLease is the lease of a datasource that is lent a sign-in, for a request to the URL. The loan and the activation are looked at again once
// the sign-in is read, so that nothing is served past the end of the test.
func (p *builtinCredentialPort) lentLease(
	ctx context.Context, loan *signInLoan, datasource, slot string, to *url.URL,
) (credential.Lease, func(), error) {
	none := func(err error) (credential.Lease, func(), error) { return credential.Lease{}, nil, err }
	if loan.slot != slot {
		return none(credentialhost.ErrNotConfigured)
	}
	// The origin that the person was asked about is compared with where the request goes, when it goes.
	if to == nil {
		return none(credentialhost.ErrTargetMismatch)
	}
	if claim, err := credential.Origin(to.Scheme + "://" + to.Host); err != nil || claim.Value != loan.origin {
		return none(credentialhost.ErrTargetMismatch)
	}
	loans := &p.pm.credentialBinds.loans
	var lease credential.Lease
	release := func() { lease.Wipe() }
	if loan.id == "" {
		lease = credential.Lease{
			Type: loan.typeID, Issuer: credential.IssuerRef{Plugin: p.pluginID, Issuer: storedLeaseIssuer}, Handle: nil, Revision: 0,
			Expiry: credential.Static(), RenewAfter: time.Time{}, Renewable: false, MaxTTL: 0, Revocation: credential.TTLBound, ParentLeases: nil,
			Material: loans.copyOf(loan),
		}
	} else {
		source := p.pm.credentialBinds.source
		if source == nil {
			return none(credentialhost.ErrNotConfigured)
		}
		who := credentialhost.Requester{
			Plugin: p.pluginID, Connection: datasource, Slot: slot, Revision: 0, Bind: 0, Target: nil, Input: false,
		}
		var err error
		if lease, err = source.Lease(ctx, who, loan.id); err != nil {
			return none(err)
		}
		release = func() { source.Release(lease) }
	}
	if !p.runs() || loans.of(p.pluginID, datasource) != loan {
		release()
		return none(credentialhost.ErrNotConfigured)
	}
	return lease, release, nil
}

// DatasourceSignIns is the host's side of the sign-ins of datasources, for the signals hub (hub.SignIns). Its errors are the hub's classes, which
// say nothing of a sign-in.
type DatasourceSignIns struct{ pm *pluginManager }

// NewDatasourceSignIns returns the sign-ins of the manager's datasources.
func NewDatasourceSignIns(manager Manager) *DatasourceSignIns {
	pm, _ := manager.(*pluginManager)
	return &DatasourceSignIns{pm: pm}
}

// signInError is a refusal of the credential records as the hub tells it.
func signInError(err error) error {
	var binding *CredentialBindingError
	var invalid *CredentialInvalidError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrCredentialNotFound):
		return hubsignals.NewError(hubsignals.ClassNotFound)
	case errors.As(err, &binding), errors.As(err, &invalid):
		return hubsignals.NewError(hubsignals.ClassInvalid)
	}
	return hubsignals.NewError(hubsignals.ClassUnavailable)
}

func (s *DatasourceSignIns) stored() (*StoredCredentials, error) {
	if s.pm.credentialBinds.stored == nil {
		return nil, hubsignals.NewError(hubsignals.ClassUnavailable)
	}
	return s.pm.credentialBinds.stored, nil
}

// Lends reports whether the plugin is a built-in that reads the sign-in of each datasource through its port.
func (s *DatasourceSignIns) Lends(pluginID string) bool {
	return s.pm.takesBuiltinCredentials(pluginID)
}

// Bound is the id of the credential that is bound to the slot of the datasource, and "" for none.
func (s *DatasourceSignIns) Bound(ctx context.Context, pluginID, datasource, slot string) (string, error) {
	bindings, err := s.pm.CredentialBindings(keycustody.WithoutPrompts(ctx), pluginID, datasource)
	if err != nil {
		return "", signInError(err)
	}
	for _, binding := range bindings {
		if !binding.Damaged && binding.Slot == slot {
			return string(binding.Credential), nil
		}
	}
	return "", nil
}

// Saved says what the credential is, when the slot of the plugin takes it.
func (s *DatasourceSignIns) Saved(ctx context.Context, pluginID, slot, id string) (hubsignals.SavedSignIn, error) {
	var none hubsignals.SavedSignIn
	ctx = keycustody.WithoutPrompts(ctx)
	if err := s.pm.CheckCredentialBinding(ctx, pluginID, slot, credentialhost.CredentialID(id)); err != nil {
		return none, signInError(err)
	}
	stored, err := s.stored()
	if err != nil {
		return none, err
	}
	entered, err := stored.List(ctx)
	if err != nil {
		return none, signInError(err)
	}
	if issued := s.pm.IssuedCredentials(); issued != nil && isIssuedID(credentialhost.CredentialID(id)) {
		recipe, infoErr := issued.Info(ctx, credentialhost.CredentialID(id))
		if infoErr != nil {
			return none, signInError(infoErr)
		}
		return hubsignals.SavedSignIn{Name: recipe.Label, Type: recipe.Type, Created: recipe.Created, Revision: 0}, nil
	}
	for _, info := range entered {
		if string(info.ID) == id {
			return hubsignals.SavedSignIn{Name: info.Label, Type: info.Type, Created: info.Created, Revision: info.Revision}, nil
		}
	}
	return none, hubsignals.NewError(hubsignals.ClassNotFound)
}

// Typed holds what was typed to its type and to the slot, and keeps nothing.
func (s *DatasourceSignIns) Typed(pluginID, slot, typeID string, material credential.Material) error {
	inventory, err := s.pm.admitSlot(pluginID, slot)
	if err != nil {
		return signInError(err)
	}
	stored, err := s.stored()
	if err != nil {
		return err
	}
	if !slotAccepts(inventory, slot, typeID) {
		return hubsignals.NewError(hubsignals.ClassInvalid)
	}
	_, err = stored.checked(typeID, material)
	return signInError(err)
}

// Lend has the port of the plugin's activation answer the datasource's slot with the sign-in, for the origin alone, until end is called.
func (s *DatasourceSignIns) Lend(
	pluginID, datasource, slot, origin, id, typeID string, material credential.Material,
) (func(), error) {
	if !s.Lends(pluginID) || datasource == "" {
		return nil, hubsignals.NewError(hubsignals.ClassUnsupported)
	}
	if _, err := s.pm.admitSlot(pluginID, slot); err != nil {
		return nil, signInError(err)
	}
	loan := &signInLoan{
		slot: slot, origin: origin, id: credentialhost.CredentialID(id), typeID: typeID, material: clonedMaterial(material),
	}
	to := loanedTo{pluginID, datasource}
	loans := &s.pm.credentialBinds.loans
	loans.mu.Lock()
	defer loans.mu.Unlock()
	if loans.lent == nil {
		loans.lent = make(map[loanedTo]*signInLoan)
	}
	loans.lent[to] = loan
	return func() {
		loans.mu.Lock()
		defer loans.mu.Unlock()
		if loans.lent[to] == loan {
			delete(loans.lent, to)
		}
		loan.material.Wipe()
	}, nil
}

// NewID is an id that no record of the host has.
func (s *DatasourceSignIns) NewID(ctx context.Context) (string, error) {
	stored, err := s.stored()
	if err != nil {
		return "", err
	}
	view, err := stored.records.HostView(keycustody.WithoutPrompts(ctx))
	if err != nil {
		return "", signInError(storedFailure(err))
	}
	for range storedIDAttempts {
		id := credentialhost.CredentialID(rand.Text())
		taken, takenErr := stored.taken(ctx, view, id)
		if takenErr != nil {
			return "", signInError(storedFailure(takenErr))
		}
		if !taken {
			return string(id), nil
		}
	}
	return "", hubsignals.NewError(hubsignals.ClassUnavailable)
}

// Keep saves what was typed as a credential under the id, and writes over none.
func (s *DatasourceSignIns) Keep(ctx context.Context, id, typeID, name string, material credential.Material) error {
	stored, err := s.stored()
	if err != nil {
		return err
	}
	_, err = stored.Create(ctx, NewCredential{ID: credentialhost.CredentialID(id), Type: typeID, Label: name, Material: material})
	if !made(err) {
		return signInError(err)
	}
	return nil
}

// Discard deletes the credential of the id, and succeeds for one that is not there. It never lets the keychain prompt: it runs where nobody asked.
func (s *DatasourceSignIns) Discard(ctx context.Context, id string) error {
	stored, err := s.stored()
	if err != nil {
		return err
	}
	err = stored.Delete(keycustody.WithoutPrompts(ctx), credentialhost.CredentialID(id))
	if errors.Is(err, ErrCredentialNotFound) || made(err) {
		return nil
	}
	return signInError(err)
}

// Bind binds the credential to the datasource's slot, after the person's yes to the set-up, which names it.
func (s *DatasourceSignIns) Bind(ctx context.Context, pluginID, datasource, slot, id string) error {
	_, err := s.pm.SetCredentialBinding(ctx, pluginID, datasource, slot, credentialhost.CredentialID(id), BindingApplyAtNextStart)
	if !made(err) {
		return signInError(err)
	}
	return nil
}

// Unbind forgets the bindings of the datasource.
func (s *DatasourceSignIns) Unbind(ctx context.Context, pluginID, datasource string) {
	s.pm.ForgetCredentialBindings(ctx, pluginID, datasource)
}

// Withhold has no lease given of a datasource that unfinished says is not finished.
func (s *DatasourceSignIns) Withhold(unfinished func(plugin, datasource string) bool) {
	loans := &s.pm.credentialBinds.loans
	loans.mu.Lock()
	defer loans.mu.Unlock()
	loans.withheld = unfinished
}
