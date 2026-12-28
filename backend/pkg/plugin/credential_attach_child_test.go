package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The whole chain with a real plugin process: the resource controller of the host, the plugin manager that hooks it, and the
// plugin of credentialModeSources (a process of the child of credential_bind_child_test.go that declares one slot and runs a
// resource provider whose managed client takes the slot's source when it starts), loaded through the manager's own load and
// bound through the loader's own createBackend. A connection is started through the controller, as a window starts it, so
// that what the plugin sees of the start is what it sees in production: the attach of the SDK's client, then the start of its
// provider. The plugin writes down, for each client it creates, what its slot's source was; and the host asks it, through the
// check of the connection, what the client's source serves.

// attachObserver is the SDK's client of the bind with a record of the attaches it was asked, and a way for a test to stand
// between the host and the plugin: around, when set, makes the call, and is given the real one.
type attachObserver struct {
	credentialClient
	mu     sync.Mutex
	seen   []credentialAttached
	around func(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef, forward func() error) error
}

func (o *attachObserver) AttachSources(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef) error {
	o.mu.Lock()
	o.seen = append(o.seen, newCredentialAttached(connection, revision, sources))
	around := o.around
	o.mu.Unlock()
	forward := func() error { return o.credentialClient.AttachSources(ctx, connection, revision, sources) }
	if around != nil {
		return around(ctx, connection, revision, sources, forward)
	}
	return forward()
}

func (o *attachObserver) attaches() []credentialAttached {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]credentialAttached(nil), o.seen...)
}

func (o *attachObserver) arrange(around func(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef, forward func() error) error) {
	o.mu.Lock()
	o.around = around
	o.mu.Unlock()
}

// observedSources is the manager's credential hook with a look at what each revoke left behind when it returns, which is when
// the controller goes on to show the plugin the change. An observer stands in front of a bind before the first attach to it: the
// host starts what was on by itself once its plugin is up again, and that attach comes before a test can look at the bind.
type observedSources struct {
	resource.CredentialSources
	observe func()
	mu      sync.Mutex
	after   func(connections []string)
}

func (o *observedSources) AttachCredentialSources(ctx context.Context, plugin, connection string, epoch uint64) error {
	o.observe()
	return o.CredentialSources.AttachCredentialSources(ctx, plugin, connection, epoch)
}

func (o *observedSources) RevokeCredentialSources(plugin string, connections []string) {
	o.CredentialSources.RevokeCredentialSources(plugin, connections)
	o.mu.Lock()
	after := o.after
	o.mu.Unlock()
	if after != nil {
		after(connections)
	}
}

// attachChain is a loaded plugin of credentialModeSources and everything a test needs to see of it.
type attachChain struct {
	t       *testing.T
	pm      *pluginManager
	ctrl    resource.Controller
	hook    *observedSources
	book    *leaseBook
	pids    string
	created string
	events  *testRecordingEmitter
	logs    *managerRecordingBackend
	// sdk is the SDK's client of the bind, and observer stands in front of it.
	sdk      *credential.PluginClient
	observer *attachObserver
}

// newAttachChain loads the plugin with a manifest that declares the credential capability, which binds it.
func newAttachChain(t *testing.T) *attachChain {
	t.Helper()
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.load()
	c.adopt()
	return c
}

// newUnloadedAttachChain is the host and the plugin installed with a manifest that declares the capabilities named, and not
// loaded. The process is the same whatever the manifest says, and serves the credential capability.
func newUnloadedAttachChain(t *testing.T, declared ...string) *attachChain {
	t.Helper()
	pm, svc := newTestManagerWithState(t)
	pm.ctx = t.Context()
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder
	logs := newManagerRecordingBackend()
	pm.logger = logging.New(logging.Config{Name: "omniview", Backend: logs, Level: logging.NewLevelController(logging.LevelDebug)})
	c := &attachChain{t: t, pm: pm, book: newLeaseBook(), events: recorder, logs: logs}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the manager's log:\n%s", strings.Join(logs.rendered(), "\n"))
		}
	})
	c.book.set("cred-1", 1, "handle-1", "material-1")
	c.book.set("cred-2", 1, "handle-2", "material-2")
	pm.credentialBinds.source = c.book

	c.ctrl = resource.NewController(pm.logger, nil, svc.PluginStore, nil)
	c.ctrl.Run(t.Context())
	t.Cleanup(func() {
		if service, ok := c.ctrl.(interface{ ServiceShutdown() error }); ok {
			_ = service.ServiceShutdown()
		}
	})
	pm.connfullControllers[capability.Resource] = c.ctrl
	// What NewManager does for the controller it is given.
	pm.configureCredentialSources(c.ctrl)
	if source, ok := c.ctrl.(interface {
		SetFatalTransportCallback(func(string, plugintypes.PluginBackend, func(func()) bool))
	}); ok {
		source.SetFatalTransportCallback(pm.markFatalSourceTransport)
	}
	c.hook = &observedSources{CredentialSources: pm, observe: func() { c.observe() }}
	hooked, ok := c.ctrl.(interface {
		SetCredentialSources(resource.CredentialSources)
	})
	require.True(t, ok, "the controller takes the manager's credential hook")
	hooked.SetCredentialSources(c.hook)

	c.pids = installCredentialPlugin(t, pm, credentialModeSources, declared...)
	c.created = filepath.Join(t.TempDir(), "created")
	t.Setenv(credentialChildResultEnv, filepath.Join(t.TempDir(), "results"))
	t.Setenv(credentialChildCreatedEnv, c.created)
	return c
}

