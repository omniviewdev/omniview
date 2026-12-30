package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/omniview/internal/devsession"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The credential bind of a plugin process (credential_bind.go). A real process (credential_bind_child_test.go) is bound
// through the loader's own createBackend, whose client configuration is the one the plugins run with (a multiplexed
// broker, mutual TLS), because the SDK's bind checks the TLS peer of the primary connection and of the brokered one
// and was tested by its authors on a broker that is not multiplexed. What needs no process is tested with a backend
// that dispenses a fake of the SDK's client.

const credentialPluginID = "credbind"

// newCredentialBindManager is a manager whose events are recorded and whose logs go through the redacting core that the
// host's own logger goes through.
func newCredentialBindManager(t *testing.T) (*pluginManager, *testRecordingEmitter, *managerRecordingBackend) {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = t.Context()
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder
	logs := newManagerRecordingBackend()
	pm.logger = logging.New(logging.Config{Name: "omniview", Backend: logs, Level: logging.NewLevelController(logging.LevelDebug)})
	return pm, recorder, logs
}

// installCredentialPlugin installs the plugin credentialPluginID as a process of the child of this file in mode, whose
// manifest declares the capabilities named (the credential capability when none is), and returns the file the process
// writes its id to. A process that is left over is ended with the test.
func installCredentialPlugin(t *testing.T, pm *pluginManager, mode string, declared ...string) string {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	shortSocketRoot(t, "cr-")
	pids := filepath.Join(t.TempDir(), "pids")
	t.Setenv(credentialChildBinary, binary)
	t.Setenv(credentialChildEnv, mode)
	t.Setenv(credentialChildPIDEnv, pids)
	t.Setenv(credentialChildHeardEnv, credentialHeardFile(pids))
	if len(declared) == 0 {
		declared = []string{credential.PluginID}
	}
	installPluginFixture(t, pm, credentialPluginID, declared, true)
	writePluginFixture(t, filepath.Join(pm.pluginsRoot.ResolvePath(credentialPluginID), "bin"),
		pluginFixtureRunsTestBinary(credentialChildBinary, "TestCredentialBindChildProcess"))
	t.Cleanup(func() {
		for _, pid := range pidsIn(t, pids) {
			killProcess(pid)
		}
	})
	return pids
}

// credentialHeardFile is where the child of the process ids in pids writes what the host said to it.
func credentialHeardFile(pids string) string { return pids + ".heard" }

// credentialHeardBy is the requests the host made to the child, in order, but for go-plugin's own (the streams it opens
// to every plugin and its request to stop one).
func credentialHeardBy(t *testing.T, pids string) []string {
	t.Helper()
	text, err := os.ReadFile(credentialHeardFile(pids))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var heard []string
	for _, request := range strings.Fields(string(text)) {
		if !strings.HasPrefix(request, "/plugin.") {
			heard = append(heard, request)
		}
	}
	return heard
}

// loadCredentialPlugin loads the plugin and unloads it with the test.
func loadCredentialPlugin(t *testing.T, pm *pluginManager) {
	t.Helper()
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pm.UnloadPlugin(credentialPluginID) })
}

func boundCredentialOf(pm *pluginManager, id string) (credentialProcess, bool) {
	pm.credentialBinds.mu.Lock()
	defer pm.credentialBinds.mu.Unlock()
	process, ok := pm.credentialBinds.processes[id]
	return process, ok
}

func requireBoundCredential(t *testing.T, pm *pluginManager, id string) credentialProcess {
	t.Helper()
	process, bound := boundCredentialOf(pm, id)
	require.True(t, bound, "the plugin's process has a bind")
	return process
}

// requireProcessEnds waits until the process is gone: the host ends the process of a plugin whose bind failed.
func requireProcessEnds(t *testing.T, pid int) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := devsession.ObserveProcess(pid)
		return err != nil
	}, 10*time.Second, 10*time.Millisecond, "the process is gone (pid %d)", pid)
}

// goroutinesByCreator counts the goroutines of this process by the function that started each one, or, for one that
// nobody started, by the function it runs. A goroutine that is left behind shows as a function that has started more
// of them than it had.
func goroutinesByCreator() map[string]int {
	var dump string
	for size := 1 << 16; ; size *= 2 {
		buffer := make([]byte, size)
		if written := runtime.Stack(buffer, true); written < size {
			dump = string(buffer[:written])
			break
		}
	}
	counts := make(map[string]int)
	for _, block := range strings.Split(dump, "\n\n") {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		if len(lines) < 2 {
			continue
		}
		key := lines[1]
		if arguments := strings.LastIndex(key, "("); arguments > 0 {
			key = key[:arguments]
		}
		for _, line := range lines {
			if creator, started := strings.CutPrefix(line, "created by "); started {
				key, _, _ = strings.Cut(creator, " in goroutine")
			}
		}
		counts[key]++
	}
	return counts
}

// credentialBindCreators are the functions that start the goroutines of a bind: the SDK's, go-plugin's broker and the
// run group that serves the callback connection.
func credentialBindCreators() []string {
	return []string{"plugin-sdk/pkg/credential", "go-plugin.(*GRPCBroker)", "oklog/run"}
}

// requireGoroutinesBackTo waits until no function has started more goroutines than it had in before (only the
// functions whose names hold one of only, when there are any). The goroutines of a bind that was retired end a moment
// after it, so the wait is for that condition, and the time it is given is only the backstop that fails the test.
func requireGoroutinesBackTo(t *testing.T, before map[string]int, why string, only ...string) {
	t.Helper()
	var grown []string
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		grown = grown[:0]
		for creator, count := range goroutinesByCreator() {
			named := len(only) == 0 || slices.ContainsFunc(only, func(part string) bool { return strings.Contains(creator, part) })
			if named && count > before[creator] {
				grown = append(grown, fmt.Sprintf("%s: %d (was %d)", creator, count, before[creator]))
			}
		}
		if len(grown) == 0 {
			return
		}
		if time.Now().After(deadline) {
			slices.Sort(grown)
			require.FailNow(t, why, "these goroutines outlive it:\n%s", strings.Join(grown, "\n"))
		}
	}
}

// requireBindGoroutines requires that a bind has goroutines, which is the control of the check that they are gone: a
// function of the SDK's credential package has started more of them than it had in before.
func requireBindGoroutines(t *testing.T, before map[string]int) {
	t.Helper()
	for creator, count := range goroutinesByCreator() {
		if strings.Contains(creator, "plugin-sdk/pkg/credential") && count > before[creator] {
			return
		}
	}
	require.FailNow(t, "a bound plugin has goroutines of its bind, and the probe sees none")
}

