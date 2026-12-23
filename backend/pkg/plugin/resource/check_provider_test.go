package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

const unservedWarning = "checks target a provider that no connection of their plugin serves"

func unservedWarnings(sink *logtest.RecordingSink) int {
	n := 0
	for _, entry := range sink.Records() {
		if entry.Message == unservedWarning && entry.Level == logging.LevelWarn {
			n++
		}
	}
	return n
}

// A check that targets a provider no connection of its plugin serves never runs: its author is told once.
func TestACheckOfAProviderThatIsNotServedIsWarnedOfOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		sink, logger := recordingLogger()
		rig.host.log = logger
		loadIngestCheck(t, rig.host.Engine(), "p1", "elsewhere", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.Equal(t, 1, unservedWarnings(sink))

		rig.changed("r2")

		assert.Equal(t, 1, unservedWarnings(sink), "the same providers are not warned of again")
	})
}

func TestACheckOfAServedProviderIsNotWarnedOf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		sink, logger := recordingLogger()
		rig.host.log = logger
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		assert.Zero(t, unservedWarnings(sink))
	})
}