func (c *attachChain) load() {
	c.t.Helper()
	loadCredentialPlugin(c.t, c.pm)
}

// observe puts an observer in front of the bind of the plugin as it is now, unless one stands there. Nil: there is no bind.
func (c *attachChain) observe() *attachObserver {
	c.pm.credentialBinds.mu.Lock()
	defer c.pm.credentialBinds.mu.Unlock()
	process, bound := c.pm.credentialBinds.processes[credentialPluginID]
	if !bound {
		return nil
	}
	observer, stands := process.client.(*attachObserver)
	if !stands {
		observer = &attachObserver{credentialClient: process.client}
		process.client = observer
		c.pm.credentialBinds.processes[credentialPluginID] = process
	}
	return observer
}

// adopt takes the bind of the plugin as it is now: the SDK's client of it, and the observer that stands in front of it.
func (c *attachChain) adopt() {
	c.t.Helper()
	c.observer = c.observe()
	require.NotNil(c.t, c.observer, "the plugin is bound")
	sdk, ok := c.observer.credentialClient.(*credential.PluginClient)
	require.True(c.t, ok, "the client of a bind that was made with a process is the SDK's")
	c.sdk = sdk
}

func (c *attachChain) setHook(sources resource.CredentialSources) {
	c.t.Helper()
	hooked, ok := c.ctrl.(interface {
		SetCredentialSources(resource.CredentialSources)
	})
	require.True(c.t, ok, "the controller takes the manager's credential hook")
	hooked.SetCredentialSources(sources)
}

// skipCrashRecovery skips a test that waits for a crashed plugin to be recovered, which the health checker does after a
// backoff of two seconds.
func skipCrashRecovery(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow: a crashed plugin is recovered after the backoff of the health checker, two seconds")
	}
}

// recoverable wires the chain as main.go wires the host: a crash that the controller finds is told to the manager, which has
// the health checker that recovers a plugin that crashed.
func (c *attachChain) recoverable() {
	c.t.Helper()
	c.ctrl.SetCrashCallback(c.pm.HandlePluginCrash)
	c.pm.Run(c.t.Context())
}

// pluginFacts is what the manager's record of the plugin says now.
type pluginFacts struct {
	phase     lifecycle.PluginPhase
	lastError string
	backend   plugintypes.PluginBackend
}

// record is what the manager's record of the plugin says now. A plugin that has none, as one that is between its unload and
// its load is, says nothing: no phase and no process.
func (c *attachChain) record() pluginFacts {
	c.pm.recordsMu.RLock()
	defer c.pm.recordsMu.RUnlock()
	record := c.pm.records[credentialPluginID]
	if record == nil {
		return pluginFacts{phase: "", lastError: "", backend: nil}
	}
	return pluginFacts{phase: record.Phase, lastError: record.LastError, backend: record.Backend}
}

// kill ends the process of the plugin the way a crash does, and waits until the host's own handle on that process says that it
// is gone. The record is not read after the kill: the host now finds a lost bind by itself, and the plugin may already be
// recovering, with another process or none, by the time anybody looks.
func (c *attachChain) kill() {
	c.t.Helper()
	pids := pidsIn(c.t, c.pids)
	require.NotEmpty(c.t, pids)
	killed := c.record().backend
	require.NotNil(c.t, killed, "the plugin has a process to kill")
	killProcess(pids[len(pids)-1])
	require.Eventually(c.t, func() bool { return killed.Exited() }, 30*time.Second, 5*time.Millisecond, "the process is gone")
}

// awaitDeadBind waits until the SDK's client of the bind answers that the bind is gone, which is what an attach is told once
// either side of the bind is: a process that was killed, a plugin that closed its side, a bind the host retired.
func (c *attachChain) awaitDeadBind() {
	c.t.Helper()
	var probe atomic.Uint64
	probe.Store(1000)
	require.Eventually(c.t, func() bool {
		ctx, cancel := context.WithTimeout(c.t.Context(), 5*time.Second)
		defer cancel()
		return status.Code(c.sdk.AttachSources(ctx, "probe", probe.Add(1), nil)) == codes.Unauthenticated
	}, 30*time.Second, 5*time.Millisecond, "the SDK's client of the bind answers that it is gone")
}