// credentialWatched is the backend of a plugin's real process with a watch on what the host does with the plugin's
// credential capability: it counts what the host dispenses of it and what the host says to the client it dispenses, and
// it runs a bind under the context the test gives it. Everything else is the process's own.
type credentialWatched struct {
	plugintypes.PluginBackend
	mu           sync.Mutex
	dispenses    int
	negotiations int
	declarations int
	binds        int
	// bindContext, when set, is what a bind runs under instead of the context the host gave it.
	bindContext func(context.Context) (context.Context, func())
}

// credentialCounts is what the host did with the credential capability of one process.
type credentialCounts struct{ dispenses, negotiations, declarations, binds int }

func (b *credentialWatched) DetectCapabilities() ([]string, error) {
	detector, ok := b.PluginBackend.(plugintypes.CapabilityDetector)
	if !ok {
		return nil, errors.New("the process's backend does not detect capabilities")
	}
	return detector.DetectCapabilities()
}

func (b *credentialWatched) Dispense(name string) (interface{}, error) {
	if name != credential.PluginID {
		return b.PluginBackend.Dispense(name)
	}
	b.count(&b.dispenses)
	raw, err := b.PluginBackend.Dispense(name)
	client, isClient := raw.(credentialClient)
	if err != nil || !isClient {
		return raw, err
	}
	return &credentialWatchedClient{credentialClient: client, backend: b}, nil
}

func (b *credentialWatched) count(counter *int) {
	b.mu.Lock()
	*counter++
	b.mu.Unlock()
}

func (b *credentialWatched) counts() credentialCounts {
	b.mu.Lock()
	defer b.mu.Unlock()
	return credentialCounts{dispenses: b.dispenses, negotiations: b.negotiations, declarations: b.declarations, binds: b.binds}
}

// credentialWatchedClient is the client the host is given of a watched process: the SDK's, counted.
type credentialWatchedClient struct {
	credentialClient
	backend *credentialWatched
}

func (c *credentialWatchedClient) Negotiate(ctx context.Context, supported []protocol.Feature) ([]protocol.Feature, error) {
	c.backend.count(&c.backend.negotiations)
	return c.credentialClient.Negotiate(ctx, supported)
}

func (c *credentialWatchedClient) Declarations(ctx context.Context, owner string) (credential.Inventory, error) {
	c.backend.count(&c.backend.declarations)
	return c.credentialClient.Declarations(ctx, owner)
}

func (c *credentialWatchedClient) ServeCredentials(ctx context.Context, service credential.HostService) (func(), error) {
	c.backend.count(&c.backend.binds)
	if c.backend.bindContext != nil {
		var release func()
		ctx, release = c.backend.bindContext(ctx)
		defer release()
	}
	return c.credentialClient.ServeCredentials(ctx, service)
}

// watchCredential makes the process of the plugin through the production createBackend and hands it to the host in a
// watch. It returns the watches of the processes the host made.
func watchCredential(pm *pluginManager, bindContext func(context.Context) (context.Context, func())) func() []*credentialWatched {
	var mu sync.Mutex
	var made []*credentialWatched
	pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		// createBackend asks the factory first, so the process is made with the factory out of the way, on the loading
		// goroutine, and the factory is put back.
		factory := pm.backendFactory
		pm.backendFactory = nil
		defer func() { pm.backendFactory = factory }()
		backend, err := pm.createBackend(meta.ID, meta, location)
		if err != nil {
			return nil, err
		}
		watched := &credentialWatched{PluginBackend: backend, bindContext: bindContext}
		mu.Lock()
		made = append(made, watched)
		mu.Unlock()
		return watched, nil
	}
	return func() []*credentialWatched {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(made)
	}
}

// expirableContext is a context that the test ends as a deadline ends one, and that ends when its parent does. A bind
// that runs under it meets its deadline when the test says so, on a runner of any speed.
type expirableContext struct {
	context.Context
	done    chan struct{}
	once    sync.Once
	expired atomic.Bool
}

func newExpirableContext(parent context.Context) (*expirableContext, func()) {
	c := &expirableContext{Context: parent, done: make(chan struct{})}
	stop := context.AfterFunc(parent, c.finish)
	return c, func() {
		stop()
		c.finish()
	}
}

func (c *expirableContext) finish() { c.once.Do(func() { close(c.done) }) }

func (c *expirableContext) expire() {
	c.expired.Store(true)
	c.finish()
}

func (c *expirableContext) Done() <-chan struct{} { return c.done }

func (c *expirableContext) Err() error {
	select {
	case <-c.done:
		switch {
		case c.expired.Load():
			return context.DeadlineExceeded
		case c.Context.Err() != nil:
			return c.Context.Err()
		default:
			return context.Canceled
		}
	default:
		return nil
	}
}

// bindEndedByTheTest makes a bind meet its deadline when the plugin has received it, which the plugin says in the file
// pids names: the bind runs under a context that the test ends as a deadline ends one, so the outcome does not depend
// on the speed of the runner. The deadline the host gives the bind is only the backstop of this one, and ended says that
// the test, and not the backstop, ended the bind.
func bindEndedByTheTest(pids string, ended *atomic.Bool) func(context.Context) (context.Context, func()) {
	return func(ctx context.Context) (context.Context, func()) {
		expirable, release := newExpirableContext(ctx)
		go func() {
			for {
				text, _ := os.ReadFile(credentialHeardFile(pids))
				if slices.Contains(strings.Fields(string(text)), "bind") {
					ended.Store(true)
					expirable.expire()
					return
				}
				select {
				case <-expirable.Done():
					return
				case <-time.After(2 * time.Millisecond):
				}
			}
		}()
		return expirable, release
	}
}

