package plugin

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// A plugin whose installed manifest declares the credential capability is bound to the host before any controller
// starts: the host negotiates the capability, pins the plugin's declarations to the installed plugin and serves the
// SDK's authenticated callback service from its credential registry (package credentialhost), one generation of the
// registry for each bind. Before a connection of a bound plugin is started the host attaches the set of its credential
// sources to the plugin (credential_attach.go). The registry gets its leases from the credentials that users enter by hand
// (credential_stored.go), which the host wires when it has its credential records (SetCredentialRecords), and the set of a
// connection is what its bindings make it (credential_binding.go). A connection that is bound to nothing, which is every
// connection until a binding is made, is attached the empty set: every call of a bound plugin is then refused with the
// permission-denied class, and a plugin that cannot be bound is not run. Nothing the plugin says in this exchange (its
// declarations, the text of an error) is logged or stored: a failure carries a fixed reason code and nothing else.
//
// The manifest is the source of truth, and the only one. It is the host's own installed data, so what a process
// advertises when it runs cannot widen what the installed plugin was declared to do, and the host does nothing of this
// for a plugin that does not declare the capability: it is not launched with a transport for it, dispensed a client of
// it, or asked anything about it. It is launched and spoken to as it was before the host could bind one.
//
// A bind lasts as long as its process, and the host ends it whenever it stops, shuts down, reloads or recovers that process
// (retireCredential). The SDK ends a bind on its own too, when the plugin closes its callback connection or either
// connection of the bind is lost, and a bind that has ended cannot be had again: only a new process has one. Each bound
// process has one goroutine that waits for that (watchCredential), and a plugin whose bind ended without the host ending
// it is handed to the recovery that a crashed plugin gets.
//
// A plugin that declares an issuer is asked for leases: the host offers the issuers role (credentialOffer), which the SDK agrees
// only with a plugin that advertises it, and a plugin advertises it only when it declares an issuer. The issuer calls of the
// plugin's client are kept beside the bind (credentialProcess.issuer), and are made through the lease cache (credential_issued.go).
// A plugin that declares no issuer is asked nothing of the kind.

// credentialBindTimeout bounds the whole of a credential bind: its negotiation, the pin of the plugin's declarations
// and the handshake of the callback service.
const credentialBindTimeout = 10 * time.Second

// declaresCredential reports whether the installed manifest of a plugin declares the credential capability.
func declaresCredential(metadata config.PluginMeta) bool {
	return slices.Contains(metadata.Capabilities, credential.PluginID)
}

// credentialLaunch adds what a process needs to be bound to the host to the plugin set and the dial options its client
// is made with when the installed manifest of the plugin declares the credential capability, and returns both as it was
// given them when it does not.
//
// The transport is one for each process and is never shared or reused: the plugin set dispenses its client, and the dial
// option observes the lifetime of the process's primary connection, which the SDK's authenticated bind requires of the
// very same instance.
func credentialLaunch(
	metadata config.PluginMeta, plugins map[int]goplugin.PluginSet, dial []grpc.DialOption,
) (map[int]goplugin.PluginSet, []grpc.DialOption) {
	if !declaresCredential(metadata) {
		return plugins, dial
	}
	transport := new(credential.Plugin)
	accepted := plugintypes.AcceptedProtocols()
	for number, set := range plugins {
		if accepted.Contains(number) {
			set[credential.PluginID] = transport
		}
	}
	return plugins, append(dial, transport.GRPCDialOption())
}

// credentialClient is what a bind uses of the SDK's host-side client of one plugin process (*credential.PluginClient).
type credentialClient interface {
	Negotiate(ctx context.Context, supported []protocol.Feature) ([]protocol.Feature, error)
	Declarations(ctx context.Context, owner string) (credential.Inventory, error)
	ServeCredentials(ctx context.Context, service credential.HostService) (func(), error)
	AttachSources(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef) error
	Fence()
	BindDone() <-chan struct{}
}

var _ credentialClient = (*credential.PluginClient)(nil)

