package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// A registry receipt belongs to the installation, not to the requesting window.
type receiptInventory struct {
	Manager
	receipt plugintypes.ArchiveProvenance
}

func (m receiptInventory) GetPlugin(string) (plugintypes.PluginInfo, error) {
	return plugintypes.PluginInfo{ArchiveProvenance: m.receipt}, nil
}
func (m receiptInventory) ListPlugins() []plugintypes.PluginInfo {
	return []plugintypes.PluginInfo{{ArchiveProvenance: m.receipt}}
}

func TestRemoteRegistryReceiptPrivacy(t *testing.T) {
	receipt := plugintypes.ArchiveProvenance{Kind: plugintypes.ArchiveRegistry, RegistryName: "Team", RegistryID: "private-source", RegistryURL: "https://registry.example.test", VerifiedSHA256: "digest"}
	local := false
	wrapper := ServiceWrapper{Mgr: receiptInventory{receipt: receipt}, AuthorizePrivateRegistry: func(context.Context) bool { return local }}
	ctx := t.Context()
	for _, access := range []bool{false, true} {
		local = access
		want := receipt
		if !local {
			want.RegistryID, want.RegistryName, want.RegistryURL = "", "", ""
		}
		one, err := wrapper.GetPlugin(ctx, "windward")
		require.NoError(t, err)
		require.Equal(t, want, one.ArchiveProvenance)
		require.Equal(t, want, wrapper.ListPlugins(ctx)[0].ArchiveProvenance)
	}
}

func TestRemoteCannotInstallLocalArchives(t *testing.T) {
	requireNoLocalInstall(t, &ServiceWrapper{AuthorizePrivateRegistry: func(context.Context) bool { return false }})
}

// A host that never set AuthorizePrivateRegistry can tell no caller apart, so every caller is refused what only the person's own window may do.
func TestAHostWithoutACallerCheckRefusesLocalAccess(t *testing.T) {
	receipt := plugintypes.ArchiveProvenance{Kind: plugintypes.ArchiveRegistry, RegistryName: "Team", RegistryID: "private-source", RegistryURL: "https://registry.example.test"}
	wrapper := &ServiceWrapper{Mgr: receiptInventory{receipt: receipt}}
	requireNoLocalInstall(t, wrapper)
	ctx := t.Context()
	_, err := wrapper.ResolveInterruptedInstall(ctx, "windward", true)
	require.ErrorIs(t, err, errPersonOnly)
	_, err = wrapper.ListKeptPluginFiles(ctx)
	require.ErrorIs(t, err, errPersonOnly)
	require.ErrorIs(t, wrapper.DeleteKeptPluginFiles(ctx, "windward"), errPersonOnly)
	require.Equal(t, plugintypes.ArchiveProvenance{Kind: plugintypes.ArchiveRegistry}, wrapper.ListPlugins(ctx)[0].ArchiveProvenance)
}

func requireNoLocalInstall(t *testing.T, wrapper *ServiceWrapper) {
	t.Helper()
	ctx := t.Context()
	_, err := wrapper.InstallDevPluginFromPath(ctx, "path")
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.InstallPluginFromPath(ctx, "path")
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.InstallFromPathPrompt(ctx)
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.PickNewLocalPlugin(ctx)
	require.ErrorIs(t, err, errLocalInstallOnly)
	require.ErrorIs(t, wrapper.InstallNewLocalPlugin(ctx, "token"), errLocalInstallOnly)
	for _, options := range []*LoadPluginOptions{{DevMode: true}, {DevModePath: "local-path"}} {
		_, err = wrapper.LoadPlugin(ctx, "windward", options)
		require.ErrorIs(t, err, errLocalInstallOnly)
	}
}

// A window's page, and so a plugin's, never names a path: a path is a first-party tool's to give. A host that never set AuthorizeLocalInstall has no such tool.
func TestAWindowCannotNameAPathToInstall(t *testing.T) {
	for name, tool := range map[string]func(context.Context) bool{"not a tool": func(context.Context) bool { return false }, "no tool check": nil} {
		t.Run(name, func(t *testing.T) {
			wrapper := ServiceWrapper{AuthorizePrivateRegistry: func(context.Context) bool { return true }, AuthorizeLocalInstall: tool}
			ctx := t.Context()
			_, err := wrapper.InstallPluginFromPath(ctx, "path")
			require.ErrorIs(t, err, errPathInstall)
			_, err = wrapper.InstallDevPluginFromPath(ctx, "path")
			require.ErrorIs(t, err, errPathInstall)
			_, err = wrapper.LoadPlugin(ctx, "windward", &LoadPluginOptions{DevModePath: "local-path"})
			require.ErrorIs(t, err, errPathInstall)
		})
	}
}
