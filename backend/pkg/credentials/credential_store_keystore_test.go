package credentials

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// A production instance gets the keystore of the platform where the build has one, and none where it has not. The selection reads
// the descriptor that instance.Resolve made, and a descriptor that is not exactly the one it makes of a production instance gets
// no keystore on any platform.
func TestAProductionInstanceGetsTheKeystoreOfThePlatformAndNeverTheDevelopmentCustody(t *testing.T) {
	home := t.TempDir()
	for _, channel := range []string{"stable", "nightly", "feature-abc"} {
		t.Run(channel, func(t *testing.T) {
			profile := resolveProduction(t, home, channel)

			custody, reason := credentialCustody(profile.Descriptor, credentialStateRoot(t, profile))

			assert.Equal(t, productionCustodyKind, custody.Kind())
			assert.NotEqual(t, keycustody.KindDevelopmentFile, custody.Kind())
			assert.Empty(t, reason)
		})
	}
}

func TestADescriptorThatIsNotExactlyAProductionInstanceGetsNoKeystore(t *testing.T) {
	home := t.TempDir()
	production := resolveProduction(t, home, "stable")
	root := credentialStateRoot(t, production)
	with := func(change func(*devcontract.InstanceDescriptor)) devcontract.InstanceDescriptor {
		descriptor := production.Descriptor
		change(&descriptor)
		return descriptor
	}
	for name, descriptor := range map[string]devcontract.InstanceDescriptor{
		"a kind in other letters":    with(func(d *devcontract.InstanceDescriptor) { d.Kind = "Production" }),
		"no kind":                    with(func(d *devcontract.InstanceDescriptor) { d.Kind = "" }),
		"the local channel":          with(func(d *devcontract.InstanceDescriptor) { d.Channel = "local" }),
		"a channel that is no one's": with(func(d *devcontract.InstanceDescriptor) { d.Channel = "beta" }),
		"a workspace":                with(func(d *devcontract.InstanceDescriptor) { d.WorkspaceID = hostCredentialTestWorkspace }),
		"a relative state root":      with(func(d *devcontract.InstanceDescriptor) { d.StateRoot = "state" }),
		"the zero descriptor":        {},
	} {
		t.Run(name, func(t *testing.T) {
			custody, reason := credentialCustody(descriptor, root)

			assert.Equal(t, keycustody.KindUnavailable, custody.Kind())
			assert.Empty(t, reason)
		})
	}
}

// A development instance is never given the keystore of the platform, whatever the platform is: it keeps its key in a file of its
// own, so that a development run never reaches into the user's keychain, and never needs it.
func TestADevelopmentInstanceNeverGetsTheKeystoreOfThePlatform(t *testing.T) {
	profile := resolveDevelopment(t, t.TempDir())

	custody, reason := credentialCustody(profile.Descriptor, credentialStateRoot(t, profile))

	assert.Equal(t, keycustody.KindDevelopmentFile, custody.Kind())
	assert.Empty(t, reason)
	_, err := keycustody.ProductionFrom(profile.Descriptor)
	require.ErrorIs(t, err, keycustody.ErrNotProduction, "and its descriptor names no production instance")
}

// promptSpy is a custody of the kind it wraps that notes, for each key it is asked for, whether the context allows it to wait for a
// person.
type promptSpy struct {
	keycustody.Custody
	allowed *[]bool
}

func (s promptSpy) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	*s.allowed = append(*s.allowed, keycustody.PromptsAllowed(ctx))
	return s.Custody.Open(ctx, scope)
}

// The start of the host never waits for a person, and what a person asks of the credentials may: the start opens the store under a
// context that says so, and the next use of it, a credential that is deleted here, does not.
func TestTheStartOpensTheStoreWithoutPromptsAndAnAttemptMayPrompt(t *testing.T) {
	profile := resolveDevelopment(t, t.TempDir())
	root := credentialStateRoot(t, profile)
	plantRecords(t, profile.Descriptor, root, "flux", "other")
	selected, refused := credentialCustody(profile.Descriptor, root)
	require.Empty(t, refused)
	var allowed []bool
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	records := wireCredentialStoreWith(context.Background(), spy, promptSpy{Custody: selected, allowed: &allowed}, "", root, logger)

	require.Len(t, spy.observers, 1)
	assert.Equal(t, []bool{false}, allowed, "the start asked for the key once, and not to be prompted")
	assert.Empty(t, unavailableReasons(sink))
	view, err := records.OwnerView(context.Background(), "flux")
	require.NoError(t, err)
	require.NoError(t, view.Delete(context.Background(), "flux-record"))
	require.GreaterOrEqual(t, len(allowed), 2, "the delete asked for the key to rewrite the store")
	for _, mayPrompt := range allowed[1:] {
		assert.True(t, mayPrompt, "and what a person asks of the credentials may be prompted")
	}
}
