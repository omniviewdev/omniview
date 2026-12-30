package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The credentials of a built-in, which runs inside the host: there is no process to bind, and no connection to start
// again. The built-in declares its slots in Go (BuiltinCredentials), and the host holds them, while an activation runs,
// where it holds what the bind of a process pinned, so that a person binds a credential to a datasource's slot through
// the same service, with the same grant question (credential_binding.go). The provider asks its port for the secret at
// each request, so that an unbinding, a removed grant and a deleted credential take effect at the next one.

// validateBuiltinCredentials checks what a built-in declares of credentials. It declares slots of the SDK's canonical
// types alone: a type or an issuer of its own needs a process to describe and serve it. It has no resource connections
// and no bind of a process, because the ids that its slots are bound for are its datasources'.
func validateBuiltinCredentials(entry CatalogEntry) error {
	declared := entry.Credentials
	switch {
	case declared.NewBackend == nil || entry.NewBackend != nil:
		return errors.New("a built-in that takes credentials is made by their factory alone")
	case !entry.Metadata.HasBackendCapabilities(),
		slices.Contains(entry.Metadata.Capabilities, string(capability.Resource)),
		slices.Contains(entry.Metadata.Capabilities, credential.PluginID):
		return errors.New("a built-in that takes credentials has a backend, and neither resource connections nor a credential bind")
	case len(declared.Declarations.Slots) == 0 || len(declared.Declarations.Types) != 0 ||
		len(declared.Declarations.Issuers) != 0:
		return errors.New("a built-in declares credential slots, and nothing else of credentials")
	}
	// The slots are held to what the SDK holds a plugin process's to: their names, bounds and what they accept.
	_, err := credential.NewManager(entry.Metadata.ID, credential.PluginOpts{
		Types: nil, Issuers: nil, Slots: declared.Declarations.Slots,
	})
	if err != nil {
		return fmt.Errorf("a built-in's credential slots: %w", err)
	}
	canonical := make(map[string]bool)
	for _, declaration := range credential.CanonicalTypes() {
		canonical[declaration.ID] = true
	}
	for _, slot := range declared.Declarations.Slots {
		for _, typeID := range slot.Accepts {
			if !canonical[typeID] {
				return fmt.Errorf("a built-in's credential slot accepts canonical types alone, not %q", typeID)
			}
		}
	}
	return nil
}

func cloneInventory(inventory credential.Inventory) credential.Inventory {
	inventory.Slots = slices.Clone(inventory.Slots)
	for index := range inventory.Slots {
		inventory.Slots[index].Accepts = slices.Clone(inventory.Slots[index].Accepts)
	}
	return inventory
}

// declareBuiltinCredentials holds what the built-in declares for a new activation of it, until the activation ends
// (retireCredential), and returns the activation's port.
func (pm *pluginManager) declareBuiltinCredentials(pluginID string, inventory credential.Inventory) plugintypes.CredentialPort {
	pm.retireCredential(pluginID)
	generation := uuid.NewString()
	process := credentialProcess{
		generation: generation, inProcess: true, client: nil, credentials: nil, stop: nil,
		slots: declaredCredentialSlots(inventory), declarations: inventory,
		attached: make(map[string]credentialAttachment), agreed: nil, backend: nil, issuer: nil,
	}
	pm.credentialBinds.mu.Lock()
	if pm.credentialBinds.processes == nil {
		pm.credentialBinds.processes = make(map[string]credentialProcess)
	}
	pm.credentialBinds.processes[pluginID] = process
	pm.credentialBinds.mu.Unlock()
	pm.credentialDeclarationsChanged()
	return &builtinCredentialPort{pm: pm, pluginID: pluginID, generation: generation}
}

// takesBuiltinCredentials says whether the plugin is a built-in that declares credentials, whether or not it runs.
func (pm *pluginManager) takesBuiltinCredentials(pluginID string) bool {
	entry, ok := pm.builtin(pluginID)
	return ok && entry.Credentials != nil
}

// builtinCredentialPort is the port of one activation of a built-in.
type builtinCredentialPort struct {
	pm         *pluginManager
	pluginID   string
	generation string
}

func (p *builtinCredentialPort) runs() bool {
	process, bound := p.pm.credentialBinds.processOf(p.pluginID)
	return bound && process.generation == p.generation
}

// Lease reads the secret of the credential that is bound to the datasource's slot. The binding and the activation are
// looked at again once the credential is read, which may take a while, so that nothing is served past an unbinding or a
// stop that came meanwhile. It never lets the keychain prompt: a request of a datasource is no act of a person.
func (p *builtinCredentialPort) Lease(ctx context.Context, datasource, slot string, to *url.URL) (credential.Lease, func(), error) {
	none := func(err error) (credential.Lease, func(), error) { return credential.Lease{}, nil, err }
	if !p.runs() {
		return none(ErrCredentialPluginNotBound)
	}
	if !validBindingConnection(datasource) {
		return none(credentialhost.ErrNotConfigured)
	}
	ctx = keycustody.WithoutPrompts(ctx)
	loans := &p.pm.credentialBinds.loans
	if loan := loans.of(p.pluginID, datasource); loan != nil {
		return p.lentLease(ctx, loan, datasource, slot, to)
	}
	if loans.isWithheld(p.pluginID, datasource) {
		return none(credentialhost.ErrNotConfigured)
	}
	if err := p.pm.LoadCredentialBindings(ctx, p.pluginID, datasource); err != nil {
		return none(err)
	}
	b := &p.pm.credentialBinds
	id := b.boundTo(p.pluginID, datasource)[slot]
	source := b.source
	if id == "" || source == nil {
		return none(credentialhost.ErrNotConfigured)
	}
	who := credentialhost.Requester{
		Plugin: p.pluginID, Connection: datasource, Slot: slot, Revision: 0, Bind: 0, Target: nil, Input: false,
	}
	lease, err := source.Lease(ctx, who, id)
	if err != nil {
		return none(err)
	}
	if !p.runs() || b.boundTo(p.pluginID, datasource)[slot] != id {
		source.Release(lease)
		// What overtook the read ended the leases that the built-in held then, and not this one.
		p.pm.endLeases(p.pluginID, id)
		return none(credentialhost.ErrNotConfigured)
	}
	return lease, func() { source.Release(lease) }, nil
}

// Forget forgets the bindings of a datasource that the built-in removes. The port of an activation that ended forgets
// nothing, and says so: a datasource of that id may be another's since.
func (p *builtinCredentialPort) Forget(ctx context.Context, datasource string) error {
	if !p.runs() {
		return ErrCredentialPluginNotBound
	}
	// An id that nothing can be bound for has nothing to forget.
	if validBindingConnection(datasource) {
		// The removal is made though the request that removed the datasource ends while it waits for a person's change.
		p.pm.ForgetCredentialBindings(context.WithoutCancel(ctx), p.pluginID, datasource)
	}
	return nil
}