// credentialOffer is what the host offers a plugin: the material and the host callback, which the SDK requires of both
// peers before it binds, the slots, whose sources the host attaches before it starts a connection, and the issuers, whose leases
// the host asks for, and the five extensions that the host implements: the target that a consumer reports of where it sends the credential
// it is served, which refines the slots, the audience that an issuer names for a lease it makes, which refines the issuers (the pin,
// credential_pin.go), the typed parameters that an issuer takes, which the host keeps in the recipe and gives the issuer with every issue
// (credential_issued.go), the AWS credential type, which a plugin may declare, accept in a slot or issue, and whose schema the host
// holds (credential_schema.go), and the presentation that declarations carry (titles, descriptions, categories, glyphs, groups, and the
// labels, help, placeholders, defaults, choices and order of fields), which the host passes on to the credential service as the plugin
// wrote it (credential_declarations.go). A role is agreed only when the plugin advertises it as well, and a plugin advertises the issuers
// only when it declares one; an extension is agreed only with a plugin that advertises it, which the SDK does only for a role that the
// plugin declares, but for presentation, which a plugin names whatever it declares. A plugin that does not name it (one built before SDK
// v0.35.0) is described without presentation and loads as it did. The prompts of issuers are offered too (credential.prompt.v1): the
// host presents the device code of an issuer that signs in its plugin's connections, for a sign-in that a person asked for
// (credential_signin.go), and nothing else; a plugin with an issuer that may prompt advertises it, and is told which of its issuers sign
// in its connections. The inputs of the revocation of a lease (credential.lease-inputs.v1) are offered as well, since the host revokes the
// leases of the issuers that revoke (credential_revoke.go), and so is the revocation handle (credential.revocation-handle.v1): the host
// writes down, for each lease of such an issuer, the one handle that the issuer states with it and never the private state that renews
// the lease, which it holds in memory only, so that it serves an issuer that revokes only on a bind that agreed it (unservedReason).
func credentialOffer() []protocol.Feature {
	return []protocol.Feature{
		protocol.FeatureMaterial, protocol.FeatureHostCallback, protocol.FeatureSlots, protocol.FeatureIssuers, protocol.FeaturePrompt,
		protocol.FeatureTarget, protocol.FeatureAudience, protocol.FeatureParameters, protocol.FeatureAWSCredentials, protocol.FeaturePresentation,
		protocol.FeatureLeaseInputs, protocol.FeatureRevocationHandle,
	}
}

// credentialReason is why a credential bind failed, why the stop of a retired one did, or why the host recovered a plugin
// whose bind it had not ended. It is one of the codes below and nothing else.
type credentialReason string

const (
	// bindUnavailable: the plugin's manifest declares the capability but the host holds no client for it.
	bindUnavailable credentialReason = "credential_unavailable"
	// bindNegotiationRefused: the plugin and the host could not agree on the capability, or the plugin does not serve it.
	bindNegotiationRefused credentialReason = "credential_negotiation_refused"
	// bindDeclarationsRefused: the host did not accept the plugin's declarations as those of the installed plugin.
	bindDeclarationsRefused credentialReason = "credential_declarations_refused"
	// bindIssuerReserved: the plugin declares an issuer under the name that the host gives to the credentials that users enter
	// by hand (storedLeaseIssuer), so that a lease which names it could have been made by the plugin.
	bindIssuerReserved credentialReason = "credential_issuer_reserved"
	// bindRefused: the plugin or the host refused the callback service, or its handshake failed.
	bindRefused credentialReason = "credential_bind_refused"
	// bindTimedOut: an answer did not come in time, so that the plugin may have bound even though the host does
	// not know it.
	bindTimedOut credentialReason = "credential_bind_timed_out"
	// stopPanicked: the stop of a retired bind panicked. The host recovers it and keeps nothing of what was raised.
	stopPanicked credentialReason = "credential_stop_panicked"
	// bindLost: the bind ended while its process ran and the host did not end it: the plugin closed its callback
	// connection, or one of the two connections of the bind was lost.
	bindLost credentialReason = "credential_bind_lost"
)

// credentialBindError is the failure of a credential bind: a fixed sentence and its reason code. It holds nothing the
// plugin said, and no error of the SDK: the load that fails with it keeps this text as the cause on the plugin's page.
type credentialBindError struct{ reason credentialReason }

func (e *credentialBindError) Error() string {
	return "The credential capability of the plugin could not be bound to Omniview (" + string(e.reason) + ")."
}

// Timeout reports that the bind ran out of time, which is what the cause of the failed load is read from.
func (e *credentialBindError) Timeout() bool { return e.reason == bindTimedOut }

