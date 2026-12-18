package diagnostics

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUILogRotationCaps(t *testing.T) {
	t.Parallel()
	w := newRotator(filepath.Join("/logs", "ui.log"))
	assert.Equal(t, 20, w.MaxSize)
	assert.Equal(t, 3, w.MaxBackups)
	assert.Equal(t, 14, w.MaxAge)
	assert.True(t, w.Compress)
}

func TestNewDiagnosticsClientSurvivesAnUnusableLogDir(t *testing.T) {
	t.Parallel()
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))

	var c *DiagnosticsClient
	require.NotPanics(t, func() { c = NewDiagnosticsClient(false, filepath.Join(blocker, "logs")) })
	require.NotNil(t, c.UI)
	require.NotPanics(t, func() {
		c.Info("msg", map[string]any{"k": "v"})
		c.Log("error", "msg", nil)
	})
	_, err := c.UI.ListLogFiles(context.Background())
	assert.Error(t, err)
}
