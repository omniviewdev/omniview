package plugin

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The bindings (credential_binding.go) with a real plugin process and the real resource controller: the plugin of
// credentialModeSources, the credentials that a user enters for it in a real store, and the attach, the start and the stop that
// a binding is applied by. The plugin's client takes its source when it starts and says, to the check of the connection, what
// that source serves (credential_attach_replace_child_test.go).

// bindingSettle is how long a test waits to see that something that has to wait for a start is still waiting.
const bindingSettle = 100 * time.Millisecond

// bindingHook is the manager as the controller's credential hook, with a look at each answer to the question that the
// controller asks before an attach, which is where a test makes a change of its own, as a window may at any moment, and a note of
// what each answer was. It is the manager itself that the wrapper embeds, so the manager's optional methods
// (resource.CredentialBinder) are the controller's to find, which a wrapper of the interface (observedSources) would hide.
type bindingHook struct {
	*pluginManager
	mu      sync.Mutex
	after   func(connection string)
	answers []resource.CredentialAttachment
	// probe, when it is set, is told when the question and the attach are being answered, which is under the registration of the
	// start that asks them.
	probe *registrationProbe
}

func (h *bindingHook) CredentialSourcesAttachment(pluginID, connectionID string, epoch uint64) resource.CredentialAttachment {
	if h.probe != nil {
		defer h.probe.registered()()
	}
	answer := h.pluginManager.CredentialSourcesAttachment(pluginID, connectionID, epoch)
	h.mu.Lock()
	h.answers = append(h.answers, answer)
	after := h.after
	h.mu.Unlock()
	if after != nil {
		after(connectionID)
	}
	return answer
}

func (h *bindingHook) AttachCredentialSources(ctx context.Context, pluginID, connectionID string, epoch uint64) error {
	if h.probe != nil {
		defer h.probe.registered()()
	}
	return h.pluginManager.AttachCredentialSources(ctx, pluginID, connectionID, epoch)
}

func (h *bindingHook) afterTheQuestion(after func(connection string)) {
	h.mu.Lock()
	h.after = after
	h.mu.Unlock()
}

// asked is the answers to the question so far, in order.
func (h *bindingHook) asked() []resource.CredentialAttachment {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.answers)
}

// bindingChain is the chain of an attachChain over a real store: the manager's credential records are over the store of a state
// root that outlives the manager, so that a test can start the host again over the same files.
type bindingChain struct {
	*attachChain
	cf        *credentialStoreFixture
	questions *bindingHook
	// ambient says that the plugin is the one that falls back to what it finds itself (credential_binding_ambient_child_test.go).
	ambient bool
	// records is the manager's credential records, and probe, when it is set, is told of every store they are asked for.
	records *CredentialRecords
	probe   *registrationProbe

	// custody and held are what the host's records open and hold: the store while it can be used, and a store opened anew for
	// each attempt when it cannot. front is the hook of a test in front of held.
	mu      sync.Mutex
	custody keycustody.Custody
	held    *credentialstore.Store
	front   *hookedStore
}

func newBindingChain(t *testing.T) *bindingChain {
	t.Helper()
	return newLoadedBindingChain(t, false)
}

// newLoadedBindingChain is newUnloadedBindingChainOf with the plugin loaded.
func newLoadedBindingChain(t *testing.T, ambient bool) *bindingChain {
	t.Helper()
	c := newUnloadedBindingChainOf(t, ambient)
	c.load()
	c.adopt()
	return c
}

// newUnloadedBindingChain is the host and the plugin installed with a manifest that declares the credential and the resource
// capability, and not loaded.
func newUnloadedBindingChain(t *testing.T) *bindingChain {
	t.Helper()
	return newUnloadedBindingChainOf(t, false)
}

func newUnloadedBindingChainOf(t *testing.T, ambient bool) *bindingChain {
	t.Helper()
	return newUnloadedBindingChainWith(t, ambient, nil)
}