// credentialFailure is the error of a bind that failed for reason, as the load reports it.
func credentialFailure(id string, reason credentialReason) error {
	return apperror.Wrap(
		&credentialBindError{reason: reason}, apperror.TypePluginLoadFailed, http.StatusInternalServerError,
		"Failed to bind plugin credentials",
	).WithInstance(id)
}

// credentialRefusal is the failure of a step of the bind that the peer answered or did not answer with err. Only the
// kind of the answer is read from err (a deadline or not), never its text: the SDK has already reduced the plugin's
// answer to a gRPC class, and the host does not rely on that.
func credentialRefusal(id string, step credentialReason, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return credentialFailure(id, bindTimedOut)
	}
	return credentialFailure(id, step)
}

// credentialProcess is the bind of one plugin process: the generation of the bind, the process's backend (which a bind
// that is lost is recovered for), the client the bind was made with (the process's only one: the SDK keeps the
// negotiation, the pin and the bind in it), the credential registry that serves the bind's callbacks, the stop of its
// callback service, the names of the slots the plugin declared and the declarations themselves (what the bind pinned, which
// the check of a stored credential reads) and what the host has attached to its connections. attached is guarded by
// credentialBinds.mu.
type credentialProcess struct {
	generation string
	backend    plugintypes.PluginBackend
	client     credentialClient
	// issuer is the issuer calls of the same client, or nil when the client is not one that has them (a fake of a test).
	issuer       issuerClient
	credentials  *credentialhost.Generation
	stop         func()
	slots        map[string]struct{}
	declarations credential.Inventory
	attached     map[string]credentialAttachment
	// agreed is the features that the plugin and the host agreed on when the bind was made (Negotiate).
	agreed []protocol.Feature
	// inProcess says that it is what a built-in declared (credential_builtin.go): it has no client, no registry and no
	// process to stop, and no connection is attached.
	inProcess bool
}

