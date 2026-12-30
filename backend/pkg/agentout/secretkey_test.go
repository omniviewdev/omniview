package agentout_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// TestSecretKey: the names of the members whose value is replaced whole are the ones that the host hides in its logs, and the names that only
// correlate lines are not.
func TestSecretKey(t *testing.T) {
	for _, name := range []string{"password", "apiKey", "access_token", "Authorization", "client-secret", "secrets", "privateKey"} {
		require.True(t, agentout.SecretKey(name), name)
	}
	for _, name := range []string{"name", "kind", "session", "sessionId", "value", "message"} {
		require.False(t, agentout.SecretKey(name), name)
	}
}
