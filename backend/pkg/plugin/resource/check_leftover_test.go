package resource

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
)

// recordedInputs records what a population told an observation.
type recordedInputs struct {
	checks.InputSink
	events []string
}

func (s *recordedInputs) Reset(string) { s.events = append(s.events, "reset") }
func (s *recordedInputs) Snapshot(string, []checks.Subject) {
	s.events = append(s.events, "snapshot")
}

// An observation that began before a population was retired, and joins it after, is told nothing of it.
func TestAJoinThatComesAfterARetirementReplaysNothing(t *testing.T) {
	feed := newCheckFeed()
	connection := checks.Connection{ID: "c", Provider: "p"}
	writer := feed.claim(connection, "widgets", func() bool { return true })
	writer.snapshot(nil)
	sink := new(recordedInputs)
	late := &checkSubscription{ctx: t.Context(), patterns: []string{"widgets"}, sink: sink}

	feed.retire(connection, "widgets")
	feed.join(writer.population, late)

	assert.Empty(t, sink.events)
}

// unwritable is a database whose disk fills.
type unwritable struct {
	checkDB
	full atomic.Bool
}

func (d *unwritable) SaveCategory(category string, values map[string]any) error {
	if d.full.Load() {
		return errors.New("the disk is full")
	}
	return d.checkDB.SaveCategory(category, values)
}

// What could not be erased of an uninstalled plugin keeps the uninstall incomplete.
func TestAnUninstallThatCannotEraseTheCheckSettingsFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		database := new(unwritable)
		database.values = map[string]any{}
		require.NoError(t, rig.host.Close())
		host, err := NewCheckHost(rig.ctrl, CheckHostOptions{
			Settings: settings.Open(database), Background: rig.background.Load, Development: false,
			Clock: checks.SystemClock(), Log: rig.host.log, Wake: nil, Sinks: nil,
		})
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, host.Close()) })

		require.NoError(t, host.store.SetOff("p1", checkRigConnection, true))
		database.full.Store(true)

		require.Error(t, rig.ctrl.OnPluginUninstalled("p1"))
	})
}