// credentialBinds holds the bind of every plugin process that has one. Its mutex guards the map and is never held
// across a call to a plugin or into a credential registry, whose locks are its own (package credentialhost).
type credentialBinds struct {
	mu        sync.Mutex
	processes map[string]credentialProcess
	// recovering is the generation of the bind that the host lost, for each plugin whose recovery it is running, until
	// that recovery ends (watchCredential). It is guarded by mu.
	recovering map[string]string
	// stopping counts the stops of retired binds that have not returned: only a test waits for it.
	stopping sync.WaitGroup
	// timeout is how long a bind may take. Zero is credentialBindTimeout: only a test holds another.
	timeout time.Duration
	// source is where the registry of each bind gets its leases: the stored credentials, once SetCredentialRecords has given
	// the manager the host's credential records, and nil before, when the registry refuses every call. A test may set another.
	source credentialhost.LeaseSource
	// stored is the stored credentials that source is, for the host to reach through Manager.StoredCredentials.
	stored *StoredCredentials
	// issued is the recipes of the credentials that plugins issue and the lease cache that serves them, once SetCredentialRecords
	// has given the manager the host's credential records, and nil before.
	issued *IssuedCredentials
	// loans are the sign-ins that are lent to datasources that are not bound, and those that are given none (credential_loan.go).
	loans signInLoans
	// desired is what each connection of each plugin is bound to: plugin, connection, slot, credential. It is what the attach of
	// a start reads (credential_attach.go), and the table that the manager's binding API writes (credential_binding.go) after it
	// writes the credential records: with records wired, the table holds a plugin's bindings once they were read (read), and
	// only a test writes it otherwise. It is guarded by mu, and a map in it is replaced, never changed in place.
	desired map[string]map[string]map[string]credentialhost.CredentialID
	// pins is what each pinned slot of each connection of each plugin is pinned to: plugin, connection, slot, target (credential_pin.go). It is
	// read from the same records as desired is, and kept with it: a change of a binding writes both, and replaces a connection's entry
	// whole, never changing it in place. It is guarded by mu.
	pins map[string]map[string]bindingPins
	// read is the plugins whose bindings the table holds in full, because they were read from the credential records, each with
	// the ids of the records of theirs that the host holds and could not read, and why (bindingRecordUnreadable, or
	// bindingRecordDamaged for a record that fails authentication): a connection whose record is one of them is refused its start.
	// They are read once for each run of the host, before the first start of one of the plugin's connections
	// asks what it is bound to and before the first change of one (credential_binding_records.go), and dropped when the plugin is
	// uninstalled. It is guarded by mu.
	read map[string]map[string]bindingRecord
	// dropped and changed count, for each plugin, the times its table was dropped (its uninstall) and the times it was changed (a
	// change was applied to it, or it was read again), so that a read, or a change, that was overtaken is made again and does not
	// put back what it saw. They are guarded by mu, and are never reset.
	dropped, changed map[string]uint64
	// reset counts the times that the table of every plugin was dropped, by a reset of the credential store (dropAll). A plugin's
	// marks count its own drops and the resets together, so that a read or a change that began before a reset is overtaken by it
	// whichever plugin it is for, and one that never had a drop of its own is overtaken as well. It is guarded by mu.
	reset uint64
	// writers orders the changes of one connection's bindings and the removals of its record (credential_binding_records.go).
	writers bindingLocks
	// pinning orders the first uses of one connection's bindings that record a pin, so that a use that finds another recording it waits for
	// it and then finds the pin recorded (credential_pin.go). It is taken before writers, which it never waits for, and by nothing else.
	pinning bindingLocks
	// listed is what the plugins list of their connections, which suggestions are computed from (credential_suggest.go). It
	// is set when the manager is made, and is nil for a manager that has no controller.
	listed connectionLists
	// changes is what the manager orders such a change by, the registration of the connection, and what it restarts a connection
	// with. It is set when the manager is made (configureCredentialSources), and is nil for a manager that has no controller.
	changes connectionCredentialChanges
	// landing counts the changes that a goroutine of their own finishes, for a caller that gave up while they waited for the
	// registration of their connection (credential_binding.go): only a test waits for it.
	landing sync.WaitGroup
	// reading is the turn of the starts to read the credential records (credential_binding_records.go, readRecords): a gate that a
	// start leaves when its context ends, which is what a mutex of the door and of the store is not.
	reading writeGate
	// facting is the turn of the reads of the credential facts (credential_facts.go): at most one goroutine reads the store for
	// them, so that a store that does not answer holds no more than one.
	facting writeGate
	// finishing is, for each connection whose change a goroutine makes the table of for a caller that gave up while it waited for the
	// registration (credential_binding.go), what ends when the table is made: the starts of the connection wait for it. It is guarded
	// by mu.
	finishing map[string]chan struct{}
	// owing is, for each plugin, the connections that were removed in this run and whose record the store has not yet been seen to remove
	// (credential_unbind.go): the start of one of them has the removal made first. It is a hint of what the credential records owe, which
	// they keep, and a connection is in it only once they have its removal written down, so that a settlement that covers the hint covers
	// the removal. It is guarded by mu.
	owing map[string]map[string]struct{}
	// provisional is, for each plugin, the connections whose start was decided from the clear index of a credential store that could not
	// be opened with its key: the file lists no record of bindings for them (credential_binding.go). It is not the table. It says nothing
	// of what a connection is bound to, it does not mark the plugin's bindings as read (read), and the only thing that asks it is the attach
	// of the start that was decided, which is refused for a connection that the host does not know (AttachCredentialSources). Nothing of
	// the removals owed or of the owners that hold a record is derived from it, and every start decides again. It is dropped when the
	// plugin's bindings are read, when they are dropped, and when the store is reset. It is guarded by mu.
	provisional map[string]map[string]struct{}
	// targetRefused is, for each plugin, the connections whose use of a credential the host refused since their last start began, and why
	// (credential_pin.go): the target that the plugin reported is not the one that the binding was approved for, or is not one that the
	// issuer attested for the credential. The start that the plugin failed for it is told as that. It is forgotten when a start of the
	// connection begins, when it is taken, and when the plugin's table is dropped. It is guarded by mu.
	targetRefused map[string]map[string]resource.TargetRefusal
	// unusable is, for each plugin, the connections whose use of a credential could not be served since their last start began, for a reason
	// that no start of the plugin ends (credential_unusable.go): the issuer refused for good, an input is gone or was rejected, a sign-in or
	// access of the issuer's own is needed, no credential is configured under the id, or the keychain is locked. The start that the plugin
	// failed for it is told as that. It is forgotten when a start of the connection begins, when it is taken, and when the plugin's table is
	// dropped. It is guarded by mu.
	unusable map[string]map[string]struct{}
	// generation counts the changes that people made to bindings, over every plugin, and approvedAt is, for each plugin's connection, the
	// count at the last one that was made to it (credential_pin.go). The count is never reset, so that a set that was attached before a
	// change is never taken for one that was attached after it: an attachment is current, and its source may record the pin of a first
	// use, only if no change of its connection is newer than it (credentialAttachment). approvedAt is dropped with the plugin's table.
	// Both are guarded by mu.
	generation uint64
	approvedAt map[string]map[string]uint64
}