func TestAPluginThatAdvertisesTheCredentialCapabilityIsBoundBeforeItRuns(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeSDK)
	loadCredentialPlugin(t, pm)

	process := requireBoundCredential(t, pm, credentialPluginID)
	_, err := uuid.Parse(process.generation)
	require.NoError(t, err, "the bind has a generation of its own")
	client, ok := process.client.(*credential.PluginClient)
	require.True(t, ok, "the client is the SDK's, dispensed from the plugin's process")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// The plugin advertises every role and the prompt. The SDK refuses a second offer that does not agree the same
	// set, so a successful answer says that the set the host offered is the one agreed: the host callback, the
	// material, the slots whose sources the host attaches and the issuers, the target and the audience that the pin
	// of a binding is decided from, the parameters of an issuer, the AWS credential type, the presentation of declarations
	// and the prompts of its issuers, the handle that an issuer that revokes states for each lease, and nothing the plugin could have used without a bind.
	agreed, err := client.Negotiate(ctx, credentialOffer())
	require.NoError(t, err)
	require.Equal(t, []protocol.Feature{
		protocol.FeatureAudience, protocol.FeatureAWSCredentials, protocol.FeatureHostCallback, protocol.FeatureIssuers,
		protocol.FeatureLeaseInputs, protocol.FeatureMaterial, protocol.FeatureParameters, protocol.FeaturePresentation, protocol.FeaturePrompt,
		protocol.FeatureRevocationHandle, protocol.FeatureSlots, protocol.FeatureTarget,
	}, agreed)
	inventory, err := client.Declarations(ctx, credentialPluginID)
	require.NoError(t, err)
	require.Len(t, inventory.Types, 1)
	require.Equal(t, credentialPluginID+".token/v1", inventory.Types[0].ID)
	_, err = client.Declarations(ctx, "someone-else")
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "the declarations are pinned to the installed plugin")

	require.Len(t, pidsIn(t, pids), 1)
	pm.recordsMu.RLock()
	running := pm.records[credentialPluginID].Phase == lifecycle.PhaseRunning && !pm.records[credentialPluginID].Backend.Exited()
	pm.recordsMu.RUnlock()
	require.True(t, running, "a plugin that is bound runs")
}

// recordedPrompts is the host's callback service with a count of the challenges the plugin asked it to present.
type recordedPrompts struct {
	credential.HostService
	prompts atomic.Int32
}

func (r *recordedPrompts) Prompt(ctx context.Context, operation string, prompt credential.Prompt) (credential.PromptDisposition, error) {
	r.prompts.Add(1)
	return r.HostService.Prompt(ctx, operation, prompt)
}

// The host offers no operation that makes a plugin call it, so this negotiates the roles and the prompt too: the
// service then has a call to refuse on the real transport (a multiplexed broker with mutual TLS, a callback connection
// of its own): the one the issuer of the plugin makes when the host asks it to issue.
func TestTheHostsCallbackServiceRefusesWhatABoundPluginAsksOfIt(t *testing.T) {
	pm := newTestManager(t)
	installCredentialPlugin(t, pm, credentialModeSDK)
	backend, err := pm.createBackend(credentialPluginID, config.PluginMeta{ID: credentialPluginID, Capabilities: []string{credential.PluginID}}, pm.pluginsRoot.ResolvePath(credentialPluginID))
	require.NoError(t, err)
	defer backend.Kill()
	raw, err := backend.Dispense(credential.PluginID)
	require.NoError(t, err)
	client, ok := raw.(*credential.PluginClient)
	require.True(t, ok)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err = client.Negotiate(ctx, []protocol.Feature{
		protocol.FeatureMaterial, protocol.FeatureHostCallback, protocol.FeatureIssuers, protocol.FeaturePrompt,
	})
	require.NoError(t, err)
	_, err = client.Declarations(ctx, credentialPluginID)
	require.NoError(t, err)
	service := &recordedPrompts{HostService: credentialhost.NewGeneration(credentialPluginID, nil, nil)}
	stop, err := client.ServeCredentials(ctx, service)
	require.NoError(t, err)
	defer stop()

	_, err = client.Issue(ctx, credential.IssueRequest{IssuerID: "robot", CandidateKey: "candidate", OperationID: "operation-1", MaxTTL: time.Minute})
	require.Equal(t, codes.PermissionDenied, status.Code(err), "the plugin was refused: %v", err)
	require.EqualValues(t, 1, service.prompts.Load(), "by the service, which the plugin reached over the bind")
}

func TestTheHostsCallbackServiceRefusesEveryCallWithThePermissionDeniedClassWhenItHoldsNothing(t *testing.T) {
	service := credentialhost.NewGeneration(credentialPluginID, nil, nil)
	_, err := service.Get(t.Context(), []byte("reference"), nil)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Equal(t, codes.PermissionDenied, status.Code(service.Invalidate(t.Context(), []byte("reference"), []byte("handle"), 1, credential.TargetRejected)))
	_, stream, err := service.Watch(t.Context(), []byte("reference"), nil)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Nil(t, stream)
	_, err = service.Prompt(t.Context(), "operation", credential.ApprovalPendingPrompt{})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}

// credentialClientFake stands in for the SDK's client of a plugin's process, which a backend of no process dispenses.
type credentialClientFake struct {
	mu       sync.Mutex
	calls    []string
	owner    string
	offered  []protocol.Feature
	stops    int
	services int
	// deadlines is the deadline of the context each call was made with, and undated the calls that were made with none:
	// a bind with no deadline waits for a plugin that never answers.
	deadlines []time.Time
	undated   []string
	// negotiate, declarations and serve answer the call of their name when set: an error fails it, and they may wait
	// for the end of the context.
	negotiate, declarations, serve func(ctx context.Context) error
	// stopHook, when set, runs first in the stop of the bind the client made, which is a test's way to see what is true when
	// the stop begins, or to make it fail.
	stopHook func()
	// fenceHook, when set, runs first in Fence, which is a test's way to see what is true when the host fences the bind.
	fenceHook func()
	// fences is how many times the bind was fenced, and bindDone is closed when the bind ends, as the SDK's is: by Fence, by
	// the stop of the bind, or by lose, which is a test's way to end it as the plugin or the network does. It is nil until
	// the bind is served, as the SDK's is.
	fences   int
	bindDone chan struct{}
	// served is the callback service the bind was given.
	served credential.HostService
	// inventory is what the plugin's declarations hold. attach, when set, answers AttachSources (credential_attach_test.go):
	// an error fails the call, and it may wait for the end of the context. attached is what each call was given, in order.
	inventory credential.Inventory
	attach    func(ctx context.Context, connection string, revision uint64, sources []credential.SourceRef) error
	attached  []credentialAttached
}

// enter records a call and the deadline of its context. A call that has none fails at once instead of waiting for an
// answer that may never come, so that a bind without a deadline is a test that fails, not one that hangs.
func (f *credentialClientFake) enter(ctx context.Context, call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	deadline, dated := ctx.Deadline()
	if !dated {
		f.undated = append(f.undated, call)
		return errors.New("the call has no deadline")
	}
	f.deadlines = append(f.deadlines, deadline)
	return nil
}