// lifecycleTrace is what the manager told the window of the plugin's life since the event from, and none of the text of it:
// each phase it passed through, why it stopped serving the window, and each event of a crash and of a recovery.
func (c *attachChain) lifecycleTrace(from int) []string {
	var trace []string
	for _, event := range c.events.getEvents()[from:] {
		switch payload := event.data[0].(type) {
		case StateChangePayload:
			trace = append(trace, fmt.Sprintf("state %s->%s", payload.From, payload.To))
		case UnloadedPayload:
			trace = append(trace, fmt.Sprintf("%s %s", event.event, payload.Cause))
		default:
			trace = append(trace, event.event)
		}
	}
	return trace
}

// crash is what the crash of a plugin came to: the class the start that came before the host found out failed with, what the
// manager said of the plugin's life from the kill, and how many processes the plugin had in all.
type crash struct {
	start    string
	life     []string
	restarts int
}

// holdExitReport holds what the host does of the next exit of the plugin's process, which it notices at once, so that a test can act before the host has found it
// out. noticed is closed when the host has noticed; release lets that report go on, and a report of anything else is not held. Set before the process is started.
func (c *attachChain) holdExitReport() (noticed <-chan struct{}, release func()) {
	found, free := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	c.pm.crashReported = func() {
		if held.CompareAndSwap(false, true) {
			close(found)
			<-free
		}
	}
	return found, sync.OnceFunc(func() { close(free) })
}

// crashBeforeTheHostFindsOut kills the process of the plugin and starts a connection straight after, then lets the host's own
// detector act (an operation on the plugin, which calls the controller's crash callback) and waits until the plugin is
// recovered. A plugin with no bind has not been found out when its start comes: what the host does of its exit is held (noticed; nil for a bound plugin). A bound plugin finds out by itself: the SDK's
// client of its bind answers that the bind is gone, which is how it answers for a dead process, and the goroutine of the host
// that waits for the bind (watchCredential) hands the plugin to recovery, so the start races it, and meets the bind or does not.
func (c *attachChain) crashBeforeTheHostFindsOut(noticed <-chan struct{}) crash {
	c.t.Helper()
	bound := noticed == nil
	from := len(c.events.getEvents())
	c.kill()
	if bound {
		c.awaitDeadBind()
	} else {
		<-noticed
	}
	var app *apperror.AppError
	startErr := c.start("conn-1")
	require.ErrorAs(c.t, startErr, &app)
	if !bound {
		require.Equal(c.t, lifecycle.PhaseRunning, c.record().phase, "the host has not found out")
	}

	_, checkErr := c.ctrl.CheckConnection(c.hostContext(), credentialPluginID, "conn-1")
	require.Error(c.t, checkErr)
	require.Eventually(c.t, func() bool {
		return slices.Contains(c.lifecycleTrace(from), EventRecovered)
	}, 60*time.Second, 10*time.Millisecond, "the plugin is recovered")

	require.Equal(c.t, lifecycle.PhaseRunning, c.record().phase)
	return crash{start: startClass(app), life: c.lifecycleTrace(from), restarts: len(pidsIn(c.t, c.pids))}
}

// startClass is how a failed start is told apart from another: by its code, or by its type when it has none, as the answer
// that a plugin is not found has none.
func startClass(app *apperror.AppError) string {
	if app.Code != "" {
		return app.Code
	}
	return app.Type
}

func (c *attachChain) bind(connection string, slots map[string]credentialhost.CredentialID) {
	c.t.Helper()
	(&attachFixture{t: c.t, pm: c.pm}).bind(connection, slots)
}

func (c *attachChain) generation() *credentialhost.Generation {
	return requireBoundCredential(c.t, c.pm, credentialPluginID).credentials
}

func (c *attachChain) served(ref []byte) bool {
	lease, err := c.generation().Get(c.t.Context(), ref, nil)
	lease.Wipe()
	return err == nil
}

func (c *attachChain) hostContext() context.Context {
	return invocation.HostContext(context.Background())
}

func (c *attachChain) start(connection string) error {
	_, err := c.ctrl.StartConnection(resource.ByPress(c.hostContext()), credentialPluginID, connection)
	return err
}

func (c *attachChain) stop(connection string) error {
	_, err := c.ctrl.StopConnection(c.hostContext(), credentialPluginID, connection)
	return err
}

// check is what the plugin's client serves through its source, as the plugin says it: "ok", the revision and a digest of
// the material, or "err:" and the class.
func (c *attachChain) check(connection string) string {
	c.t.Helper()
	status, err := c.ctrl.CheckConnection(c.hostContext(), credentialPluginID, connection)
	require.NoError(c.t, err)
	return status.Details
}