// newUnloadedBindingChainWith is newUnloadedBindingChainOf for a host whose key custody is the one given, which is the fixture's own
// when it is nil. The state root has no file of the store.
func newUnloadedBindingChainWith(t *testing.T, ambient bool, custody keycustody.Custody) *bindingChain {
	t.Helper()
	c := newWiredBindingChain(t, ambient, custody)
	if ambient {
		c.pids = installCredentialAmbientPlugin(t, c.pm)
	} else {
		c.pids = installCredentialPlugin(t, c.pm, credentialModeSources, credential.PluginID, "resource")
	}
	t.Setenv(credentialChildCreatedEnv, c.created)
	return c
}

func newWiredBindingChain(t *testing.T, ambient bool, custody keycustody.Custody) *bindingChain {
	t.Helper()
	cf := newCredentialStoreFixtureFor(t)
	store := cf.store
	if custody == nil {
		custody = cf.custody
	} else {
		store = cf.open(t, custody)
	}
	c := &bindingChain{attachChain: &attachChain{t: t}, cf: cf, ambient: ambient}
	c.wire(cf.pm, store, custody)
	c.created = filepath.Join(t.TempDir(), "created")
	return c
}

// wire is what the application does with a manager and the controller it is given (newUnloadedAttachChain does it with a lease
// book): the controller takes the manager as its credential hook, and the manager's credential records are over the store.
func (c *bindingChain) wire(pm *pluginManager, store *credentialstore.Store, custody keycustody.Custody) {
	t := c.t
	t.Helper()
	pm.ctx = t.Context()
	c.pm = pm
	c.setHeld(store, custody)
	ctrl := resource.NewController(pm.logger, nil, c.cf.svc.PluginStore, nil)
	ctrl.Run(t.Context())
	t.Cleanup(func() {
		if service, ok := ctrl.(interface{ ServiceShutdown() error }); ok {
			_ = service.ServiceShutdown()
		}
	})
	c.ctrl = ctrl
	pm.connfullControllers[capability.Resource] = ctrl
	pm.configureCredentialSources(ctrl)
	if source, ok := ctrl.(interface {
		SetFatalTransportCallback(func(string, plugintypes.PluginBackend, func(func()) bool))
	}); ok {
		source.SetFatalTransportCallback(pm.markFatalSourceTransport)
	}
	c.questions = &bindingHook{pluginManager: pm, probe: c.probe}
	c.setHook(c.questions)
	c.records = recordsOver(pm.stateRoot, c.storeFor, custody.Kind(), pm.logger)
	pm.AddUninstallObserver(c.records)
	pm.SetCredentialRecords(c.records)
	t.Cleanup(func() {
		if t.Failed() {
			for _, record := range c.cf.sink.Records() {
				t.Logf("log: %s %v", record.Message, record.Fields)
			}
		}
	})
}

// setHeld makes store the one that the host's records hold, with the custody it was opened with.
func (c *bindingChain) setHeld(store *credentialstore.Store, custody keycustody.Custody) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.custody, c.held, c.front = custody, store, &hookedStore{Store: store}
}

