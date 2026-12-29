package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/bootstrap"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	feed "github.com/omniviewdev/omniview/internal/updater"
)

var (
	errActiveWorkBlocksRestart = errors.New("active work would be lost; confirm restart")
	errUpdateOperationRunning  = errors.New("another update operation is running")
	errRestartNotWired         = errors.New("the update cannot restart: nothing was wired to ask about running work")
)

type UpdateService struct {
	updater        *wailsupdater.Updater
	provider       *feed.Provider
	channel        string
	root           string
	configured     bool
	updateMode     func() string
	checkInterval  func() time.Duration
	listActiveWork func() []ActiveWork
	// prepareEnd asks about the operations that a restart would cut off and stops them. An error means that the app must go on running; the
	// returned function admits operations again when the restart did not happen.
	// listed is the active work of the last list given out, which a yes to restart despite it was about.
	listed            []ActiveWork
	prepareEnd        func(ctx context.Context, said actions.AlsoEnds) (func(), error)
	modeChanged       chan struct{}
	stopSubscriptions []func()
	// emit and focusMain reach the windows.
	emit      func(name string, data any)
	focusMain func() error
	// restartApp replaces the Wails restart in tests, which must not start a swap helper.
	restartApp func(context.Context) error
	// installation, installProblem and appDir (the folder holding the app) are read once, at construction.
	installation   feed.Installation
	installProblem string
	appDir         string
	publishMu      sync.Mutex
	mu             sync.Mutex
	flow           sync.Mutex
	identityMu     sync.Mutex
	identities     map[string]profileIdentity
	lastError      string
	available      availableUpdate
	// phase is the operation that is running, "" when none is. ready says that the available release's verified file is in
	// the download folder, failed that the last operation left nothing ready and Error says why.
	phase         wailsupdater.State
	ready, failed bool
	// discard is a downloaded file to delete when the app quits.
	discard string
	// copyTarget is the state root of another channel that a switch of this app asked to copy its data to, and helperSince when the helper of the
	// last restart was started.
	copyTarget  string
	helperSince time.Time
	// copyGuarded is the state root whose guard a switch under way holds, and quitting says that the app ends: no copy is asked for any more.
	copyGuarded string
	quitting    bool
	// freeSpace replaces diskspace.Available in tests.
	freeSpace  func(path string) (uint64, error)
	restarting bool
	// helper says that a swap helper is running for the restart under way, and resumeRestart takes back what that restart holds.
	helper            bool
	gaveUp            bool
	resumeRestart     func()
	switchTarget      string
	operationCancel   context.CancelFunc
	canceled          bool
	lastCheckedAt     string
	asked             bool // the person has checked in this run
	unsupportedReason string
	unpublished       bool // the last check found no feed for the channel
	version           string
	restartFailure    string
	cancel            context.CancelFunc
}

type profileIdentity struct {
	channel string
	handle  *os.File
}

// ActiveWork is work that a restart would end.
type ActiveWork struct {
	Kind        string `json:"kind"` // "terminal", "log-stream", "port-forward", "task", "unknown"
	Description string `json:"description"`
	// id is which terminal or port forward it is. The others are told apart by their kind alone: a log stream that starts again is no new work.
	id string
}

type ChannelOption struct {
	Channel             string            `json:"channel"`
	Branch              string            `json:"branch"`
	Status              string            `json:"status"`
	DesktopVersion      string            `json:"desktopVersion"`
	StatePath           string            `json:"statePath"`
	StateExists         bool              `json:"stateExists"`
	StateIdentity       string            `json:"stateIdentity"`
	StateModifiedAt     string            `json:"stateModifiedAt"`
	StateInUse          string            `json:"stateInUse"`
	StateFileModifiedAt map[string]string `json:"stateFileModifiedAt"`
	StateError          string            `json:"stateError"`
}

type ChannelList struct {
	Current string          `json:"current"`
	Options []ChannelOption `json:"options"`
	Error   string          `json:"error"`
}

