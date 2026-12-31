package plugin

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

// A crashed plugin's last lines are its own log text: they are logged at Debug under
// local keys, never at Error.
func TestPluginCrashContextStaysOutOfErrorLogs(t *testing.T) {
	const pluginText = "panic in acme-billing-reconciler"
	sink := &logtest.RecordingSink{}
	logger := logging.New(logging.Config{
		Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug),
	})
	logs, err := pluginlog.NewManager(t.TempDir(), pluginlog.DefaultRotation())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logs.Close()) })
	_, err = logs.Stream("crash-test").Write([]byte("[ERROR] " + pluginText + "\n"))
	require.NoError(t, err)

	pm := joined(&pluginManager{
		logger:       logger,
		ctx:          context.Background(),
		emitter:      testNoopEmitter{},
		pluginLogMgr: logs,
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})
	pm.records["crash-test"] = &plugintypes.PluginRecord{
		ID:           "crash-test",
		Phase:        lifecycle.PhaseRunning,
		StateMachine: lifecycle.NewPluginStateMachine("crash-test", lifecycle.PhaseRunning),
	}
	hc := NewHealthChecker(testLogger(t), pm)
	hc.recoveryStates["crash-test"] = &CrashRecoveryState{Attempts: maxCrashRetries, NextBackoff: maxCrashBackoff}
	pm.healthChecker = hc

	pm.reportCrash("crash-test")

	var keptLocally bool
	for _, record := range sink.Records() {
		blob := fmt.Sprint(record.Message, record.Fields)
		if !strings.Contains(blob, pluginText) {
			continue
		}
		require.Equal(t, logging.LevelDebug, record.Level, "plugin text logged above Debug: %v", record)
		for _, f := range record.Fields {
			if strings.Contains(fmt.Sprint(f.Value), pluginText) {
				require.True(t, telemetryutil.LocalOnlyLogKey(f.Key), "plugin text under the shipped key %q", f.Key)
				keptLocally = true
			}
		}
	}
	require.True(t, keptLocally, "the crash context must stay in the local log")
}
