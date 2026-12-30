package devworkspace

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

func TestEnsureLinkProtocolEvidenceCoalescesAndCancelsWaiters(t *testing.T) {
	collection := evidenceCollection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	probe := func(ctx context.Context) (LinkProtocolEvidence, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return fixtureLinkEvidence(), nil
		case <-ctx.Done():
			return LinkProtocolEvidence{}, ctx.Err()
		}
	}
	launch := func(ctx context.Context) error {
		report, err := ensureLinkProtocolEvidence(ctx, collection, LinkProtocolEvidence{}, io.Discard, probe)
		if err != nil {
			return err
		}
		return report.validate()
	}
	results := make(chan error, 2)
	go func() { results <- launch(ctx) }()
	select {
	case <-started:
	case err := <-results:
		t.Fatalf("first launch exited before probe: %v", err)
	}
	waiter, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	require.ErrorIs(t, launch(waiter), context.DeadlineExceeded)
	go func() { results <- launch(ctx) }()
	close(release)
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	require.Equal(t, int32(1), calls.Load())
}

func TestEnsureLinkProtocolEvidencePreservesBadReports(t *testing.T) {
	collection := evidenceCollection(t)
	path := LinkProtocolReportPath(collection)
	probe, runs := stubProbe(fixtureLinkEvidence(), nil)
	for _, raw := range []string{`{"secret-name":true}`, `{"protocol":"workspace"}`, `null`, `{`} {
		require.NoError(t, devsession.WritePrivateFile(path, []byte(raw)))
		_, err := ensureLinkProtocolEvidence(context.Background(), collection, LinkProtocolEvidence{}, io.Discard, probe)
		require.ErrorContains(t, err, "implicit collection report")
		require.NotContains(t, err.Error(), "secret-name")
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, raw, string(got))
	}
	require.Zero(t, *runs)
}

func TestProbeFailedInstallSkipsDependentPeerAudit(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees")
	}
	scratch, err := devcontract.CanonicalPath(t.TempDir())
	require.NoError(t, err)
	p := newProtocolProbe(context.Background())
	var commands []string
	p.tools.pnpm = func(_ *probeFixture, args ...string) error {
		commands = append(commands, args[0])
		return errors.New("ERR_PNPM_BAD_CONFIG_DEP")
	}
	err = p.run(scratch)
	require.ErrorContains(t, err, "ERR_PNPM_BAD_CONFIG_DEP")
	require.Equal(t, []string{"install"}, commands)
}