// provider is the plugin's connection lifecycle as the controller holds it, which a test asks for what the controller would not:
// a start that has no hook.
func (c *attachChain) provider() resourcev2.ConnectionLifecycle {
	c.t.Helper()
	c.pm.recordsMu.RLock()
	backend := c.pm.records[credentialPluginID].Backend
	c.pm.recordsMu.RUnlock()
	raw, err := backend.Dispense(resource.PluginName)
	require.NoError(c.t, err)
	connections, ok := raw.(resourcev2.ConnectionLifecycle)
	require.True(c.t, ok)
	return connections
}

// plugin is what the plugin wrote down of the clients it created, in order, and what the host wrote beside it.
func (c *attachChain) plugin() []string {
	c.t.Helper()
	text, err := os.ReadFile(c.created)
	if os.IsNotExist(err) || len(text) == 0 {
		return nil
	}
	require.NoError(c.t, err)
	return strings.Split(strings.TrimSpace(string(text)), "\n")
}

// note writes a line beside the plugin's own, so that the order of what the host did and what the plugin saw is the order of
// the file.
func (c *attachChain) note(line string) {
	c.t.Helper()
	handle, err := os.OpenFile(c.created, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(c.t, err)
	_, err = fmt.Fprintln(handle, line)
	require.NoError(c.t, errors.Join(err, handle.Close()))
}

// acknowledge notes each attach the plugin acknowledged, as the host learns of it.
func (c *attachChain) acknowledge(_ context.Context, connection string, revision uint64, _ []credential.SourceRef, forward func() error) error {
	err := forward()
	if err == nil {
		c.note(fmt.Sprintf("acknowledged %s %d", connection, revision))
	}
	return err
}

// requireCode requires that err is a failure of the host's resource boundary of the class code.
func requireCode(t *testing.T, code string, err error) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, code, app.Code)
}

func TestTheSourcesAreAttachedAndAcknowledgedBeforeTheStartReachesTheRealPlugin(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	c.observer.arrange(c.acknowledge)

	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 1)
	require.Equal(t, credentialAttached{connection: "conn-1", revision: 1, slots: []string{api}, refs: attached[0].refs}, attached[0])
	require.Equal(t, []string{"acknowledged conn-1 1", "conn-1=ok"}, c.plugin(),
		"the plugin acknowledged the set, and then created its client, which found its source in it")
	require.True(t, c.served(attached[0].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the plugin is served through it")

	// The controls. A start of the plugin's provider that the host did not attach finds no source; and a connection that is
	// bound to nothing is attached the empty set, which the plugin acknowledges before its start fails as an unauthorized one.
	_, err := c.provider().StartConnection(c.hostContext(), "conn-3")
	require.Error(t, err)
	require.Equal(t, "UNAUTHORIZED", resourcev2.ErrorCode(err))
	err = c.start("conn-2")
	requireCode(t, "UNAUTHORIZED", err)
	require.Equal(t, []string{
		"acknowledged conn-1 1", "conn-1=ok", "conn-3=err:credential-required", "acknowledged conn-2 1", "conn-2=err:credential-required",
	}, c.plugin())
	states, err := c.ctrl.GetAllConnectionStates(c.hostContext())
	require.NoError(t, err)
	for _, state := range states[credentialPluginID] {
		if state.Connection.ID == "conn-2" {
			require.Equal(t, sdktypes.ConnectionStatusFailed, state.Readiness)
			require.NotNil(t, state.ReadinessError)
			require.Equal(t, "UNAUTHORIZED", state.ReadinessError.Code, "the failure is the one every unauthorized start has")
		}
	}
}

// A start of a connection that is running attaches nothing, so that the client that is running keeps its source (replacing
// the set would end it: the agents' relay starts a connection for every call it makes). A stop moves the epoch: the first
// start after it attaches a set of fresh references.
func TestAStartOfARunningConnectionLeavesItsClientItsSourceAndTheFirstStartAfterAStopReplacesTheSet(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]

	require.NoError(t, c.start("conn-1"))
	require.NoError(t, c.start("conn-1"))

	require.Len(t, c.observer.attaches(), 1, "a start of a running connection attaches nothing")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the client that is running still has its source")

	require.NoError(t, c.stop("conn-1"))
	require.True(t, c.served(first.refs[0]), "a plain stop revokes nothing")
	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision)
	require.NotEqual(t, first.refs[0], attached[1].refs[0])
	require.False(t, c.served(first.refs[0]), "the set that was attached before the stop is revoked by the one that replaces it")
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "the new client has the new set")
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())
}

