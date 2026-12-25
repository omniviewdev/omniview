package exec

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A shell that is over because its connection now reaches another system says so on its screen, after its own output.
func TestAShellOfAMovedConnectionSaysWhyItIsOver(t *testing.T) {
	moved := false
	c := &controller{moved: func(string, string) bool { return moved }}
	s := &resourceShell{plugin: "plugin"}
	require.Equal(t, shellRead([]byte("$ "), shellDetached), c.toldMoved(s, shellRead([]byte("$ "), shellDetached)))

	moved = true
	require.Equal(t, shellRead([]byte("$ "+shellMovedLine), shellEnded), c.toldMoved(s, shellRead([]byte("$ "), shellDetached)))
}