func (f *credentialClientFake) Negotiate(ctx context.Context, supported []protocol.Feature) ([]protocol.Feature, error) {
	if err := f.enter(ctx, "negotiate"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.offered = supported
	f.mu.Unlock()
	if f.negotiate != nil {
		if err := f.negotiate(ctx); err != nil {
			return nil, err
		}
	}
	return supported, nil
}

func (f *credentialClientFake) Declarations(ctx context.Context, owner string) (credential.Inventory, error) {
	if err := f.enter(ctx, "declarations"); err != nil {
		return credential.Inventory{}, err
	}
	f.mu.Lock()
	f.owner = owner
	f.mu.Unlock()
	if f.declarations != nil {
		if err := f.declarations(ctx); err != nil {
			return credential.Inventory{}, err
		}
	}
	f.mu.Lock()
	inventory := f.inventory
	f.mu.Unlock()
	return inventory, nil
}

func (f *credentialClientFake) AttachSources(
	ctx context.Context, connection string, revision uint64, sources []credential.SourceRef,
) error {
	f.mu.Lock()
	f.attached = append(f.attached, newCredentialAttached(connection, revision, sources))
	attach := f.attach
	f.mu.Unlock()
	if attach != nil {
		return attach(ctx, connection, revision, sources)
	}
	return nil
}

func (f *credentialClientFake) ServeCredentials(ctx context.Context, service credential.HostService) (func(), error) {
	if err := f.enter(ctx, "serve"); err != nil {
		return nil, err
	}
	if _, serves := service.(*credentialhost.Generation); serves {
		f.mu.Lock()
		f.services++
		f.mu.Unlock()
	}
	f.mu.Lock()
	f.served = service
	f.mu.Unlock()
	if f.serve != nil {
		if err := f.serve(ctx); err != nil {
			return nil, err
		}
	}
	done := make(chan struct{})
	f.mu.Lock()
	f.bindDone = done
	f.mu.Unlock()
	return func() {
		f.closeBindDone(done)
		f.mu.Lock()
		hook := f.stopHook
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
		f.mu.Lock()
		f.stops++
		f.mu.Unlock()
	}, nil
}

func (f *credentialClientFake) Fence() {
	f.mu.Lock()
	f.fences++
	hook := f.fenceHook
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.endBind()
}

func (f *credentialClientFake) BindDone() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bindDone
}

// endBind closes the channel of the bind that was served last, as the SDK closes its own when the bind ends for any reason.
func (f *credentialClientFake) endBind() {
	f.mu.Lock()
	done := f.bindDone
	f.mu.Unlock()
	f.closeBindDone(done)
}

// closeBindDone closes the channel of a bind's end, once.
func (f *credentialClientFake) closeBindDone(done chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	default:
		close(done)
	}
}

// lose ends the bind as a plugin that closes its callback connection does: nothing was fenced or stopped by the host.
func (f *credentialClientFake) lose() { f.endBind() }

func (f *credentialClientFake) fenced() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fences
}

func (f *credentialClientFake) serving() credential.HostService {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.served
}

func (f *credentialClientFake) stopped() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops
}

func (f *credentialClientFake) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *credentialClientFake) undatedCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.undated)
}

func (f *credentialClientFake) datedCalls() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.deadlines)
}

// credentialFakeBackend is a backend that is no process and advertises the credential capability, with the client the
// plugin set of a process would dispense.
func credentialFakeBackend(client any) *plugintypes.InProcessBackend {
	return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{credential.PluginID: client}})
}

// installCredentialFake installs the plugin credentialPluginID, whose process each load makes with next.
func installCredentialFake(t *testing.T, pm *pluginManager, next func() plugintypes.PluginBackend) {
	t.Helper()
	installPluginFixture(t, pm, credentialPluginID, []string{credential.PluginID}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return next(), nil }
}

func TestTheBindIsInPlaceBeforeAnyControllerStartsAndSaysWhatTheHostOffers(t *testing.T) {
	pm := newTestManager(t)
	fake := &credentialClientFake{}
	counting := &dispenseCountingBackend{InProcessBackend: credentialFakeBackend(fake)}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return counting })
	var seen []string
	observe := func(step string) func(string) error {
		return func(id string) error {
			_, bound := boundCredentialOf(pm, id)
			seen = append(seen, fmt.Sprintf("%s:%t", step, bound))
			return nil
		}
	}
	pm.managers["probe"] = credentialProbeManager{onInit: observe("init"), onStart: observe("start")}

	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.Empty(t, fake.undatedCalls(), "every step of the bind has a deadline")
	require.NoError(t, err)
	deadlines := fake.datedCalls()
	require.Len(t, deadlines, 3)
	require.True(t, deadlines[0].Equal(deadlines[1]) && deadlines[1].Equal(deadlines[2]), "the three steps are bound by one deadline")

	require.Equal(t, []string{"init:true", "start:true"}, seen, "the bind was in place when the host initialised and started the plugin")
	require.Equal(t, []string{"negotiate", "declarations", "serve"}, fake.called(), "in the order the SDK needs")
	require.Equal(t, credentialPluginID, fake.owner, "the declarations are pinned to the plugin that was installed")
	require.ElementsMatch(t, []protocol.Feature{
		protocol.FeatureMaterial, protocol.FeatureHostCallback, protocol.FeatureSlots, protocol.FeatureIssuers, protocol.FeaturePrompt,
		protocol.FeatureTarget, protocol.FeatureAudience, protocol.FeatureParameters, protocol.FeatureAWSCredentials, protocol.FeaturePresentation,
		protocol.FeatureLeaseInputs, protocol.FeatureRevocationHandle,
	}, fake.offered)
	require.Equal(t, 1, fake.services, "the service the bind was given is the registry's, with nothing bound")
	require.Zero(t, fake.stopped())
	require.Equal(t, []string{credential.PluginID}, counting.dispensesOf(credential.PluginID), "the client is dispensed once, and kept")
	require.Same(t, fake, requireBoundCredential(t, pm, credentialPluginID).client)
	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	require.Equal(t, []string{credential.PluginID}, counting.dispensesOf(credential.PluginID), "and never dispensed again, not even to retire it")
}

// credentialProbeManager is a plugin manager of the host that runs what it is given at the steps of a load.
type credentialProbeManager struct{ onInit, onStart func(id string) error }

func (m credentialProbeManager) OnPluginInit(_ context.Context, id string, _ config.PluginMeta) error {
	if m.onInit == nil {
		return nil
	}
	return m.onInit(id)
}

func (m credentialProbeManager) OnPluginStart(_ context.Context, id string, _ config.PluginMeta) error {
	if m.onStart == nil {
		return nil
	}
	return m.onStart(id)
}