// An attach that does not end ends the start at the caller's context or at the host's deadline, whichever comes first, with
// the plugin told nothing. Its references are revoked and its revision is spent: the next start attaches a greater one, and
// the plugin serves that.
func TestAnAttachThatDoesNotEndFailsTheStartAndTheNextStartAttachesAGreaterRevision(t *testing.T) {
	// parked is the plugin's silence: the attach is in its hands until its context ends. entered is closed when it is. stuck is
	// set when the backstop of the test ended it, which a host that sets no deadline of its own leaves to it.
	var stuck atomic.Bool
	parked := func(entered chan struct{}) func(context.Context, string, uint64, []credential.SourceRef, func() error) error {
		var once sync.Once
		return func(ctx context.Context, _ string, _ uint64, _ []credential.SourceRef, _ func() error) error {
			once.Do(func() { close(entered) })
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
				stuck.Store(true)
				return errors.New("the attach was never ended")
			}
		}
	}
	// afterwards is what holds whichever way the attach ended.
	afterwards := func(t *testing.T, c *attachChain) {
		t.Helper()
		require.False(t, stuck.Load(), "the attach ended with its context, and no backstop was needed")
		require.Empty(t, c.plugin(), "the start never reached the plugin")
		failed := c.observer.attaches()
		require.Len(t, failed, 1)
		require.False(t, c.served(failed[0].refs[0]), "what was attached may have been applied: its references are revoked")

		c.pm.credentialBinds.mu.Lock()
		c.pm.credentialBinds.timeout = 0
		c.pm.credentialBinds.mu.Unlock()
		c.observer.arrange(nil)
		require.NoError(t, c.start("conn-1"))
		next := c.observer.attaches()
		require.Len(t, next, 2)
		require.EqualValues(t, 2, next[1].revision, "a greater revision than the one that may have been applied")
		require.Equal(t, []string{"conn-1=ok"}, c.plugin())
		require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the plugin serves the set it was acknowledged")
	}

	t.Run("the caller gives up", func(t *testing.T) {
		c := newAttachChain(t)
		c.bind("conn-1", onAPI("cred-1"))
		entered := make(chan struct{})
		c.observer.arrange(parked(entered))
		ctx, giveUp := context.WithCancel(c.hostContext())
		defer giveUp()
		started := make(chan error, 1)
		go func() {
			_, err := c.ctrl.StartConnection(ctx, credentialPluginID, "conn-1")
			started <- err
		}()
		receive(t, entered, "the attach to be in flight")
		giveUp()

		requireCode(t, "CANCELLED", receive(t, started, "the start to end"))

		afterwards(t, c)
	})

	t.Run("the host's deadline passes", func(t *testing.T) {
		c := newAttachChain(t)
		c.bind("conn-1", onAPI("cred-1"))
		// A deadline that is past before the attach begins: the plugin's silence ends at it by construction, and no verdict is
		// read off a clock.
		c.pm.credentialBinds.mu.Lock()
		c.pm.credentialBinds.timeout = time.Nanosecond
		c.pm.credentialBinds.mu.Unlock()
		c.observer.arrange(parked(make(chan struct{})))

		requireCode(t, "UNAUTHORIZED", c.start("conn-1"))

		afterwards(t, c)
	})
}

// The reply of an attach is lost after the plugin applied the set: the host does not know, revokes its references and fails
// the start. The plugin holds the set, and is served nothing through it; the next start attaches a greater revision, which
// the plugin takes over the one it held, and refuses a revision it has passed.
func TestAnAttachWhoseReplyIsLostLeavesAPluginThatHoldsASetTheHostRefusesToServe(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	c.observer.arrange(func(_ context.Context, _ string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		_ = forward()
		return context.DeadlineExceeded
	})

	err := c.start("conn-1")

	requireCode(t, "UNAUTHORIZED", err)
	require.Empty(t, c.plugin(), "the start did not reach the plugin")
	lost := c.observer.attaches()[0]
	require.False(t, c.served(lost.refs[0]), "the host revoked what it could not tell the plugin had applied")
	// A start that does not go through the host, which is the only way to see what the plugin holds: it has the set.
	_, err = c.provider().StartConnection(c.hostContext(), "conn-1")
	require.NoError(t, err)
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "the plugin applied the set")
	require.Equal(t, "err:PermissionDenied", c.check("conn-1"), "and the host serves nothing through it")
	_, err = c.provider().StopConnection(c.hostContext(), "conn-1")
	require.NoError(t, err)

	c.observer.arrange(nil)
	require.NoError(t, c.start("conn-1"))
	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision)
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "the plugin serves the greater revision")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	stale := c.sdk.AttachSources(ctx, "conn-1", lost.revision, []credential.SourceRef{{Slot: api, Ref: lost.refs[0]}})
	require.Equal(t, codes.FailedPrecondition, status.Code(stale), "a revision that was passed is refused")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the set the plugin serves is the one that was acknowledged")
}

