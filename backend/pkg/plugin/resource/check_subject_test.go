package resource

import (
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// What is said of one object, by the address that its page knows it by.
func TestTheCheckHostSaysWhetherItHoldsAnObjectAndHasJudgedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		coverage := func() CheckConnectionCoverage { return rig.host.Coverage("p1", checkRigConnection) }
		nobody := func(string) bool { return false }

		held := coverage()
		assert.Equal(t, 1, held.Checks("nodes"))
		assert.Empty(t, held.Uncovered("nodes"))
		assert.False(t, held.Pending("nodes", nobody), "its first pass has ended")
		assert.Equal(t, CheckCoverageNoCheck, held.Uncovered("pods"), "which no check targets")

		reference := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		address, err := resourcev2.AddressKey(reference.Address)
		require.NoError(t, err)
		other := reference.Address
		other.ID = "two"
		never, err := resourcev2.AddressKey(other)
		require.NoError(t, err)
		subject := func(typ, addressKey, incarnation string) CheckPresence {
			_, presence := rig.host.Subject("p1", checkRigConnection, typ, addressKey, incarnation)
			return presence
		}
		key, presence := rig.host.Subject("p1", checkRigConnection, "nodes", address, "uid-1")
		assert.Equal(t, CheckObjectHeld, presence)
		require.NotEmpty(t, key)
		assert.Equal(t, CheckObjectHeld, subject("nodes", address, ""), "a page that says no incarnation")
		assert.Equal(t, CheckObjectUnseen, subject("nodes", never, ""), "one that they have not held is not gone")
		assert.Equal(t, CheckObjectUnseen, subject("nodes", address, "uid-2"), "nor a successor that has not reached them")
		assert.Equal(t, CheckObjectUnknown, subject("pods", never, ""), "of a type that is not listed nothing is known")
		_, presence = rig.host.Subject("p1", "elsewhere", "nodes", address, "uid-1")
		assert.Equal(t, CheckObjectUnknown, presence)

		// A check that is switched on beside another reads the objects that are held, and its first pass ends.
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
			{
				ID: "p1/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "nodes"},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			},
			{
				ID: "p1/second", Version: "1.0.0", Title: "Stopped resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "nodes"},
				When: `self.facts.phase == "Stopped"`, Message: "Resource is stopped",
			},
		}}}))
		rig.host.PacksChanged("p1")
		rig.judge()
		held = coverage()
		assert.Equal(t, 2, held.Checks("nodes"))
		assert.False(t, held.Pending("nodes", nobody))

		off, on := false, true
		for _, enabled := range []*bool{&off, &on} {
			require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/second", settings.Check{Enabled: enabled}))
			rig.host.SettingsChanged()
			rig.judge()
		}
		held = coverage()
		assert.Equal(t, 2, held.Checks("nodes"))
		assert.False(t, held.Pending("nodes", nobody), "switched on again")
		require.Len(t, held.Engine.Rows, 2)
		assert.Equal(t, uint64(1), held.Engine.Rows[1].Cleared, "and it has judged the object")

		// Another object takes the name, with no removal told: the one that was held is gone.
		successor := ingestObservation(open, "one", "uid-2", map[string]resourcev2.Value{}, nil)
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeUpsert, Observation: &successor},
		}}})
		rig.judge()
		assert.Equal(t, CheckObjectHeld, subject("nodes", address, "uid-2"))
		assert.Equal(t, CheckObjectGone, subject("nodes", address, "uid-1"))

		later := sourceTestRecord(open.request.Target, "one", "uid-2").Reference
		removed := resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &later}
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{removed}}})
		rig.judge()
		assert.Equal(t, CheckObjectGone, subject("nodes", address, "uid-2"), "deleted")
		assert.Equal(t, CheckObjectGone, subject("nodes", address, ""))
		assert.Equal(t, CheckObjectUnseen, subject("nodes", address, "uid-3"), "a successor of it is not")
	})
}

