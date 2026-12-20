package telemetry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/ownservers"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// A plugin's trace receiver is a server of the host: its address is one the host's URL opener refuses while it listens, and not after.
func TestAPluginTraceReceiverIsAnOwnServerWhileItListens(t *testing.T) {
	svc := New(Config{UserLevel: privacy.LevelAll, Traces: true, OTLPEndpoint: "http://127.0.0.1:1"}, "", "", "", false, t.TempDir())
	receiver, err := svc.StartPluginReceiver("kubernetes")
	require.NoError(t, err)
	address := strings.TrimSuffix(strings.TrimPrefix(receiver.TracesEndpoint, "http://"), "/v1/traces")
	assert.Contains(t, ownservers.Addresses(), address)
	receiver.Close()
	assert.NotContains(t, ownservers.Addresses(), address)
}
