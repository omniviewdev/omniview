package telemetry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileLogDropsDebugAndKeepsInfo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	zl, _, err := buildZapLogger(false, nil, "warn", dir, nil)
	require.NoError(t, err)
	zl.Debug("debug-line-marker")
	zl.Info("info-line-marker")
	require.NoError(t, zl.Sync())

	data, err := os.ReadFile(filepath.Join(dir, "omniview.log"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "info-line-marker")
	assert.NotContains(t, string(data), "debug-line-marker")
}

func TestFileWriterRotation(t *testing.T) {
	t.Parallel()
	w := newFileWriter("/logs")
	assert.Equal(t, filepath.Join("/logs", "omniview.log"), w.Filename)
	assert.Equal(t, 50, w.MaxSize)
	assert.Equal(t, 3, w.MaxBackups)
	assert.Equal(t, 14, w.MaxAge)
	assert.True(t, w.Compress)
}