func (credentialProbeManager) OnPluginStop(context.Context, string, config.PluginMeta) error {
	return nil
}
func (credentialProbeManager) OnPluginShutdown(context.Context, string, config.PluginMeta) error {
	return nil
}
func (credentialProbeManager) OnPluginDestroy(context.Context, string, config.PluginMeta) error {
	return nil
}

// dispenseCountingBackend counts what the host dispenses from a backend.
type dispenseCountingBackend struct {
	*plugintypes.InProcessBackend
	mu        sync.Mutex
	dispensed []string
}

func (b *dispenseCountingBackend) Dispense(name string) (interface{}, error) {
	b.mu.Lock()
	b.dispensed = append(b.dispensed, name)
	b.mu.Unlock()
	return b.InProcessBackend.Dispense(name)
}

func (b *dispenseCountingBackend) dispenses() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.dispensed...)
}

// dispensesOf is the dispenses of one capability; other bindings, such as the telemetry
// level's lifecycle client, dispense their own.
func (b *dispenseCountingBackend) dispensesOf(name string) []string {
	var of []string
	for _, dispensed := range b.dispenses() {
		if dispensed == name {
			of = append(of, dispensed)
		}
	}
	return of
}

// A plugin whose manifest does not declare the capability is not dispensed a client of it, though its process advertises
// the capability when it runs (an in-process backend advertises the providers it holds): the advertisement is ignored.
func TestAPluginThatDoesNotDeclareTheCredentialCapabilityIsNeverDispensedItsClient(t *testing.T) {
	pm := newTestManager(t)
	fake := &credentialClientFake{}
	counting := &dispenseCountingBackend{InProcessBackend: plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": "mock", "exec": "mock", credential.PluginID: fake},
	})}
	installPluginFixture(t, pm, "plain", []string{"resource", "exec"}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return counting, nil }

	_, err := pm.LoadPlugin("plain", nil)
	require.NoError(t, err)

	require.NotContains(t, counting.dispenses(), credential.PluginID)
	require.Empty(t, fake.called(), "nothing was said to the client of a capability the manifest does not declare")
	_, bound := boundCredentialOf(pm, "plain")
	require.False(t, bound)
}

func TestACapabilityTheHostHoldsNoClientForFailsTheLoadWithAFixedReason(t *testing.T) {
	for name, backend := range map[string]func() plugintypes.PluginBackend{
		"the client is not the SDK's": func() plugintypes.PluginBackend { return credentialFakeBackend("not a client") },
		"the client cannot be dispensed": func() plugintypes.PluginBackend {
			return credentialDispenseFails{credentialFakeBackend(nil)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm, _, _ := newCredentialBindManager(t)
			installCredentialFake(t, pm, backend)

			_, err := pm.LoadPlugin(credentialPluginID, nil)

			requireFailedCredentialLoad(t, pm, err, bindUnavailable)
		})
	}
}

// credentialDispenseFails fails to dispense the capability, with an error that says the canary.
type credentialDispenseFails struct{ *plugintypes.InProcessBackend }

func (credentialDispenseFails) Dispense(string) (interface{}, error) {
	return nil, errors.New(credentialCanary)
}

// requireFailedCredentialLoad requires that the load failed on the bind with reason: the plugin has a failed record
// that says the reason and nothing the plugin said, and has no bind.
func requireFailedCredentialLoad(t *testing.T, pm *pluginManager, err error, reason credentialReason) {
	t.Helper()
	require.Error(t, err)
	var appError *apperror.AppError
	require.ErrorAs(t, err, &appError)
	require.Equal(t, apperror.TypePluginLoadFailed, appError.Type)
	var bindError *credentialBindError
	require.ErrorAs(t, err, &bindError)
	if reason != bindTimedOut {
		require.NotEqual(t, bindTimedOut, bindError.reason,
			"the backstop deadline ended the bind before the plugin answered: a runner too slow, or a plugin that did not answer")
	}
	require.Equal(t, reason, bindError.reason)
	require.NotContains(t, err.Error(), credentialCanary)

	pm.recordsMu.RLock()
	record := pm.records[credentialPluginID]
	require.NotNil(t, record)
	phase, lastError := record.Phase, record.LastError
	pm.recordsMu.RUnlock()
	require.Equal(t, lifecycle.PhaseFailed, phase)
	require.Contains(t, lastError, string(reason))
	require.NotContains(t, lastError, credentialCanary)
	require.NotContains(t, lastError, "rpc error", "the record keeps the host's sentence, never a transport's")
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound, "a bind that failed is not kept")
}

// Of the features that plugin-sdk v0.31.0 added, which both peers negotiate, the host offers five: the target that a consumer reports of
// where it sends the credential, the audience that an issuer names for a lease, which the pin of a binding is decided from, the typed
// parameters of an issuer, which a recipe holds and every issue is given, the AWS credential type, and the inputs of the revocation of a
// lease: the host revokes the leases of the issuers that declare it, and an issuer that signs in to revoke is given the login that its
// recipe names. Since v0.35.0 it offers the presentation of declarations as well (credential.presentation.v1), which it passes on to the
// credential service, and the prompts of issuers (credential.prompt.v1), whose device code it presents for the sign-in of a connection
// (credential_signin.go). Since v0.43.0 it offers the revocation handle (credential.revocation-handle.v1), by which an issuer that revokes
// names each lease and which is all that the host writes down of it, and serves such an issuer on no bind that did not agree it.
func TestTheHostOffersTheTargetTheAudienceTheParametersTheAWSTypeThePresentationPromptsTheInputsOfARevocationAndTheRevocationHandle(t *testing.T) {
	offered := []protocol.Feature{
		protocol.FeatureTarget, protocol.FeatureAudience, protocol.FeatureParameters, protocol.FeatureAWSCredentials, protocol.FeaturePresentation,
		protocol.FeaturePrompt, protocol.FeatureLeaseInputs, protocol.FeatureRevocationHandle,
	}
	for _, feature := range offered {
		require.Contains(t, credentialOffer(), feature)
	}
}

// The SDK refuses a declaration of the reserved issuer before the host sees it, so the host's check is not reached through a
// bind; it stays, as the host's own guard against a lease that cannot be told from one of its store.
func TestTheHostRefusesAnIssuerOfTheNameThatItReserves(t *testing.T) {
	declared := func(ids ...string) credential.Inventory {
		var inventory credential.Inventory
		for _, id := range ids {
			inventory.Issuers = append(inventory.Issuers, credential.IssuerDeclaration{ID: id})
		}
		return inventory
	}
	require.True(t, declaresReservedIssuer(declared("robot", storedLeaseIssuer)))
	require.False(t, declaresReservedIssuer(declared("robot")))
	require.False(t, declaresReservedIssuer(credential.Inventory{}))
}

