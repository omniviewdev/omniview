//go:build server || mcp

package consent

import (
	"embed"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnavailableConsentChildDoesNotStartHost(t *testing.T) {
	require.Nil(t, NewPresenter())
	handled, exit := RunChild([]string{childArgument}, embed.FS{})
	require.True(t, handled)
	require.NotZero(t, exit)
}
