package plugin

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// v0.36.0 loads no plugin at all when the state folder holds a name that begins as an archive recovery marker and does not end in ".json".
func TestNoMarkerMovedAsideStopsVersion036FromLoadingPlugins(t *testing.T) {
	pm := markerQuarantineFixture(t)
	evidence := map[string]string{
		".archive-recovery-flux.json":                         "a damaged marker",
		".archive-recovery-unrelated.json.invalid.1700000000": "moved aside by an earlier build of this line",
	}
	for name, content := range evidence {
		require.NoError(t, pm.stateRoot.WriteFile(name, []byte(content), recoveryMarkerPerm))
	}
	require.NoError(t, pm.Initialize(context.Background()))
	evidence[".archive-recovery-resolved.json"] = "a marker that a person resolved"
	require.NoError(t, pm.stateRoot.WriteFile(".archive-recovery-resolved.json", []byte(evidence[".archive-recovery-resolved.json"]), recoveryMarkerPerm))
	require.NoError(t, pm.endInterrupted("resolved"))

	entries, err := pm.stateRoot.ReadDir(".")
	require.NoError(t, err)
	var kept []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), archiveRecoveryPrefix) {
			assert.True(t, strings.HasSuffix(entry.Name(), ".json"), "v0.36.0 refuses %s", entry.Name())
		}
		if data, readErr := pm.stateRoot.ReadFile(entry.Name()); readErr == nil {
			for _, content := range evidence {
				if string(data) == content {
					kept = append(kept, content)
				}
			}
		}
	}
	assert.Len(t, kept, len(evidence), "what was moved aside is still there, unchanged")
}
