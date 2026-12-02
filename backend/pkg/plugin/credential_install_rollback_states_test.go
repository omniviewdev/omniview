package plugin

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

// What the rollback of a first installation does with the records of its plugin in each state the store can be in. It makes the
// call an uninstall makes, so that the answer for a store that only a person can open is the uninstall's: the erasure is
// recorded as owed, and the rollback completes. The answers that keep an uninstall incomplete, to be retried from its marker,
// are not available to a rollback: they are recorded as owed too, and a rollback that cannot record one ends as one that
// requires recovery.

// owedRollbackLogs are the error classes of the lines logged for the rollbacks of the plugin that completed with an erasure owed
// because the erase could not be made.
func owedRollbackLogs(sink *logtest.RecordingSink, pluginID string) []string {
	var classes []string
	for _, record := range sink.Records() {
		if record.Message != failedInstallOwed {
			continue
		}
		fields := record.ToMap()
		if fields["pluginID"] != pluginID {
			continue
		}
		class, _ := fields["errorClass"].(string)
		classes = append(classes, class)
	}
	return classes
}

// failedFirstInstall installs the plugin with its load held, has a credential entered, runs what the test arranges to happen
// while the plugin loads, and lets the load fail; it returns the credential and what the install answered.
func (h *rollbackHost) failedFirstInstall(archive string, meanwhile func()) (credentialhost.CredentialID, error) {
	t := h.t
	t.Helper()
	stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
	installed := h.installing(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustEnter("secret-" + rollbackSentinel)
	if meanwhile != nil {
		meanwhile()
	}
	stage.let()
	err := receive(t, installed, "the first installation")
	require.Error(t, err, "the installation fails and is rolled back")
	return id, err
}

// requireRefused requires that the door to the plugin's records refuses with the reason, as it does while an erasure is owed and
// cannot be settled.
func (h *rollbackHost) requireRefused(reason StoredReason) {
	t := h.t
	t.Helper()
	_, err := h.pm.StoredCredentials().List(t.Context(), credentialPluginID)
	require.Equal(t, reason, unavailableOf(t, err), "no one is handed the records until the erasure is settled")
	_, err = h.pm.StoredCredentials().Create(t.Context(), credentialPluginID, NewCredential{
		Type: tokenOf(credentialPluginID), Label: "a token", Material: tokenMaterial("secret-" + rollbackSentinel),
	})
	require.Error(t, err)
	if reason != "" {
		require.Equal(t, reason, unavailableOf(t, err))
	}
}

func TestARollbackOverAStoreThatOnlyAPersonCanOpenOwesTheErasureAndTheNextInstallationCannotReadUntilItIsSettled(t *testing.T) {
	for _, row := range unreadableStoreRows() {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			var restore func() keycustody.Custody

			id, _ := h.failedFirstInstall(archive, func() {
				// The store is the way of the row when the rollback comes to erase: the plugin was bound while it was readable.
				var custody keycustody.Custody
				custody, restore = row.damage(t, h.f)
				h.records.custody = custody.Kind()
				h.reopening(custody)
				require.Equal(t, row.want, h.f.open(t, custody).State(), "precondition: the store is in the state of the row")
			})

			// The rollback completes, and what it owes is on the list, which is the whole of what it left of the plugin.
			h.requireRolledBack()
			assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure is owed")
			assert.Equal(t, []string{string(row.want)}, leftBehindReasons(t, h.f.sink, credentialPluginID), "with one fixed reason logged")
			assert.Empty(t, owedRollbackLogs(h.f.sink, credentialPluginID), "by the erase's own rule, not the rollback's")
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, h.root(), string(id)), "the record stays in the store file, as ciphertext")

			// The plugin is installed again, which the unreadable store does not stop, and is handed nothing of what it left.
			_, err := h.pm.InstallPluginFromPath(archive)
			require.NoError(t, err)
			_, err = h.pm.StoredCredentials().Lease(t.Context(), who(credentialPluginID), id)
			require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the plugin is told that the credential is not there")
			h.requireRefused(StoredReasonErasureOwed)
			assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "and the erasure stays owed")

			// The store can be read again, with no restart: the first access erases first.
			custody := restore()
			h.records.custody = custody.Kind()
			h.reopening(custody)
			h.requireServedNothing(id)
			h.requireNothingOf(id, nil)
		})
	}
}

