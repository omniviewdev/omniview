package resource

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const unservedWarning = "no connected connection of this plugin serves "

func unservedWarnings(sink *logtest.RecordingSink) int {
	n := 0
	for _, entry := range sink.Records() {
		if strings.HasPrefix(entry.Message, unservedWarning) && entry.Level == logging.LevelWarn {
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

// Each check is warned of once, whatever connections of the plugin come and go afterwards.
func TestEachCheckOfAnUnservedProviderIsWarnedOfOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		sink, logger := recordingLogger()
		rig.host.log = logger
		unserved := func(id string) check.Check {
			return check.Check{
				ID: id, Version: "1.0.0", Title: "Running", Category: check.CategoryReliability, Severity: severity.Info,
				Maturity: check.MaturityStable, Target: check.Target{Provider: "elsewhere", Type: "pods"}, When: `true`, Message: "Running",
			}
		}
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{unserved("p1/one"), unserved("p1/two")}}}))
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.Equal(t, 2, unservedWarnings(sink), "one for each check")

		rig.start(t, "p1", "second")
		rig.judge()
		rig.host.connectionStopped("p1", "second")
		rig.changed("r2")

		assert.Equal(t, 2, unservedWarnings(sink))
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
