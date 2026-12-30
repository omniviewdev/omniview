//go:build server || mcp

package consent

import (
	"embed"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestUnavailableConsentChildDoesNotStartHost(t *testing.T) {
	require.Nil(t, NewPresenter((*application.App)(nil), nil, Connections{}))
	handled, exit := RunChild([]string{childArgument}, embed.FS{})
	require.True(t, handled)
	require.NotZero(t, exit)
}
