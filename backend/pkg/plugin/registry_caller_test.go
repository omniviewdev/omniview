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
	wrapper := ServiceWrapper{Mgr: receiptInventory{receipt: receipt}, AuthorizePrivateMarketplace: func(context.Context) bool { return local }}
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
	wrapper := ServiceWrapper{AuthorizePrivateMarketplace: func(context.Context) bool { return false }}
	ctx := t.Context()
	_, err := wrapper.InstallDevPluginFromPath(ctx, "path")
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.InstallPluginFromPath(ctx, "path")
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.InstallFromPathPrompt(ctx)
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.InstallInDevMode(ctx)
	require.ErrorIs(t, err, errLocalInstallOnly)
	_, err = wrapper.PickNewLocalPlugin(ctx, false)
	require.ErrorIs(t, err, errLocalInstallOnly)
	require.ErrorIs(t, wrapper.InstallNewLocalPlugin(ctx, "token"), errLocalInstallOnly)
	for _, options := range []*LoadPluginOptions{{DevMode: true}, {DevModePath: "local-path"}} {
		_, err = wrapper.LoadPlugin(ctx, "windward", options)
		require.ErrorIs(t, err, errLocalInstallOnly)
	}
}