// An object is held by the checks only once they have judged it: one that was deleted and made again is in the table of
// its follower before the engine has seen it.
func TestAnObjectIsNotHeldBeforeTheChecksHaveJudgedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		reference := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		address, err := resourcev2.AddressKey(reference.Address)
		require.NoError(t, err)
		subject := func(incarnation string) CheckPresence {
			_, presence := rig.host.Subject("p1", checkRigConnection, "nodes", address, incarnation)
			return presence
		}
		send := func(change resourcev2.SourceChange) {
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{change}}})
		}
		send(resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &reference})
		rig.judge()
		require.Equal(t, CheckObjectGone, subject("uid-1"))

		var connection checks.Connection
		for _, watched := range rig.host.Watched() {
			connection = checks.Connection{ID: watched.ID, Provider: watched.Provider}
		}
		var judged atomic.Int64
		t.Cleanup(rig.host.OnChange(func(string, string) {
			if subject("uid-2") == CheckObjectHeld {
				judged.Add(1)
			}
		}))
		population := rig.host.feed.population(connection, "nodes")
		require.NotNil(t, population)
		// The engine cannot take the object while its population is held.
		population.pass.Lock()
		again := ingestObservation(open, "one", "uid-2", map[string]resourcev2.Value{}, nil)
		send(resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &again})
		synctest.Wait()
		assert.Equal(t, CheckObjectUnseen, subject("uid-2"), "the checks have not judged it")
		assert.Equal(t, CheckObjectUnseen, subject(""))
		require.Zero(t, judged.Load())

		population.pass.Unlock()
		rig.judge()
		assert.Equal(t, CheckObjectHeld, subject("uid-2"))
		assert.Positive(t, judged.Load(), "who follows is told, also when the checks found nothing")

		// A change of an object that was judged is judged again, and it stays held meanwhile.
		population.pass.Lock()
		changed := ingestObservation(open, "one", "uid-2", map[string]resourcev2.Value{}, map[string]string{"app": "db"})
		send(resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &changed})
		synctest.Wait()
		assert.Equal(t, CheckObjectHeld, subject("uid-2"))
		population.pass.Unlock()
		rig.judge()
	})
}

// A pass that finds nothing tells no finding, and its end is still a change: what was not checked before it now is.
func TestTheEndOfAFirstPassTellsWhoFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		// Covered is what sends a window its event. It is set before any connection has a goroutine.
		var windows atomic.Int64
		rig.host.covered = func() { windows.Add(1) }
		pack := func(ids ...string) []check.Pack {
			out := check.Pack{Schema: check.PackSchema}
			for _, id := range ids {
				out.Checks = append(out.Checks, check.Check{
					ID: id, Version: "1.0.0", Title: "Stopped resource", Category: check.CategoryReliability,
					Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "nodes"},
					When: `self.facts.phase == "Stopped"`, Message: "Resource is stopped",
				})
			}
			return []check.Pack{out}
		}
		require.Empty(t, rig.host.Engine().LoadPacks("p1", pack("p1/first")))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		var connection checks.Connection
		for _, watched := range rig.host.Watched() {
			connection = checks.Connection{ID: watched.ID, Provider: watched.Provider}
		}
		var told, checked atomic.Int64
		t.Cleanup(rig.host.OnChange(func(string, string) {
			told.Add(1)
			coverage := rig.host.Coverage("p1", checkRigConnection)
			if coverage.Checks("nodes") == 2 && !coverage.Pending("nodes", func(string) bool { return false }) {
				checked.Add(1)
			}
		}))

		// The pass of the check that is switched on waits for the objects, which the test holds.
		population := rig.host.feed.population(connection, "nodes")
		require.NotNil(t, population)
		population.pass.Lock()
		require.Empty(t, rig.host.Engine().LoadPacks("p1", pack("p1/first", "p1/second")))
		rig.host.PacksChanged("p1")
		synctest.Wait()
		held := rig.host.Coverage("p1", checkRigConnection)
		assert.True(t, held.Pending("nodes", func(string) bool { return false }))
		require.Positive(t, told.Load(), "the switch itself was told")
		require.Zero(t, checked.Load())
		before := windows.Load()

		population.pass.Unlock()
		rig.judge()

		assert.Positive(t, checked.Load(), "and the end of the pass is")
		assert.Greater(t, windows.Load(), before, "a window is told too: it showed that the check had not run")
		assert.Zero(t, rig.findings().Len())
	})
}

// A follower remembers a bounded number of removed objects, and of those it forgets the oldest first.
func TestAFollowerForgetsTheOldestOfTheRemovedObjectsItRemembers(t *testing.T) {
	follower := new(checkFollower)
	follower.rememberLocked("again", nil)
	for i := range maxLeftObjects - 1 {
		follower.rememberLocked(strconv.Itoa(i), nil)
	}
	require.Len(t, follower.left, maxLeftObjects)

	// Removed a second time, it is among the newest: the turn of its first removal does not forget it.
	follower.rememberLocked("0", nil)
	follower.rememberLocked("again", nil)
	follower.rememberLocked("next", nil)

	assert.Len(t, follower.left, maxLeftObjects)
	assert.Len(t, follower.leftRing, maxLeftObjects)
	assert.Contains(t, follower.left, "again")
	assert.Contains(t, follower.left, "next")
	assert.NotContains(t, follower.left, "1", "the oldest that was not removed again")
}
