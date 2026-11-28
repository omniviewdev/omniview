//go:build server

package reveal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// In the server build the real revealer starts nothing: there is no desktop to show a file on.
func TestTheServerBuildsRevealerRefusesWithoutStartingAnything(t *testing.T) {
	assert.Equal(t, Result{Reason: ReasonServerMode}, New().Reveal("/etc/hostname"))
}