func NewUpdateService(app *application.App, channel, root, version string, updateMode func() string, listActiveWork func() []ActiveWork) *UpdateService {
	s := &UpdateService{ //nolint:exhaustruct // The other fields start at their zero values.
		updater: app.Updater, channel: channel, root: root, version: version,
		updateMode: updateMode, listActiveWork: listActiveWork, modeChanged: make(chan struct{}, 1),
		emit: func(name string, data any) { app.Event.Emit(name, data) },
	}
	if reason := buildUnsupportedReason(); reason != "" {
		s.unsupportedReason = reason
		return s
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "updater disabled: %v\n", err)
		return s
	}
	if runtime.GOOS == goosLinux {
		exe = appImagePath(exe)
	}
	s.installation = feed.DetectInstallation(exe, runtime.GOOS, feed.DefaultCaskrooms())
	s.appDir = filepath.Dir(s.installation.Path)
	provider, err := feed.NewProvider(channel, root, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "updater disabled: %v\n", err)
		return s
	}
	if provider == nil {
		return s
	}
	s.installProblem = updateTargetProblem(exe, runtime.GOOS, directoryIsWritable)
	s.provider = provider
	if err := s.updater.Init(wailsupdater.Config{CurrentVersion: version, Providers: []wailsupdater.Provider{provider}, Window: wailsupdater.WindowNone}); err != nil {
		fmt.Fprintf(os.Stderr, "updater disabled: %v\n", err)
		return s
	}
	s.configured = true
	s.removeAbandonedStaging()
	s.pruneInstalled()
	// Listing the folder of an app on the Desktop or in Downloads can raise a macOS permission prompt, so older leftovers
	// are looked for only after an update, or where apps are expected to be.
	if s.recoverFromFailedRestart() || filepath.Base(s.appDir) == "Applications" {
		go s.removeLeftovers()
	}
	return s
}

func buildUnsupportedReason() string {
	if !updatesSupportedByBuild {
		return "Updates are managed by the server that hosts this Omniview instance."
	}
	return ""
}

func (s *UpdateService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if !s.configured {
		return nil
	}
	ctx, s.cancel = context.WithCancel(ctx)
	if app := application.Get(); app != nil {
		s.stopSubscriptions = append(s.stopSubscriptions, app.Event.On(bootstrap.SettingsChangedEvent, func(*application.CustomEvent) { s.settingsChanged() }))
	}
	go s.schedule(ctx)
	return nil
}

