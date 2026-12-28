package resource_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// sampleSignalChecks are the two checks of the SDK's sample pack that read signals, as they are but for their ids and
// what they target, which is the fixture plugin's.
func sampleSignalChecks(t *testing.T) []check.Check {
	t.Helper()
	command := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/omniviewdev/plugin-sdk")
	// The module's own requirement, not that of a go.work in a folder above the checkout.
	command.Env = append(command.Environ(), "GOWORK=off")
	out, err := command.Output()
	require.NoError(t, err)
	root, err := os.OpenRoot(filepath.Join(strings.TrimSpace(string(out)), "templates", "checks"))
	require.NoError(t, err)
	defer root.Close()
	data, err := root.ReadFile("checks/example.yaml")
	require.NoError(t, err)
	pack, err := check.DecodePack(data)
	require.NoError(t, err)
	var running []check.Check
	for _, c := range pack.Checks {
		if c.ID != "example/service.high-cpu" && c.ID != "example/service.restarting" {
			continue
		}
		c.ID = "p1/" + strings.TrimPrefix(c.ID, "example/")
		c.Target = check.Target{Provider: "p1", Type: "pods"}
		c.Tests, c.Docs = nil, ""
		running = append(running, c)
	}
	require.Len(t, running, 2)
	return running
}

// listed is what a window lists of the findings of the connection in one state: the check, and why a live one is not
// confirmed or a resolved one is over.
func listed(t *testing.T, service *checksdesktop.Service, state checks.State) []string {
	t.Helper()
	request, err := json.Marshal(map[string]any{"plugin": "p1", "connection": "conn-1", "state": state})
	require.NoError(t, err)
	answer, err := service.List(t.Context(), string(request))
	require.NoError(t, err)
	out := []string{}
	for _, f := range answer.Findings {
		why := f.Resolution
		if f.State != string(checks.StateResolved) && f.StaleCause != "" {
			why = "stale"
		}
		out = append(out, strings.TrimSpace(f.Check+" "+why))
	}
	slices.Sort(out)
	return out
}

func windowService(t *testing.T, proof resource.SignalProof) *checksdesktop.Service {
	t.Helper()
	service, err := checksdesktop.New(checksdesktop.Config{
		Engine: proof.Host().Engine(), Host: proof.Host(), Settings: noSettings{}, Packs: noPacks{}, Windows: anyWindow{}, Events: checksdesktop.NewEvents(func(string, string) {}),
		Fixes: windowFixes(t, proof.Host()),
		Press: noPress,
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, service.ServiceShutdown()) })
	return service
}

// both is the two sample checks as a window names them.
func both() []string { return []string{"p1/service.high-cpu", "p1/service.restarting"} }

// The two sample checks of signals open on what the source says, stay and are said to be unconfirmed while it says
// nothing, and clear only on what it says once it is back.
func TestTheSampleSignalChecksAreProvenThroughTheWindowService(t *testing.T) {
	running := sampleSignalChecks(t)
	synctest.Test(t, func(t *testing.T) {
		proof := resource.NewSignalProof(t, running)
		service := windowService(t, proof)
		proof.Run(t)
		proof.Restarted(t, "Restarted")
		require.Equal(t, both(), listed(t, service, checks.StateOpen))

		proof.Fails(t)
		proof.Pass(5 * time.Minute)
		require.Equal(t, []string{"p1/service.high-cpu stale", "p1/service.restarting stale"}, listed(t, service, checks.StateOpen))
		require.Empty(t, listed(t, service, checks.StateResolved), "resolved by silence")

		proof.Returns(t)
		require.Empty(t, listed(t, service, checks.StateOpen))
		require.Equal(t, []string{"p1/service.high-cpu cleared", "p1/service.restarting cleared"}, listed(t, service, checks.StateResolved))
	})
}

// A plugin that crashes takes its connections with it: what was found on them is withdrawn, and nothing says it cleared.
func TestACrashOfThePluginWithdrawsWhatItsSignalChecksFound(t *testing.T) {
	running := sampleSignalChecks(t)
	synctest.Test(t, func(t *testing.T) {
		proof := resource.NewSignalProof(t, running)
		service := windowService(t, proof)
		proof.Run(t)
		proof.Restarted(t, "Restarted")
		require.Equal(t, both(), listed(t, service, checks.StateOpen))

		proof.Crashes(t)

		require.Empty(t, proof.Host().Watched())
		heard := proof.Heard()
		require.Contains(t, heard, checks.TransitionWithdrawn)
		require.NotContains(t, heard, checks.TransitionCleared)
	})
}
