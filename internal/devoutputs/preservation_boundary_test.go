package devoutputs

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreserveStandaloneDependenciesWithoutAdoption(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	target := filepath.Join(repo, "node_modules")
	writeOutput(t, filepath.Join(target, ".bin", "vitest"), "private")
	parent := privateOutputFixtureDirectory(t)
	leaf := "saved"
	if filepath.Separator == '/' {
		leaf = "backup-12:30"
	}
	dest := filepath.Join(parent, leaf)
	redirect := filepath.Join(privateOutputFixtureDirectory(t), "redirect")
	if err := os.Symlink(parent, redirect); err == nil {
		_, err = Reconcile(ctx, w, repo, string(modules), filepath.Join(redirect, leaf))
		require.ErrorContains(t, err, "preservation destination")
		// The message quotes its paths, which doubles the separators of a Windows one.
		require.ErrorContains(t, err, strconv.Quote(parent))
		require.NotContains(t, err.Error(), "producer path")
		require.NoDirExists(t, dest)
	}
	_, err := Reconcile(ctx, w, repo, string(modules), dest)
	require.NoError(t, err)
	require.NoDirExists(t, target)
	raw, err := os.ReadFile(filepath.Join(dest, ".bin", "vitest"))
	require.NoError(t, err)
	require.Equal(t, "private", string(raw))
	report, err := Inspect(ctx, w, []Request{ModuleRequest(repo)})
	require.NoError(t, err)
	require.Equal(t, "absent", report.Entries[0].Ownership)
	_, err = BeginVite(ctx, w, repo)
	require.Error(t, err, "moving a standalone root is not an install")
}

func TestPreserveStoppedCacheNeverMovesLiveOrExecutableBytes(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	installer, err := BeginInstall(ctx, w, repo)
	require.NoError(t, err)
	bin := filepath.Join(repo, "node_modules/.bin/vitest")
	writeOutput(t, bin, "installed")
	require.NoError(t, installer.Finish(ctx))
	writer, err := BeginVite(ctx, w, repo)
	require.NoError(t, err)
	dest := filepath.Join(privateOutputFixtureDirectory(t), "saved")
	_, err = Reconcile(ctx, w, repo, string(typeCache), dest)
	require.Error(t, err)
	require.NoDirExists(t, dest)
	require.NoError(t, writer.Finish(ctx))
	stamp := filepath.Join(repo, "node_modules/.tmp/tsconfig.app.tsbuildinfo")
	writeOutput(t, stamp, "compiler metadata")
	writeOutput(t, bin, "changed executable")
	_, err = Reconcile(ctx, w, repo, string(typeCache), dest)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(dest, filepath.Base(stamp)))
	require.NoError(t, err)
	require.Equal(t, "compiler metadata", string(raw))
	_, err = BeginVite(ctx, w, repo)
	var conflict *Conflict
	require.ErrorAs(t, err, &conflict)
	require.Contains(t, conflict.ChangedPaths, bin)
	require.NoFileExists(t, stamp)
	writeOutput(t, bin, "installed")
	writer, err = BeginVite(ctx, w, repo)
	require.NoError(t, err)
	require.NoError(t, writer.Finish(ctx))
}

func TestPreservationRefusesOverlappingProducerBeforeIntent(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	nested := filepath.Join(repo, "node_modules", "other")
	writeOutput(t, filepath.Join(nested, "package.json"), `{"name":"other"}`)
	installer, err := BeginInstall(ctx, w, nested)
	require.NoError(t, err)
	writeOutput(t, filepath.Join(nested, "node_modules", "managed"), "keep")
	require.NoError(t, installer.Finish(ctx))
	dest := filepath.Join(privateOutputFixtureDirectory(t), "saved")
	_, err = Reconcile(ctx, w, repo, string(modules), dest)
	require.ErrorContains(t, err, "overlaps another producer")
	require.NoDirExists(t, dest)
	require.FileExists(t, filepath.Join(nested, "node_modules", "managed"))
	require.NoError(t, Validate(ctx, w))
}

func TestMissingBoundaryDiffersFromMissingTrackedChild(t *testing.T) {
	w, repo := outputFixture(t)
	root := filepath.Join(repo, "dist")
	require.NoError(t, os.Remove(filepath.Join(root, ".gitkeep")))
	for _, state := range []string{"present", "absent"} {
		if state == "absent" {
			require.NoError(t, os.Remove(root))
		}
		report, err := Inspect(context.Background(), w, []Request{{Consumer: repo, Producer: Distribution}})
		require.NoError(t, err)
		c := report.Entries[0].Conflict
		require.NotNil(t, c)
		require.Equal(t, state, c.TargetState)
		require.Equal(t, state == "present", strings.Contains(c.Guidance, "reconcile-output"))
	}
}

func TestCanceledInspectionStopsBeforeReadingFilePayload(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := snapshotSource{Reader: strings.NewReader("payload"), ctx: ctx}
	var buf [8]byte
	n, err := source.Read(buf[:])
	require.Zero(t, n)
	require.ErrorIs(t, err, context.Canceled)
}