func (c *bindingChain) storeFor(ctx context.Context) (recordStore, error) {
	c.mu.Lock()
	held, custody, front, probe := c.held, c.custody, c.front, c.probe
	c.mu.Unlock()
	if probe != nil {
		probe.storeCall()
	}
	if state := held.State(); state == credentialstore.Empty || state == credentialstore.Ready {
		return front, nil
	}
	store, err := credentialstore.Open(ctx, c.pm.stateRoot, custody, time.Now)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// hooks is the hook of a test in front of the store that the host holds.
func (c *bindingChain) hooks() *hookedStore {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.front
}

// lock makes the store that the host holds one that cannot be used, as it is when the key custody has no key, and returns what
// puts it right.
func (c *bindingChain) lock() func() {
	c.t.Helper()
	locked, err := credentialstore.Open(c.t.Context(), c.pm.stateRoot, keycustody.Unavailable{}, time.Now)
	require.NoError(c.t, err)
	require.Equal(c.t, credentialstore.LockedNoCustody, locked.State())
	c.mu.Lock()
	previous, custody := c.held, c.custody
	c.mu.Unlock()
	c.setHeld(locked, keycustody.Unavailable{})
	return func() { c.setHeld(previous, custody) }
}

// restart is the host started again over the same state root and the same plugin: the manager, the controller and the plugin's
// process are new, the store is opened again and nothing is in memory. The chain it returns has the plugin loaded.
func (c *bindingChain) restart() *bindingChain {
	return c.restartWith(c.cf.custody)
}

// restartWith is restart for a host whose key custody is the one given: a custody that is unavailable is a host that cannot read
// the store file that an earlier run made.
func (c *bindingChain) restartWith(custody keycustody.Custody) *bindingChain {
	t := c.t
	t.Helper()
	require.NoError(t, c.pm.UnloadPlugin(credentialPluginID))
	c.pm.credentialBinds.stopping.Wait()
	fresh := newTestManager(t)
	fresh.stateRoot, fresh.pluginsRoot = c.pm.stateRoot, c.pm.pluginsRoot
	fresh.pidTracker = NewPIDTracker(c.pm.stateRoot)
	fresh.logger = c.pm.logger
	next := &bindingChain{
		attachChain: &attachChain{t: t, pids: c.pids, created: c.created},
		cf:          c.cf,
		ambient:     c.ambient,
		probe:       c.probe,
	}
	next.wire(fresh, c.cf.open(t, custody), custody)
	next.load()
	next.adopt()
	return next
}

// enter is a credential that the user enters for the plugin: a token of the type that the plugin's slot takes.
func (c *bindingChain) enter(secret string) credentialhost.CredentialID {
	c.t.Helper()
	id, err := c.pm.StoredCredentials().Create(c.t.Context(), NewCredential{
		Type: tokenOf(credentialPluginID), Label: "the token", Material: tokenMaterial(secret),
	})
	require.NoError(c.t, err)
	return id
}

// set binds the credential to the slot of the connection, for the connection's next start, and requires that it is saved.
func (c *bindingChain) set(connection string, id credentialhost.CredentialID) {
	c.t.Helper()
	outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, connection, api, id, BindingApplyAtNextStart)
	require.NoError(c.t, err)
	require.Equal(c.t, BindingSavedForNextStart, outcome.Applied)
}

func (c *bindingChain) bindings(connection string) []CredentialBinding {
	c.t.Helper()
	listed, err := c.pm.CredentialBindings(c.hostContext(), credentialPluginID, connection)
	require.NoError(c.t, err)
	return listed
}

func (c *bindingChain) boundTo(connection string, id credentialhost.CredentialID) []CredentialBinding {
	return []CredentialBinding{{Plugin: credentialPluginID, Connection: connection, Slot: api, Credential: id}}
}

// loadWithFailingDiscovery loads the plugin with a discovery that fails while the file that it returns exists.
func (c *bindingChain) loadWithFailingDiscovery() string {
	c.t.Helper()
	fails := filepath.Join(c.t.TempDir(), "discovery-fails")
	c.t.Setenv(credentialChildLoadFailsEnv, fails)
	c.load()
	c.adopt()
	return fails
}

// failStops puts a backend in front of the plugin's that fails the stop of a connection while the flag that this returns is set.
// It is called before the plugin is loaded.
func (c *bindingChain) failStops() *atomic.Bool {
	fail := &atomic.Bool{}
	pm := c.pm
	pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		// createBackend asks the factory first, so the process is made with the factory out of the way.
		factory := pm.backendFactory
		pm.backendFactory = nil
		defer func() { pm.backendFactory = factory }()
		backend, err := pm.createBackend(meta.ID, meta, location)
		if err != nil {
			return nil, err
		}
		return &stopFailingBackend{PluginBackend: backend, fail: fail}, nil
	}
	return fail
}

// stopFailingBackend is the plugin's backend whose resource client does not stop a connection while fail is set, as a client
// whose plugin cannot be reached does not. Everything else is the plugin's.
type stopFailingBackend struct {
	plugintypes.PluginBackend
	fail *atomic.Bool
}

func (b *stopFailingBackend) DetectCapabilities() ([]string, error) {
	detector, ok := b.PluginBackend.(plugintypes.CapabilityDetector)
	if !ok {
		return nil, errors.New("the process's backend does not detect capabilities")
	}
	return detector.DetectCapabilities()
}