func TestABindThatFailsInAnyStepFailsTheLoadAndEndsTheProcess(t *testing.T) {
	require.Equal(t, credentialCanary, devdiag.Redact(credentialCanary), "the redactor leaves the canary alone, so that its absence from the logs says something")
	for _, test := range []struct {
		mode   string
		reason credentialReason
		cause  UnloadCause
		// heard is what the host said to the plugin, when the plugin is one that writes it down (nil: not checked).
		heard []string
	}{
		{credentialModeClosed, bindRefused, UnloadFailed, nil},
		{credentialModeWrongVersion, bindRefused, UnloadFailed, []string{"negotiate", "declarations", "bind"}},
		{credentialModeBindError, bindRefused, UnloadFailed, []string{"negotiate", "declarations", "bind"}},
		{credentialModeNegotiateError, bindNegotiationRefused, UnloadFailed, []string{"negotiate"}},
		// The host does not go on to bind a plugin whose declarations it refused.
		{credentialModeForeignDeclarations, bindDeclarationsRefused, UnloadFailed, []string{"negotiate", "declarations"}},
		// Nor one that declares an issuer under the name that a lease of a credential that a user entered carries. The SDK
		// refuses that declaration itself, in the host's client, before declaresReservedIssuer is asked (see
		// TestTheHostRefusesAnIssuerOfTheNameThatItReserves for the host's own check).
		{credentialModeReservedIssuer, bindDeclarationsRefused, UnloadFailed, []string{"negotiate", "declarations"}},
		// Nor one whose presentation the SDK's client in the host refuses: a title with markup, which a person would read, or a title that
		// is plain text of a plugin that did not name credential.presentation.v1 (the host never reads what it did not agree).
		{credentialModeHostilePresentation, bindDeclarationsRefused, UnloadFailed, []string{"negotiate", "declarations"}},
		{credentialModeUnaskedPresentation, bindDeclarationsRefused, UnloadFailed, []string{"negotiate", "declarations"}},
		// The plugin that stalls has the bind and never answers it: the test ends the bind as a deadline does.
		{credentialModeStall, bindTimedOut, UnloadTimedOut, []string{"negotiate", "declarations", "bind"}},
	} {
		t.Run(test.mode, func(t *testing.T) {
			pm, recorder, logs := newCredentialBindManager(t)
			pids := installCredentialPlugin(t, pm, test.mode)
			before := goroutinesByCreator()
			// Every plugin but the stalling one ends the bind with its own answer, and the host's deadline is the
			// backstop that fails the test if it is the deadline that ends it (requireFailedCredentialLoad).
			var ended atomic.Bool
			var bindContext func(context.Context) (context.Context, func())
			if test.mode == credentialModeStall {
				bindContext = bindEndedByTheTest(pids, &ended)
			}
			watchCredential(pm, bindContext)

			_, err := pm.LoadPlugin(credentialPluginID, nil)

			requireFailedCredentialLoad(t, pm, err, test.reason)
			require.Equal(t, test.mode == credentialModeStall, ended.Load(), "the test ended the bind of the stalling plugin and of no other")
			processEnds(t, pids)
			requireGoroutinesBackTo(t, before, "a bind that failed leaves no goroutine of its own", credentialBindCreators()...)
			if test.heard != nil {
				require.Equal(t, test.heard, credentialHeardBy(t, pids))
			}
			events := recorder.getEvents()
			require.Equal(t, toldOf(credentialPluginID, string(test.cause)), toldUnloaded(t, events), "the window is told a code: %v", names(events))
			require.NotContains(t, fmt.Sprintf("%+v", events), credentialCanary)
			lines := logs.rendered()
			require.NotEmpty(t, lines)
			for _, line := range lines {
				require.NotContains(t, line, credentialCanary)
			}
		})
	}
}

// retirement of the bind at each site that retires a plugin's process, with a backend of no process.

func loadedCredentialFake(t *testing.T) (*pluginManager, *credentialClientFake, *plugintypes.PluginRecord) {
	t.Helper()
	pm, _, _ := newCredentialBindManager(t)
	fake := &credentialClientFake{}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.True(t, bound)
	pm.recordsMu.RLock()
	record := pm.records[credentialPluginID]
	pm.recordsMu.RUnlock()
	return pm, fake, record
}