func (s *UpdateService) ServiceShutdown() error {
	for _, stop := range s.stopSubscriptions {
		stop()
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Lock()
	s.quitting = true
	if s.operationCancel != nil {
		s.operationCancel()
	}
	discard := s.discard
	s.mu.Unlock()
	// A channel switch starts another profile, which never looks in this one's download folder.
	if discard != "" {
		_ = os.Remove(discard)
	}
	s.takeBackCopy()
	s.identityMu.Lock()
	for _, identity := range s.identities {
		_ = identity.handle.Close()
	}
	s.identities = nil
	s.identityMu.Unlock()
	return nil
}

// helperWait is how long the swap helper waits for the app to end before it gives the swap up.
const helperWait = 30 * time.Second

// takeBackCopy removes the request for a copy of a switch that this app leaves without restarting into the other channel. A request that is left
// there keeps the other channel's own app from starting while this one is open. It stays while a swap helper may still wait for this app to end.
func (s *UpdateService) takeBackCopy() {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := s.copyTarget
	if target == "" || s.helper || time.Since(s.helperSince) < helperWait {
		return
	}
	s.copyTarget = ""
	release := func() error { return nil }
	// A switch that is still under way holds the guard for this app, and may not unwind before the app ends.
	if s.copyGuarded != target {
		var err error
		if release, err = instance.LockSwitchProfile(context.Background(), target); err != nil {
			log.Printf("take back channel copy: %v", err)
			return
		}
	}
	if discardErr := instance.DiscardPendingSwitchCopy(target, s.root); discardErr != nil {
		log.Printf("take back channel copy: %v", discardErr)
	}
	if releaseErr := release(); releaseErr != nil {
		log.Printf("release channel profile guard: %v", releaseErr)
	}
}

// settingsChanged wakes the schedule loop; a pending wake already covers this change.
func (s *UpdateService) settingsChanged() {
	s.publish() // The status carries the mode.
	select {
	case s.modeChanged <- struct{}{}:
	default:
	}
}

func (s *UpdateService) currentMode() string {
	mode := s.updateMode()
	switch mode {
	case coresettings.UpdateModeAutomatic, coresettings.UpdateModeCheckOnly, coresettings.UpdateModeManual:
		return mode
	}
	s.mu.Lock()
	s.lastError = fmt.Sprintf("unknown update mode %q; background checks are off", mode)
	s.mu.Unlock()
	return coresettings.UpdateModeManual
}

// Background check timing.
const (
	scheduledCheckInterval = 6 * time.Hour
	busyRetryInterval      = time.Second
)

// interval is the time between background checks: the person's setting, or six hours when it names none.
func (s *UpdateService) interval() time.Duration {
	if s.checkInterval != nil {
		if d := s.checkInterval(); d > 0 {
			return d
		}
	}
	return scheduledCheckInterval
}

// CheckIntervalOf reads general.check_interval_hours: a whole number of hours from one to a week. Anything else is the default.
func CheckIntervalOf(values map[string]any) time.Duration {
	hours, ok := values["check_interval_hours"].(float64)
	if i, isInt := values["check_interval_hours"].(int); isInt {
		hours, ok = float64(i), true
	}
	if !ok || hours != math.Trunc(hours) || hours < 1 || hours > coresettings.MaxCheckIntervalHours {
		return scheduledCheckInterval
	}
	return time.Duration(hours) * time.Hour
}

// schedule runs background checks: at startup, at the person's interval (six hours by default), and when the
// mode changes to Automatic or Check only. A check that finds another update
// operation running stays pending and retries.
func (s *UpdateService) schedule(ctx context.Context) {
	mode := s.currentMode()
	pending := true
	var retry <-chan time.Time
	every := s.interval()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if pending {
			retry = nil
			if s.runScheduledCheck(ctx, mode) {
				pending = false
			} else {
				retry = time.After(busyRetryInterval)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			mode = s.currentMode()
			pending = true
		case <-s.modeChanged:
			if next := s.interval(); next != every {
				every = next
				ticker.Reset(every)
			}
			next := s.currentMode()
			if next != mode {
				pending = next != coresettings.UpdateModeManual
			}
			mode = next
		case <-retry:
		}
	}
}

// runScheduledCheck reports false when another update operation holds the flow.
func (s *UpdateService) runScheduledCheck(ctx context.Context, mode string) bool {
	var err error
	switch mode {
	case coresettings.UpdateModeCheckOnly:
		err = s.check(ctx, false)
	case coresettings.UpdateModeAutomatic:
		err = s.check(ctx, true)
	}
	return !errors.Is(err, errUpdateOperationRunning)
}

// beginOperation makes the returned context cancelable through Cancel until finish runs.
func (s *UpdateService) beginOperation(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.operationCancel = cancel
	s.canceled, s.failed = false, false
	s.lastError = s.restartFailure
	s.mu.Unlock()
	return ctx, func() {
		s.mu.Lock()
		s.operationCancel = nil
		s.mu.Unlock()
		cancel()
	}
}

// recordResult stores the outcome of an operation and ends its phase. A canceled operation is not an error.
func (s *UpdateService) recordResult(err error) {
	s.mu.Lock()
	s.phase = ""
	s.failed = false
	switch {
	case err == nil:
		s.lastError = s.restartFailure
	case errors.Is(err, errActiveWorkBlocksRestart):
		s.lastError = s.restartFailure // The person is asked again: nothing failed.
	case errors.Is(err, context.Canceled):
		s.canceled = true
		s.lastError = s.restartFailure
	default:
		s.lastError = checkErrorText(err)
		s.failed = !s.ready
	}
	s.mu.Unlock()
	s.publish()
}

// operationResult marks the failure of a canceled operation as a
// cancellation. Wails joins provider errors into text, which loses
// context.Canceled.
func operationResult(opCtx context.Context, err error) error {
	if err != nil && !errors.Is(err, context.Canceled) && errors.Is(opCtx.Err(), context.Canceled) {
		return fmt.Errorf("%w: %w", context.Canceled, err)
	}
	return err
}

// check looks for an update. A downloaded release stays ready unless the check finds another.
func (s *UpdateService) check(ctx context.Context, downloadWhenFound bool) error {
	if !s.flow.TryLock() {
		return errUpdateOperationRunning
	}
	defer s.flow.Unlock()
	s.mu.Lock()
	// A pending channel switch points the provider at the other channel.
	skip := s.restarting || (s.ready && s.switchTarget != "")
	// A ready release stays shown as ready while the check runs.
	if !skip && !s.ready {
		s.phase = wailsupdater.StateChecking
	}
	s.mu.Unlock()
	if skip {
		return nil
	}
	opCtx, finish := s.beginOperation(ctx)
	defer finish()
	s.publish()
	release, err := s.updater.Check(opCtx)
	// A channel with no feed yet has nothing to offer: an answer, not a failure. The updater joins its providers' errors into text.
	unpublished := err != nil && strings.HasPrefix(checkErrorText(err), feed.ErrNoRelease.Error())
	if unpublished {
		release, err = nil, nil
	}
	if err == nil {
		downloaded := s.offer(release)
		s.mu.Lock()
		s.unpublished = unpublished
		s.lastCheckedAt = time.Now().UTC().Format(time.RFC3339)
		s.mu.Unlock()
		// The mode can change while the manifest loads; only Automatic downloads on its own.
		if release != nil && !downloaded && downloadWhenFound && s.installProblem == "" && s.currentMode() == coresettings.UpdateModeAutomatic {
			err = s.download(opCtx, release)
		}
	}
	err = operationResult(opCtx, err)
	s.recordResult(err)
	return err
}

// offer makes release, which may be nil, the available one. It reports whether an earlier download of it is complete, and
// deletes every other downloaded file.
func (s *UpdateService) offer(release *wailsupdater.Release) bool {
	found := describeUpdate(release)
	downloaded := release != nil && s.installProblem == "" && verifyDownload(s.cachePath(release), release) == nil
	s.mu.Lock()
	s.available, s.ready, s.unpublished = found, downloaded, false
	s.mu.Unlock()
	s.pruneDownloads(func(name string) bool { return release != nil && name == release.Artifact.Filename })
	return downloaded
}

// ReleaseNotes returns the documents of the newest releases of the channel that updates come from, as a JSON array. An error means that there is nothing more to tell
// of an update than its status says.
func (s *UpdateService) ReleaseNotes(ctx context.Context) (string, error) {
	if s.provider == nil {
		return "", errors.New("updates are not configured")
	}
	return s.provider.Notes(ctx)
}

// Check looks for an update now. Automatic mode also downloads it.
func (s *UpdateService) Check() error {
	if !s.configured {
		return errors.New("updater is not configured")
	}
	s.mu.Lock()
	s.asked = true
	s.mu.Unlock()
	return s.check(context.Background(), s.currentMode() == coresettings.UpdateModeAutomatic)
}

// Download downloads the update that a previous check found.
func (s *UpdateService) Download() error {
	if !s.configured {
		return errors.New("updater is not configured")
	}
	if s.installProblem != "" {
		return errors.New(s.installProblem)
	}
	if !s.flow.TryLock() {
		return errUpdateOperationRunning
	}
	defer s.flow.Unlock()
	s.mu.Lock()
	release, ready := s.available.release, s.ready
	s.mu.Unlock()
	if release == nil || ready {
		return errors.New("no update is available; check for updates first")
	}
	opCtx, finish := s.beginOperation(context.Background())
	defer finish()
	err := operationResult(opCtx, s.download(opCtx, release))
	s.recordResult(err)
	return err
}

// Cancel stops the running check or download.
func (s *UpdateService) Cancel() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.operationCancel == nil {
		return errors.New("no update check or download is running")
	}
	s.operationCancel()
	return nil
}

