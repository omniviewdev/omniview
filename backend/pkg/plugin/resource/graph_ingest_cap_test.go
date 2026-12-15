package resource

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The ingest gives the history the person's size limit as the cap of each environment it names, and the history keeps to it: the host measures and expires nothing for the size.

func TestTheIngestGivesTheHistoryTheSizeLimitAsTheCapOfAnEnvironmentBeforeAnySessionOpens(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.settings.maxSize.Store(64 << 20)

	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")

	assert.Equal(t, []graphhistory.CapRequest{{Environment: "env-1", Bytes: 64 << 20}}, rig.sink.capsGiven(),
		"one cap, for the one environment that the pods and the nodes share, was given before the first session of the connection opened")
}

func TestAChangeOfTheSizeLimitGivesEveryEnvironmentItsNewCapOnce(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.settings.maxSize.Store(64 << 20)
	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")

	rig.settings.maxSize.Store(32 << 20)
	rig.ingest.SettingsChanged()

	assert.Equal(t, []graphhistory.CapRequest{{Environment: "env-1", Bytes: 64 << 20}, {Environment: "env-1", Bytes: 32 << 20}}, rig.sink.capsGiven())
}

func TestAConnectionThatCannotHaveTheCapOfItsEnvironmentGivenRecordsNothingIntoItUntilItCan(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.settings.maxSize.Store(64 << 20)
	rig.sink.refuseCaps(errors.New("the history could not take the cap"))

	rig.ingest.connectionReady("p1", "conn-1")
	require.Eventually(t, func() bool { return rig.clock.waiting() > 0 }, 10*time.Second, time.Millisecond, "the plan waits to be made again")
	assert.Empty(t, rig.provider.opens, "no session of the connection is opened while the environment has no cap")

	rig.sink.refuseCaps(nil)
	rig.clock.fire()
	rig.open(t, "pods")

	assert.Equal(t, int64(64<<20), rig.sink.capHeld("env-1"), "the environment is named again and capped, and then it is recorded into")
}

func TestAnEnvironmentThatTheHistoryDoesNotHoldIsCappedWhenTheConnectionNamesItAgain(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.settings.maxSize.Store(64 << 20)
	// The history says that it does not hold the environment, as it does while a clearing of it is under way.
	rig.sink.refuseCaps(graphhistory.ErrNotFound)

	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")
	require.Zero(t, rig.sink.capHeld("env-1"), "the plan went on though there was no cap to give an environment that is not held")

	rig.sink.refuseCaps(nil)
	rig.ingest.decideAgain()

	require.Eventually(t, func() bool { return rig.sink.capHeld("env-1") == 64<<20 }, 10*time.Second, time.Millisecond, "the next decision names the environment again, and the cap is given")
}
