//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

var errUnavailable = errors.New("native consent unavailable")

const (
	childWaitDelay = 2 * time.Second
	waylandBackend = "wayland"
	x11Backend     = "x11"
)

type presenter struct{}

// NewPresenter starts a fresh, isolated native process for each confirmation.
func NewPresenter() actions.Presenter { return presenter{} }

func (presenter) Present(ctx context.Context, req actions.Confirmation) (bool, error) {
	return present(ctx, childArgument, req)
}

func present(ctx context.Context, argument string, req actions.Confirmation) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	deadline, ok := ctx.Deadline()
	if !ok || req.ID == "" {
		return false, errUnavailable
	}
	request := prompt{Request: req, Challenge: rand.Text(), Deadline: deadline}
	body, err := encodePayload(request, maxPromptBytes)
	if err != nil {
		return false, err
	}
	proof, err := exchange(ctx, argument, body)
	if err != nil {
		return false, err
	}
	allowed, proofErr := verifyProof(request, proof)
	if stop := ctx.Err(); stop != nil {
		return false, stop
	}
	return allowed, proofErr
}

// exchange keeps the request pipe open across the dialog. EOF revokes consent
// in the child even if the parent disappears without cancelling its context.
func exchange(ctx context.Context, argument string, body []byte) (decisionProof, error) {
	executable, err := os.Executable()
	if err != nil {
		return decisionProof{}, errUnavailable
	}
	profile, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		return decisionProof{}, errUnavailable
	}
	defer removeProfile(profile)
	input, send, err := os.Pipe()
	if err != nil {
		return decisionProof{}, errUnavailable
	}
	defer func() { _ = send.Close() }()

	var received proofBuffer
	child := exec.CommandContext(ctx, executable, argument)
	child.Env = childEnvironment(profile, os.Environ())
	child.Dir = profile
	child.Stdin = input
	child.Stdout = &received
	// EOF revokes first and lets the native webview shut down cleanly. The
	// grace period still ends in a kill and reap if the child cannot close.
	child.Cancel = send.Close
	child.WaitDelay = childWaitDelay
	startErr := child.Start()
	// Keeping a second reader here could block Write if the child dies.
	_ = input.Close()
	if startErr != nil {
		return decisionProof{}, errUnavailable
	}
	writeErr := writePacket(send, body)
	waitErr := child.Wait()
	if ctx.Err() != nil {
		return decisionProof{}, ctx.Err()
	}
	if writeErr != nil || waitErr != nil {
		return decisionProof{}, errUnavailable
	}
	return received.proof()
}

// proofBuffer caps output before decoding; stdout is a private protocol, not a
// log. Extra output or a truncated frame cannot be mistaken for approval.
type proofBuffer struct{ buffer bytes.Buffer }

func (p *proofBuffer) Write(data []byte) (int, error) {
	if p.buffer.Len()+len(data) > maxProofBytes+frameHeaderBytes {
		return 0, errUnavailable
	}
	return p.buffer.Write(data)
}

func (p *proofBuffer) proof() (decisionProof, error) {
	var result decisionProof
	if err := readPacket(&p.buffer, maxProofBytes, &result); err != nil || p.buffer.Len() != 0 {
		return decisionProof{}, errUnavailable
	}
	return result, nil
}

// Preserve only OS/session discovery settings, never debugger, product, Vite,
// browser override, loader or credential settings from the parent.
func childEnvironment(profile string, parent []string) []string {
	env := []string{
		"HOME=" + profile, "USERPROFILE=" + profile,
		"APPDATA=" + profile, "LOCALAPPDATA=" + profile,
		"CFFIXED_USER_HOME=" + profile,
		"XDG_CONFIG_HOME=" + profile, "XDG_DATA_HOME=" + profile,
		"XDG_CACHE_HOME=" + profile, "XDG_STATE_HOME=" + profile,
		"TEMP=" + profile, "TMP=" + profile, "TMPDIR=" + profile,
		"GOTRACEBACK=none",
	}
	var home, display, authority string
	for _, entry := range parent {
		key, value, _ := strings.Cut(entry, "=")
		canonical := strings.ToUpper(key)
		switch canonical {
		case "HOME":
			home = value
		case "XAUTHORITY":
			authority = value
		case "DISPLAY":
			display = value
			env = append(env, entry)
		case "XDG_SESSION_TYPE":
			if value == waylandBackend || value == x11Backend {
				env = append(env, entry)
			}
		case "GDK_BACKEND":
			if backends := nativeGTKBackends(value); backends != "" {
				env = append(env, "GDK_BACKEND="+backends)
			}
		case "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR",
			"DBUS_SESSION_BUS_ADDRESS", "LANG", "LC_ALL", "LC_CTYPE":
			env = append(env, entry)
		}
	}
	if authority == "" && display != "" && filepath.IsAbs(home) {
		authority = filepath.Join(home, ".Xauthority")
	}
	if authority != "" {
		// Xlib resolves a relative XAUTHORITY against the launch directory.
		// Keep that meaning after switching to the disposable profile.
		if absolute, err := filepath.Abs(authority); err == nil {
			env = append(env, "XAUTHORITY="+absolute)
		}
	}
	return env
}

func nativeGTKBackends(value string) string {
	// GTK tries the list in order; "*" means try the remaining backends.
	// Expand it locally so it cannot select a browser backend such as Broadway.
	native := [...]string{waylandBackend, x11Backend}
	ordered := make([]string, 0, len(native))
	for requested := range strings.SplitSeq(value, ",") {
		for _, backend := range native {
			if (requested == backend || requested == "*") && !slices.Contains(ordered, backend) {
				ordered = append(ordered, backend)
			}
		}
	}
	return strings.Join(ordered, ",")
}
