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
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/window"
)

var (
	errUnavailable = errors.New("native consent unavailable")
	// errNotShown means a question of a kind that the window never shows: it shows a person's own question and an agent's, and the question of an automation is
	// its grant's to answer. It is a no, and no child is started for it.
	errNotShown = errors.New("native consent does not show this kind of question")
	// errNotDelivered means a warm child was gone before it took the prompt, so
	// it never saw one and a new child may be asked instead.
	errNotDelivered = errors.New("consent child did not take the prompt")
	// errNoSign means a window that must show itself did not, or stopped.
	errNoSign = errors.New("consent window shows no sign of life")
)

const (
	childWaitDelay = 2 * time.Second
	// warmFailureLimit is how many warm children in a row may die unused
	// before none is started in the background, for instance with no display.
	// A prompt still starts a child, and a completed one resets the count.
	warmFailureLimit = 3
	waylandBackend   = "wayland"
	x11Backend       = "x11"
	// drawnLimit is how long the window of an end may take to show its question, and silenceLimit how long it may then say nothing.
	drawnLimit   = 3 * time.Second
	silenceLimit = 5 * time.Second
	// systemLimit is drawnLimit for the system's own dialog: a process starts for it, and nobody is asked after it.
	systemLimit = 10 * time.Second
)

// raiseEvery is how often a question is brought to the front at most: each time takes the keyboard and holds the answers back, and a page of the app can ask for it.
const raiseEvery = 2 * time.Second

// presenter asks in a private native child process, one process for each
// prompt, so a prompt never shares a renderer, profile or pipe with another.
// The next child is started ahead of time: it has its window loaded and hidden
// and waits for its one prompt frame, so a prompt costs only the time to draw.
type presenter struct {
	argument string
	// system is the argument of the child that asks in the system's own dialog; empty where there is none.
	system                   string
	drawnLimit, silenceLimit time.Duration
	// frame is the host window to center over; nil, or false, centers on the screen.
	frame func() (application.Rect, bool)
	// theme is the theme of the app now; nil keeps the page's own.
	theme func() Theme
	// connections says what the host knows of the connections that a question names.
	connections Connections
	// life ends with the host. Every child's context derives from it.
	life   context.Context
	end    context.CancelFunc
	reaped sync.WaitGroup // one for each child until it is gone and its profile removed

	mu       sync.Mutex
	warm     *child    // started, no prompt yet
	asking   *child    // shows a question that is not followed
	question string    // the id of that question
	raised   time.Time // when it was last brought to the front
	failures int       // warm children in a row that died unused
}

// NewPresenter confirms in a private native process and keeps the next one
// warm. The first starts as the application does; each prompt starts its
// replacement; the host's shutdown ends them all.
func NewPresenter(app *application.App, theme func() Theme, connections Connections) Presenter {
	p := newPresenter(childArgument, hostFrame(app))
	p.system = systemArgument
	p.theme, p.connections = theme, connections
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		p.replenish()
	})
	app.OnShutdown(p.close)
	return p
}

func newPresenter(argument string, frame func() (application.Rect, bool)) *presenter {
	life, end := context.WithCancel(context.Background())
	return &presenter{
		argument: argument, system: "", drawnLimit: drawnLimit, silenceLimit: silenceLimit, frame: frame, theme: nil, connections: Connections{Tile: nil, Environment: nil}, life: life, end: end, reaped: sync.WaitGroup{},
		mu: sync.Mutex{}, warm: nil, asking: nil, question: "", raised: time.Time{}, failures: 0,
	}
}

// hostFrame is where the user is working: the focused host window, else the
// main one, while it is on screen.
func hostFrame(app *application.App) func() (application.Rect, bool) {
	return func() (application.Rect, bool) {
		windows := []application.Window{window.InFront(app)}
		if primary, ok := app.Window.GetByName(window.MainWindowName); ok {
			windows = append(windows, primary)
		}
		for _, host := range windows {
			if host == nil || !host.IsVisible() || host.IsMinimised() {
				continue
			}
			if frame := host.Bounds(); frame.Width > 0 && frame.Height > 0 {
				return frame, true
			}
		}
		return application.Rect{}, false
	}
}

func (p *presenter) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	return p.approve(ctx, p.connections.said(req), nil)
}

func (p *presenter) ApproveEnd(ctx context.Context, req access.Confirmation, changes <-chan access.EndChange) (bool, error) {
	// Both ways to ask show the same: the window, and the system's dialog where it shows nothing.
	req = p.connections.said(req)
	now := &followed{changes: changes, question: req}
	approved, err := p.approve(ctx, req, now)
	// A wait needs no answer, so it goes on with no window.
	if err == nil || ctx.Err() != nil || req.Stopping || p.system == "" {
		return approved, err
	}
	deadline, _ := ctx.Deadline()
	request := prompt{Request: now.question, Challenge: rand.Text(), Deadline: deadline, Theme: Theme{Fixed: "", Dark: "", Light: ""}}
	body, err := encodePayload(promptFrame{prompt: request, Anchor: nil, Followed: true}, maxPromptBytes)
	if err != nil {
		return false, err
	}
	c, err := p.spawn(p.system)
	if err != nil {
		return false, err
	}
	// The system's dialog holds the main thread of its process, which can then not end by itself.
	defer c.kill()
	proof, err := p.exchange(ctx, c, false, body, "", now, systemLimit)
	if err != nil {
		return false, err
	}
	return verifyProof(request, proof)
}

