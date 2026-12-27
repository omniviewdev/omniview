package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

const (
	builtinID   = "fixture-builtin"
	builtinSlot = "token"
)

// builtinFixture is a manager with credential records over a real store and one built-in that declares a slot of a bearer
// token for each of its datasources.
type builtinFixture struct {
	*bindingFixture
	// ports are the ports that the activations were given, in order.
	ports []plugintypes.CredentialPort
}

func builtinEntry(ports *[]plugintypes.CredentialPort) CatalogEntry {
	return CatalogEntry{
		Metadata: config.PluginMeta{ID: builtinID, Name: "Fixture", Version: "1.0.0", Capabilities: []string{"signals"}},
		Credentials: &BuiltinCredentials{
			Declarations: credential.Inventory{
				Slots: []credential.Slot{{Name: builtinSlot, Accepts: []string{credential.TypeBearer}}},
			},
			NewBackend: func(_ context.Context, port plugintypes.CredentialPort) (plugintypes.PluginBackend, error) {
				*ports = append(*ports, port)
				return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
			},
		},
	}
}

func newBuiltinFixture(t *testing.T) *builtinFixture {
	t.Helper()
	f := &builtinFixture{bindingFixture: newBindingFixture(t)}
	catalog, err := NewCatalog([]CatalogEntry{builtinEntry(&f.ports)})
	require.NoError(t, err)
	f.pm.catalog = catalog
	require.NoError(t, f.pm.discoverBuiltins(nil))
	f.load(builtinID)
	require.Len(t, f.ports, 1)
	return f
}

// port is the port of the activation that runs.
func (f *builtinFixture) port() plugintypes.CredentialPort { return f.ports[len(f.ports)-1] }

func (f *builtinFixture) token(value string) credentialhost.CredentialID {
	f.t.Helper()
	return f.create(builtinID, credential.TypeBearer, tokenMaterial(value))
}

// secret reads the token of a datasource through the port, as the provider does for one request.
func secret(t *testing.T, port plugintypes.CredentialPort, datasource string) (string, error) {
	t.Helper()
	lease, release, err := port.Lease(t.Context(), datasource, builtinSlot, nil)
	if err != nil {
		require.Nil(t, release)
		require.Nil(t, lease.Material)
		return "", err
	}
	defer release()
	return string(lease.Material["token"]), nil
}

func requireSecret(t *testing.T, port plugintypes.CredentialPort, datasource, want string) {
	t.Helper()
	got, err := secret(t, port, datasource)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func requireNoSecret(t *testing.T, port plugintypes.CredentialPort, datasource string) error {
	t.Helper()
	got, err := secret(t, port, datasource)
	require.Error(t, err)
	require.Empty(t, got)
	return err
}

func TestABuiltinSlotBindsAfterTheGrant(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	approver := &answeringApprover{answer: nil}
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, approver, nil)

	declared := service.GetCredentialDeclarations(builtinID)
	require.Equal(t, DeclarationsKnown, declared.Reason)
	require.Len(t, declared.Slots, 1)
	result, err := service.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, string(id), BindingApplyModeNow)

	require.NoError(t, err)
	require.Equal(t, BindingResultNextStart, result.Result, "no connection is started again: the next request reads it")
	require.Len(t, approver.asked, 1)
	require.Equal(t, builtinID, approver.asked[0].Plugin)
	require.Equal(t, "Fixture", approver.asked[0].PluginName)
	requireSecret(t, f.port(), "one", "t-one")
}

func TestABuiltinsBindingChangeIsTold(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	var told []string
	OnBoundSecretChange(f.pm, func(pluginID, connectionID, datasource string) {
		told = append(told, pluginID+"/"+connectionID+"/"+datasource)
	})

	_, err := f.pm.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, id, BindingApplyAtNextStart)
	require.NoError(t, err)
	_, err = f.pm.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, id, BindingApplyAtNextStart)
	require.NoError(t, err)
	_, err = f.pm.ClearCredentialBinding(t.Context(), builtinID, "one", builtinSlot, BindingApplyAtNextStart)
	require.NoError(t, err)

	require.Equal(t, []string{builtinID + "//one", builtinID + "//one"}, told, "a binding as it was is no change")
}