// A connection that is removed and created again under the same ID: its references are dead when the host goes on to show
// the plugin the removal, the start after the recreation attaches a fresh set under a greater revision, and the attach of
// the old set cannot come after it.
func TestAConnectionRemovedAndCreatedAgainIsAttachedAFreshSetAndTheOldOneIsDeadBeforeEitherChange(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	old := c.observer.attaches()[0]
	var dead []bool
	c.hook.mu.Lock()
	c.hook.after = func([]string) { dead = append(dead, !c.served(old.refs[0])) }
	c.hook.mu.Unlock()

	require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"))
	require.Equal(t, []bool{true}, dead, "the references were dead when the controller went on to apply the removal")
	_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)
	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision, "the revision of a connection never goes back, even for a recreated one")
	require.NotEqual(t, old.refs[0], attached[1].refs[0])
	require.False(t, c.served(old.refs[0]))
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	late := c.sdk.AttachSources(ctx, "conn-1", old.revision, []credential.SourceRef{{Slot: api, Ref: old.refs[0]}})
	require.Equal(t, codes.FailedPrecondition, status.Code(late), "the old set is refused when it comes after the new one")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the plugin still serves the new one")
}

// A plugin that is restarted is a new process with a new bind and a registry of its own: nothing of the old one is reused,
// and the first start after the restart attaches against the new one.
func TestTheFirstStartAfterARestartAttachesAgainstTheNewBind(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	before := requireBoundCredential(t, c.pm, credentialPluginID)
	old := c.observer.attaches()[0]
	require.NoError(t, c.stop("conn-1"), "the host starts what was on again by itself, before the new bind is watched")

	_, err := c.pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	c.adopt()

	after := requireBoundCredential(t, c.pm, credentialPluginID)
	require.NotEqual(t, before.generation, after.generation)
	require.NotSame(t, before.credentials, after.credentials)
	_, prepareErr := before.credentials.Prepare("conn-1", nil)
	require.ErrorIs(t, prepareErr, credentialhost.ErrClosed, "the registry of the old bind is closed")
	require.False(t, c.served(old.refs[0]), "and what it minted is nothing to the new one")

	require.NoError(t, c.start("conn-1"))
	attached := c.observer.attaches()
	require.Len(t, attached, 1, "the client of the new bind was asked, and the old one is not")
	require.EqualValues(t, 1, attached[0].revision, "the new bind's revisions begin again")
	require.NotEqual(t, old.refs[0], attached[0].refs[0])
	require.True(t, c.served(attached[0].refs[0]))
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin(), "the process that was started again created its client from the new set")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
}

// The host starts what was on by itself once its plugin is up again, and nobody asks for it: that start attaches a fresh set to the new bind.
func TestTheHostsOwnStartAfterARestartAttachesAgainstTheNewBind(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	before, old := c.observer, c.observer.attaches()[0]

	_, err := c.pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(c.plugin()) == 2 }, 30*time.Second, time.Millisecond, "the host started it again")
	c.adopt()

	require.Len(t, before.attaches(), 1, "the old bind was asked for nothing more")
	attached := c.observer.attaches()
	require.Len(t, attached, 1)
	require.EqualValues(t, 1, attached[0].revision, "the new bind's revisions begin again")
	require.NotEqual(t, old.refs[0], attached[0].refs[0])
	require.False(t, c.served(old.refs[0]))
	require.True(t, c.served(attached[0].refs[0]))
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin(), "its client was created from that set")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
}

// A plugin that closes its side of the bind while its process lives, as one does that loses its callback connection, has a
// bind that cannot be replaced and a process that runs on without it. The host finds that out by itself: the goroutine that
// waits for the bind (watchCredential) ends the bind as a retirement does and hands the plugin to the recovery that a crashed
// plugin gets, which starts it again as a new process with a new bind, and nothing waits for a start or a check to find the
// loss. The plugin goes through the phases that a plugin whose process was killed goes through, its old process is gone, and
// the new bind serves its connections.
func TestAPluginThatClosesItsSideOfTheBindWhileItsProcessLivesIsRecoveredAsANewProcessWithANewBind(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	c.adopt()
	c.bind(credentialCloseBindConnection, onAPI("cred-1"))
	require.NoError(t, c.start(credentialCloseBindConnection))
	before := requireBoundCredential(t, c.pm, credentialPluginID)
	old := pidsIn(t, c.pids)
	oldBackend := c.record().backend
	from := len(c.events.getEvents())

	// The check closes the callback connection before it replies. Keep recovery from stopping
	// the old process and cancelling the very RPC that triggered it until the reply arrives.
	release := c.holdTheRecovery()
	_, err := c.ctrl.CheckConnection(c.hostContext(), credentialPluginID, credentialCloseBindConnection)
	release()
	require.NoError(t, err)
	c.awaitRecovered(from)
	c.awaitQuiet()

	requireCrashPhases(t, c.lifecycleTrace(from))
	require.Equal(t, 1, c.crashesCharged(), "and the crash was counted once")
	require.Len(t, pidsIn(t, c.pids), len(old)+1, "it was started again, once")
	requireProcessEnds(t, old[0])
	require.NotSame(t, oldBackend, c.record().backend, "as a new process")
	after := requireBoundCredential(t, c.pm, credentialPluginID)
	require.NotEqual(t, before.generation, after.generation, "with a new bind")
	_, prepareErr := before.credentials.Prepare("probe", nil)
	require.ErrorIs(t, prepareErr, credentialhost.ErrClosed, "the registry of the bind that was lost is closed")
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the new bind serves the plugin")
}