// followed is the question of an end as it is now. It is read again only after the exchange that follows it.
type followed struct {
	changes  <-chan access.EndChange
	question access.Confirmation
}

func (p *presenter) approve(ctx context.Context, req access.Confirmation, now *followed) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if req.Kind != string(invocation.KindWindow) && req.Kind != string(invocation.KindAgent) {
		return false, errNotShown
	}
	deadline, ok := ctx.Deadline()
	if !ok || req.ID == "" {
		return false, errUnavailable
	}
	theme := Theme{Fixed: "", Dark: "", Light: ""}
	if p.theme != nil {
		theme = p.theme()
	}
	// A new challenge for each attempt: a warm child that was gone before it
	// took the prompt is replaced by a cold one, which gets a prompt of its own.
	for useWarm := true; ; useWarm = false {
		request := prompt{Request: req, Challenge: rand.Text(), Deadline: deadline, Theme: theme}
		body, err := encodePayload(promptFrame{prompt: request, Anchor: p.anchor(), Followed: now != nil}, maxPromptBytes)
		if err != nil {
			return false, err
		}
		c, warm, err := p.acquire(useWarm)
		if err != nil {
			return false, err
		}
		proof, err := p.exchange(ctx, c, warm, body, req.ID, now, p.drawnLimit)
		if warm && errors.Is(err, errNotDelivered) {
			continue
		}
		if err != nil {
			return false, err
		}
		p.recovered()
		allowed, proofErr := verifyProof(request, proof)
		if stop := ctx.Err(); stop != nil {
			return false, stop
		}
		return allowed, proofErr
	}
}

func (p *presenter) Front(question string) (bool, bool) {
	// The broker asks one question at a time, and nothing but this writes to the child of one that is not followed.
	p.mu.Lock()
	asking, isAsked := p.asking, p.question == question
	due := isAsked && time.Since(p.raised) >= raiseEvery
	if due {
		p.raised = time.Now()
	}
	p.mu.Unlock()
	if asking == nil {
		return false, false
	}
	if !due {
		return isAsked, !isAsked
	}
	_, err := asking.send.Write(raiseOf(question))
	return err == nil, false
}

func (p *presenter) anchor() *application.Rect {
	if p.frame == nil {
		return nil
	}
	if frame, ok := p.frame(); ok {
		return &frame
	}
	return nil
}

// acquire returns the child for the next prompt: the warm one if it is still
// running, else a new one started now. The bool says which it was.
func (p *presenter) acquire(useWarm bool) (*child, bool, error) {
	if p.life.Err() != nil {
		return nil, false, errUnavailable
	}
	if useWarm {
		p.mu.Lock()
		warm := p.warm
		p.warm = nil
		p.mu.Unlock()
		if warm != nil && !warm.exited() {
			return warm, true, nil
		}
	}
	cold, err := p.spawn(p.argument)
	return cold, false, err
}

// replenish starts the next warm child unless one already waits, the host is
// ending, or warm children keep dying.
func (p *presenter) replenish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.warm != nil || p.failures >= warmFailureLimit || p.life.Err() != nil {
		return
	}
	c, err := p.spawn(p.argument)
	if err != nil {
		p.failures++
		return
	}
	p.warm = c
	go p.watch(c)
}

// watch replaces a warm child that exits before any prompt took it.
func (p *presenter) watch(c *child) {
	<-c.done
	p.mu.Lock()
	unused := p.warm == c
	if unused {
		p.warm = nil
		p.failures++
	}
	p.mu.Unlock()
	if unused {
		p.replenish()
	}
}

// recovered notes a completed prompt: children can run here, so warm ones are
// worth starting again.
func (p *presenter) recovered() {
	p.mu.Lock()
	p.failures = 0
	p.mu.Unlock()
	p.replenish()
}

// close ends every child, warm or mid-prompt: EOF revokes, and a child that
// cannot exit is killed after childWaitDelay. It returns when each child is
// reaped and its profile removed.
func (p *presenter) close() {
	p.end()
	p.reaped.Wait()
}

// child is one native process and the pipes of its single prompt.
type child struct {
	profile string
	send    *os.File // EOF revokes consent in the child
	output  *proofBuffer
	stop    context.CancelFunc // EOF now, then a kill after childWaitDelay
	kill    func()
	done    chan struct{} // closed once the process is reaped and its profile removed
	waitErr error         // valid once done is closed
}

