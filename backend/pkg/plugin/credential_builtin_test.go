package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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
	lease, release, err := port.Lease(t.Context(), datasource, builtinSlot)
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

	_, _, err := f.port().Lease(t.Context(), "one", "another-slot")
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
	f.port().Forget(t.Context(), "one")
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
	first.Forget(t.Context(), "one")

	_, err = f.pm.SetPluginEnabled(builtinID, true)
	require.NoError(t, err)
	f.load(builtinID)
	// The port of an activation that ended answers nothing, whatever runs now, and removes nothing.
	require.ErrorIs(t, requireNoSecret(t, first, "one"), ErrCredentialPluginNotBound)
	first.Forget(t.Context(), "one")
	requireSecret(t, f.port(), "one", "t-one")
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
