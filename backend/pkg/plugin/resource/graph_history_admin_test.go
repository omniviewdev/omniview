package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The service that a person maintains the history with and the service that reads it are two services of one
// history: they stand on one admission, and the history is closed once, by the one that maintains it.

func TestGraphHistoryAdminServiceShutdownClosesTheBackend(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})

	require.NoError(t, NewGraphHistoryAdminService(fixture.admission, nil).ServiceShutdown())

	assert.Equal(t, 1, fixture.backend.closed)
}

// Wails calls ServiceStartup and ServiceShutdown on every service that has them, so the service that reads the
// history having either would close the history a second time, or start a second loop that maintains it, in an order
// the host does not choose.
func TestOnlyTheAdminServiceStartsTheMaintenanceLoopAndClosesTheHistory(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	admin := NewGraphHistoryAdminService(fixture.admission, nil)

	type shutter interface{ ServiceShutdown() error }
	type starter interface {
		ServiceStartup(context.Context, application.ServiceOptions) error
	}

	_, readsShutDown := any(fixture.service).(shutter)
	_, readsStart := any(fixture.service).(starter)
	_, adminShutsDown := any(admin).(shutter)
	_, adminStarts := any(admin).(starter)

	assert.False(t, readsShutDown, "the service that reads the history does not close it")
	assert.False(t, readsStart, "and starts no loop")
	assert.True(t, adminShutsDown)
	assert.True(t, adminStarts)
}

// What Info says of every connection changed when the history was compacted, its size among it: the windows are
// told once, so that the usage gauge of the settings page reads again, and nothing is read on a timer.
func TestGraphHistoryACompactionIsToldToTheWindowsAsAChangeOfWhatInfoSays(t *testing.T) {
	settings := maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}
	rig := newMaintenanceRig(t, settings, invocation.NewScope(invocation.KindWindow))
	t.Cleanup(func() { _ = rig.ingest.Shutdown(context.Background()) })
	_, err := rig.ingest.signals.subscribe(
		"window", subscribeRequest{global: true, data: false, load: "load", replaces: ""})
	require.NoError(t, err)
	before := rig.ingest.signals.epoch.Load()

	require.NoError(t, rig.service.Compact(context.Background()))

	assert.Equal(t, before+1, rig.ingest.signals.epoch.Load())
}

// There is one pool of slots, as there has always been: a window whose reads hold every slot is not answered by a
// person's choice either, so a page that loops on one of the services cannot keep the history's few readers from the
// other.
func TestGraphHistoryTheReadsAndTheAdminServiceDrawOnOneSetOfSlots(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	admin := NewGraphHistoryAdminService(fixture.admission, nil)
	release, finished, clock := holdOneSlot(t, fixture)

	refused := make(chan error, 1)
	go func() {
		_, err := admin.ListClearable(context.Background())
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.fire()

	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "the slot is a read's, and the admin service waits for it")
	release()
	require.NoError(t, <-finished)
	listed, err := admin.ListClearable(context.Background())
	require.NoError(t, err, "the slot is free again once the read ends")
	assert.Empty(t, listed)
}
