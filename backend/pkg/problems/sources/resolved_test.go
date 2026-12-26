package sources_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// cooled waits until whatever cools down has left.
func cooled() {
	time.Sleep(time.Hour)
	synctest.Wait()
}

func howMany(r *problems.Registry) int {
	entries, _ := r.Resolved(time.Time{})
	return len(entries)
}

func TestAConnectionHasResolvedOnlyOnceItWasSeenConnected(t *testing.T) {
	for name, test := range map[string]struct {
		then     []string
		resolved int
	}{
		"connected":              {[]string{"CONNECTED"}, 1},
		"pending for good":       {[]string{"PENDING"}, 0},
		"pending then connected": {[]string{"PENDING", "CONNECTED"}, 1},
		"connected then pending": {[]string{"CONNECTED", "PENDING"}, 1},
		"stopped":                {[]string{"DISCONNECTED"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				host := hostOf(map[string][]resource.ConnectionState{"p": {connection("c1", "FAILED")}})
				source := connections(t, r, host, nil)
				require.Len(t, r.Snapshot().Records, 1)
				for _, next := range test.then {
					host.set(func() { host.value["p"] = []resource.ConnectionState{connection("c1", next)} })
					source.Changed()
					settle()
				}
				cooled()
				assert.Empty(t, r.Snapshot().Records)
				assert.Equal(t, test.resolved, howMany(r))
			})
		})
	}
}

func TestAProblemOfALinkedPluginHasResolvedOnlyOnceThePluginIsReady(t *testing.T) {
	broken := []devserver.Problem{{Message: "undefined: x", Source: "go-build"}}
	for name, test := range map[string]struct {
		then     []devtools.Phase
		resolved int
	}{
		"ready":                        {[]devtools.Phase{devtools.PhaseReady}, 1},
		"restarting":                   {[]devtools.Phase{devtools.PhaseStarting}, 0},
		"failed to start again":        {[]devtools.Phase{devtools.PhaseFailed}, 0},
		"building for good":            {[]devtools.Phase{devtools.PhaseBuilding}, 0},
		"building, then ready in time": {[]devtools.Phase{devtools.PhaseBuilding, devtools.PhaseReady}, 1},
		"stopped":                      {[]devtools.Phase{devtools.PhaseStopped}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := list(t)
				plugin := devtools.Plugin{ID: "p", Name: "P", Phase: devtools.PhaseFailed, Problems: broken}
				source := linked(t, r, func() []devtools.Plugin { return []devtools.Plugin{plugin} })
				require.Len(t, r.Snapshot().Records, 1)
				for _, phase := range test.then {
					plugin.Phase, plugin.Problems = phase, nil
					source.Changed()
					settle()
				}
				cooled()
				assert.Empty(t, r.Snapshot().Records)
				assert.Equal(t, test.resolved, howMany(r))
			})
		})
	}
}
