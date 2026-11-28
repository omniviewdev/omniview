//go:build !server

package reveal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The native build's revealer is not a server: it would reveal (nothing is started here: only its mode is read).
func TestTheNativeBuildsRevealerIsNotInServerMode(t *testing.T) {
	assert.False(t, New().serverMode)
}