// Each state that keeps an uninstall incomplete: the rollback owes the erasure instead and completes. What ends the cause is what
// the next installation settles first; until then, nothing hands the plugin's records to anyone.
func TestARollbackThatCannotEraseOwesTheErasureAndTheNextInstallationSettlesItFirst(t *testing.T) {
	rows := []struct {
		name string
		// arrange makes the erase fail while the plugin loads, and returns what ends the cause. endContext ends the context that the
		// installation runs under, which the host does as it shuts down.
		arrange func(h *rollbackHost, endContext func()) (end func())
		// reason is how the door refuses the plugin's records while the cause stands.
		reason StoredReason
	}{
		{"the key custody is locked while the host holds the store", func(h *rollbackHost, _ func()) func() {
			h.f.custody.fail(keycustody.ErrLocked)
			return func() { h.f.custody.fail(nil) }
		}, StoredReasonErasureOwed},
		{"the erase fails in a store that can be read", func(h *rollbackHost, _ func()) func() {
			h.holding().hookErase(func(string, func() error) error { return credentialstore.ErrIO })
			return func() { h.holding().hookErase(nil) }
		}, StoredReasonErasureOwed},
		{"no store can be had", func(h *rollbackHost, _ func()) func() {
			h.storeUnavailable(credentialstore.ErrIO)
			return func() { h.storeUnavailable(nil) }
		}, StoredReasonIO},
		{"the context of the installation ends", func(h *rollbackHost, endContext func()) func() {
			endContext()
			return func() { h.pm.ctx = context.Background() }
		}, ""},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			ctx, endContext := context.WithCancel(context.Background())
			t.Cleanup(endContext)
			h.pm.ctx = ctx
			var end func()

			id, _ := h.failedFirstInstall(archive, func() { end = row.arrange(h, endContext) })

			// An uninstall stays incomplete here. The rollback completes, and owes.
			h.requireRolledBack()
			assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure is owed")
			assert.Len(t, owedRollbackLogs(h.f.sink, credentialPluginID), 1, "and the rollback says so once")
			assert.Empty(t, leftBehindReasons(t, h.f.sink, credentialPluginID))
			for _, record := range h.f.sink.Records() {
				assert.NotContains(t, record.Message+" "+toText(record.ToMap()), "rollback-sentinel", "no record text in a log line")
			}
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, h.root(), string(id)), "the record is where it was")

			// Nothing hands the records to anyone while the cause stands, which a context that ended is not: it is the
			// installation's, and the store is as it was, so that the first access settles.
			if row.reason != "" {
				_, err := h.pm.StoredCredentials().List(t.Context(), credentialPluginID)
				require.Error(t, err)
				require.Equal(t, row.reason, unavailableOf(t, err))
				assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()))
			}

			// The cause ends, and the installation of the same ID settles the erasure before it can read.
			end()
			delete(h.pm.managers, rollbackProbe)
			_, err := h.pm.InstallPluginFromPath(archive)
			require.NoError(t, err, "the plugin is installed again")
			h.requireServedNothing(id)
			h.requireNothingOf(id, nil)
		})
	}
}

// toText is the text of the fields of a log line, for a search for what must not be in one.
func toText(fields map[string]any) string {
	var text bytes.Buffer
	for key, value := range fields {
		text.WriteString(key)
		text.WriteString("=")
		if s, ok := value.(string); ok {
			text.WriteString(s)
		}
		text.WriteString(" ")
	}
	return text.String()
}

// A store that can be read and whose erase keeps failing stops the next installation: it would own what its predecessor left.
func TestAnInstallationOfAPluginWhoseRolledBackPredecessorOwesAnErasureIsStoppedWhileTheEraseFailsInAStoreThatCanBeRead(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	id, _ := h.failedFirstInstall(archive, func() {
		h.holding().hookErase(func(string, func() error) error { return credentialstore.ErrIO })
	})
	h.requireRolledBack()
	require.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()))

	_, err := h.pm.InstallPluginFromPath(archive)

	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	require.ErrorIs(t, err, credentialstore.ErrIO)
	assert.Equal(t, "Stored credentials of the plugin could not be erased", appErr.Title)
	h.requireRolledBack()
	assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure stays owed")

	h.holding().hookErase(nil)
	h.requireInstallsAgain(archive, id)
}