func (b *credentialBinds) bindTimeout() time.Duration {
	if b.timeout > 0 {
		return b.timeout
	}
	return credentialBindTimeout
}

// SetCredentialRecords gives the manager the host's credential records, from which it makes the stored credentials that the
// registry of every bind gets its leases from, and the bindings of connections to them are kept. It must be called before plugin
// operations begin, as SetPluginStateReleaser must. Nothing is stored until a user enters a credential or binds one: until
// then nothing of a connection is bound, and no plugin is served any. The records tell the manager when they erase a plugin's records,
// under the gate of their writes, so that what the manager holds of the plugin's bindings goes with them (CredentialRecords.erase).
func (pm *pluginManager) SetCredentialRecords(records *CredentialRecords) {
	b := &pm.credentialBinds
	b.stored = newStoredCredentials(records, pm.credentialTypes)
	b.issued = newIssuedCredentials(records, b.processOf, pm.credentialTypes, func() credentialhost.LeaseSource { return b.source })
	b.source = &credentialRouter{stored: b.stored, issued: b.issued.Cache(), pins: b}
	b.stored.replaced = b.issued.parentReplaced
	b.stored.settling = b.issued.settleLogin
	records.erased = pm.credentialsErased
}

// StoredCredentials returns the credentials that users entered by hand, or nil before SetCredentialRecords.
func (pm *pluginManager) StoredCredentials() *StoredCredentials { return pm.credentialBinds.stored }

// IssuedCredentials returns the credentials that plugins issue, or nil before SetCredentialRecords.
func (pm *pluginManager) IssuedCredentials() *IssuedCredentials { return pm.credentialBinds.issued }

// prompter is what the registry of a bind presents its plugin's prompts with: the sign-ins of connections, which the issued credentials
// hold once SetCredentialRecords has made them, and nothing before, when every prompt is refused.
func (b *credentialBinds) prompter() credentialhost.Prompter {
	if b.issued == nil {
		return nil
	}
	return b.issued
}

// processOf returns the bind of the plugin's current process, and says no for a plugin that has none.
func (b *credentialBinds) processOf(pluginID string) (credentialProcess, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	process, bound := b.processes[pluginID]
	return process, bound
}

// slotTakes says whether the slot that a use was made through (Requester.Slot) takes a lease of the type, by the declarations that the
// plugin's current bind pinned: a plugin that has none takes nothing.
func (b *credentialBinds) slotTakes(who credentialhost.Requester, typeID string) bool {
	process, bound := b.processOf(who.Plugin)
	return bound && slotAccepts(process.declarations, who.Slot, typeID)
}

// credentialsErased is what the manager does when the credential records erase a plugin's records (CredentialRecords.erase): it
// drops what it holds of the plugin's bindings, and what this run remembers of the plugin's grants that a target rejected, and the lease
// cache forgets the entries that the plugin had as the consumer of a recipe and the recipes that name it as their issuer, which the
// records erased. The credentials that the plugin's bindings named are the host's and stay.
func (pm *pluginManager) credentialsErased(pluginID string) {
	b := &pm.credentialBinds
	b.drop(pluginID)
	if b.stored != nil {
		b.stored.forgetGrants(pluginID)
	}
	if issued := b.issued; issued != nil {
		issued.forgetPlugin(pluginID)
	}
}

// drainIssued closes the lease cache of the recipes, which retires every lease that it holds for the shutdown and lets the issues that
// are under way land, and gives the revocations that are due the budget to be made, while the issuers still run.
func (b *credentialBinds) drainIssued(budget time.Duration) {
	b.mu.Lock()
	issued := b.issued
	b.mu.Unlock()
	if issued == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	issued.Drain(ctx)
}

// closeIssued ends the lease cache of the recipes: the host is shutting down.
func (b *credentialBinds) closeIssued() {
	if b.issued != nil {
		b.issued.Close()
	}
}

