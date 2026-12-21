package devworkspace

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRemovalProgressResetsSlowStageAndJoinsWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var stderr bytes.Buffer
		p := startRemovalProgress(&stderr)
		p.stage("first check")
		synctest.Wait()
		time.Sleep(4 * time.Second)
		p.stage("second check")
		synctest.Wait()
		time.Sleep(6 * time.Second)
		p.close()
		require.Contains(t, stderr.String(), "[4s]: second check")
		require.NotContains(t, stderr.String(), "Still removing workspace: first check")
		require.Contains(t, stderr.String(), "Still removing workspace: second check (5s in this stage)")
	})
}
