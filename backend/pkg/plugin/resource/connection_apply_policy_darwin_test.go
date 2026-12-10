//go:build darwin && !ios && cgo && !server

package resource

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/applypolicy"
	"github.com/omniviewdev/omniview/internal/devcontract"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/stretchr/testify/require"
)

func TestConnectionProfileChangesRevokeApplyPolicyBeforeProviderMutation(t *testing.T) {
	if os.Getenv("OMNIVIEW_KEYCHAIN_TEST") != "1" {
		t.Skip("set OMNIVIEW_KEYCHAIN_TEST=1 to exercise a disposable native Keychain")
	}
	state := t.TempDir()
	keychain := filepath.Join(state, "profile-apply-policy.keychain-db")
	security := func(t *testing.T, args ...string) {
		t.Helper()
		output, err := exec.CommandContext(t.Context(), "/usr/bin/security", args...).CombinedOutput()
		require.NoError(t, err, "security %s: %s", args[0], output)
	}
	security(t, "create-keychain", "-p", "test", keychain)
	t.Cleanup(func() { _ = exec.Command("/usr/bin/security", "delete-keychain", keychain).Run() })
	security(t, "set-keychain-settings", keychain)
	security(t, "unlock-keychain", "-p", "test", keychain)
	t.Setenv("OMNIVIEW_DEV_APPLY_KEYCHAIN", keychain)
	profile := devcontract.InstanceDescriptor{Kind: "development", Channel: "local", InstanceID: "fixture", WorkspaceID: "fixture", StateRoot: state}
	store := applypolicy.Open(profile)
	require.NotNil(t, store)

	const owner = "kubernetes"
	native := profileTestConnection("reusable", "A")
	second := profileTestConnection("untouched", "B")
	scope := applypolicy.Scope{Owner: owner, Provider: owner, Connection: native.ID, Continuity: "fixture-cluster-uid"}
	other := scope
	other.Connection = second.ID
	gvr := applypolicy.GVR{Group: "apps", Version: "v1", Resource: "deployments"}
	ctx := testInvocationContext()
	enroll := func(t *testing.T, scope applypolicy.Scope) {
		t.Helper()
		before := store.Current(ctx, scope, gvr)
		require.True(t, before.RequireReview)
		require.True(t, before.Editable)
		require.NoError(t, store.SetDefault(ctx, scope, gvr, before, true))
	}
	grant := func() applypolicy.Decision { return store.Current(ctx, scope, gvr) }
	start := func() (*controller, *mockProvider) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.editors.policy = applypolicy.Open(profile)
		provider := connectionOverlayTestProvider(native, second)
		provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{native, second}, nil }
		registerMockPlugin(ctrl, owner, provider)
		return ctrl, provider
	}

	enroll(t, scope)
	enroll(t, other)
	original := grant()
	ctrl, provider := start()
	_, err := ctrl.LoadConnections(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, original, grant(), "normal first discovery must not clear existing enrollment")

	t.Run("display only and ordinary restart preserve grants", func(t *testing.T) {
		display := native
		display.Name = "a different display name"
		_, err := ctrl.SaveConnectionProfile(ctx, owner, display, nil)
		require.NoError(t, err)
		restarted, restartedProvider := start()
		restarted.pluginStoreFn = ctrl.pluginStoreFn
		connections, err := restarted.LoadConnections(ctx, owner)
		require.NoError(t, err)
		require.Contains(t, connections, display)
		require.Equal(t, original, restarted.editors.policy.Current(ctx, scope, gvr))
		ctrl, provider = restarted, restartedProvider
	})

	t.Run("canceled revocation never reaches provider", func(t *testing.T) {
		held, release, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		var once sync.Once
		defer once.Do(func() { close(release) })
		go func() {
			result <- store.IfCurrent(t.Context(), scope, gvr, original, func() error {
				close(held)
				<-release
				return nil
			})
		}()
		select {
		case <-held:
		case err := <-result:
			t.Fatalf("could not hold policy fence: %v", err)
		case <-time.After(2 * time.Second):
			t.Fatal("policy fence did not start")
		}
		blocked := make(chan struct{})
		ctrl.SetConnectionChangeHook(func(string, string) func() { close(blocked); return nil })
		defer ctrl.SetConnectionChangeHook(nil)
		calls := make(chan struct{}, 1)
		provider.ApplyConnectionOverlayFunc = func(context.Context, resourcev2.ConnectionOverlay) error {
			calls <- struct{}{}
			return errors.New("profile mutation reached provider")
		}
		defer func() { provider.ApplyConnectionOverlayFunc = nil }()
		changeCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		changed := make(chan error, 1)
		go func() {
			_, err := ctrl.SaveConnectionProfile(changeCtx, owner, profileTestConnection(native.ID, "C"), nil)
			changed <- err
		}()
		select {
		case <-blocked:
		case err := <-changed:
			t.Fatalf("route did not enter the reconfiguration fence: %v", err)
		case <-time.After(2 * time.Second):
			t.Fatal("route did not start reconfiguration")
		}
		cancel()
		require.Equal(t, "CANCELLED", resourcev2.ErrorCode(waitProfileFence(t, changed)))
		require.Empty(t, calls)
		once.Do(func() { close(release) })
		require.NoError(t, waitProfileFence(t, result))
		require.Equal(t, original, grant(), "canceled revocation did not replace the profile")
	})

	t.Run("locked keychain refuses retarget while preserving old connection", func(t *testing.T) {
		security(t, "lock-keychain", keychain)
		defer security(t, "unlock-keychain", "-p", "test", keychain)
		_, err := ctrl.SaveConnectionProfile(ctx, owner, profileTestConnection(native.ID, "C"), nil)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		connections, err := provider.ListConnections(ctx)
		require.NoError(t, err)
		require.Equal(t, "A", connections[0].Data["endpoint"])
		active, err := ctrl.GetConnection(ctx, owner, native.ID)
		require.NoError(t, err)
		require.Equal(t, "A", active.Data["endpoint"])
	})
	require.Equal(t, original, grant(), "unapplied retarget leaves original profile and grant intact")

	t.Run("provider rejection cannot restore a revoked grant", func(t *testing.T) {
		provider.ApplyConnectionOverlayFunc = func(ctx context.Context, _ resourcev2.ConnectionOverlay) error {
			require.True(t, store.Current(ctx, scope, gvr).RequireReview, "provider sees revocation before the retarget")
			return errors.New("endpoint rejected")
		}
		defer func() { provider.ApplyConnectionOverlayFunc = nil }()
		_, err := ctrl.SaveConnectionProfile(ctx, owner, profileTestConnection(native.ID, "C"), nil)
		require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
		require.True(t, grant().RequireReview)
		require.ErrorIs(t, store.IfCurrent(ctx, scope, gvr, original, func() error { return nil }), applypolicy.ErrChanged)
	})

	t.Run("successful retarget retires the grant at the same ID and UID", func(t *testing.T) {
		enroll(t, scope)
		result, err := ctrl.SaveConnectionProfile(ctx, owner, profileTestConnection(native.ID, "C"), nil)
		require.NoError(t, err)
		require.Equal(t, "C", result.Profile.Connection.Data["endpoint"])
		require.True(t, grant().RequireReview)
	})

	t.Run("explicit reset clears policy with the same client configuration", func(t *testing.T) {
		_, err := ctrl.SaveConnectionProfile(ctx, owner, native, nil)
		require.NoError(t, err)
		enroll(t, scope)
		reset, err := ctrl.ResetConnectionProfile(ctx, owner, native.ID)
		require.NoError(t, err)
		require.Equal(t, "A", reset.Profile.Connection.Data["endpoint"])
		require.True(t, grant().RequireReview)
	})

	t.Run("remove and reuse of the same ID and UID do not retain consent", func(t *testing.T) {
		enroll(t, scope)
		require.NoError(t, ctrl.RemoveConnection(ctx, owner, native.ID))
		require.True(t, grant().RequireReview)
		// Model an orphan from a previous build that could remove a profile but
		// did not know how to revoke its policy. Reuse must clear the orphan too.
		enroll(t, scope)
		_, err := ctrl.SaveConnectionProfile(ctx, owner, native, nil)
		require.NoError(t, err)
		require.True(t, grant().RequireReview)
	})
	require.False(t, store.Current(ctx, other, gvr).RequireReview, "revocation must not touch a different route")
}
