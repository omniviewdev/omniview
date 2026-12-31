//go:build !server

package hostruntime

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// ConfigureNativeProfile runs before application.New and again after acquiring
// the stable profile guard. Stock WebKit uses the immutable bundle's default
// persistent datastore on Mac.
func ConfigureNativeProfile(options *application.Options, profile instance.Profile) error {
	if profile.Descriptor.Kind != "development" {
		// Without a folder WebView2 takes one by the name of the executable, which is Omniview.exe in every channel. A feature channel is
		// installed beside the stable app and gets its own; nightly is installed over it, and both keep the one they have.
		if releasechannel.IsFeature(profile.Descriptor.Channel) {
			options.Windows.WebviewUserDataPath = filepath.Join(profile.Descriptor.StateRoot, "webview")
		}
		return nil
	}
	options.Windows.WebviewUserDataPath = profile.WebviewRoot
	nativeID := "dev.omniview.workspace.w" + strings.ReplaceAll(profile.Descriptor.WorkspaceID, "-", "")
	options.Linux.ProgramName = nativeID
	options.Linux.ApplicationID = nativeID
	if runtime.GOOS == "linux" {
		if err := profile.ValidateNativeHostEnvironment(os.Getenv); err != nil {
			return err
		}
		if _, err := instance.RestoreNativeChildEnvironment(os.Environ()); err != nil {
			return fmt.Errorf("invalid native host environment: %w", err)
		}
	}
	return validateNativeBundle(profile)
}

// PrepareProfileRuntime prepares the resolved profile's runtime directories.
func PrepareProfileRuntime(profile instance.Profile) error {
	return profile.PrepareRuntime()
}
