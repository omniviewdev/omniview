package appstate

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A second start tells a held state from a broken one: the first is handed over to the running app.
func TestASecondServiceOnAHeldRootSaysSo(t *testing.T) {
	root := t.TempDir()
	first, err := New(WithRoot(root))
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close() })

	_, err = New(WithRoot(root))

	require.ErrorIs(t, err, ErrHeld)
}
