package problemsource_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// version is an object as its provider gives it at one version, taken in now.
func version(key, status, revision string) memports.Object {
	out := failed(key, status)
	out.Revision, out.Read = revision, time.Now()
	return out
}

func (r *rig) read() {
	r.registry.Watching(plugin, connection, problems.Watched, time.Now())
}

// sleptOn has one finding open, sleeps a night and wakes.
func sleptOn(t *testing.T) (*rig, time.Time) {
	t.Helper()
	r := newRig(t)
	r.read()
	r.put(version("one", "failed", "7"))
	r.changed()
	slept := time.Now()
	r.registry.Slept()
	time.Sleep(8 * time.Hour)
	r.registry.Woke()
	return r, slept
}

func (r *rig) resolved() []*problems.Resolved {
	time.Sleep(time.Hour)
	synctest.Wait()
	entries, _ := r.registry.Resolved(time.Time{})
	return entries
}

func TestWhatHealedDuringASleepIsListedOnceItsObjectIsReadAnew(t *testing.T) {
	for name, order := range map[string]func(*rig){
		"stale clear, states read, new version": func(r *rig) {
			r.put(version("one", "fine", "7"))
			r.changed()
			r.read()
			require.Empty(t, r.resolved(), "the version that was held says nothing")
			r.put(version("one", "recovered", "9"))
			r.changed()
		},
		"new version, then states read": func(r *rig) {
			r.put(version("one", "fine", "9"))
			r.changed()
			require.Empty(t, r.resolved(), "the connection is not read")
			r.read()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, slept := sleptOn(t)
				order(r)
				got := r.resolved()
				require.Len(t, got, 1)
				assert.True(t, got[0].After.Equal(slept), got[0].After)
				assert.True(t, got[0].At.After(slept.Add(8*time.Hour)))
				assert.True(t, got[0].OpenUnknown)
			})
		})
	}
}

func TestAFindingThatIsStillThereAfterASleepIsNotListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _ := sleptOn(t)
		r.read()
		r.changed()
		assert.Empty(t, r.resolved())
		assert.Contains(t, r.rows(), "finding one")

		// A new version that still has it shows it was open then.
		seen := time.Now()
		again := version("one", "failed", "8")
		again.Facts["token"] = resourcev2.StringFact("another")
		r.put(again)
		r.changed()
		time.Sleep(time.Minute)
		r.put(version("one", "fine", "9"))
		r.changed()
		got := r.resolved()
		require.Len(t, got, 1)
		assert.True(t, got[0].After.Equal(seen), got[0].After)
	})
}

func TestAHealByTheClockOrOfAProviderWithoutVersionsIsNotListedAfterASleep(t *testing.T) {
	for name, revision := range map[string]string{"the same version again": "7", "no version": ""} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, _ := sleptOn(t)
				r.read()
				r.put(version("one", "fine", revision))
				r.changed()
				assert.Empty(t, r.resolved())
			})
		})
	}
}

// A check that opens after the wake on what was held before it stands on nothing that was read.
func TestWhatOpensOnHeldDataAfterASleepIsNotListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.read()
		held := version("one", "failed", "7")
		r.registry.Slept()
		time.Sleep(8 * time.Hour)
		r.registry.Woke()
		r.read()
		r.put(held)
		r.changed()
		held.Facts = failed("one", "fine").Facts
		r.put(held)
		r.changed()
		assert.Empty(t, r.resolved())
	})
}
