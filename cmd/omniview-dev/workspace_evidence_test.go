package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

// The collection's report is read when an earlier up has stored one. Until then there is none to read: that is not an error, because up derives it. A report named
// on the command line that cannot be read stays an error.
func TestWorkspaceLaunchInputsReadTheCollectionsReportOnlyWhenOneIsStored(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".omniview-dev"), 0o700))

	options, err := workspaceLaunchInputs(workspaceCommand{root: root}, devworkspace.LaunchOptions{})
	require.NoError(t, err)
	require.Empty(t, options.LinkEvidence.Protocol)

	stored := devworkspace.LinkProtocolEvidence{Protocol: "workspace", Versions: []string{devcompose.Version}, AtomicDist: true, Peers: true, Runtime: true}
	raw, err := json.Marshal(stored)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(devworkspace.LinkProtocolReportPath(root), raw, 0o600))
	options, err = workspaceLaunchInputs(workspaceCommand{root: root}, devworkspace.LaunchOptions{})
	require.NoError(t, err)
	require.Equal(t, stored, options.LinkEvidence)

	_, err = workspaceLaunchInputs(workspaceCommand{root: root, linkEvidence: filepath.Join(root, "missing.json")}, devworkspace.LaunchOptions{})
	require.Error(t, err)
}