// ActiveWork lists the work that a restart would end.
func (s *UpdateService) ActiveWork() []ActiveWork {
	work := s.activeWork()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listed = work
	return work
}

func (s *UpdateService) activeWork() []ActiveWork {
	if s.listActiveWork == nil {
		return []ActiveWork{}
	}
	if work := s.listActiveWork(); work != nil {
		return work
	}
	return []ActiveWork{}
}

func (s *UpdateService) ListChannels() ChannelList {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	previous := s.identities
	s.identities = make(map[string]profileIdentity)
	list := ChannelList{Current: s.channel, Options: []ChannelOption{
		{Channel: releasechannel.Stable, Status: "active"},
		{Channel: releasechannel.Nightly, Status: "active"},
	}}
	foundCurrent := false
	if s.provider != nil {
		index, err := s.provider.FetchIndex(context.Background())
		if err != nil {
			list.Error = fmt.Sprintf("load channel index: %v", err)
		} else {
			for _, entry := range index.Channels {
				if !releasechannel.IsFeature(entry.Channel) {
					continue
				}
				list.Options = append(list.Options, ChannelOption{
					Channel: entry.Channel, Branch: entry.Branch, Status: entry.Status,
					DesktopVersion: entry.DesktopVersion,
				})
				foundCurrent = foundCurrent || entry.Channel == s.channel
			}
		}
	}
	if releasechannel.IsFeature(s.channel) && !foundCurrent {
		list.Options = append(list.Options, ChannelOption{Channel: s.channel, Status: "archived"})
	}
	home, err := os.UserHomeDir()
	for i := range list.Options {
		if list.Options[i].Channel == s.channel && s.root != "" {
			list.Options[i].StatePath = s.root
		} else if err == nil {
			list.Options[i].StatePath = filepath.Join(home, releasechannel.StateLabel(list.Options[i].Channel))
		}
		list.Options[i].StateInUse = "unknown"
		if list.Options[i].StatePath != "" {
			info, statErr := os.Lstat(list.Options[i].StatePath)
			if statErr != nil && !os.IsNotExist(statErr) {
				list.Options[i].StateError = statErr.Error()
			}
			list.Options[i].StateExists = statErr == nil
			if statErr == nil && list.Options[i].Channel != s.channel {
				// What a switch that was never finished left there is not data of the channel.
				pending, pendingErr := instance.SwitchCopyPending(list.Options[i].StatePath)
				if pendingErr != nil {
					list.Options[i].StateError = pendingErr.Error()
				}
				list.Options[i].StateExists = !pending
			}
			if statErr == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				handle, identityErr := openProfileIdentity(list.Options[i].StatePath)
				if identityErr == nil {
					var pinned os.FileInfo
					pinned, identityErr = handle.Stat()
					if identityErr == nil && (!pinned.IsDir() || !os.SameFile(info, pinned)) {
						identityErr = fmt.Errorf("channel data changed during discovery")
					}
					value := ""
					if identityErr == nil {
						for token, existing := range previous {
							if existing.channel != list.Options[i].Channel {
								continue
							}
							oldInfo, statErr := existing.handle.Stat()
							if statErr == nil && os.SameFile(oldInfo, pinned) {
								value = token
								_ = handle.Close()
								handle = existing.handle
								delete(previous, token)
								break
							}
						}
						if value == "" {
							var token [32]byte
							_, identityErr = rand.Read(token[:])
							value = hex.EncodeToString(token[:])
						}
					}
					if identityErr == nil {
						list.Options[i].StateIdentity = value
						s.identities[value] = profileIdentity{channel: list.Options[i].Channel, handle: handle}
						info = pinned
					} else {
						_ = handle.Close()
					}
				}
				if identityErr != nil {
					list.Options[i].StateError = identityErr.Error()
				}
				list.Options[i].StateFileModifiedAt = make(map[string]string)
				for _, name := range []string{"settings.db", "settings.db-wal", "plugin_state.json", instance.SwitchSeedFile, "update-checkpoints.json"} {
					fileInfo, fileErr := os.Lstat(filepath.Join(list.Options[i].StatePath, name))
					if fileErr == nil && fileInfo.Mode().IsRegular() {
						list.Options[i].StateFileModifiedAt[name] = fileInfo.ModTime().UTC().Format(time.RFC3339)
					}
				}
				list.Options[i].StateModifiedAt = info.ModTime().UTC().Format(time.RFC3339)
				if list.Options[i].Channel == s.channel {
					list.Options[i].StateInUse = "in-use"
				} else {
					list.Options[i].StateInUse = profileLockStatus(list.Options[i].StatePath)
				}
			}
		}
	}
	for _, identity := range previous {
		_ = identity.handle.Close()
	}
	return list
}