// A plugin whose process died is recovered by the path that finds the crash, whether a start of one of its connections came
// before the host found it or not: the attach that the dead process cannot take fails the start, and does nothing else. The
// host finds the crash of a plugin that is bound by itself, through its bind, and the start races that: it is refused at the
// attach if it meets the bind, and fails at the provider like any other if the bind has been retired. The plugin goes through
// the same phases and is started again the same number of times as one whose manifest does not declare the capability, which
// has no bind and is started as it always was.
func TestAPluginWhoseProcessDiedIsRecoveredWhateverItsBindWhenAStartCameBeforeTheHostFoundOut(t *testing.T) {
	skipCrashRecovery(t)
	var without, with crash
	t.Run("a plugin that does not declare the capability", func(t *testing.T) {
		c := newUnloadedAttachChain(t, "resource")
		c.recoverable()
		noticed, release := c.holdExitReport()
		defer release()
		c.load()
		without = c.crashBeforeTheHostFindsOut(noticed)
	})
	t.Run("a plugin that declares it", func(t *testing.T) {
		c := newUnloadedAttachChain(t, credential.PluginID, "resource")
		c.recoverable()
		c.load()
		c.adopt()
		with = c.crashBeforeTheHostFindsOut(nil)
	})
	if t.Failed() {
		return
	}

	require.Contains(t, []string{"UNAUTHORIZED", without.start, apperror.TypePluginNotFound}, with.start,
		"the start fails at the attach that the dead process cannot take, or, once the host has found the crash, where any other "+
			"does, or finds the plugin unloaded, for the recovery has unloaded it and has not loaded it again")
	require.NotEmpty(t, without.start, "and the start of a plugin with no bind fails, at the provider")
	require.Equal(t, without.life, with.life, "the plugin went through the same phases")
	require.Equal(t, without.restarts, with.restarts, "and was started again the same number of times")
	require.Equal(t, 2, with.restarts)
	require.Contains(t, with.life, fmt.Sprintf("state %s->%s", lifecycle.PhaseRunning, lifecycle.PhaseRecovering))
	require.Equal(t, []string{fmt.Sprintf("state %s->%s", lifecycle.PhaseStarting, lifecycle.PhaseRunning), EventRecovered},
		with.life[len(with.life)-2:], "and ended recovered, and running")
}

// A crash that is handled while the attach of a start is in flight (the plugin is recovering and its bind is retired when
// the attach is answered, as unauthenticated) is recovered: the answer fails the start and does not call the recovery off.
func TestACrashHandledWhileAnAttachIsInFlightIsRecovered(t *testing.T) {
	skipCrashRecovery(t)
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.load()
	c.adopt()
	c.bind("conn-1", onAPI("cred-1"))
	before := requireBoundCredential(t, c.pm, credentialPluginID)
	from := len(c.events.getEvents())
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c.observer.arrange(func(_ context.Context, _ string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		once.Do(func() { close(entered) })
		<-release
		return forward()
	})
	started := make(chan error, 1)
	go func() { started <- c.start("conn-1") }()
	receive(t, entered, "the attach to be in flight")
	c.kill()
	c.awaitDeadBind()
	crashed := make(chan struct{})
	go func() {
		defer close(crashed)
		c.pm.reportCrash(credentialPluginID)
	}()
	require.Eventually(t, func() bool {
		_, bound := boundCredentialOf(c.pm, credentialPluginID)
		return !bound && c.record().phase == lifecycle.PhaseRecovering
	}, 30*time.Second, time.Millisecond, "the crash is handled: the plugin is recovering and its bind is retired")

	close(release)

	requireCode(t, "UNAUTHORIZED", receive(t, started, "the start to end"))
	c.awaitRecovered(from)
	receive(t, crashed, "the report of the crash to be answered")
	require.Contains(t, c.lifecycleTrace(from), EventRecovered, "the recovery that the crash began was not called off")
	require.Equal(t, lifecycle.PhaseRunning, c.record().phase)
	require.Len(t, pidsIn(t, c.pids), 2, "the plugin was started again")
	after := requireBoundCredential(t, c.pm, credentialPluginID)
	require.NotEqual(t, before.generation, after.generation, "with a bind of its own")
}

