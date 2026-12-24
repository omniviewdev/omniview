package devworkspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsdk"
)

func TestStandaloneDependencyEditRemovesOnlyOwnedSDKReplacement(t *testing.T) {
	original := "module example.org/test\n\nrequire " + devsdk.Module + " v0.1.0 // indirect\n"
	owned := "replace " + devsdk.Module + " => ../sdk\n"
	edited := "module example.org/test\n\nrequire " + devsdk.Module + " v0.1.0\n"
	other := "replace example.org/other => ../other // keep this\n"
	e := linkFile{Path: "go.mod", Original: []byte(original), Applied: []byte(original + owned)}
	e.OriginalHash, e.AppliedHash = linkHash(e.Original, true), linkHash(e.Applied, true)
	for _, current := range []string{edited + owned + other, edited + other} {
		got, err := standaloneLinkBytes(context.Background(), e, []byte(current))
		require.NoError(t, err)
		require.Equal(t, edited+other, string(got))
	}
	_, err := standaloneLinkBytes(context.Background(), e, []byte(edited+"replace "+devsdk.Module+" => ../other\n"))
	require.ErrorIs(t, err, errOverlayOverlap)
}

func TestOverlayConflictExportsStandaloneWithoutRestoringAnyFile(t *testing.T) {
	m, w, j := recoveryFixture(t)
	path := filepath.Join(w.Root, "omniview", "go.mod")
	original := "module example.org/test\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0600))
	e, err := snapshotLinkFile(w.Root, path)
	require.NoError(t, err)
	e.Applied = []byte(original + "replace " + devsdk.Module + " => ../sdk\n")
	e.AppliedHash = linkHash(e.Applied, true)
	j.Files = append(j.Files, e)
	j.Plan.GoRoots = append(j.Plan.GoRoots, filepath.Dir(path))
	edited := original + "replace " + devsdk.Module + " => ../my-fork\n"
	require.NoError(t, os.WriteFile(path, []byte(edited), 0600))
	require.NoError(t, saveLinkJournal(j))
	_, err = m.RecoverLinks(context.Background(), w.Manifest.Slug)
	var refusal *devcontract.Error
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "link_merge_conflict", refusal.Code)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, edited, string(raw))
	root := filepath.Join(m.Root, ".omniview-dev", "recovery", w.Manifest.WorkspaceID)
	candidates, err := filepath.Glob(filepath.Join(root, "standalone-*-go.mod"))
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Contains(t, refusal.Message, candidates[0])
	raw, err = os.ReadFile(candidates[0])
	require.NoError(t, err)
	require.Equal(t, original, string(raw))
	retained, err := loadLinkJournal(w)
	require.NoError(t, err)
	require.Equal(t, j.Phase, retained.Phase)
}
