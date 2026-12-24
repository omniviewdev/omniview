//go:build windows

package resource

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestProfileCredentialsWindowsRejectBroadenedDACL(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	connection := profileTestConnection("registry", "https://registry.example")
	token := "private-token-marker"
	_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", connection, &ConnectionProfileCredentials{Token: &token})
	require.NoError(t, err)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	stored, err := readDesiredConnections(root)
	require.NoError(t, err)
	file, err := root.OpenFile(profileCredentialPrefix+stored.Profiles[0].CredentialsRef, os.O_RDONLY, 0)
	require.NoError(t, err)
	defer file.Close()
	require.NoError(t, validateProfileCredentialFile(file))
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	require.NoError(t, err)
	public, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;WD)")
	require.NoError(t, err)
	dacl, _, err := public.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(root.ResolvePath(profileCredentialPrefix+stored.Profiles[0].CredentialsRef), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
	require.Error(t, validateProfileCredentialFile(file))
	_, err = readDesiredConnections(root)
	require.ErrorContains(t, err, "permissions are unsafe")
	_, err = ctrl.ListConnectionProfiles(testInvocationContext(), "plugin")
	require.Error(t, err)
	require.NotContains(t, err.Error(), token)
}

func TestProfileCredentialsWindowsRejectBroadParentBeforeCreation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	path := root.ResolvePath("")
	original, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	require.NoError(t, err)
	t.Cleanup(func() {
		dacl, _, err := original.DACL()
		if err == nil {
			_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
		}
	})
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	require.NoError(t, err)
	public, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FR;;;WD)")
	require.NoError(t, err)
	dacl, _, err := public.DACL()
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
	token := "must-never-reach-disk"
	_, err = ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("registry", "endpoint"), &ConnectionProfileCredentials{Token: &token})
	require.Error(t, err)
	entries, err := root.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), profileCredentialPrefix), "must refuse before creating any private file")
	}
}

func TestProfileCredentialsWindowsCreateNativeProtectedHandle(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("native-acl")
	require.NoError(t, err)
	// Direct native creation reports the precise operation and OS error;
	// consumer-facing errors remain sanitized.
	file, err := createProfileCredentialFile(root, "native-acl-probe")
	if err != nil {
		t.Fatalf("create native protected credential handle: %v", err)
	}
	defer file.Close()
	duplicate, err := createProfileCredentialFile(root, "native-acl-probe")
	require.Error(t, err, "exclusive creation must not replace a private file")
	require.Nil(t, duplicate)
	require.NoError(t, validateProfileCredentialFile(file))
	_, err = file.WriteString("non-secret-native-acl-probe")
	require.NoError(t, err)
	require.NoError(t, file.Sync())
	require.NoError(t, file.Close())
	reopened, err := openProfileCredentialFile(root, "native-acl-probe")
	require.NoError(t, err)
	defer reopened.Close()
	require.NoError(t, validateProfileCredentialFile(reopened))
}

func TestProfileCredentialsWindowsReplayRejectsBroadenedPublicStorage(t *testing.T) {
	for _, target := range []string{"directory", "public-profile"} {
		t.Run(target, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			connection := profileTestConnection("registry", "trusted-endpoint")
			registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider(connection))
			token := "protected-private-marker"
			_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", connection, &ConnectionProfileCredentials{Token: &token})
			require.NoError(t, err)
			root, err := ctrl.pluginStoreFn("plugin")
			require.NoError(t, err)
			state, err := readDesiredConnections(root)
			require.NoError(t, err)
			private, err := openProfileCredentialFile(root, profileCredentialPrefix+state.Profiles[0].CredentialsRef)
			require.NoError(t, err)
			require.NoError(t, validateProfileCredentialFile(private))
			require.NoError(t, private.Close())
			path := root.ResolvePath("")
			flags := "OICI"
			if target == "public-profile" {
				path = root.ResolvePath(connectionProfileStoreName)
				flags = ""
			}
			original, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
			require.NoError(t, err)
			t.Cleanup(func() {
				dacl, _, err := original.DACL()
				if err == nil {
					_ = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
				}
			})
			user, err := windows.GetCurrentProcessToken().GetTokenUser()
			require.NoError(t, err)
			public, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + user.User.Sid.String() + ")(A;" + flags + ";FR;;;WD)")
			require.NoError(t, err)
			dacl, _, err := public.DACL()
			require.NoError(t, err)
			require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
			restarted, _ := newTestControllerWithEmitter(t)
			restarted.pluginStoreFn = ctrl.pluginStoreFn
			provider := connectionOverlayTestProvider(connection)
			applies := 0
			provider.ApplyConnectionOverlayFunc = func(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
				applies++
				return provider.applyConnectionOverlay(ctx, overlay)
			}
			registerMockPlugin(restarted, "plugin", provider)
			effective, err := restarted.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{connection})
			require.Error(t, err)
			require.NotContains(t, err.Error(), token)
			require.Empty(t, effective)
			require.Zero(t, applies)
			require.Empty(t, restarted.getConnections("plugin"))
		})
	}
}
