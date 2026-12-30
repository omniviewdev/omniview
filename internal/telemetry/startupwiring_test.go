package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func startServiceIn(t *testing.T, dir string, level privacy.Level) *Service {
	t.Helper()
	t.Cleanup(resetGlobalOTel)
	svc := New(Config{UserLevel: level}, "test", "abc", "2026-01-01", true, t.TempDir())
	svc.SetHubDir(dir)
	require.NoError(t, svc.Init(context.Background()))
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc
}

// At level off the startup timing does nothing: no join, and no launch record.
func TestStartupTimingFollowsTheLevel(t *testing.T) {
	dir := t.TempDir()
	off := startServiceIn(t, dir, privacy.LevelOff)
	assert.Nil(t, off.StartStartup(startup.RuntimeReady), "no startup timing at level off")
	_, err := os.Stat(filepath.Join(dir, "startup.json"))
	require.ErrorIs(t, err, os.ErrNotExist, "no launch record at level off")

	local := startServiceIn(t, dir, privacy.LevelLocal)
	assert.True(t, local.hubs.earlier, "the store an earlier launch left is earlier content")
	join := local.StartStartup(startup.RuntimeReady, startup.WindowShown)
	require.NotNil(t, join)
	_, err = os.Stat(filepath.Join(dir, "startup.json"))
	require.NoError(t, err, "the launch is recorded at level local")

	// A level that drops to off before startup finishes discards the join.
	require.NoError(t, local.ApplyConfig(context.Background(), Config{UserLevel: privacy.LevelOff}))
	join.Observe(startup.WindowShown, time.Now())
	_, shown := join.Reached()[startup.WindowShown]
	assert.False(t, shown, "nothing is recorded once the level is off")
}

// The hub creates its store during Init, so whether the directory held anything is read
// before: a new directory is a first run.
func TestEarlierContentIsReadBeforeTheHubStarts(t *testing.T) {
	dir := t.TempDir()
	svc := startServiceIn(t, dir, privacy.LevelLocal)
	assert.False(t, svc.hubs.earlier, "a new directory has no earlier content")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.NotEmpty(t, entries, "the hub created its store")
}