// A rollback that can neither erase nor record the erasure cannot be left to be retried, and cannot complete over what would be
// lost: it ends as one that requires recovery. What is left is exactly this: the plugin's directory where it was published, the
// recovery marker, which says that the installation never committed, a failed record of the plugin in the inventory, the plugin's
// process gone and its bind retired, and the credential in the store, neither erased nor owed. The ID cannot be installed, loaded,
// reloaded or uninstalled while the marker is there, and nothing in this state can be written for the plugin, which is not bound.
func TestARollbackThatCanNeitherEraseNorOweEndsAsOneThatRequiresRecoveryAndKeepsTheIDFromBeingInstalled(t *testing.T) {
	rows := []struct {
		name string
		// arrange makes the erase and the record of the erasure fail while the plugin loads.
		arrange func(h *rollbackHost)
	}{
		{"no store can be had and the list cannot be written", func(h *rollbackHost) {
			h.storeUnavailable(credentialstore.ErrIO)
			h.records.owed.fault = failAt(owedStepCreate, errors.New("disk full at /private/state"))
		}},
		{"the store needs a person and the list cannot be read", func(h *rollbackHost) {
			custody, _ := unreadableStoreRows()[1].damage(h.t, h.f)
			h.reopening(custody)
			require.NoError(h.t, os.WriteFile(filepath.Join(h.root(), owedFile), []byte("a list that is not one"), 0o600))
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")

			id, err := h.failedFirstInstall(archive, func() { row.arrange(h) })

			require.True(t, errors.Is(err, errOwedNotWritten) || errors.Is(err, ErrOwedListUnreadable), "the cause is the one that could not be recorded: %v", err)
			var appErr *apperror.AppError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, "Plugin archive rollback requires recovery", appErr.Title)
			record, listed := h.listed()
			require.True(t, listed, "the plugin stays listed, failed")
			assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
			assert.Contains(t, record.LastError, "requires recovery")
			assert.NotContains(t, record.LastError+err.Error(), "disk full", "no cause text of the file system")
			marker, readErr := h.pm.readArchiveRecovery(credentialPluginID)
			require.NoError(t, readErr)
			require.NotNil(t, marker, "the recovery marker stays")
			assert.False(t, marker.committed, "and says that the installation never committed")
			assert.DirExists(t, h.pm.pluginsRoot.ResolvePath(credentialPluginID), "no file of the installation was moved")
			_, bound := boundCredentialOf(h.pm, credentialPluginID)
			assert.False(t, bound, "the plugin has no bind")
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, h.root(), string(id)), "the credential is in the store, neither erased nor owed")
			var failedStep []string
			for _, entry := range h.f.sink.Records() {
				if entry.Message == "plugin archive rollback step failed" && entry.Level == logging.LevelWarn {
					step, isString := entry.ToMap()["step"].(string)
					require.True(t, isString, "the step is named")
					failedStep = append(failedStep, step)
				}
			}
			assert.Equal(t, []string{"erase_credentials"}, failedStep, "the step that failed is named")

			_, installErr := h.pm.InstallPluginFromPath(archive)
			require.ErrorAs(t, installErr, &appErr)
			assert.Equal(t, "Plugin archive replacement requires recovery", appErr.Title, "the ID cannot be installed")
			_, loadErr := h.pm.LoadPlugin(credentialPluginID, nil)
			require.Error(t, loadErr, "or loaded")
			_, uninstallErr := h.pm.UninstallPlugin(credentialPluginID)
			require.Error(t, uninstallErr, "or uninstalled over the proof")
			_, err = h.enter("secret-" + rollbackSentinel)
			require.Error(t, err, "and nothing can be written for it")
		})
	}
}

// An observer that keeps no list of what is owed has no way to owe an erasure it could not make: its error ends the rollback as
// one that requires recovery, as an uninstall's error keeps an uninstall incomplete.
func TestARollbackWhoseObserverCannotOweItsErasureRequiresRecovery(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	var told []string
	h.pm.AddUninstallObserver(observerFunc(func(_ context.Context, id string) error {
		told = append(told, id)
		return errors.New("the observer's store is offline")
	}))
	archive := h.archive("1.0.0")

	_, err := h.failedFirstInstall(archive, nil)

	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, "Plugin archive rollback requires recovery", appErr.Title)
	assert.Equal(t, []string{credentialPluginID}, told)
	assert.Empty(t, owedOnDisk(t, h.root()), "nothing is owed by an observer that keeps no list")
	record, listed := h.listed()
	require.True(t, listed)
	assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
}

// lateWriteOf is the write of that name of the stored credentials, as a user's call of it, over the credential that the plugin
// has when the write is made.
func (h *rollbackHost) lateWriteOf(name string, id credentialhost.CredentialID, handle []byte) lateWrite {
	ctx := h.t.Context()
	stored := h.pm.StoredCredentials()
	late := NewCredential{Type: tokenOf(credentialPluginID), Label: "late", Material: tokenMaterial("late-" + rollbackSentinel)}
	switch name {
	case "Create":
		return lateWrite{name, "put", func() error { _, err := stored.Create(ctx, credentialPluginID, late); return err }, ErrCredentialPluginNotBound}
	case "Replace":
		return lateWrite{name, "put", func() error { _, err := stored.Replace(ctx, credentialPluginID, id, late.Material); return err }, ErrCredentialNotFound}
	case "Rename":
		return lateWrite{name, "put", func() error { return stored.Rename(ctx, credentialPluginID, id, late.Label) }, ErrCredentialNotFound}
	case "Reject":
		return lateWrite{name, "put", func() error { return stored.Reject(ctx, who(credentialPluginID), id, handle, 1) }, nil}
	default:
		return lateWrite{name, "delete", func() error { return stored.Delete(ctx, credentialPluginID, id) }, ErrCredentialNotFound}
	}
}

