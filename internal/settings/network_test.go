package categories

import (
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNetworkDefaultsKeepTheHostsBehaviour(t *testing.T) {
	require.Equal(t, "system", Network.Settings[settingProxyMode].Default, "before this setting the host followed the environment")
	require.Equal(t, "general", Network.Parent)
	require.True(t, Network.Settings[settingCAFiles].RequiresRestart, "authorities are read once, before the transport is used")
	require.False(t, Network.Settings[settingProxyMode].RequiresRestart)
}

func TestProxyModeValidation(t *testing.T) {
	v := Network.Settings[settingProxyMode].Validator
	for _, ok := range []string{"none", "system", "manual"} {
		require.True(t, v(ok).Valid, ok)
	}
	for _, bad := range []any{"", "auto", 1, nil} {
		require.False(t, v(bad).Valid, bad)
	}
}

func TestProxyURLValidation(t *testing.T) {
	v := Network.Settings[settingProxyURL].Validator
	require.True(t, v("").Valid)
	require.True(t, v("http://proxy.corp:3128").Valid)
	for _, bad := range []any{"http://user:pw@proxy.corp", "proxy.corp", "ftp://x", 3, "http://proxy.corp/a"} {
		result := v(bad)
		require.False(t, result.Valid, bad)
		require.NotContains(t, result.Message, "pw")
	}
}

func TestCertificateFilesValidation(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	dir := t.TempDir()
	good := filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(good, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600))
	junk := filepath.Join(dir, "junk.pem")
	require.NoError(t, os.WriteFile(junk, []byte("not a certificate"), 0o600))

	v := Network.Settings[settingCAFiles].Validator
	require.True(t, v([]string{}).Valid)
	require.True(t, v([]string{good}).Valid)
	require.True(t, v([]any{good, good}).Valid)
	for _, bad := range []any{[]string{junk}, []string{"relative.pem"}, []string{filepath.Join(dir, "missing.pem")}, []string{dir}, 7, good, []string{good, junk}} {
		result := v(bad)
		require.False(t, result.Valid, bad)
		require.NotContains(t, result.Message, "not a certificate")
	}
	require.False(t, v(slices.Repeat([]string{good}, 17)).Valid)
	require.True(t, Network.Settings[settingCAFiles].FileSelection.Multiple, "the page offers a list of files to browse for")
}

func TestNoProxyValidation(t *testing.T) {
	v := Network.Settings[settingNoProxy].Validator
	require.True(t, v("").Valid)
	require.True(t, v("internal.corp, .svc.local, 10.0.0.0/8").Valid)
	require.False(t, v("a\nb").Valid)
	require.False(t, v(1).Valid)
}

func TestToastDurationValidation(t *testing.T) {
	v := Notifications.Settings[settingToastDuration].Validator
	for _, ok := range []any{2, 8, 60, float64(15)} {
		require.True(t, v(ok).Valid, ok)
	}
	for _, bad := range []any{1, 61, 0, -3, 2.5, "8", nil} {
		require.False(t, v(bad).Valid, bad)
	}
	require.EqualValues(t, DefaultToastSeconds, Notifications.Settings[settingToastDuration].Default)
}

func TestCheckIntervalValidation(t *testing.T) {
	v := General.Settings["check_interval_hours"].Validator
	for _, ok := range []any{1, 6, 168, float64(24)} {
		require.True(t, v(ok).Valid, ok)
	}
	for _, bad := range []any{0, 169, -1, 1.5, "6", nil} {
		require.False(t, v(bad).Valid, bad)
	}
	require.EqualValues(t, DefaultCheckIntervalHours, General.Settings["check_interval_hours"].Default)
}