// claimSwitchTarget makes the state root of a channel ready for a switch to it. The request of a switch that was never
// finished goes, unless another app that is open made it: the choice made now is the one that counts. A copy is refused when the channel has data. The guard that
// this needs is held until the returned function is called.
func claimSwitchTarget(targetRoot, ownRoot, target string, copyCurrentData bool) (_ func() error, err error) {
	abandoned, err := instance.SwitchCopyPending(targetRoot)
	if err != nil {
		return nil, fmt.Errorf("check channel data: %w", err)
	}
	if !copyCurrentData && !abandoned {
		return func() error { return nil }, nil
	}
	guard, err := instance.LockSwitchProfile(context.Background(), targetRoot)
	if err != nil {
		return nil, fmt.Errorf("acquire channel profile guard: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, guard())
		}
	}()
	if err = instance.DiscardPendingSwitchCopy(targetRoot, ownRoot); err != nil {
		return nil, err
	}
	if !copyCurrentData {
		return guard, nil
	}
	if _, err = os.Lstat(targetRoot); err == nil {
		return nil, fmt.Errorf("%s already has its own data; copy is only available for a new channel", target)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("check channel data: %w", err)
	}
	return guard, nil
}

func (s *UpdateService) SwitchChannel(target string, copyCurrentData bool) (err error) {
	s.flow.Lock()
	defer s.flow.Unlock()
	if !s.configured || s.provider == nil {
		return fmt.Errorf("updater is not configured")
	}
	if s.installProblem != "" {
		return errors.New(s.installProblem)
	}
	defer s.publish()
	if target == s.channel {
		return fmt.Errorf("already on channel %s", target)
	}
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if ready {
		return fmt.Errorf("restart to apply the downloaded update before switching channels")
	}
	if !releasechannel.Valid(target) {
		return fmt.Errorf("invalid update channel %q", target)
	}
	if releasechannel.IsFeature(target) {
		index, indexErr := s.provider.FetchIndex(context.Background())
		if indexErr != nil {
			return fmt.Errorf("load channel index: %w", indexErr)
		}
		active := false
		for _, entry := range index.Channels {
			if entry.Channel == target && entry.Status == "active" && entry.DesktopVersion != "" {
				active = true
				break
			}
		}
		if !active {
			return fmt.Errorf("channel %s has no active desktop release", target)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory: %w", err)
	}
	targetRoot := filepath.Join(home, releasechannel.StateLabel(target))
	s.takeBackCopy() // What an earlier switch asked for and never applied.
	releaseGuard, err := claimSwitchTarget(targetRoot, s.root, target, copyCurrentData)
	if err != nil {
		return err
	}
	defer func() {
		// In one step: takeBackCopy must not take the guard for held once it is let go.
		s.mu.Lock()
		releaseErr := releaseGuard()
		s.copyGuarded = ""
		s.mu.Unlock()
		switch {
		case releaseErr == nil:
		case err != nil:
			err = errors.Join(err, fmt.Errorf("release channel profile guard: %w", releaseErr))
		default:
			log.Printf("release channel profile guard: %v", releaseErr)
		}
	}()
	if err = s.provider.SetTarget(target); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = s.provider.SetTarget("")
		}
	}()
	ctx, finish := s.beginOperation(context.Background())
	defer finish()
	defer func() {
		err = operationResult(ctx, err)
		s.recordResult(err)
	}()
	// Said from here on, so that the window shows the work as a switch to the other channel.
	s.mu.Lock()
	s.switchTarget = target
	s.mu.Unlock()
	defer func() {
		if err != nil {
			s.mu.Lock()
			s.switchTarget = ""
			s.mu.Unlock()
		}
	}()
	s.setPhase(wailsupdater.StateChecking)
	release, err := s.updater.Check(ctx)
	if err != nil {
		return errors.New(checkErrorText(err))
	}
	if release == nil {
		return fmt.Errorf("channel %s has no release for this platform", target)
	}
	// The updater now holds the target channel's release. A switch that fails leaves no release to offer: the one known
	// before can no longer be downloaded without another check.
	downloaded := s.offer(release)
	defer func() {
		if err != nil {
			s.mu.Lock()
			var none availableUpdate
			s.available, s.ready = none, false
			s.mu.Unlock()
		}
	}()
	if copyCurrentData {
		if err = s.askForCopy(targetRoot); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				if removeErr := os.Remove(filepath.Join(targetRoot, instance.SwitchSeedFile)); removeErr != nil {
					err = errors.Join(err, fmt.Errorf("remove switch seed: %w", removeErr))
				} else if removeErr := os.Remove(targetRoot); removeErr != nil {
					err = errors.Join(err, fmt.Errorf("remove switch target: %w", removeErr))
				}
			}
		}()
	}
	if !downloaded {
		if err = s.download(ctx, release); err != nil {
			return err
		}
	}
	return nil
}