func (c *child) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// spawn starts a child that waits for its prompt frame on stdin. The profile
// is a fresh OS-private directory that only this child uses and that goes
// away with it.
func (p *presenter) spawn(argument string) (*child, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, errUnavailable
	}
	profile, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		return nil, errUnavailable
	}
	input, send, err := os.Pipe()
	if err != nil {
		removeProfile(profile)
		return nil, errUnavailable
	}
	ctx, stop := context.WithCancel(p.life)
	c := &child{profile: profile, send: send, output: &proofBuffer{buffer: bytes.Buffer{}, beats: make(chan struct{}, 1)}, stop: stop, kill: nil, done: make(chan struct{}), waitErr: nil}
	cmd := exec.CommandContext(ctx, executable, argument)
	cmd.Env = childEnvironment(profile, os.Environ())
	cmd.Dir = profile
	cmd.Stdin = input
	cmd.Stdout = c.output
	// EOF revokes first and lets the native webview shut down cleanly. The
	// grace period still ends in a kill and reap if the child cannot close.
	cmd.Cancel = send.Close
	cmd.WaitDelay = childWaitDelay
	p.reaped.Add(1)
	startErr := cmd.Start()
	// Keeping a second reader here could block Write if the child dies.
	_ = input.Close()
	if startErr != nil {
		p.reaped.Done()
		stop()
		_ = send.Close()
		removeProfile(profile)
		return nil, errUnavailable
	}
	c.kill = func() { _ = cmd.Process.Kill() }
	go func() {
		c.waitErr = cmd.Wait()
		_ = send.Close()
		removeProfile(profile)
		stop()
		close(c.done)
		p.reaped.Done()
	}()
	return c, nil
}

// exchange hands the prompt to the child and waits for its proof. The pipe
// stays open across the dialog: EOF revokes consent in the child even if the
// parent disappears without cancelling its context. While the user decides,
// the next warm child starts.
func (p *presenter) exchange(ctx context.Context, c *child, warm bool, body []byte, question string, now *followed, drawn time.Duration) (decisionProof, error) {
	defer context.AfterFunc(ctx, c.stop)()
	writeErr := writePacket(c.send, body)
	if writeErr == nil {
		p.replenish()
	} else {
		c.stop()
	}
	if now == nil && writeErr == nil {
		p.mu.Lock()
		p.asking, p.question, p.raised = c, question, time.Time{}
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			p.asking, p.question = nil, ""
			p.mu.Unlock()
		}()
	}
	if now != nil && writeErr == nil {
		if err := p.follow(ctx, c, now, drawn); err != nil {
			return decisionProof{}, err
		}
	}
	<-c.done
	if err := ctx.Err(); err != nil {
		return decisionProof{}, err
	}
	if writeErr != nil {
		if warm {
			return decisionProof{}, errNotDelivered
		}
		return decisionProof{}, errUnavailable
	}
	if c.waitErr != nil {
		return decisionProof{}, errUnavailable
	}
	return c.output.proof()
}

// follow passes the changes of the question on to the child until it is done. It does not wait for a window that is frozen: neither for its
// answer, nor for its end.
func (p *presenter) follow(ctx context.Context, c *child, now *followed, drawn time.Duration) error {
	ended := make(chan struct{})
	passed := make(chan struct{})
	defer func() { close(ended); <-passed }()
	go func() {
		defer close(passed)
		for {
			select {
			case change := <-now.changes:
				change.Operations = p.connections.operations(change.Operations)
				now.question.Title, now.question.Operations = change.Title, change.Operations
				if body, err := encodePayload(change, maxPromptBytes); err == nil {
					_ = writePacket(c.send, body) // A child that is gone ends the exchange itself.
				}
			case <-ended:
				return
			}
		}
	}()
	sign := time.NewTimer(drawn)
	defer sign.Stop()
	for {
		select {
		case <-c.done:
			return nil
		case <-c.output.beats:
			sign.Reset(p.silenceLimit)
		case <-sign.C:
			c.kill()
			return errNoSign
		case <-ctx.Done():
			c.stop()
			return ctx.Err()
		}
	}
}

// proofBuffer caps output before decoding; stdout is a private protocol, not a
// log. Extra output or a truncated frame cannot be mistaken for approval.
type proofBuffer struct {
	buffer bytes.Buffer
	beats  chan struct{} // Holds one beat until it is heard.
}

func (p *proofBuffer) Write(data []byte) (int, error) {
	if p.buffer.Len()+len(data) > maxProofBytes+frameHeaderBytes {
		return 0, errUnavailable
	}
	n, err := p.buffer.Write(data)
	for bytes.HasPrefix(p.buffer.Bytes(), beat[:]) {
		p.buffer.Next(len(beat))
		select {
		case p.beats <- struct{}{}:
		default:
		}
	}
	return n, err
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