// loadWithACredential holds the load of the first installation, has a credential entered, and takes the handle of its lease, so
// that every write of the stored credentials can be made over it. The load then fails when it is let go on, or, when commitFails
// is set, succeeds and has the write of the inventory fail, so that the plugin runs and is bound until the rollback stops it. It
// returns what the install answers, to be received.
func (h *rollbackHost) loadWithACredential(archive string, commitFails bool) (*loadStage, <-chan error, credentialhost.CredentialID, []byte) {
	t := h.t
	t.Helper()
	var stage *loadStage
	if commitFails {
		h.failCommit()
		stage = h.holdLoad("start", nil)
	} else {
		stage = h.holdLoad("start", errors.New("the plugin refuses to start"))
	}
	installed := h.installing(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustEnter("secret-" + rollbackSentinel)
	lease, err := h.pm.StoredCredentials().Lease(t.Context(), who(credentialPluginID), id)
	require.NoError(t, err)
	handle := bytes.Clone(lease.Handle)
	h.pm.StoredCredentials().Release(lease)
	return stage, installed, id, handle
}

// rollbackKind is one of the two ways a first installation is rolled back with a bind in place: the plugin's start fails, which
// ends its process and retires its bind before the rollback begins, or the inventory cannot be written, which leaves the plugin
// running and bound until the rollback stops it.
type rollbackKind struct {
	name        string
	commitFails bool
}

func rollbackKinds() []rollbackKind {
	return []rollbackKind{{"the plugin refuses to start", false}, {"the inventory cannot be written", true}}
}

// A write that is under way when the installation rolls back is finished first, and what it wrote is erased with the rest.
func TestAWriteThatIsUnderWayWhenARollbackErasesLandsFirstAndIsErasedWithTheRest(t *testing.T) {
	for _, kind := range rollbackKinds() {
		for _, name := range lateWriteNames() {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				h := newRollbackHost(t)
				h.useFake()
				stage, installed, id, handle := h.loadWithACredential(h.archive("1.0.0"), kind.commitFails)
				write := h.lateWriteOf(name, id, handle)
				parked := h.holding().parkWrite(t, write.call)
				written := writer(func() (struct{}, error) { return struct{}{}, write.run() })
				receive(t, parked.entered, "the write is inside the store's call, and holds the gate")

				stage.let()
				waited := waitsAtTheGate(t, "(*CredentialRecords).OnPluginUninstalled", func() bool { return len(installed) > 0 })
				parked.release()

				require.NoError(t, receive(t, written, "the write").err, "the write that was under way is finished, and not refused")
				require.Error(t, receive(t, installed, "the installation"), "and the installation is rolled back")
				h.requireRolledBack()
				h.requireNothingOf(id, nil)
				require.True(t, waited, "the erase waited for the write that was under way")
			})
		}
	}
}

// A write that comes while the rollback erases waits for it, and finds the plugin not bound, or its records gone.
func TestAWriteThatComesWhileARollbackErasesWaitsForItAndFindsThePluginNotBoundOrItsRecordsGone(t *testing.T) {
	for _, kind := range rollbackKinds() {
		for _, name := range lateWriteNames() {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				h := newRollbackHost(t)
				h.useFake()
				parked := h.holding().parkErase(t)
				stage, installed, id, handle := h.loadWithACredential(h.archive("1.0.0"), kind.commitFails)
				write := h.lateWriteOf(name, id, handle)

				stage.let()
				receive(t, parked.entered, "the rollback is inside the store's erase, and holds the gate")
				written := writer(func() (struct{}, error) { return struct{}{}, write.run() })
				waited := waitsAtTheGate(t, "(*StoredCredentials)."+name, func() bool { return len(written) > 0 })
				parked.release()

				answer := receive(t, written, "the write").err
				if write.after == nil {
					require.NoError(t, answer)
				} else {
					require.ErrorIs(t, answer, write.after, "the write is refused with a typed error, and writes nothing")
				}
				require.Error(t, receive(t, installed, "the installation"))
				h.requireRolledBack()
				h.requireNothingOf(id, nil)
				require.True(t, waited, "the write waited for the erase that was under way")
			})
		}
	}
}