// askForCopy leaves the request to copy this app's data for the channel at targetRoot, whose guard the caller holds. An app that quits asks for
// none: the request would outlive it.
func (s *UpdateService) askForCopy(targetRoot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quitting {
		return context.Canceled
	}
	if err := instance.WriteSwitchSeed(targetRoot, s.root); err != nil {
		return err
	}
	s.copyTarget, s.copyGuarded = targetRoot, targetRoot
	return nil
}

// DeleteChannelData removes only an inactive channel's default profile.
func (s *UpdateService) DeleteChannelData(channel, stateIdentity string) error {
	s.flow.Lock()
	defer s.flow.Unlock()
	if !releasechannel.Valid(channel) {
		return fmt.Errorf("invalid update channel %q", channel)
	}
	if channel == s.channel {
		return fmt.Errorf("cannot delete the current channel")
	}
	s.mu.Lock()
	target := s.switchTarget
	s.mu.Unlock()
	if channel == target {
		return fmt.Errorf("cannot delete the pending switch target")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory: %w", err)
	}
	home, err = devcontract.CanonicalPath(home)
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	path := filepath.Join(home, releasechannel.StateLabel(channel))
	info, err := captureProfileIdentity(path)
	if err != nil {
		return fmt.Errorf("inspect channel data: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("channel data must be a directory, not a symlink")
	}
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	identity, ok := s.identities[stateIdentity]
	if !ok || stateIdentity == "" || identity.channel != channel {
		return fmt.Errorf("channel data identity is unavailable or expired")
	}
	pinned, err := identity.handle.Stat()
	if err != nil || !os.SameFile(pinned, info) {
		return fmt.Errorf("channel data changed since discovery")
	}
	info = pinned
	if s.root == "" {
		return fmt.Errorf("current profile root is unavailable")
	}
	overlap, err := devcontract.ProfilePathsOverlap(path, s.root)
	if err != nil {
		return fmt.Errorf("check profile overlap: %w", err)
	}
	if overlap {
		return fmt.Errorf("channel data overlaps the current profile")
	}
	if err := devcontract.ValidateProductionProfileIsolation(path, home); err != nil {
		return fmt.Errorf("check channel profile ownership: %w", err)
	}
	release, err := instance.LockSwitchProfile(context.Background(), path)
	if err != nil {
		return fmt.Errorf("acquire channel profile guard: %w", err)
	}
	defer func() { _ = release() }()
	return deleteInactiveProfile(path, info)
}

// Restart applies the prepared update. Active work blocks it unless the caller confirms.
func (s *UpdateService) Restart(restartDespiteActiveWork bool) error {
	if !restartDespiteActiveWork && len(s.activeWork()) > 0 {
		return errActiveWorkBlocksRestart
	}
	if !s.flow.TryLock() {
		return errUpdateOperationRunning
	}
	defer s.flow.Unlock()
	var listed []ActiveWork
	s.mu.Lock()
	if restartDespiteActiveWork {
		// The yes was to the list this host gave out.
		listed = s.listed
	}
	restarting, ready, switching, release := s.restarting, s.ready, s.switchTarget != "", s.available.release
	gaveUp := s.gaveUp
	s.mu.Unlock()
	if gaveUp {
		return errors.New(givenUpWords(switching))
	}
	if restarting {
		return wailsupdater.ErrRestartPending
	}
	if !ready {
		return wailsupdater.ErrNotReady
	}
	resume := func() {}
	// allow has the person asked about what the restart would cut off or lose. Each yes holds until resume.
	allow := func(ctx context.Context) error {
		// Asked here and not of prepareEnd alone: it only counts, and on macOS no shell at its prompt.
		if moreWork(listed, s.activeWork()) {
			return errActiveWorkBlocksRestart
		}
		if s.prepareEnd == nil {
			return errRestartNotWired
		}
		allowed, endErr := s.prepareEnd(ctx, namedIn(listed))
		if endErr != nil {
			return apperror.ForResource(endErr, "")
		}
		before := resume
		resume = func() { allowed(); before() }
		return nil
	}
	// Before the unpacking, so that a no costs nothing, and again before the swap helper starts: the windows stay in use in between.
	if err := allow(context.Background()); err != nil {
		return err
	}
	s.mu.Lock()
	s.resumeRestart = func() { resume() }
	s.mu.Unlock()
	path := s.cachePath(release)
	// A channel switch starts another profile, which never reads the restart record.
	target, discard := release.Version, ""
	if switching {
		target, discard = "", path
	}
	// Set before the restart: the app can quit before the call returns.
	s.mu.Lock()
	s.discard = discard
	s.mu.Unlock()
	ctx, finish := s.beginOperation(context.Background())
	defer finish()
	s.setPhase(wailsupdater.StateInstalling)
	err := s.unpackAndRestart(ctx, release, target, allow)
	s.mu.Lock()
	// The window stays in "installing" until this process exits, or the quit is declined (AbandonRestart).
	s.restarting = err == nil && s.helper
	if err != nil {
		s.discard = ""
	}
	s.mu.Unlock()
	if err == nil {
		return nil
	}
	resume()
	err = operationResult(ctx, err)
	if verifyDownload(path, release) != nil {
		_ = os.Remove(path)
		s.mu.Lock()
		s.ready = false
		s.mu.Unlock()
	}
	s.recordResult(err)
	return err
}

// restartTargetFile holds the version that the last restart tried to start.
// restartFailedFile holds a version that the Wails helper rolled back once, and
// skippedVersionFile one that it rolled back twice and is not offered again.
const (
	restartTargetFile  = "update-restart-target"
	restartFailedFile  = "update-restart-failed"
	skippedVersionFile = "update-skipped-version"
)

// recoverFromFailedRestart detects a restart that the Wails helper rolled
// back: the running version differs from the recorded restart target. The
// helper also gives up when the old process is slow to exit, so a version is
// skipped only after its second failure; a newer release is still offered. It reports whether a restart was recorded.
func (s *UpdateService) recoverFromFailedRestart() bool {
	restarted := false
	targetPath := filepath.Join(s.root, restartTargetFile)
	failedPath := filepath.Join(s.root, restartFailedFile)
	skippedPath := filepath.Join(s.root, skippedVersionFile)
	if target, err := os.ReadFile(targetPath); err == nil {
		restarted = true
		if removeErr := os.Remove(targetPath); removeErr != nil {
			log.Printf("remove update restart record: %v", removeErr)
		}
		switch {
		case string(target) == s.version:
			_ = os.Remove(failedPath)
		// Only a release version is recorded; anything else is a corrupt record.
		case releasechannel.ValidVersion(s.channel, string(target)):
			s.recordRollback(target, failedPath, skippedPath)
		}
	}
	if skipped, err := os.ReadFile(skippedPath); err == nil && len(skipped) > 0 {
		s.updater.SkipVersion(string(skipped))
	}
	return restarted
}

// recordRollback notes that the version target, which the last restart tried to start, was rolled back.
func (s *UpdateService) recordRollback(target []byte, failedPath, skippedPath string) {
	// The helper's copy of the app, which it leaves behind when it could not finish.
	if s.installation.Path != "" {
		if removeErr := os.RemoveAll(s.installation.Path + ".bak"); removeErr != nil {
			log.Printf("remove update backup: %v", removeErr)
		}
	}
	s.restartFailure = fmt.Sprintf("Omniview %s did not start, so Omniview kept %s. You can try again.", target, s.version)
	if failed, readErr := os.ReadFile(failedPath); readErr == nil && string(failed) == string(target) {
		_ = os.Remove(failedPath)
		if writeErr := os.WriteFile(skippedPath, target, 0o600); writeErr != nil { //nolint:gosec // The path is the profile root and a constant name; the content is a validated version.
			log.Printf("record skipped update: %v", writeErr)
		}
		s.restartFailure = fmt.Sprintf("Omniview %s did not start, so Omniview kept %s. This update is skipped; a newer one will be offered.", target, s.version)
	} else if writeErr := os.WriteFile(failedPath, target, 0o600); writeErr != nil { //nolint:gosec // As above.
		log.Printf("record failed update restart: %v", writeErr)
	}
	s.lastError = s.restartFailure
}

// removeIsolatedProfile deletes through a pinned directory, never its pathname.
// The empty quarantine is retained because removing its name would race a rename.
func removeIsolatedProfile(path string, expected os.FileInfo) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !info.IsDir() || !os.SameFile(expected, info) {
		return fmt.Errorf("isolated channel data changed")
	}
	return removeProfileContents(root)
}