// pinnedCredentialDeclarations returns what the plugin's current bind pinned of its declarations, and says no for a plugin that
// has no bind: it is not loaded, or does not declare the capability, or its bind was lost.
func (pm *pluginManager) pinnedCredentialDeclarations(pluginID string) (credential.Inventory, bool) {
	pm.credentialBinds.mu.Lock()
	defer pm.credentialBinds.mu.Unlock()
	process, bound := pm.credentialBinds.processes[pluginID]
	return process.declarations, bound
}

// declaresReservedIssuer says whether the plugin declares an issuer under the name that is reserved to the host: the one that a
// lease of a credential that a user entered names (storedLeaseIssuer). A lease names its issuer under the plugin's own ID, and the
// leases that a plugin's own issuers make name theirs the same way, so that a plugin which could declare this name could hand the
// SDK a lease that cannot be told from the host's.
func declaresReservedIssuer(inventory credential.Inventory) bool {
	return slices.ContainsFunc(inventory.Issuers, func(issuer credential.IssuerDeclaration) bool {
		return issuer.ID == storedLeaseIssuer
	})
}

// bindCredential binds the plugin of a started process to the host, and does nothing for a plugin whose manifest does
// not declare the credential capability: nothing is detected, dispensed or asked for it, and no goroutine is started. For
// one that does, the bind is required: a process that does not serve the capability, and any step that is refused or whose
// outcome is not known, fails the load (the SDK ends the plugin's side of such a bind and the process must go with it, so
// the caller shuts the process down). A backend that holds no client of the capability, as a built-in plugin's does not,
// fails it too, and so does a plugin that declares an issuer under the name that the host reserves (declaresReservedIssuer). A
// bind that is made is kept, and watched for its end (watchCredential).
func (pm *pluginManager) bindCredential(id string, metadata config.PluginMeta, backend plugintypes.PluginBackend) error {
	if !declaresCredential(metadata) {
		return nil
	}
	pm.retireCredential(id)

	raw, err := backend.Dispense(credential.PluginID)
	if err != nil {
		return credentialFailure(id, bindUnavailable)
	}
	client, ok := raw.(credentialClient)
	if !ok {
		return credentialFailure(id, bindUnavailable)
	}
	issuer, _ := raw.(issuerClient)

	ctx, cancel := context.WithTimeout(context.Background(), pm.credentialBinds.bindTimeout())
	defer cancel()
	agreed, err := client.Negotiate(ctx, credentialOffer())
	if err != nil {
		return credentialRefusal(id, bindNegotiationRefused, err)
	}
	// The owner is the plugin the host installed, never an identity the plugin states.
	inventory, err := client.Declarations(ctx, id)
	if err != nil {
		return credentialRefusal(id, bindDeclarationsRefused, err)
	}
	if declaresReservedIssuer(inventory) {
		return credentialFailure(id, bindIssuerReserved)
	}
	credentials := credentialhost.NewGeneration(id, pm.credentialBinds.source, pm.credentialBinds.prompter())
	stop, err := client.ServeCredentials(ctx, credentials)
	if err != nil {
		credentials.Close()
		return credentialRefusal(id, bindRefused, err)
	}

	process := credentialProcess{
		generation: uuid.NewString(), backend: backend, client: client, issuer: issuer, credentials: credentials, stop: stop,
		slots: declaredCredentialSlots(inventory), declarations: inventory, attached: make(map[string]credentialAttachment),
		agreed: agreed,
	}
	pm.credentialBinds.mu.Lock()
	if pm.credentialBinds.processes == nil {
		pm.credentialBinds.processes = make(map[string]credentialProcess)
	}
	pm.credentialBinds.processes[id] = process
	issued := pm.credentialBinds.issued
	pm.credentialBinds.mu.Unlock()
	pm.credentialDeclarationsChanged()
	if issued != nil {
		if declaresRevoking(inventory) {
			// The first plugin that can have left a lease owed is bound: the journal is loaded, and what a run that ended left as served
			// is owed for the restart. Nothing touches the store before a plugin that could need it runs.
			issued.StartRevocations()
		}
		// A revocation that was owed while the issuer did not run can be asked now.
		issued.WakeIssuer(id)
	}
	go pm.watchCredential(id, process)
	return nil
}

