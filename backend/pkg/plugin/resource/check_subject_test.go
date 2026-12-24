package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		key, gone := rig.host.Subject("p1", checkRigConnection, "nodes", address)
		assert.False(t, gone)
		require.NotEmpty(t, key)

		other := reference.Address
		other.ID = "two"
		address, err = resourcev2.AddressKey(other)
		require.NoError(t, err)
		key, gone = rig.host.Subject("p1", checkRigConnection, "nodes", address)
		assert.True(t, gone, "the type is listed whole and does not name it")
		assert.Empty(t, key)

		_, gone = rig.host.Subject("p1", checkRigConnection, "pods", address)
		assert.False(t, gone, "of a type that is not listed nothing is known")
		_, gone = rig.host.Subject("p1", "elsewhere", "nodes", address)
		assert.False(t, gone)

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

		removed := resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &reference}
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{removed}}})
		rig.judge()
		address, err = resourcev2.AddressKey(reference.Address)
		require.NoError(t, err)
		_, gone = rig.host.Subject("p1", checkRigConnection, "nodes", address)
		assert.True(t, gone, "deleted")
	})
}
