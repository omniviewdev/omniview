package devworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// stubProbe stands in for the real probe, which installs React from the npm registry, and counts its runs.
func stubProbe(evidence LinkProtocolEvidence, err error) (func(context.Context) (LinkProtocolEvidence, error), *int) {
	runs := new(int)
	return func(context.Context) (LinkProtocolEvidence, error) {
		*runs++
		return evidence, err
	}, runs
}

func evidenceCollection(t *testing.T) string {
	t.Helper()
	collection := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Dir(LinkProtocolReportPath(collection)), 0o700))
	return collection
}

func storeReport(t *testing.T, collection string, evidence LinkProtocolEvidence) {
	t.Helper()
	raw, err := json.Marshal(evidence)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(LinkProtocolReportPath(collection), raw, 0o600))
}

func readReport(t *testing.T, collection string) LinkProtocolEvidence {
	t.Helper()
	raw, err := os.ReadFile(LinkProtocolReportPath(collection))
	require.NoError(t, err)
	var evidence LinkProtocolEvidence
	require.NoError(t, json.Unmarshal(raw, &evidence))
	return evidence
}

// otherPin is a report of a pnpm that is not the pinned one.
func otherPin() LinkProtocolEvidence {
	return LinkProtocolEvidence{Protocol: "workspace", Versions: []string{"11.0.0"}, AtomicDist: true, Peers: true, Runtime: true}
}

func TestEnsureLinkProtocolEvidenceUsesWhatCoversThePin(t *testing.T) {
	probe, runs := stubProbe(fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	var progress bytes.Buffer

	got, err := ensureLinkProtocolEvidence(context.Background(), collection, fixtureLinkEvidence(), &progress, probe)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Zero(t, *runs, "evidence in hand is not probed again")
	require.Empty(t, progress.String())
	_, statErr := os.Stat(LinkProtocolReportPath(collection))
	require.True(t, os.IsNotExist(statErr), "nothing is stored when nothing was derived")
}

func TestEnsureLinkProtocolEvidenceReadsTheCollectionsStoredReport(t *testing.T) {
	probe, runs := stubProbe(fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	storeReport(t, collection, fixtureLinkEvidence())

	got, err := ensureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard, probe)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Zero(t, *runs, "a stored report for the pin is not probed again")
}

func TestEnsureLinkProtocolEvidenceProbesOnceAndStoresTheReport(t *testing.T) {
	probe, runs := stubProbe(fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	var progress bytes.Buffer

	got, err := ensureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, &progress, probe)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Equal(t, 1, *runs)
	require.Contains(t, progress.String(), "running the probe once", "up says what it is doing")
	require.Contains(t, progress.String(), LinkProtocolReportPath(collection), "and where the report goes")
	require.Equal(t, fixtureLinkEvidence(), readReport(t, collection))
	entries, err := os.ReadDir(filepath.Dir(LinkProtocolReportPath(collection)))
	require.NoError(t, err)
	require.Len(t, entries, 2, "only the stable probe lock and atomic report remain")
	require.FileExists(t, filepath.Join(filepath.Dir(LinkProtocolReportPath(collection)), "link-protocol.lock"))
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(LinkProtocolReportPath(collection))
		require.NoError(t, statErr)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	again, err := ensureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard, probe)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), again)
	require.Equal(t, 1, *runs, "the probe runs once per pin")
}

func TestEnsureLinkProtocolEvidenceProbesAgainForAReportOfAnotherPin(t *testing.T) {
	probe, runs := stubProbe(fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	storeReport(t, collection, otherPin())

	got, err := ensureLinkProtocolEvidence(context.Background(), collection, otherPin(), io.Discard, probe)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Equal(t, 1, *runs)
	require.Equal(t, fixtureLinkEvidence(), readReport(t, collection), "the report of the old pin is replaced")
}

func TestEnsureLinkProtocolEvidenceStoresNothingForAFailedProbe(t *testing.T) {
	failure := errors.New("the peer gate failed")
	probe, _ := stubProbe(LinkProtocolEvidence{}, failure)
	collection := evidenceCollection(t)

	_, err := ensureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard, probe)

	require.ErrorIs(t, err, failure)
	require.ErrorContains(t, err, "protocol probe failed")
	_, statErr := os.Stat(LinkProtocolReportPath(collection))
	require.True(t, os.IsNotExist(statErr), "a failed probe leaves no report that a later run could take for evidence")
}
