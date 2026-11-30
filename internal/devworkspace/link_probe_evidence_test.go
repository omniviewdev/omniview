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

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/stretchr/testify/require"
)

// stubProbe replaces the probe for one test and counts its runs: the real one installs React from the npm registry.
func stubProbe(t *testing.T, evidence LinkProtocolEvidence, err error) *int {
	t.Helper()
	runs := 0
	original := probeLinkProtocol
	probeLinkProtocol = func(context.Context) (LinkProtocolEvidence, error) {
		runs++
		return evidence, err
	}
	t.Cleanup(func() { probeLinkProtocol = original })
	return &runs
}

func evidenceCollection(t *testing.T) string {
	t.Helper()
	collection := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Dir(LinkProtocolReportPath(collection)), 0700))
	return collection
}

func storeReport(t *testing.T, collection string, evidence LinkProtocolEvidence) {
	t.Helper()
	raw, err := json.Marshal(evidence)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(LinkProtocolReportPath(collection), raw, 0600))
}

func readReport(t *testing.T, collection string) LinkProtocolEvidence {
	t.Helper()
	raw, err := os.ReadFile(LinkProtocolReportPath(collection))
	require.NoError(t, err)
	var evidence LinkProtocolEvidence
	require.NoError(t, json.Unmarshal(raw, &evidence))
	return evidence
}

var otherPin = LinkProtocolEvidence{Protocol: "workspace", Versions: []string{"11.0.0"}, AtomicDist: true, Peers: true, Runtime: true}

func TestEnsureLinkProtocolEvidenceUsesWhatCoversThePin(t *testing.T) {
	runs := stubProbe(t, fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	var progress bytes.Buffer

	got, err := EnsureLinkProtocolEvidence(context.Background(), collection, fixtureLinkEvidence(), &progress)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Zero(t, *runs, "evidence in hand is not probed again")
	require.Empty(t, progress.String())
	_, statErr := os.Stat(LinkProtocolReportPath(collection))
	require.True(t, os.IsNotExist(statErr), "nothing is stored when nothing was derived")
}

func TestEnsureLinkProtocolEvidenceReadsTheCollectionsStoredReport(t *testing.T) {
	runs := stubProbe(t, fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	storeReport(t, collection, fixtureLinkEvidence())

	got, err := EnsureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Zero(t, *runs, "a stored report for the pin is not probed again")
}

func TestEnsureLinkProtocolEvidenceProbesOnceAndStoresTheReport(t *testing.T) {
	runs := stubProbe(t, fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	var progress bytes.Buffer

	got, err := EnsureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, &progress)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Equal(t, 1, *runs)
	require.Contains(t, progress.String(), "running the probe once", "up says what it is doing")
	require.Contains(t, progress.String(), LinkProtocolReportPath(collection), "and where the report goes")
	require.Equal(t, fixtureLinkEvidence(), readReport(t, collection))
	entries, err := os.ReadDir(filepath.Dir(LinkProtocolReportPath(collection)))
	require.NoError(t, err)
	require.Len(t, entries, 1, "the atomic write leaves no temporary file")
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(LinkProtocolReportPath(collection))
		require.NoError(t, statErr)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}

	again, err := EnsureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), again)
	require.Equal(t, 1, *runs, "the probe runs once per pin")
}

func TestEnsureLinkProtocolEvidenceProbesAgainForAReportOfAnotherPin(t *testing.T) {
	runs := stubProbe(t, fixtureLinkEvidence(), nil)
	collection := evidenceCollection(t)
	storeReport(t, collection, otherPin)

	got, err := EnsureLinkProtocolEvidence(context.Background(), collection, otherPin, io.Discard)

	require.NoError(t, err)
	require.Equal(t, fixtureLinkEvidence(), got)
	require.Equal(t, 1, *runs)
	require.Equal(t, fixtureLinkEvidence(), readReport(t, collection), "the report of the old pin is replaced")
}

func TestEnsureLinkProtocolEvidenceStoresNothingForAFailedProbe(t *testing.T) {
	stubProbe(t, LinkProtocolEvidence{}, errors.New("the peer gate failed"))
	collection := evidenceCollection(t)

	_, err := EnsureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard)

	var failure *devcontract.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "link_protocol_probe_failed", failure.Code)
	require.Contains(t, failure.Message, "the peer gate failed")
	require.Contains(t, failure.Message, "--link-evidence", "the way out is named")
	_, statErr := os.Stat(LinkProtocolReportPath(collection))
	require.True(t, os.IsNotExist(statErr), "a failed probe leaves no report that a later run could take for evidence")
}
