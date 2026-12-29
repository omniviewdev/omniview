//go:build windows

package terminal

import (
	"context"
	"net/http"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Manager manages terminal sessions. The host has no ConPTY backend, so no session can exist on
// Windows and every call that would reach one answers the typed `unsupported` error. Nothing about
// a pty (its size, its foreground, its directory, how its shell ended) can be said of a session that
// cannot start.
type Manager struct{}

// NewManager returns a manager that starts nothing.
func NewManager(_ context.Context, _ logging.Logger) *Manager { return &Manager{} }

// unsupportedError is what a build that cannot run local terminals answers with.
func unsupportedError() error {
	return coded(apperror.WrapWithDetail(ErrUnsupported, TypeUnsupported, http.StatusNotImplemented,
		"Terminals are not supported", "Local terminal sessions are not supported on Windows."),
		"UNSUPPORTED")
}

// Running names no terminal: none can run.
func (m *Manager) Running() []Named { return nil }

// CountRunning is zero, as Running is empty.
func (m *Manager) CountRunning() int { return 0 }

// CountBusy is zero, as Running is empty.
func (m *Manager) CountBusy() int { return 0 }

// Start is not supported.
func (m *Manager) Start(_ Options) (Session, error) { return Session{}, unsupportedError() }

// Shutdown ends nothing: no session can exist.
func (m *Manager) Shutdown() {}

// ServeChannel ends the stream at once: no terminal can exist.
func (m *Manager) ServeChannel(ch Channel) { _ = ch.Close() }

// CloseChannel is not supported.
func (m *Manager) CloseChannel(_ string) error { return unsupportedError() }

// ChannelBusy is not supported.
func (m *Manager) ChannelBusy(_ string) (Foreground, error) {
	var none Foreground
	return none, unsupportedError()
}

// ChannelCommands is not supported.
func (m *Manager) ChannelCommands(_ string) (Commands, error) {
	var none Commands
	return none, unsupportedError()
}

// ChannelResolveLink is not supported.
func (m *Manager) ChannelResolveLink(_, _, _ string) (LinkResolution, error) {
	var none LinkResolution
	return none, unsupportedError()
}

// ChannelCwd is not supported.
func (m *Manager) ChannelCwd(_ string) (Directory, error) {
	var none Directory
	return none, unsupportedError()
}

// ListChannels lists nothing: no terminal can exist. It is an empty list, as on any platform, and not none, for a request that
// is valid; one that is longer than a page holds is refused as it is everywhere.
func (m *Manager) ListChannels(presented []string) ([]ChannelListed, error) {
	if err := checkListedCaps(len(presented)); err != nil {
		return nil, err
	}
	return []ChannelListed{}, nil
}

// HoldsID says no terminal is held: none can exist.
func (m *Manager) HoldsID(_ string) bool { return false }

// DismissChannel is not supported.
func (m *Manager) DismissChannel(_ string) error { return unsupportedError() }

// SetIntegration is accepted and ignored: no shell starts here.
func (m *Manager) SetIntegration(_ func() (bool, error)) {}

// ChannelRevealPath is not supported.
func (m *Manager) ChannelRevealPath(_, _, _ string) (string, RevealReason, error) {
	return "", "", unsupportedError()
}