func TestEveryPathThatRetiresAPluginProcessRetiresItsCredentialBind(t *testing.T) {
	retiredOnce := func(t *testing.T, pm *pluginManager, fake *credentialClientFake) {
		t.Helper()
		pm.credentialBinds.stopping.Wait()
		require.Equal(t, 1, fake.stopped(), "the bind was stopped, once")
		_, bound := boundCredentialOf(pm, credentialPluginID)
		require.False(t, bound)
	}
	t.Run("stopPlugin", func(t *testing.T) {
		pm, fake, record := loadedCredentialFake(t)
		require.NoError(t, pm.stopPlugin(record))
		retiredOnce(t, pm, fake)
		require.NoError(t, pm.stopPlugin(record), "stopping a plugin that is stopped is safe")
		retiredOnce(t, pm, fake)
	})
	t.Run("shutdownPlugin", func(t *testing.T) {
		pm, fake, record := loadedCredentialFake(t)
		require.NoError(t, pm.shutdownPlugin(credentialPluginID, record))
		retiredOnce(t, pm, fake)
		require.NoError(t, pm.shutdownPlugin(credentialPluginID, record))
		retiredOnce(t, pm, fake)
	})
	t.Run("unload", func(t *testing.T) {
		pm, fake, _ := loadedCredentialFake(t)
		require.NoError(t, pm.UnloadPlugin(credentialPluginID))
		retiredOnce(t, pm, fake)
	})
	t.Run("the host's shutdown", func(t *testing.T) {
		pm, fake, _ := loadedCredentialFake(t)
		pm.Shutdown()
		retiredOnce(t, pm, fake)
	})
	t.Run("a crash", func(t *testing.T) {
		pm, fake, _ := loadedCredentialFake(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // the manager's own retry gives up at once
		pm.ctx = ctx
		pm.reportCrash(credentialPluginID)
		retiredOnce(t, pm, fake)
		pm.reportCrash(credentialPluginID)
		retiredOnce(t, pm, fake)
	})
	t.Run("a fatal source transport, for the process that is the plugin's own", func(t *testing.T) {
		pm, fake, record := loadedCredentialFake(t)
		own := func(commit func()) bool { commit(); return true }
		stale := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
		pm.markFatalSourceTransport(credentialPluginID, stale, own)
		pm.credentialBinds.stopping.Wait()
		require.Zero(t, fake.stopped(), "the failure of a process that is no longer the plugin's retires nothing")
		pm.markFatalSourceTransport(credentialPluginID, record.Backend, func(func()) bool { return false })
		pm.credentialBinds.stopping.Wait()
		require.Zero(t, fake.stopped(), "nor does one the resource registration no longer owns")
		pm.markFatalSourceTransport(credentialPluginID, record.Backend, own)
		retiredOnce(t, pm, fake)
		pm.markFatalSourceTransport(credentialPluginID, record.Backend, own)
		retiredOnce(t, pm, fake)
	})
	t.Run("a start that fails after the bind", func(t *testing.T) {
		pm, _, _ := newCredentialBindManager(t)
		fake := &credentialClientFake{}
		installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
		for step, manager := range map[string]credentialProbeManager{
			"init":  {onInit: func(string) error { return errors.New("the host's manager refused") }, onStart: nil},
			"start": {onInit: nil, onStart: func(string) error { return errors.New("the host's manager refused") }},
		} {
			pm.managers["probe"] = manager
			before := fake.stopped()
			_, err := pm.LoadPlugin(credentialPluginID, nil)
			require.Error(t, err, step)
			pm.credentialBinds.stopping.Wait()
			require.Equal(t, before+1, fake.stopped(), "the failed load stopped the bind it made (%s)", step)
			_, bound := boundCredentialOf(pm, credentialPluginID)
			require.False(t, bound, step)
		}
	})
	t.Run("a bind that is still held when the process is made again", func(t *testing.T) {
		pm, fake, _ := loadedCredentialFake(t)
		other := &credentialClientFake{}
		declares := config.PluginMeta{ID: credentialPluginID, Capabilities: []string{credential.PluginID}}
		require.NoError(t, pm.bindCredential(credentialPluginID, declares, credentialFakeBackend(other)))
		pm.credentialBinds.stopping.Wait()
		require.Equal(t, 1, fake.stopped(), "the bind of the process that is gone is retired first")
		process := requireBoundCredential(t, pm, credentialPluginID)
		require.Same(t, other, process.client)
	})
}

func TestACrashRetiresTheCredentialBindBeforeAnythingIsToldOrRecovered(t *testing.T) {
	pm, fake, _ := loadedCredentialFake(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pm.ctx = ctx
	announced := false
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event != EventCrash {
			return
		}
		announced = true
		_, bound := boundCredentialOf(pm, credentialPluginID)
		require.False(t, bound, "the bind has left the holder, and its stop is under way, when the crash is announced")
	})

	pm.reportCrash(credentialPluginID)

	require.True(t, announced)
	pm.credentialBinds.stopping.Wait()
	require.Equal(t, 1, fake.stopped())
}

// The retirement of a bind does not wait for its stop: the bind has left the holder when it returns, whatever the stop is
// doing, a second retirement finds nothing and stops nothing, and the holder's lock is not held while the stop runs (a
// stop that asks the holder about a bind, as the SDK's callback service may while it drains, finds it free).
func TestRetiringABindDoesNotWaitForItsStop(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	var stops atomic.Int32
	started := make(chan struct{})
	released := make(chan struct{})
	pm.credentialBinds.processes = map[string]credentialProcess{credentialPluginID: {
		generation:  "generation",
		client:      &credentialClientFake{},
		credentials: credentialhost.NewGeneration(credentialPluginID, nil, nil),
		stop: func() {
			stops.Add(1)
			_, _ = boundCredentialOf(pm, credentialPluginID)
			close(started)
			<-released
		},
	}}

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		pm.retireCredential(credentialPluginID)
	}()
	select {
	case <-returned:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the retirement of a bind waited for its stop")
	}
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the stop of a retired bind never started")
	}
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound, "the bind is gone from the holder while its stop is still running")
	pm.retireCredential(credentialPluginID)
	close(released)
	pm.credentialBinds.stopping.Wait()
	require.EqualValues(t, 1, stops.Load(), "a second retirement stopped nothing")
}

// requireStopsReturn waits for the stops of the binds that were retired to return. The time it gives is only the backstop
// that fails the test: a stop that does not return is a test that fails, and does not hang.
func requireStopsReturn(t *testing.T, pm *pluginManager) {
	t.Helper()
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		pm.credentialBinds.stopping.Wait()
	}()
	select {
	case <-returned:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the stop of a retired bind did not return")
	}
}

func TestABindThatTheHostCannotCompleteInTimeFailsTheLoadAsTimedOut(t *testing.T) {
	pm, recorder, _ := newCredentialBindManager(t)
	fake := &credentialClientFake{serve: func(ctx context.Context) error {
		<-ctx.Done() // the plugin never answers
		return ctx.Err()
	}}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	// A deadline that has passed before the bind begins: the fake plugin's bind waits for it, so the outcome is the same
	// whatever the speed of the runner.
	pm.credentialBinds.timeout = time.Nanosecond

	_, err := pm.LoadPlugin(credentialPluginID, nil)

	require.Empty(t, fake.undatedCalls(), "every step of the bind has a deadline: the step that never answers is ended by it")
	requireFailedCredentialLoad(t, pm, err, bindTimedOut)
	require.Equal(t, toldOf(credentialPluginID, "timeout"), toldUnloaded(t, recorder.getEvents()))
}

func TestWhatAPeerAnswersACredentialStepWithIsNeverKept(t *testing.T) {
	for step, hook := range map[string]func(*credentialClientFake, func(context.Context) error){
		"negotiate":    func(f *credentialClientFake, fail func(context.Context) error) { f.negotiate = fail },
		"declarations": func(f *credentialClientFake, fail func(context.Context) error) { f.declarations = fail },
		"serve":        func(f *credentialClientFake, fail func(context.Context) error) { f.serve = fail },
	} {
		t.Run(step, func(t *testing.T) {
			pm, _, logs := newCredentialBindManager(t)
			fake := &credentialClientFake{}
			hook(fake, func(context.Context) error { return status.Error(codes.Internal, credentialCanary) })
			installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })

			_, err := pm.LoadPlugin(credentialPluginID, nil)

			requireFailedCredentialLoad(t, pm, err, map[string]credentialReason{
				"negotiate": bindNegotiationRefused, "declarations": bindDeclarationsRefused, "serve": bindRefused,
			}[step])
			for _, line := range logs.rendered() {
				require.NotContains(t, line, credentialCanary)
			}
		})
	}
}