// What is told of a change may read the bindings or take time, so no connection's writers wait for it.
func TestABindingChangeIsToldWithNoWritersLockHeld(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	var held []int
	OnBoundSecretChange(f.pm, func(string, string, string) {
		locks := &f.pm.credentialBinds.writers
		locks.mu.Lock()
		defer locks.mu.Unlock()
		held = append(held, len(locks.held))
	})

	_, err := f.pm.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, id, BindingApplyAtNextStart)

	require.NoError(t, err)
	require.Equal(t, []int{0}, held)
}

func TestNoGrantNoSecret(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	approver := &answeringApprover{answer: ErrCredentialGrantDenied}
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, approver, nil)

	_, err := service.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, string(id), BindingApplyModeNextStart)

	require.Error(t, err)
	require.Len(t, approver.asked, 1)
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured)
}

func TestAnUnboundSlotGivesNoSecret(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured)

	f.set(builtinID, "one", builtinSlot, id)
	requireSecret(t, f.port(), "one", "t-one")
	f.clear(builtinID, "one", builtinSlot)
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured, "at the next request")

	_, _, err := f.port().Lease(t.Context(), "one", "another-slot", nil)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	_, err = f.pm.SetCredentialBinding(t.Context(), builtinID, "one", "another-slot", id, BindingApplyAtNextStart)
	require.ErrorIs(t, err, ErrCredentialBinding)
}

func TestAnotherDatasourcesSecretIsNotGiven(t *testing.T) {
	f := newBuiltinFixture(t)
	f.set(builtinID, "one", builtinSlot, f.token("t-one"))
	require.ErrorIs(t, requireNoSecret(t, f.port(), "two"), credentialhost.ErrNotConfigured)

	f.set(builtinID, "two", builtinSlot, f.token("t-two"))
	requireSecret(t, f.port(), "one", "t-one")
	requireSecret(t, f.port(), "two", "t-two")

	// A removed datasource forgets its binding, so that one made later under its id has none.
	require.NoError(t, f.port().Forget(t.Context(), "one"))
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured)
	require.Empty(t, f.listed(builtinID, "one"))
	requireSecret(t, f.port(), "two", "t-two")
}

func TestAStoppedBuiltinGetsNothing(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	f.set(builtinID, "one", builtinSlot, id)
	first := f.port()

	_, err := f.pm.SetPluginEnabled(builtinID, false)
	require.NoError(t, err)

	require.ErrorIs(t, requireNoSecret(t, first, "one"), ErrCredentialPluginNotBound)
	require.Equal(t, DeclarationsNotLoaded, f.pm.CredentialDeclarations(builtinID).Reason)
	_, err = f.pm.SetCredentialBinding(t.Context(), builtinID, "two", builtinSlot, id, BindingApplyAtNextStart)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound)
	require.ErrorIs(t, first.Forget(t.Context(), "one"), ErrCredentialPluginNotBound)

	_, err = f.pm.SetPluginEnabled(builtinID, true)
	require.NoError(t, err)
	f.load(builtinID)
	// The port of an activation that ended answers nothing, whatever runs now, and removes nothing.
	require.ErrorIs(t, requireNoSecret(t, first, "one"), ErrCredentialPluginNotBound)
	require.ErrorIs(t, first.Forget(t.Context(), "one"), ErrCredentialPluginNotBound)
	requireSecret(t, f.port(), "one", "t-one")
	// The built-in repeats a removal that failed on the port of the activation that runs.
	require.NoError(t, f.port().Forget(t.Context(), "one"))
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured)
}