// A start of a connection that nobody listed is answered as it always was, however many of them there are, and leaves the
// registry of the bind as it was: the registry remembers every connection it is asked to attach for good, up to a limit, and a
// plugin that is asked about connections that are not its own must not use it up for the connections that are.
func TestStartsOfConnectionsNobodyListedAnswerWhatTheyAlwaysDidAndLeaveTheRegistryAlone(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	answer := func(connection string) *apperror.AppError {
		var app *apperror.AppError
		if err := c.start(connection); errors.As(err, &app) {
			return app
		}
		return nil
	}
	c.setHook(nil)
	bare := answer("ghost")
	c.setHook(c.hook)
	require.NotNil(t, bare)
	require.Equal(t, "NOT_FOUND", bare.Code)

	const workers, each = 8, 250
	answers := make([][]*apperror.AppError, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				answers[worker] = append(answers[worker], answer(fmt.Sprintf("ghost-%d-%d", worker, i)))
			}
		}()
	}
	wg.Wait()

	for _, byWorker := range answers {
		require.Len(t, byWorker, each)
		for _, hosted := range byWorker {
			require.NotNil(t, hosted)
			require.Equal(t, bare.Code, hosted.Code)
			require.Equal(t, bare.Title, hosted.Title)
			require.Equal(t, bare.Detail, hosted.Detail)
		}
	}
	require.Empty(t, c.observer.attaches(), "the plugin was never asked to attach anything for a connection nobody listed")
	probe, err := c.generation().Prepare("a-connection-of-the-plugin", nil)
	require.NoError(t, err, "the registry of the bind has room for a connection of the plugin")
	c.generation().Abandon(probe)
	require.NoError(t, c.start("conn-1"), "and a connection that is listed still starts")
	require.Equal(t, []string{"conn-1=ok"}, c.plugin())
}

// The gate exists in production by one line of NewManager. Every other test of this file installs the hook itself: this one
// takes the manager that NewManager returns and the controller it was given, and starts a connection of a bound plugin through
// the controller. The plugin finds its source in the set that was attached before it was asked to start only if the manager
// installed itself as the controller's hook.
func TestTheManagerNewManagerReturnsIsTheCredentialHookOfTheControllerItWasGiven(t *testing.T) {
	svc := appstate.NewTestService(t)
	ctrl := resource.NewController(testLogger(t), nil, svc.PluginStore, nil)
	ctrl.Run(t.Context())
	t.Cleanup(func() {
		if service, ok := ctrl.(interface{ ServiceShutdown() error }); ok {
			_ = service.ServiceShutdown()
		}
	})
	pm, ok := NewManager(testLogger(t), svc.RootDir(), svc.Plugins(), ctrl, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil).(*pluginManager)
	require.True(t, ok)
	pm.ctx = t.Context()
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	pm.credentialBinds.source = book
	installCredentialPlugin(t, pm, credentialModeSources, credential.PluginID, "resource")
	created := filepath.Join(t.TempDir(), "created")
	t.Setenv(credentialChildResultEnv, filepath.Join(t.TempDir(), "results"))
	t.Setenv(credentialChildCreatedEnv, created)
	loadCredentialPlugin(t, pm)
	(&attachFixture{t: t, pm: pm}).bind("conn-1", onAPI("cred-1"))

	_, err := ctrl.StartConnection(invocation.HostContext(context.Background()), credentialPluginID, "conn-1")

	require.NoError(t, err)
	text, err := os.ReadFile(created)
	require.NoError(t, err)
	require.Equal(t, "conn-1=ok", strings.TrimSpace(string(text)), "the plugin found its source: its set was attached before the start")
}

// A plugin whose manifest does not declare the capability has no bind: the host dispenses nothing of the capability for it
// before or at its start, and the start reaches the plugin as it does where the host has no hook at all, which finds no
// source to take, as it always did.
func TestAPluginWithNoBindIsAskedNothingAtItsStart(t *testing.T) {
	c := newUnloadedAttachChain(t, "resource")
	watched := watchCredential(c.pm, nil)
	c.load()
	_, bound := boundCredentialOf(c.pm, credentialPluginID)
	require.False(t, bound)

	err := c.start("conn-1")

	requireCode(t, "UNAUTHORIZED", err)
	require.Equal(t, []string{"conn-1=err:credential-required"}, c.plugin(), "the start reached the plugin, which had no source to find")
	require.Len(t, watched(), 1)
	require.Equal(t, credentialCounts{}, watched()[0].counts(), "the host never dispensed the capability of a plugin that did not declare it")
	c.pm.credentialBinds.mu.Lock()
	defer c.pm.credentialBinds.mu.Unlock()
	require.Empty(t, c.pm.credentialBinds.processes)
}