// retireCredential ends the bind of the plugin's process, if it has one, in this order:
//
//  1. The bind leaves the holder. Nothing looks it up from now on, and the goroutine that waits for its end
//     (watchCredential), which the next step wakes, finds that the host ended it and does nothing.
//  2. The SDK's bind is fenced (Fence).
//  3. The registry is closed.
//  4. The callback service is stopped, on a goroutine of its own (endCredential).
//
// Steps 1 to 3 are done when it returns, in the caller's goroutine, and none of them waits for the plugin, the peer or a
// handler. What holds then: the SDK delivers nothing that has not passed its last check, which for a result (a reply of the
// registry, a notification of a watch) is the one before the SDK publishes it, and for a request the one gRPC makes before it
// writes the call. So a reply that the registry returned and the SDK has not published is refused and its lease is given back
// to the lease source, no callback that arrives from now on reaches the registry, and no call to the plugin starts. The
// registry refuses every later Get, Invalidate and Watch, every reference of the bind is revoked, every watch of it has
// ended, and a Get that is parked before it is authorized, or inside the lease source, is refused when it goes on and its
// lease is given back.
//
// What does not hold: what has passed the SDK's last check is not recalled, so a reply or a notification may be written after
// this returns, with the material it carries, and is to be taken as delivered. A callback that the SDK admitted just before
// the fence may enter the registry's handler after this returns: it is refused there if the registry is closed by then, and if
// it got in before, it may ask the lease source for a lease (which is given back) or report a rejection to it, and its result
// is refused all the same. And the stop is not done.
//
// The SDK is fenced before the registry is closed, as the SDK says a host should do. A reply then gets past the SDK's last
// check only while the registry is still open, or is refused. With the registry closed first, a reply that had passed the
// registry's re-check could get past that check after the registry had revoked its reference: the window that this order
// closes. Neither call waits for the peer or a handler: the fence changes the SDK client's state under its own lock, and
// closing the registry does the same under the registry's and ends the subscriptions at the lease source, whose cancel
// functions must not block. The fence goes first because it is the one that a lease source cannot hold up. Neither is called
// with a lock that a callback of the SDK or the release of a lease needs: the holder's mutex is not held.
//
// The stop goes on a goroutine of its own because stopping the callback server of a process that is alive and does not
// answer (a stopped or a wedged one, as opposed to a dead one) waits on the multiplexed connection until its keepalive gives
// the connection up: closing a stream does not end a read on it until the peer closes its end or the session dies. The
// goroutine ends then, or as soon as the process is killed, which every path that retires a bind goes on to do. Retiring
// twice is safe: the second call finds no bind, and returns before the first has done its steps.
//
// It reports whether the plugin has no bind to retire because the host lost it and is recovering the plugin
// (watchCredential): a report of the crash of such a plugin is the report of the same loss, and does not start a second
// recovery. The answer and the retirement are one step under the holder's mutex, so that a crash handler can ask before it
// changes anything of the plugin: of a report and the loss that come together, the one that takes the bind is the one that
// recovers the plugin, and the other finds that it has been taken.
func (pm *pluginManager) retireCredential(id string) bool {
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[id]
	delete(pm.credentialBinds.processes, id)
	_, recovering := pm.credentialBinds.recovering[id]
	pm.credentialBinds.mu.Unlock()
	if !bound {
		return recovering
	}
	pm.endCredential(id, process)
	pm.credentialDeclarationsChanged()
	return false
}

// recoveringLostBind reports what retireCredential would, and changes nothing: the plugin has no bind because the host
// lost it and is recovering the plugin.
func (pm *pluginManager) recoveringLostBind(id string) bool {
	pm.credentialBinds.mu.Lock()
	defer pm.credentialBinds.mu.Unlock()
	_, bound := pm.credentialBinds.processes[id]
	_, recovering := pm.credentialBinds.recovering[id]
	return !bound && recovering
}

// endCredential ends a bind that has left the holder: the steps of retireCredential after the first, whoever ended it, the
// host or the plugin. What this run remembers of the plugin's grants that a target rejected ends with the bind: what the plugin reads next
// it reads through the references of a bind that is new (StoredCredentials.forgetGrants).
func (pm *pluginManager) endCredential(id string, process credentialProcess) {
	if stored := pm.credentialBinds.stored; stored != nil {
		defer stored.forgetGrants(id)
	}
	if process.inProcess {
		return
	}
	process.client.Fence()
	process.credentials.Close()
	pm.credentialBinds.stopping.Add(1)
	go func() {
		defer pm.credentialBinds.stopping.Done()
		defer pm.containCredentialStop(id)
		process.stop()
	}()
}

