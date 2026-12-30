package problemsource_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

func (r *rig) listed() []*problems.Resolved {
	synctest.Wait()
	entries, _ := r.registry.Resolved(time.Time{})
	return entries
}

func TestAVersionThatWasReadBeforeASleepAndJudgedAfterItProvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		before := time.Now()
		r, _ := sleptOn(t)
		r.read()
		held := version("one", "fine", "8")
		held.Read = before
		r.put(held)
		r.changed()
		assert.Empty(t, r.resolved())
	})
}

// A source that resets gives the same version again, as a new row.
func TestTheSameVersionTakenInAnewProvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.read()
		r.registry.Slept()
		time.Sleep(8 * time.Hour)
		r.registry.Woke()
		r.read()
		time.Sleep(time.Minute)
		r.put(version("one", "failed", "7"))
		r.changed()
		r.put(version("one", "fine", "7"))
		r.changed()
		assert.Empty(t, r.resolved())
	})
}

func TestAHeldClearIsNotReleasedByForgettingItsGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _ := sleptOn(t)
		r.read()
		time.Sleep(24 * time.Hour)
		r.put(version("one", "fine", "7"))
		r.changed()
		time.Sleep(6*24*time.Hour + time.Hour)
		r.registry.Watching(plugin, connection, problems.NotReadable, time.Now())
		r.read()
		assert.Empty(t, r.listed())
	})
}

func TestManyClearsAreProvedInOneCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"), failed("two", "failed"), failed("three", "failed"))
		r.changed()
		r.put(failed("one", "fine"), failed("two", "fine"), failed("three", "fine"))
		r.changed()
		assert.Equal(t, 1, r.registry.proofs)
	})
}

func TestTheResolvedFindingsAreReadOnceForARebuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(version("one", "failed", "1"), version("two", "failed", "1"), version("three", "failed", "1"))
		r.changed()
		r.put(version("one", "fine", "2"), version("two", "fine", "2"), version("three", "fine", "2"))
		r.changed()
		before := r.host.resolvedReads()
		r.changed()
		assert.Equal(t, 1, r.host.resolvedReads()-before)
	})
}