func (b *stopFailingBackend) Dispense(name string) (interface{}, error) {
	dispensed, err := b.PluginBackend.Dispense(name)
	if err != nil || name != resource.PluginName {
		return dispensed, err
	}
	client, ok := dispensed.(*resourceplugin.Client)
	if !ok {
		return nil, errors.New("the resource client is not the host's")
	}
	return &stopFailingClient{Client: client, fail: b.fail}, nil
}

type stopFailingClient struct {
	*resourceplugin.Client
	fail *atomic.Bool
}

func (c *stopFailingClient) StopConnection(ctx context.Context, id string) (sdktypes.Connection, error) {
	if c.fail.Load() {
		return sdktypes.Connection{}, resourcev2.NewError("UNAVAILABLE", "The plugin cannot be reached.")
	}
	return c.Client.StopConnection(ctx, id)
}

// A credential that a user entered is bound to the slot of a connection, and the connection is started: the plugin's client
// takes the credential through the reference of its source and reads it at the revision it has, and a replacement is read at its
// revision without a restart. Clearing the binding of a connection that runs, applied at once, stops the client and starts
// another that is told that no credential is configured, which is the start that fails with a credential that is required. A
// binding outlives the host: the next run of it reads the binding, and the next start attaches it to a client that reads the
// credential as the user left it.
func TestAStoredCredentialIsBoundServedFollowedThroughItsReplacementsClearedAndKeptThroughARestartOfTheHost(t *testing.T) {
	c := newBindingChain(t)
	require.NotNil(t, c.pm.credentialBinds.changes, "the manager orders the changes of bindings with the controller's starts and stops")
	ctx := c.hostContext()
	id := c.enter("secret-1")

	outcome, err := c.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, id, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil}, outcome,
		"the connection is not running, so it takes its binding when it is started")

	require.NoError(t, c.start("conn-1"))
	attached := c.observer.attaches()
	require.Len(t, attached, 1)
	require.Equal(t, []string{api}, attached[0].slots)
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "the plugin's client takes the credential through its reference")

	revision, err := c.pm.StoredCredentials().Replace(ctx, id, tokenMaterial("secret-2"))
	require.NoError(t, err)
	require.EqualValues(t, 2, revision)
	require.Equal(t, "ok:2:"+digestOf("secret-2"), c.check("conn-1"), "the client reads the replacement through its source")
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "and it was not restarted for it")
	require.Len(t, c.observer.attaches(), 1)

	outcome, err = c.pm.ClearCredentialBinding(ctx, credentialPluginID, "conn-1", api, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingRestarted, outcome.Applied, "the connection ran, and was stopped and started again")
	requireCode(t, "UNAUTHORIZED", outcome.Restart)
	require.Equal(t, []string{"conn-1=ok", "conn-1=err:credential-required"}, c.plugin(),
		"the plugin made a second client, and its slot has no credential")
	attached = c.observer.attaches()
	require.Len(t, attached, 2)
	require.Empty(t, attached[1].slots, "the set that was attached holds no source")
	require.False(t, c.served(attached[0].refs[0]), "and the reference of the old set is dead")
	require.Empty(t, c.bindings(""))

	outcome, err = c.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, id, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingSavedForNextStart, outcome.Applied, "a connection whose start failed is not running: it takes the binding at its next start")

	next := c.restart()
	require.Equal(t, c.boundTo("conn-1", id), next.bindings(""), "the binding is kept by the host that was started again")
	require.NoError(t, next.start("conn-1"))
	require.Equal(t, "ok:2:"+digestOf("secret-2"), next.check("conn-1"), "and its next start attaches it: the plugin reads the credential as the user left it")
	require.Equal(t, []string{"conn-1=ok", "conn-1=err:credential-required", "conn-1=ok"}, next.plugin())
}