// lose takes the bind of the plugin out of the holder as a bind that the host did not end, and says that it is recovering
// the plugin, in one step; it takes nothing, and says nothing, if the holder no longer has this very bind: the host ended
// it, and has replaced it, or has not.
func (b *credentialBinds) lose(id, generation string) (credentialProcess, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	process, held := b.processes[id]
	if !held || process.generation != generation {
		var none credentialProcess
		return none, false
	}
	delete(b.processes, id)
	if b.recovering == nil {
		b.recovering = make(map[string]string)
	}
	b.recovering[id] = generation
	return process, true
}

// recovered says that the recovery of the plugin for the bind it lost is over.
func (b *credentialBinds) recovered(id, generation string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.recovering[id] == generation {
		delete(b.recovering, id)
	}
}

// watchCredential is the goroutine of one bound process that waits for its bind to end, and ends with it: a plugin with no
// bind has none. It holds no lock while it waits for either of two things: the SDK saying that the bind ended (BindDone,
// which closes for the host's own fence and stop as for the plugin closing its callback connection, the loss of either
// connection of the bind and a changed agreement), and the close of the bind's registry, which every retirement of the host
// does.
//
// It does nothing when the host ended the bind, which is every stop, reload, shutdown and handled crash: retireCredential
// takes the bind out of the holder before it fences it, so the goroutine that the fence wakes finds the holder without it.
// When the bind ended and the holder still has this very bind, the host did not end it, and the plugin runs on with a bind
// that cannot be replaced: every start of its connections would fail until it is a new process. The bind is ended as the host
// would end it (endCredential), and the plugin is handed to recovery on a goroutine of its own, as the reports of a crash
// are, so that this one ends with the bind.
func (pm *pluginManager) watchCredential(id string, process credentialProcess) {
	select {
	case <-process.credentials.Done():
		return
	case <-process.client.BindDone():
	}
	lost, held := pm.credentialBinds.lose(id, process.generation)
	if !held {
		return
	}
	pm.endCredential(id, lost)
	pm.credentialDeclarationsChanged()
	go pm.recoverLostCredential(id, lost)
}

// recoverLostCredential hands a plugin whose bind was lost to the recovery that a crashed plugin gets: the one that the
// failed health probe of a live process takes (handleProbedCrash), which marks the plugin as recovering, reloads it after a
// backoff and counts the crash against its budget. A plugin whose recovery budget is spent is left as that recovery leaves
// it. The loss can come at any time of the plugin's life, so the hand-off waits for the lock that a load, a reload, an
// unload and a shutdown hold, and does nothing unless the process the bind was lost in is still the plugin's running one:
// a bind lost while the host stops, reloads or shuts the plugin down ends with that, and a plugin that the host has
// replaced is not recovered a second time. It holds no lock but the plugin's own, and not for the recovery.
func (pm *pluginManager) recoverLostCredential(id string, lost credentialProcess) {
	defer pm.credentialBinds.recovered(id, lost.generation)
	lock := pm.pluginOpsLock(id)
	lock.Lock()
	pm.recordsMu.RLock()
	record := pm.records[id]
	current := record != nil && record.Phase == lifecycle.PhaseRunning && sameProcess(record.Backend, lost.backend)
	pm.recordsMu.RUnlock()
	if !current {
		lock.Unlock()
		return
	}
	pm.logger.Errorw(pm.ctx, "credential bind lost", "pluginID", id, "reason", string(bindLost))
	pm.handlePluginCrash(id, &probedCrash{record: record, backend: lost.backend}, lock.Unlock)
}

// sameProcess reports whether two backends are the one process. A backend that cannot be compared is never taken for
// another, as everywhere the manager identifies a process by its backend.
func sameProcess(a, b plugintypes.PluginBackend) bool {
	return a != nil && reflect.TypeOf(a).Comparable() && a == b
}

// containCredentialStop keeps a panic in the stop of a retired bind from ending the host: the stop runs on a goroutine
// that no caller can recover. It records the fixed reason and nothing of what was raised.
func (pm *pluginManager) containCredentialStop(id string) {
	if recover() != nil {
		pm.logger.Errorw(pm.ctx, "credential bind stop failed", "pluginID", id, "reason", string(stopPanicked))
	}
}
