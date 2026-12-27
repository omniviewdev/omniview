package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheChecksSayWhetherTheyHaveFirstAnsweredForAConnection(t *testing.T) {
	for name, list := range map[string]func(*testing.T, *checkRig){
		"a type with an object": func(t *testing.T, rig *checkRig) { rig.list(t, "nodes", resourcev2.EnumerationExhausted) },
		"a type with none": func(t *testing.T, rig *checkRig) {
			ingestSnapshot(rig.open(t, "nodes"), resourcev2.EnumerationExhausted)
			rig.judge()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
				require.Empty(t, rig.host.Reads())

				rig.start(t, "p1", checkRigConnection)
				synctest.Wait()
				require.Equal(t, []CheckRead{{PluginID: "p1", Connection: checkRigConnection, Answered: false}}, rig.host.Reads())

				list(t, rig)
				require.Equal(t, []CheckRead{{PluginID: "p1", Connection: checkRigConnection, Answered: true}}, rig.host.Reads())
			})
		})
	}
}

func TestAConnectionThatNoCheckReadsIsNotAmongWhatTheChecksRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.start(t, "p1", checkRigConnection)
		synctest.Wait()
		require.Empty(t, rig.host.Reads())
	})
}

// Checks that are turned off one by one leave a connection as unread as the one switch does, and it is said the same way.
func TestAConnectionWhoseChecksAreEachTurnedOffIsSaidToBeOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		synctest.Wait()
		off := false
		for _, target := range rig.host.Engine().Targets("p1") {
			require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, target.Check.ID, settings.Check{Enabled: &off}))
		}
		synctest.Wait()
		require.Equal(t, []CheckRead{{PluginID: "p1", Connection: checkRigConnection, Answered: true, Off: true}}, rig.host.Reads())
	})
}
