package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The memo's TTL runs from the moment the Get returned the object, not from the end of the read that asked for it: a
// read of two objects whose Gets return at 1 s and at 4 s leaves the first verified until 6 s, not until 9 s.
func TestExtensionReadMemoTTLRunsFromTheGetNotFromTheEndOfTheRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bounds := new(evidenceBounds)
		e := newBoundedHarness(context.Background(), bounds, "west", func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			if request.Reference.Address.ID == "object-0" {
				time.Sleep(time.Second)
			} else {
				time.Sleep(4 * time.Second)
			}
			return objectRecord(request), nil
		})
		jobs := memoJobs(context.Background(), 2)
		start := time.Now()
		e.lookup(jobs)
		require.Equal(t, 4*time.Second, time.Since(start), "the read ends when its slowest Get returns")
		early, late := jobs[0].memo, jobs[1].memo
		time.Sleep(evidenceMemoTTL - 3*time.Second - time.Nanosecond) // 1 ns before the first object's 6 s
		require.True(t, bounds.isVerified(early, time.Now()), "inside its TTL, counted from its own Get")
		time.Sleep(time.Nanosecond)
		require.False(t, bounds.isVerified(early, time.Now()), "past its TTL: it ran from the Get, not from the end of the read")
		require.True(t, bounds.isVerified(late, time.Now()))
	})
}

// The memo holds what is still verified: what expired is dropped by age, not only when the memo is full.
func TestExtensionReadMemoDropsWhatExpiredByAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var bounds evidenceBounds
		citation := func(i int) verifiedCitation {
			return verifiedCitation{principal: "me", connection: "west", address: strconv.Itoa(i), incarnation: "uid"}
		}
		for i := range 100 {
			bounds.remember(citation(i), time.Now())
		}
		time.Sleep(3 * time.Second)
		bounds.remember(citation(100), time.Now())
		time.Sleep(3 * time.Second) // the first hundred are 6 s old, the next one 3 s
		bounds.remember(citation(101), time.Now())
		require.Len(t, bounds.verified, 2, "far below its bound, the memo holds only what is still verified")
		require.True(t, bounds.isVerified(citation(100), time.Now()))
		require.True(t, bounds.isVerified(citation(101), time.Now()))
		require.False(t, bounds.isVerified(citation(0), time.Now()))
	})
}

// A verification names the person it was made for. A read with no person keeps nothing for anyone and is served nothing.
func TestExtensionReadNoMemoWithoutAPerson(t *testing.T) {
	bounds := new(evidenceBounds)
	anonymous := &relatedEvidence{ctx: context.Background(), principal: "", route: resourcev2.AccessRoute{Connection: "west"}, bounds: bounds}
	_, memoizable := anonymous.verification("pods/web-1", "uid")
	assert.False(t, memoizable, "a read with no person has no verification to keep or to serve")

	nobody := verifiedCitation{principal: "", connection: "west", address: "pods/web-1", incarnation: "uid"}
	bounds.remember(nobody, time.Now())
	assert.False(t, bounds.isVerified(nobody, time.Now()), "a citation with no person is never served")
	assert.Empty(t, bounds.verified, "and never kept")

	e := newBoundedHarness(context.Background(), bounds, "west", func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		return objectRecord(request), nil
	})
	jobs := memoJobs(context.Background(), 3)
	for _, job := range jobs {
		job.memo.principal = ""
	}
	e.lookup(jobs)
	allowed, _ := settled(t, jobs)
	assert.Equal(t, 3, allowed, "the read itself is verified")
	assert.Empty(t, bounds.verified, "and none of it is kept for anyone")
}
