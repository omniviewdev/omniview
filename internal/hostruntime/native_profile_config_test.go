//go:build !server

package hostruntime

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
)

func TestAFeatureChannelHasItsOwnWebView2Folder(t *testing.T) {
	folder := func(channel, root string) string {
		var options application.Options
		require.NoError(t, ConfigureNativeProfile(&options, instance.Profile{Descriptor: devcontract.InstanceDescriptor{
			Kind: "production", Channel: channel, StateRoot: root,
		}}))
		return options.Windows.WebviewUserDataPath
	}
	home := filepath.Join(t.TempDir(), "Jörg 田中")

	// Empty is the folder that WebView2 has always had, by the name of the executable. Nightly is installed over stable, and stays with it.
	require.Empty(t, folder("stable", filepath.Join(home, ".omniview")))
	require.Empty(t, folder("nightly", filepath.Join(home, ".omniview-nightly")))
	for _, channel := range []string{"feature-ui-next", "feature-look"} {
		root := filepath.Join(home, ".omniview-"+channel)
		require.Equal(t, filepath.Join(root, "webview"), folder(channel, root))
	}
}
