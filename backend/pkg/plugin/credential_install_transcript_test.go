package plugin

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// With no credential record in the store, which is what a host has until a user enters one, the credential records that the
// application registers change nothing of what an installation does: what a failed first installation, a successful one and a
// failed update leave and say is the same with the records registered as without them.

// installTranscript runs the installations that the title says, one after the other, over a host with a real credential store
// that holds nothing, and returns what the host did and said at the end of each: what the install answered, the events that it
// emitted, the messages that it logged and the files that it left, with the part of each that differs from run to run (paths,
// times, ids) left out. The credential records are registered with the manager when wired is true.
func installTranscript(t *testing.T, wired bool) []string {
	t.Helper()
	f := newCredentialStoreFixtureFor(t)
	pm := f.pm
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder
	if wired {
		records := NewCredentialRecords(f.svc.RootDir(), storeOf(f.store), f.custody.Kind(), pm.logger)
		pm.AddUninstallObserver(records)
		pm.SetCredentialRecords(records)
	}
	pm.backendFactory = fakeBackends()
	var failNext atomic.Bool
	pm.managers[rollbackProbe] = credentialProbeManager{onStart: func(string) error {
		if failNext.CompareAndSwap(true, false) {
			return errors.New("the plugin refuses to start")
		}
		return nil
	}}

	var lines []string
	events, logs := 0, 0
	step := func(name string, err error) {
		pm.credentialBinds.stopping.Wait()
		answer := "ok"
		if err != nil {
			answer = "error"
			var appErr *apperror.AppError
			if errors.As(err, &appErr) {
				answer += " " + appErr.Type + " " + appErr.Title
			}
		}
		lines = append(lines, name+": "+answer)
		all := recorder.getEvents()
		for _, event := range all[events:] {
			lines = append(lines, "  event: "+event.event)
		}
		events = len(all)
		logged := f.sink.Records()
		for _, record := range logged[logs:] {
			lines = append(lines, "  log: "+record.Level.String()+" "+record.Message)
		}
		logs = len(logged)
		pm.recordsMu.RLock()
		_, listed := pm.records[credentialPluginID]
		pm.recordsMu.RUnlock()
		lines = append(lines, "  listed: "+map[bool]string{true: "yes", false: "no"}[listed])
		lines = append(lines, "  files: "+strings.Join(filesOf(t, f.svc.Root()), " "))
	}

	failNext.Store(true)
	_, err := pm.InstallPluginFromPath(rollbackArchiveOf(t, "1.0.0", false))
	step("a first installation that fails", err)
	_, err = pm.InstallPluginFromPath(rollbackArchiveOf(t, "1.0.0", false))
	step("a first installation that succeeds", err)
	failNext.Store(true)
	_, err = pm.InstallPluginFromPath(rollbackArchiveOf(t, "1.1.0", false))
	step("an update that fails", err)
	_, err = pm.InstallPluginFromPath(rollbackArchiveOf(t, "1.1.0", false))
	step("an update that succeeds", err)
	return lines
}

// filesOf is the names of what is under the root, with the files that hold what runs of the manager keep out of the answer.
func filesOf(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if info, infoErr := entry.Info(); infoErr == nil && info.Mode().IsRegular() && info.Size() == 0 {
			relative += " (empty)"
		}
		names = append(names, filepath.ToSlash(relative))
		return nil
	}))
	slices.Sort(names)
	return names
}

func TestRegisteringTheCredentialRecordsChangesNothingOfAnInstallationWhileNothingIsStored(t *testing.T) {
	unwired := installTranscript(t, false)
	loadFailure := "error " + apperror.TypePluginLoadFailed + " Failed to load plugin after install"
	require.Contains(t, unwired, "a first installation that fails: "+loadFailure, "the transcript is not empty")
	require.Contains(t, unwired, "a first installation that succeeds: ok")
	require.Contains(t, unwired, "an update that fails: "+loadFailure)

	wired := installTranscript(t, true)

	require.Equal(t, unwired, wired, "the installations load, fail, roll back and commit as they did, and leave the files they left")
	for _, line := range wired {
		require.NotContains(t, line, owedFile, "nothing is owed")
	}
}
