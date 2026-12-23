package extplace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The window's port of the SDK's selectors of resource types is tried on a copy of the SDK's own cases, which this holds
// to the module that the host is built with: a new version of the SDK with other cases fails here.
func TestTheWindowsCasesOfTypeSelectorsAreTheSDKs(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/omniviewdev/plugin-sdk").Output()
	require.NoError(t, err)
	want, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "pkg", "typeselect", "testdata", "cases.json"))
	require.NoError(t, err)
	held, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "typeselect.cases.json"))
	require.NoError(t, err)
	require.Equal(t, string(want), string(held), "copy pkg/typeselect/testdata/cases.json of the SDK over typeselect.cases.json")
}
