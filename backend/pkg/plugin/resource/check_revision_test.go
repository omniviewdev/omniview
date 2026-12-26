package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a check judges says which version of the object the provider gave and when it was taken in: a list of problems
// takes a clear after a sleep of the machine only of a new version.
func TestTheSubjectOfACheckCarriesTheProvidersVersionAndWhenItWasRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCheckRig(t)
		loadIngestCheck(t, r.host.Engine(), "p1", "p1", "pods")
		r.start(t, "p1", checkRigConnection)
		open := r.open(t, "pods")
		observation := ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, nil)
		revision := "41"
		observation.Record.SourceRevision = &revision
		ingestSnapshot(open, resourcev2.EnumerationExhausted, observation)
		r.judge()

		follower, _ := r.host.follower(checkRigKey(), "pods")
		require.NotNil(t, follower)
		follower.mu.Lock()
		defer follower.mu.Unlock()
		require.Len(t, follower.rows, 1)
		for _, row := range follower.rows {
			assert.Equal(t, "41", row.subject.Revision)
			assert.False(t, row.subject.Read.IsZero())
		}
	})
}
