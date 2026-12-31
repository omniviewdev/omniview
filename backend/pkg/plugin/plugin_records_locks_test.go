package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// What follows holds the locks around the records of the plugins and their state file, each in the smallest case that shows it.

const waitsAtLeast = 50 * time.Millisecond

// An install that commits takes the record from before it out of pendingArchiveState, and the plugin's own record counts from then on. Who takes a
// snapshot meanwhile sees the plugin once, before or after.
func TestASnapshotTakenWhileAnInstallCommitsHoldsThePluginOnce(t *testing.T) {
	pm := newTestManager(t)
	pm.records["alpha"] = &plugintypes.PluginRecord{ID: "alpha"}
	before := &plugintypes.PluginStateRecord{ID: "alpha"}
	over := make(chan struct{})
	var installing sync.WaitGroup
	installing.Go(func() {
		for {
			select {
			case <-over:
				return
			default:
			}
			pm.recordsMu.Lock()
			pm.pendingArchiveState = map[string]*plugintypes.PluginStateRecord{"alpha": before}
			pm.recordsMu.Unlock()
			pm.recordsMu.Lock()
			pm.pendingArchiveState = nil
			pm.recordsMu.Unlock()
		}
	})
	seen := map[int]int{}
	for range 2000 {
		seen[len(pm.pluginStateSnapshot(""))]++
	}
	close(over)
	installing.Wait()
	require.Equal(t, map[int]int{1: 2000}, seen, "snapshots, by how often they hold the plugin")
}

func TestTheStateFileIsWrittenByOneAtATime(t *testing.T) {
	pm := newTestManager(t)
	pm.records["alpha"] = &plugintypes.PluginRecord{ID: "alpha"}
	written := make(chan error, 1)
	stateMu.Lock()
	go func() { written <- pm.writePluginStateJSON() }()
	select {
	case err := <-written:
		stateMu.Unlock()
		t.Fatalf("it was written while another one writes: %v", err)
	case <-time.After(waitsAtLeast):
	}
	stateMu.Unlock()
	require.NoError(t, <-written)
}

// Who writes the state file next writes what the records say. So nobody may, from when the file says that a plugin is off until its record does.
func TestNobodyWritesTheStateFileBetweenTheFileAndTheRecordOfAPluginThatIsTurnedOff(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	installPluginFixture(t, pm, "alpha", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(pm.pluginsRoot.ResolvePath("alpha/assets"), 0o755))
	_, err := pm.LoadPlugin("alpha", nil)
	require.NoError(t, err)

	pm.recordsMu.RLock() // The record cannot be stored.
	off := make(chan error, 1)
	go func() { _, offErr := pm.SetPluginEnabled("alpha", false); off <- offErr }()
	saysOff := func() bool {
		data, readErr := pm.stateRoot.ReadFile(stateFileName)
		var states []plugintypes.PluginStateRecord
		return readErr == nil && json.Unmarshal(data, &states) == nil && len(states) == 1 && !states[0].Enabled
	}
	assert.Eventually(t, saysOff, 5*time.Second, time.Millisecond)
	for until := time.Now().Add(waitsAtLeast); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if stateMu.TryLock() {
			stateMu.Unlock()
			t.Error("another one can write that the plugin is on")
			break
		}
	}
	pm.recordsMu.RUnlock()
	require.NoError(t, <-off)
}

// Each uninstall of a refused plugin adds its id to those that are in the ledger already.
func TestTheLedgerKeepsEachRefusedIDOfUninstallsThatRunAtOnce(t *testing.T) {
	const uninstalls = 16
	pm := newTestManager(t)
	pm.syncLedgerDir = func() error { return nil }
	begin := make(chan struct{})
	var uninstalling sync.WaitGroup
	for i := range uninstalls {
		uninstalling.Go(func() {
			<-begin
			assert.NoError(t, pm.recordRefusedID(fmt.Sprint("acme_", i)))
		})
	}
	close(begin)
	uninstalling.Wait()
	ids, err := pm.readRefusedLedger()
	require.NoError(t, err)
	require.Len(t, ids, uninstalls)
}

func TestARefusedReleaseIsRememberedOnlyWhileNobodyReadsTheRecord(t *testing.T) {
	pm := newTestManager(t)
	pm.records["alpha"] = &plugintypes.PluginRecord{ID: "alpha"}
	contractindex.Build() // The first call is slow, and would be taken for the wait.
	remembered := make(chan struct{})
	pm.recordsMu.RLock()
	go func() { defer close(remembered); pm.rememberUnfit("alpha", "1.0.0", "checksum", "newer") }()
	select {
	case <-remembered:
		t.Error("the record was changed while it is read")
	case <-time.After(waitsAtLeast):
	}
	pm.recordsMu.RUnlock()
	<-remembered
	require.Len(t, pm.records["alpha"].UnfitReleases, 1)
}

// An operation that runs inside another, as the shutdown in a reload, leaves the spans that follow it to the outer one.
func TestAnOperationThatEndsGivesTheSpansBackToTheOneAroundIt(t *testing.T) {
	type key struct{}
	pm := newTestManager(t)
	bind := func(name string) func() {
		return pm.lifecycleBind(context.WithValue(t.Context(), key{}, name), "alpha")
	}
	endOuter := bind("reload")
	bind("shutdown")()
	require.Equal(t, "reload", pm.lifecycleCtx("alpha").Value(key{}))
	endOuter()
	require.Nil(t, pm.lifecycleCtx("alpha").Value(key{}))
}