func TestADisabledThenEnabledBuiltinKeepsItsBinding(t *testing.T) {
	f := newBuiltinFixture(t)
	f.set(builtinID, "one", builtinSlot, f.token("t-one"))

	_, err := f.pm.SetPluginEnabled(builtinID, false)
	require.NoError(t, err)
	_, err = f.pm.SetPluginEnabled(builtinID, true)
	require.NoError(t, err)
	f.load(builtinID)

	require.Len(t, f.ports, 2)
	requireSecret(t, f.port(), "one", "t-one")
	require.Len(t, f.listed(builtinID, "one"), 1)
}

// The port is the host's own for what it composes: a plugin process has its bind and no other way, and a built-in is
// composed as one or the other.
func TestAProcessPluginIsStillRefusedWithoutItsBind(t *testing.T) {
	f := newBuiltinFixture(t)
	// Its process answers with no client of the bind.
	f.pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}
	installPluginFixture(t, f.pm, "process-plugin", []string{credential.PluginID}, true)
	_, err := f.pm.LoadPlugin("process-plugin", nil)
	require.Error(t, err)
	require.Equal(t, DeclarationsNotLoaded, f.pm.CredentialDeclarations("process-plugin").Reason)

	var ports []plugintypes.CredentialPort
	for name, change := range map[string]func(*CatalogEntry){
		"the capability of a process": func(e *CatalogEntry) { e.Metadata.Capabilities = []string{credential.PluginID} },
		"connections of its own":      func(e *CatalogEntry) { e.Metadata.Capabilities = []string{"resource"} },
		"two factories": func(e *CatalogEntry) {
			e.NewBackend = func(context.Context) (plugintypes.PluginBackend, error) { return nil, nil }
		},
		"no factory": func(e *CatalogEntry) { e.Credentials.NewBackend = nil },
		"no slot":    func(e *CatalogEntry) { e.Credentials.Declarations.Slots = nil },
		"a slot of no type": func(e *CatalogEntry) {
			e.Credentials.Declarations.Slots = []credential.Slot{{Name: builtinSlot}}
		},
		"a type of its own": func(e *CatalogEntry) {
			e.Credentials.Declarations.Slots[0].Accepts = []string{builtinID + ".token/v1"}
		},
		"a name that cannot be stored": func(e *CatalogEntry) {
			e.Credentials.Declarations.Slots[0].Name = strings.Repeat("a", 300)
		},
		"a slot twice": func(e *CatalogEntry) {
			e.Credentials.Declarations.Slots = append(e.Credentials.Declarations.Slots, e.Credentials.Declarations.Slots[0])
		},
		"an issuer": func(e *CatalogEntry) {
			e.Credentials.Declarations.Issuers = []credential.IssuerDeclaration{{ID: "x"}}
		},
	} {
		entry := builtinEntry(&ports)
		change(&entry)
		_, err = NewCatalog([]CatalogEntry{entry})
		require.Error(t, err, name)
	}
}

func TestADeletedCredentialStopsAtTheNextRead(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	f.set(builtinID, "one", builtinSlot, id)
	requireSecret(t, f.port(), "one", "t-one")

	_, err := f.pm.StoredCredentials().Replace(t.Context(), id, tokenMaterial("t-new"))
	require.NoError(t, err)
	requireSecret(t, f.port(), "one", "t-new")

	require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), id))
	require.Error(t, requireNoSecret(t, f.port(), "one"))
}

// A built-in reports no destination for its requests, so that a lease that its issuer restricts to an audience cannot be
// shown to be meant for one, and is refused as any other such use is.
func TestAnAudienceBoundLeaseIsRefusedToABuiltin(t *testing.T) {
	f := newBuiltinFixture(t)
	who := credentialhost.Requester{Plugin: builtinID, Connection: "one", Slot: builtinSlot}

	err := f.pm.credentialBinds.admitTarget(t.Context(), who, "an-id", []credential.Claim{{Kind: "host", Value: "a"}}, true)

	require.ErrorIs(t, err, credentialhost.ErrTargetMismatch)
}

