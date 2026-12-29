package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/wkperf"
)

type listedProcesses []PluginProcessInfo

func (l listedProcesses) GetPluginProcesses() []PluginProcessInfo { return l }

// The profiling sampler measures only the processes the host verified as its own, and asks each time.
func TestTheProfilingSamplerIsGivenOnlyVerifiedPluginProcesses(t *testing.T) {
	processes := listedProcesses{
		{PluginID: "mine", Ownership: "verified", Identity: &devsession.ProcessObservation{PID: 41}},
		{PluginID: "unverified", Ownership: "unverified", Identity: &devsession.ProcessObservation{PID: 42}},
		{PluginID: "no-identity", Ownership: "verified"},
	}
	list := WkperfProcesses(&processes)
	assert.Equal(t, []wkperf.PluginProcess{{ID: "mine", PID: 41}}, list())
	processes = nil
	assert.Empty(t, list())
}