func TestAPluginIsBoundForActivitiesAndForCredentialsThroughOneMultiplexedConnection(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pm.activities = activityBrokerManager(activityObserverService(t)).activities
	installCredentialPlugin(t, pm, credentialModeSDK)
	before := goroutinesByCreator()
	loadCredentialPlugin(t, pm)

	requireBoundCredential(t, pm, credentialPluginID)
	pm.activities.mu.Lock()
	_, reporting := pm.activities.processes[credentialPluginID]
	pm.activities.mu.Unlock()
	require.True(t, reporting, "the plugin's activities are bound too")

	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
	pm.activities.mu.Lock()
	_, reporting = pm.activities.processes[credentialPluginID]
	pm.activities.mu.Unlock()
	require.False(t, reporting)
	requireGoroutinesBackTo(t, before, "neither bind outlives the process", credentialBindCreators()...)
}

func TestAReloadedPluginIsBoundAgainThroughANewTransportAndANewClient(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeSDK)
	before := goroutinesByCreator()
	loadCredentialPlugin(t, pm)
	first := requireBoundCredential(t, pm, credentialPluginID)
	requireBindGoroutines(t, before)
	oneBind := goroutinesByCreator()

	_, err := pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	second := requireBoundCredential(t, pm, credentialPluginID)

	require.NotEqual(t, first.generation, second.generation)
	require.NotSame(t, first.client, second.client, "the client of the old process is not reused")
	processIDs := pidsIn(t, pids)
	require.Len(t, processIDs, 2)
	requireProcessEnds(t, processIDs[0])
	// The first bind ended: no function has started more goroutines than it had when the first bind was the only one
	// that was live, and the new process holds the one that is live now. (Asking the old client to bind again would not
	// say so: the SDK refuses a second bind on a client that has one, so it errors on a bind that is still live.)
	requireGoroutinesBackTo(t, oneBind, "the first bind ended and the new process holds the only one", credentialBindCreators()...)
}

func TestARetiredBindLeavesNoGoroutineBehind(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	installCredentialPlugin(t, pm, credentialModeSDK)
	// A first cycle starts what a process and its connection start once, which is not the bind's.
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	before := goroutinesByCreator()

	for range 3 {
		_, err = pm.LoadPlugin(credentialPluginID, nil)
		require.NoError(t, err)
		requireBindGoroutines(t, before)

		require.NoError(t, pm.UnloadPlugin(credentialPluginID))
		requireGoroutinesBackTo(t, before, "no function has started more goroutines than it had before the cycle")
	}
}

func TestARetiredBindStopsServingAPluginThatKeepsRunning(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	installCredentialPlugin(t, pm, credentialModeSDK)
	before := goroutinesByCreator()
	loadCredentialPlugin(t, pm)
	pm.recordsMu.RLock()
	record := pm.records[credentialPluginID]
	pm.recordsMu.RUnlock()
	requireBoundCredential(t, pm, credentialPluginID)
	requireBindGoroutines(t, before)

	require.NoError(t, pm.stopPlugin(record))

	requireGoroutinesBackTo(t, before, "the goroutines of the bind end with the bind, and the process is still running", credentialBindCreators()...)
	require.False(t, record.Backend.Exited(), "stopping the controllers ends the bind and leaves the process to its shutdown")
}

func TestACrashedProcessIsRetiredWithoutWaitingForIt(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeSDK)
	before := goroutinesByCreator()
	// The manager's context is set before the load, as Initialize sets it before any plugin operation: the goroutine that
	// waits for the bind (watchCredential) reads it when it sees the loss of the process, and nothing orders that read
	// after a write the test made once the load had started it.
	ctx, cancel := context.WithCancel(t.Context())
	pm.ctx = ctx
	loadCredentialPlugin(t, pm)
	cancel() // the manager's own retry gives up at once
	for _, pid := range pidsIn(t, pids) {
		killProcess(pid)
		requireProcessEnds(t, pid)
	}

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		pm.reportCrash(credentialPluginID)
	}()

	select {
	case <-finished:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the handling of a crash waited for a process that is gone")
	}
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
	requireGoroutinesBackTo(t, before, "the goroutines of the bind end with the bind", credentialBindCreators()...)
}

// A crash whose bind loss the manager sees before the crash is reported is recovered once, by the goroutine that saw the loss
// (watchCredential), and the report that follows finds the plugin being recovered and returns without waiting for the recovery
// or the process. The recovery is held where it tells the window of the crash, so that the report comes while it runs.
func TestACrashWhoseBindLossIsSeenFirstIsRecoveredOnceAndItsReportWaitsForNothing(t *testing.T) {
	pm, events, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeSDK)
	told := make(chan struct{})
	release := make(chan struct{})
	var tell, free sync.Once
	pm.emitter = extensionEventFunc(func(event string, args ...any) {
		events.Emit(event, args...)
		if event == EventCrash {
			tell.Do(func() { close(told) })
			<-release
		}
	})
	// The watch over the process may see the same crash first: its report is held until the loss of the bind was.
	pm.crashReported = func() {
		select {
		case <-told:
		case <-t.Context().Done():
		}
	}
	before := goroutinesByCreator()
	// Set before the load, for the reason TestACrashedProcessIsRetiredWithoutWaitingForIt gives.
	ctx, cancel := context.WithCancel(t.Context())
	pm.ctx = ctx
	loadCredentialPlugin(t, pm)
	// The recovery holds the plugin's lock while it is held, and the unload of the cleanup above waits for that lock.
	t.Cleanup(func() { free.Do(func() { close(release) }) })
	cancel() // the manager's own retry gives up at once
	for _, pid := range pidsIn(t, pids) {
		killProcess(pid)
		requireProcessEnds(t, pid)
	}
	select {
	case <-told:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the loss of the bind was not handed to recovery")
	}

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		pm.reportCrash(credentialPluginID)
	}()
	select {
	case <-finished:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the report of the crash waited for the recovery of the lost bind")
	}
	free.Do(func() { close(release) })

	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
	require.Equal(t, 1, countEvents(events.getEvents(), EventCrash), "the crash was told once")
	requireGoroutinesBackTo(t, before, "the goroutines of the bind and of its recovery end with them",
		append(credentialBindCreators(), "(*pluginManager).bindCredential", "(*pluginManager).watchCredential")...)
}
