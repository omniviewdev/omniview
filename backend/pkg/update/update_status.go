package update

import (
	"errors"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"

	feed "github.com/omniviewdev/omniview/internal/updater"
	"github.com/omniviewdev/omniview/internal/version"
)

const (
	updateStatusChangedEvent = "update/status_changed"
	updateOpenEvent          = "update/open"
)

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[UpdateStatus](updateStatusChangedEvent)
	application.RegisterEvent[UpdateOpenRequest](updateOpenEvent)
}

// UpdateOpenRequest asks the main window to show updates.
type UpdateOpenRequest struct {
	Check bool `json:"check"` // the page runs a check itself
}

// UpdateStatus is what the page knows about updates.
//
// AvailableVersion and the fields that describe it (Size, PublishedAt, Changes, ChangesPartial, CompareURL, ReleaseURL,
// InstallerURL) always belong to one release, and are empty after a check that found nothing. A failed check keeps them:
// State "error" with an AvailableVersion means the last operation failed (Error says why) and that release is still the
// newest one found; Download accepts it. State "ready" can carry an Error too: a check or restart failed, and the
// downloaded update can still be applied.
type UpdateStatus struct {
	State             string            `json:"state"`
	Version           string            `json:"version"`
	AvailableVersion  string            `json:"availableVersion"`
	Error             string            `json:"error"`
	Channel           string            `json:"channel"`
	SwitchTarget      string            `json:"switchTarget"`
	Canceled          bool              `json:"canceled"`
	ReleaseURL        string            `json:"releaseUrl"`
	LastCheckedAt     string            `json:"lastCheckedAt"`
	UnsupportedReason string            `json:"unsupportedReason"`
	Unpublished       bool              `json:"unpublished"` // the channel has no release yet, so nothing is offered
	Size              int64             `json:"size"`        // bytes, 0 unknown
	PublishedAt       string            `json:"publishedAt"` // RFC3339 UTC or ""
	Changes           []feed.Change     `json:"changes"`     // what is new since the running build; never null
	ChangesPartial    bool              `json:"changesPartial"`
	CompareURL        string            `json:"compareUrl"`
	InstallerURL      string            `json:"installerUrl"`
	Installation      feed.Installation `json:"installation"`
	InstallProblem    string            `json:"installProblem"` // why this app cannot replace itself; checks still work
	Mode              string            `json:"mode"`           // general.update_mode
}

// availableUpdate is the newest release a check found.
type availableUpdate struct {
	release                                           *wailsupdater.Release
	releaseURL, publishedAt, compareURL, installerURL string
	changes                                           []feed.Change
	changesPartial                                    bool
}

func describeUpdate(release *wailsupdater.Release) availableUpdate {
	if release == nil {
		var none availableUpdate
		return none
	}
	details := feed.Details(release)
	changes, complete := feed.ChangesSince(details.Changes, version.GitCommit)
	published := ""
	if !release.PublishedAt.IsZero() {
		published = release.PublishedAt.UTC().Format(time.RFC3339)
	}
	return availableUpdate{
		release: release, releaseURL: details.ReleaseURL, publishedAt: published,
		compareURL: feed.CompareURL(version.GitCommit, details.GitSHA), installerURL: details.InstallerURL,
		changes: changes, changesPartial: len(details.Changes) > 0 && !complete,
	}
}

// Status reports the current state. It reads memory only.
func (s *UpdateService) Status() UpdateStatus {
	configured := s.updater.State() != wailsupdater.StateUnconfigured
	mode := ""
	if s.updateMode != nil {
		mode = s.updateMode()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found, size := "", int64(0)
	if release := s.available.release; release != nil {
		found, size = release.Version, release.Artifact.Size
	}
	// The service owns the state: what the updater last did need not be what is known about the available release.
	state := wailsupdater.StateUnconfigured
	switch {
	case !configured:
	case s.phase != "":
		state = s.phase
	case s.ready:
		state = wailsupdater.StateReady
	case s.failed:
		state = wailsupdater.StateError
	case found != "":
		state = wailsupdater.StateAvailable
	case s.lastCheckedAt != "":
		state = wailsupdater.StateUpToDate
	default:
		state = wailsupdater.StateIdle
	}
	changes := s.available.changes
	if changes == nil {
		changes = []feed.Change{}
	}
	return UpdateStatus{
		State: string(state), Version: s.version, AvailableVersion: found,
		Error: s.lastError, Channel: s.channel, SwitchTarget: s.switchTarget,
		Canceled: s.canceled, ReleaseURL: s.available.releaseURL, LastCheckedAt: s.lastCheckedAt,
		UnsupportedReason: s.unsupportedReason, Unpublished: s.unpublished, Size: size, PublishedAt: s.available.publishedAt,
		Changes: changes, ChangesPartial: s.available.changesPartial, CompareURL: s.available.compareURL,
		InstallerURL: s.available.installerURL, Installation: s.installation, InstallProblem: s.installProblem, Mode: mode,
	}
}

// publish sends the status to the windows. The lock keeps an older snapshot from being sent after a newer one.
// The caller must not hold s.mu.
func (s *UpdateService) publish() {
	if s.emit == nil {
		return
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	s.emit(updateStatusChangedEvent, s.Status())
}

// ShowUpdates brings the main window forward and asks it to show updates.
func (s *UpdateService) ShowUpdates(check bool) error {
	if s.focusMain == nil || s.emit == nil {
		return errors.New("the main window is not ready")
	}
	if err := s.focusMain(); err != nil {
		return err
	}
	s.emit(updateOpenEvent, UpdateOpenRequest{Check: check})
	return nil
}

// checkErrorText drops what Wails wraps around the one provider's message, so that the person reads the message.
func checkErrorText(err error) string {
	return strings.TrimPrefix(err.Error(), "updater: all providers failed: omniview: ")
}
