package goldens

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	sdkModule = "github.com/omniviewdev/plugin-sdk"
	// goldenInSDK is where the SDK keeps the exact bytes of resourcev2.AddressKey for every valid address, and the addresses it refuses.
	goldenInSDK = "pkg/resource/v2/testdata/address_key.json"
	// goldenInRuntime is the runtime's copy of that file. The runtime's addressKey is tested against it, so it must be the SDK's file.
	goldenInRuntime = "../../../packages/omniviewdev-runtime/src/resource/v2/testdata/address_key.json"
)

// sdkDirectory is the directory of the plugin SDK this host is built with: the module cache's copy of the version in go.mod, or the checkout a replace directive names.
func sdkDirectory(t *testing.T) string {
	t.Helper()
	command := exec.Command("go", "list", "-m", "-f", "{{if .Replace}}{{.Replace.Dir}}{{else}}{{.Dir}}{{end}}", sdkModule)
	command.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	output, err := command.CombinedOutput()
	require.NoError(t, err, "resolve the SDK module: %s", output)
	directory := strings.TrimSpace(string(output))
	require.NotEmpty(t, directory, "the SDK module is not in the module cache")
	return directory
}

// TestAddressKeyGoldenCopyIsTheFileOfThePinnedSDK holds the one source of truth of the address key. The SDK's golden file is what Go writes; the runtime keeps a copy
// that its own addressKey is tested against, so a window writes the bytes Go writes. A pin bump that changes the SDK's file fails here until the copy moves:
// copy the SDK's file over the runtime's.
func TestAddressKeyGoldenCopyIsTheFileOfThePinnedSDK(t *testing.T) {
	sdk := filepath.Join(sdkDirectory(t), filepath.FromSlash(goldenInSDK))
	runtime := filepath.FromSlash(goldenInRuntime)

	want, err := os.ReadFile(sdk)
	require.NoError(t, err, "the SDK has no golden file of address keys")
	got, err := os.ReadFile(runtime)
	require.NoError(t, err, "the runtime has no copy of the golden file of address keys")

	require.True(t, bytes.Equal(want, got), "the runtime's copy of the address key golden file differs from the SDK's: copy %s over %s", sdk, runtime)
}