// A change of a binding that comes between the question that a start asks of the host (is the connection's set current?) and
// the attach that follows it waits for the start. The start attaches nothing: its set is current. The change then restarts the
// connection, and the plugin has no client when the new set reaches it. A change that landed in the middle of the start would
// reach a client that is running, whose sources the replacement ends: it would say connected and serve a source that is gone.
func TestABindingChangedBetweenTheQuestionAndTheAttachOfAStartWaitsForItAndLeavesNoClientOnARetiredSource(t *testing.T) {
	c := newBindingChain(t)
	ctx := c.hostContext()
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
	atAttach := c.readinessAtAttach()

	var result BindingOutcome
	var resultErr error
	done := make(chan struct{})
	var landedInside atomic.Bool
	var once sync.Once
	c.questions.afterTheQuestion(func(connection string) {
		once.Do(func() {
			go func() {
				result, resultErr = c.pm.SetCredentialBinding(ctx, credentialPluginID, connection, api, two, BindingApplyNow)
				close(done)
			}()
			select {
			case <-done:
				landedInside.Store(true)
			case <-time.After(bindingSettle):
			}
		})
	})

	require.NoError(t, c.start("conn-1"), "the start goes on as it was admitted: its set is current")
	require.False(t, landedInside.Load(), "the change did not land inside the start")
	select {
	case <-done:
		require.FailNow(t, "the change was made before the start that it waited for was over")
	default:
	}
	receive(t, done, "the change that waited for the start")

	require.NoError(t, resultErr)
	require.Equal(t, BindingOutcome{Applied: BindingRestarted, Restart: nil}, result, "it found the connection running, and restarted it")
	attached := c.observer.attaches()
	require.Len(t, attached, 2, "the start attached nothing, and the change attached the new set once")
	require.Equal(t, []sdktypes.ConnectionStatusCode{sdktypes.ConnectionStatusDisconnected}, *atAttach,
		"the plugin had no client when the new set reached it")
	require.False(t, c.served(first.refs[0]))
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"), "the client that runs serves the new credential")
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())
}

// What is saved for the next start leaves a client that runs as it is, and the next start of the connection, whoever makes it,
// replaces the set: it stops the client first. A change that is already made is no change, and restarts nothing.
func TestABindingSavedForTheNextStartLeavesTheClientAndTheNextStartReplacesItsSet(t *testing.T) {
	c := newBindingChain(t)
	ctx := c.hostContext()
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	atAttach := c.readinessAtAttach()

	c.set("conn-1", two)

	require.Len(t, c.observer.attaches(), 1, "nothing was attached")
	require.True(t, c.served(first.refs[0]), "the set of the running client is served as it was")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "and the client keeps its credential")
	require.Equal(t, []string{"conn-1=ok"}, c.plugin())

	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.Equal(t, []sdktypes.ConnectionStatusCode{sdktypes.ConnectionStatusDisconnected}, *atAttach, "the client was stopped first")
	require.False(t, c.served(first.refs[0]))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"))
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())

	outcome, err := c.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, two, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingOutcome{Applied: BindingUnchanged, Restart: nil}, outcome)
	require.Len(t, c.observer.attaches(), 2, "a binding that was as asked restarts nothing")
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())
}

// A restart that the stop of the connection fails is a binding that is saved and a client that runs as it did: nothing was
// attached, the outcome says why, and the next start stops the client and attaches the set of the binding.
func TestABindingAppliedNowToAConnectionWhoseStopFailsIsSavedAndTheNextStartReplacesItsSet(t *testing.T) {
	c := newUnloadedBindingChain(t)
	fail := c.failStops()
	c.load()
	c.adopt()
	ctx := c.hostContext()
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]

	fail.Store(true)
	outcome, err := c.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, two, BindingApplyNow)

	require.NoError(t, err, "the binding is saved")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied, "and the connection did not take it")
	requireCode(t, "UNAVAILABLE", outcome.Restart)
	require.Equal(t, c.boundTo("conn-1", two), c.bindings("conn-1"))
	require.Len(t, c.observer.attaches(), 1, "the set of the new binding was not attached while the client ran")
	require.True(t, c.served(first.refs[0]))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "and the client runs on the credential it had")

	fail.Store(false)
	require.NoError(t, c.start("conn-1"))
	require.Len(t, c.observer.attaches(), 2)
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"), "the start that follows applies the binding")
}