func removeProfileContents(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	closeErr := dir.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for _, name := range names {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

// restartGivenUp is what a person is told after a declined restart: the updater starts no second one in this process. A switch of channels is not
// kept for the next start, as a downloaded update is.
const (
	restartGivenUp = "Quit and open Omniview to install the update"
	switchGivenUp  = "Quit and open Omniview, then switch channels again"
)

func givenUpWords(switching bool) string {
	if switching {
		return switchGivenUp
	}
	return restartGivenUp
}

// replaces says that the update's helper runs: it waits for this process to end, swaps the app and starts the new one.
func (s *UpdateService) replaces() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.helper
}

// abandonRestart gives up a restart whose swap helper is running and whose quit the person declined: the helper waits only so long for this
// process to end, so the app goes on as before and what the restart held runs again. The update is installed after the app is opened again.
func (s *UpdateService) abandonRestart() {
	s.mu.Lock()
	if !s.helper {
		s.mu.Unlock()
		return
	}
	s.helper, s.restarting, s.discard = false, false, ""
	s.gaveUp, s.lastError = true, givenUpWords(s.switchTarget != "")
	resume := s.resumeRestart
	s.mu.Unlock()
	// It was declined, and did not fail to start.
	if err := os.Remove(filepath.Join(s.root, restartTargetFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("remove update restart record: %v", err)
	}
	resume()
	s.setPhase(wailsupdater.StateReady)
}

// Wire gives the service what the host knows: how a restart asks about the work it would cut off, how often updates are looked for and how
// the main window is brought forward. The host calls it once, before the service starts. A function, so that the page is not bound to it.
func Wire(
	s *UpdateService,
	prepareEnd func(ctx context.Context, said actions.AlsoEnds) (func(), error),
	checkInterval func() time.Duration,
	focusMain func() error,
) {
	if s.prepareEnd != nil {
		panic("the update service is wired twice")
	}
	s.prepareEnd, s.checkInterval, s.focusMain = prepareEnd, checkInterval, focusMain
}

// Replaces and AbandonRestart are what the host's quit asks of the service. Functions, so that the page is not bound to them.
func Replaces(s *UpdateService) bool { return s.replaces() }

func AbandonRestart(s *UpdateService) { s.abandonRestart() }

// MayFetchPictures says whether a page may bring a picture of release notes from the update server. Where a person turned the
// checks off, nothing goes there before they check themselves; a build without an updater never does.
func MayFetchPictures(s *UpdateService) bool {
	if !s.configured {
		return false
	}
	if s.currentMode() != coresettings.UpdateModeManual {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked // A check from before the checks were turned off is no asking.
}