// A removal that the built-in gave up on waiting for still happens: a person's change of the same datasource holds the
// turn to write, as it may for as long as a keychain's dialog takes.
func TestARemovalOutlivesItsContext(t *testing.T) {
	f := newBuiltinFixture(t)
	f.set(builtinID, "one", builtinSlot, f.token("t-one"))
	other := f.token("t-two")
	held, release := holdBindingWrite(f)
	changed := make(chan error, 1)
	ctx := t.Context()
	go func() {
		_, err := f.pm.SetCredentialBinding(ctx, builtinID, "one", builtinSlot, other, BindingApplyAtNextStart)
		changed <- err
	}()
	<-held
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	port := f.port()
	forgot := make(chan error, 1)
	go func() { forgot <- port.Forget(cancelled, "one") }()

	select {
	case err := <-forgot:
		t.Errorf("the removal gave up with its context: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	release()

	require.NoError(t, <-changed)
	if !t.Failed() {
		require.NoError(t, <-forgot)
	}
	require.ErrorIs(t, requireNoSecret(t, f.port(), "one"), credentialhost.ErrNotConfigured)
	require.Empty(t, f.listed(builtinID, "one"))
}

// holdBindingWrite holds the next record that the store is given until release.
func holdBindingWrite(f *builtinFixture) (<-chan struct{}, func()) {
	held, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.hooked().hooks(nil, func(_ credentialstore.Record, next func() error) error {
		once.Do(func() { close(held); <-goOn })
		return next()
	})
	return held, func() { close(goOn) }
}

// heldSource holds a lease that its source has made, until release, and counts what is given back.
type heldSource struct {
	credentialhost.LeaseSource
	held, goOn chan struct{}
	once       sync.Once
	released   atomic.Int32
}

func holdLeases(f *builtinFixture) *heldSource {
	source := &heldSource{LeaseSource: f.pm.credentialBinds.source, held: make(chan struct{}), goOn: make(chan struct{})}
	f.pm.credentialBinds.source = source
	return source
}

func (s *heldSource) Lease(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credential.Lease, error) {
	lease, err := s.LeaseSource.Lease(ctx, who, id)
	s.once.Do(func() { close(s.held); <-s.goOn })
	return lease, err
}

func (s *heldSource) Release(lease credential.Lease) {
	s.released.Add(1)
	s.LeaseSource.Release(lease)
}

// What ends or changes a binding while a lease is being made: the lease is given back and nothing of it is served.
func TestALeaseThatWasOvertakenIsNotServed(t *testing.T) {
	for name, overtake := range map[string]func(t *testing.T, f *builtinFixture){
		"a stop": func(t *testing.T, f *builtinFixture) {
			_, err := f.pm.SetPluginEnabled(builtinID, false)
			require.NoError(t, err)
		},
		"a reload": func(t *testing.T, f *builtinFixture) {
			_, err := f.pm.ReloadPlugin(builtinID)
			require.NoError(t, err)
		},
		"an unbinding": func(_ *testing.T, f *builtinFixture) { f.clear(builtinID, "one", builtinSlot) },
		"another credential": func(_ *testing.T, f *builtinFixture) {
			f.set(builtinID, "one", builtinSlot, f.token("t-two"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBuiltinFixture(t)
			f.set(builtinID, "one", builtinSlot, f.token("t-one"))
			source := holdLeases(f)
			port := f.port()
			type answer struct {
				lease credential.Lease
				err   error
			}
			answered := make(chan answer, 1)
			ctx := t.Context()
			go func() {
				lease, _, err := port.Lease(ctx, "one", builtinSlot, nil)
				answered <- answer{lease, err}
			}()
			<-source.held

			overtake(t, f)
			close(source.goOn)

			got := <-answered
			require.Error(t, got.err)
			require.Nil(t, got.lease.Material)
			require.EqualValues(t, 1, source.released.Load())
		})
	}
}

func TestAFailedFactoryLeavesNoPort(t *testing.T) {
	var port plugintypes.CredentialPort
	var ports []plugintypes.CredentialPort
	entry := builtinEntry(&ports)
	entry.Credentials.NewBackend = func(_ context.Context, given plugintypes.CredentialPort) (plugintypes.PluginBackend, error) {
		port = given
		return nil, errors.New("no backend")
	}
	f := newBindingFixture(t)
	catalog, err := NewCatalog([]CatalogEntry{entry})
	require.NoError(t, err)
	f.pm.catalog = catalog
	require.NoError(t, f.pm.discoverBuiltins(nil))

	_, err = f.pm.LoadPlugin(builtinID, nil)

	require.Error(t, err)
	require.ErrorIs(t, requireNoSecret(t, port, "one"), ErrCredentialPluginNotBound)
}

// A recipe that is unbound while its first lease is made leaves no lease held for the built-in.
func TestARecipeUnboundWhileItIsReadIsNotKept(t *testing.T) {
	h := newLeaseEndHost(t)
	f := &builtinFixture{bindingFixture: h.bindingFixture}
	catalog, err := NewCatalog([]CatalogEntry{builtinEntry(&f.ports)})
	require.NoError(t, err)
	f.pm.catalog = catalog
	require.NoError(t, f.pm.discoverBuiltins(nil))
	f.load(builtinID)
	id := h.recipe()
	f.set(builtinID, "one", builtinSlot, id)
	store := f.hooked()
	held, goOn := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	store.hooks(func(got string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		record, readErr := next()
		if got == string(id) && reads.Add(1) == 2 {
			close(held)
			<-goOn
		}
		return record, readErr
	}, nil)
	port := f.port()
	answered := make(chan error, 1)
	ctx := t.Context()
	go func() {
		_, _, leaseErr := port.Lease(ctx, "one", builtinSlot, nil)
		answered <- leaseErr
	}()
	<-held

	f.clear(builtinID, "one", builtinSlot)
	close(goOn)

	require.Error(t, <-answered)
	readBy, _ := h.readBy(id)
	require.Empty(t, readBy)
}

// The question of a grant speaks of what a built-in's slots are bound for.
func TestABuiltinsGrantQuestionSpeaksOfDatasources(t *testing.T) {
	f := newBuiltinFixture(t)
	approver := &answeringApprover{answer: nil}
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, approver, nil)

	_, err := service.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, string(f.token("t-one")), BindingApplyModeNextStart)

	require.NoError(t, err)
	require.Len(t, approver.asked, 1)
	_, message := readPrompt(approver.asked[0])
	require.Contains(t, message, "no data source of it uses this credential")
	require.NotContains(t, message, "connection")
}

func TestNoSecretIsInAnErrorOrALog(t *testing.T) {
	const value = "Bearer-s3cr3t-value"
	sink := newManagerRecordingBackend()
	f := newBuiltinFixture(t)
	f.pm.logger = logging.New(logging.Config{
		Name: "omniview", Backend: sink, Level: logging.NewLevelController(logging.LevelDebug),
	})
	id := f.token(value)
	f.set(builtinID, "one", builtinSlot, id)
	requireSecret(t, f.port(), "one", value)

	var said []string
	said = append(said, requireNoSecret(t, f.port(), "two-"+value).Error())
	require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), id))
	said = append(said, requireNoSecret(t, f.port(), "one").Error())
	f.openErr = errors.New("store " + value)
	_, err := f.pm.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, id, BindingApplyAtNextStart)
	said = append(said, err.Error())

	said = append(said, sink.rendered()...)
	require.False(t, slices.ContainsFunc(said, func(line string) bool { return strings.Contains(line, "s3cr3t") }), "%q", said)
}
