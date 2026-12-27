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

// Without a version of the provider's the facts stand for one: the same facts taken in again read as the same.
func TestAProviderWithoutVersionsIsMarkedByTheFactsOfTheObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newCheckRig(t)
		loadIngestCheck(t, r.host.Engine(), "p1", "p1", "pods")
		r.start(t, "p1", checkRigConnection)
		open := r.open(t, "pods")
		observe := func(phase string) resourcev2.SourceObservation {
			return ingestObservationFacts(open, "one", "uid-1", map[string]resourcev2.Value{}, nil,
				map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(phase)})
		}
		mark := func() string {
			r.judge()
			follower, _ := r.host.follower(checkRigKey(), "pods")
			follower.mu.Lock()
			defer follower.mu.Unlock()
			for _, row := range follower.rows {
				return row.subject.Revision
			}
			return ""
		}
		ingestSnapshot(open, resourcev2.EnumerationExhausted, observe("Running"))
		first := mark()
		require.NotEmpty(t, first)
		ingestChanged(open, observe("Failed"))
		assert.NotEqual(t, first, mark())
		ingestChanged(open, observe("Running"))
		assert.Equal(t, first, mark())
	})
}