// The bindings of a connection that the controller removed are removed with it, and a connection created again under its ID
// starts with none: it is attached an empty set, and is told, as any connection is that nothing is bound to, that no credential
// is configured. The bindings of the plugin's other connections are not touched.
func TestTheBindingsOfAConnectionTheControllerRemovedAreRemovedAndTheOnesOfOthersAreNot(t *testing.T) {
	c := newBindingChain(t)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	c.set("conn-2", two)
	require.NoError(t, c.start("conn-1"))

	require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"))

	require.Empty(t, c.bindings("conn-1"))
	require.Equal(t, c.boundTo("conn-2", two), c.bindings(""))
	_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)
	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.Empty(t, attached[1].slots, "the connection that was created again was attached no source")
	require.Equal(t, []string{"conn-1=ok", "conn-1=err:credential-required"}, c.plugin())
}

// A start of a connection that the controller does not list is attached when a binding is held for it, and a binding that the
// host cannot serve fails the start, as it does for a connection that is listed: the start does not go on to a plugin that holds
// the set that the connection had. A connection that nobody lists and nothing binds is left to the plugin, as it always was.
func TestAStartOfAConnectionTheListLostFailsClosedForABindingTheHostCannotServe(t *testing.T) {
	c := newUnloadedBindingChain(t)
	fails := c.loadWithFailingDiscovery()
	one := c.enter("secret-1")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
	failDiscovery(t, fails)
	require.Error(t, c.loadConnections(), "the discovery fails")
	require.Zero(t, c.listed(), "and the controller lists nothing")
	// A binding of a slot that the plugin does not declare, as a table that the API did not write (or a plugin that was updated)
	// can hold: a set that the host cannot attach: the binding names a credential that its slot does not take, so it is told as a credential
	// that cannot be used, and not as the sign-in of a connection that binds nothing.
	c.bind("conn-1", map[string]credentialhost.CredentialID{"undeclared": one})

	requireCode(t, "CREDENTIAL_UNUSABLE", c.start("conn-1"))

	require.Len(t, c.observer.attaches(), 1, "the start attached nothing")
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "and the plugin was not asked to start a client")
	requireCode(t, "NOT_FOUND", c.start("ghost"))
	require.Len(t, c.observer.attaches(), 1, "a connection that nobody lists and nothing binds is the plugin's, as it was")
}

// A credential that was deleted fails the start of a connection that is bound to it, whether the connection's set is current or
// not, and a store that cannot be read does the same for a bound connection and for no other: a connection that is not bound to
// anything is attached what it always was. What the user sees is a start that failed because credentials are required.
func TestAStartOfABoundConnectionIsRefusedWhenItsCredentialIsGoneOrTheStoreIsLockedAndAnUnboundOneIsAttachedAsItWas(t *testing.T) {
	c := newBindingChain(t)
	ctx := c.hostContext()
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	c.set("conn-2", two)
	require.NoError(t, c.start("conn-1"))
	require.NoError(t, c.start("conn-2"))

	require.NoError(t, c.pm.StoredCredentials().Delete(ctx, two))
	// The connection's binding is held and its credential is gone, so the credential is what is at fault: the start is told in the class
	// that sends the person to the credential, and not as the sign-in that a plugin that lost its bind is (UNAUTHORIZED, below).
	requireCode(t, "CREDENTIAL_UNUSABLE", c.start("conn-2"))
	require.Len(t, c.observer.attaches(), 2, "a credential that is gone: nothing was attached, though the set is the one that runs")
	require.Equal(t, c.boundTo("conn-2", two), c.bindings("conn-2"), "and the binding is kept for the user to see and change")
	require.Equal(t, []string{"conn-1=ok", "conn-2=ok"}, c.plugin())

	require.NoError(t, c.stop("conn-1"))
	unlock := c.lock()
	requireCode(t, "CREDENTIAL_STORE_UNREADABLE", c.start("conn-1"))
	require.Len(t, c.observer.attaches(), 2, "a store that is locked: the bound connection was attached nothing")
	requireCode(t, "UNAUTHORIZED", c.start("conn-3"))
	attached := c.observer.attaches()
	require.Len(t, attached, 3, "and a connection bound to nothing was attached its set, which is empty, as before")
	require.Equal(t, "conn-3", attached[2].connection)
	require.Empty(t, attached[2].slots)
	unlock()

	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "the store usable again, the connection takes its binding")
}
