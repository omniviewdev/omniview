//go:build !windows

package exec

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// THE CHANNEL TERMINAL AT THE EXEC LANE (docs/ui-next/terminal-channel-protocol.md).
//
// A terminal is reached by a capability and a stream, and by nothing else: no call names it by its id, it has no window, and the
// capability is nowhere the host writes. These tests drive it through the wrapper a page calls, with the host's controller and manager.

// pipeChannel is a stream as the exec lane serves it: the host's end is a terminal.Channel, and the page's end is the test.
type pipeChannel struct {
	mu     sync.Mutex
	cond   *sync.Cond
	toPage [][]byte
	toHost [][]byte
	closed bool
	done   chan struct{}
}

func newPipeChannel(t *testing.T) *pipeChannel {
	t.Helper()
	p := &pipeChannel{mu: sync.Mutex{}, toPage: nil, toHost: nil, closed: false, done: make(chan struct{})}
	p.cond = sync.NewCond(&p.mu)
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func (p *pipeChannel) Send(frame []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("closed")
	}
	p.toPage = append(p.toPage, frame)
	p.cond.Broadcast()
	return nil
}

func (p *pipeChannel) Recv() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.toHost) == 0 && !p.closed {
		p.cond.Wait()
	}
	if p.closed {
		return nil, errors.New("closed")
	}
	frame := p.toHost[0]
	p.toHost = p.toHost[1:]
	return frame, nil
}

func (p *pipeChannel) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.done)
	}
	p.cond.Broadcast()
	return nil
}

func (p *pipeChannel) Done() <-chan struct{} { return p.done }

func (p *pipeChannel) page(frame []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.toHost = append(p.toHost, slices.Clone(frame))
	}
	p.cond.Broadcast()
}

func (p *pipeChannel) frames() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.toPage)
}

// text is what the host sent as output, in order, and whether the stream was told how the terminal ended.
func (p *pipeChannel) text() (string, bool) {
	var out strings.Builder
	ended := false
	for _, frame := range p.frames() {
		switch {
		case len(frame) >= 9 && frame[0] == 0x82:
			out.Write(frame[9:])
		case len(frame) >= 1 && frame[0] == 0x84:
			ended = true
		}
	}
	return out.String(), ended
}

func (p *pipeChannel) waitText(t *testing.T, want string) string {
	t.Helper()
	var got string
	require.Eventually(t, func() bool { got, _ = p.text(); return strings.Contains(got, want) }, 30*time.Second, 2*time.Millisecond,
		"the stream never carried %q", want)
	return got
}

func (p *pipeChannel) waitEnded(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { _, ended := p.text(); return ended }, 30*time.Second, 2*time.Millisecond, "the stream never carried the end")
}

func attachRequest(capability string) []byte {
	return append([]byte{0x01}, fmt.Sprintf(`{"v":2,"cap":%q}`, capability)...)
}

// serve serves a stream that shows the capability, on a goroutine of its own, and returns the page's end of it.
func (fx *terminalFixture) serve(capability string) *pipeChannel {
	fx.t.Helper()
	ch := newPipeChannel(fx.t)
	go fx.ctrl.ServeTerminalChannel(ch)
	ch.page(attachRequest(capability))
	return ch
}

// controlOffVariable names the controls to switch off, set by hand (no runner is in the tree); the terminal
// package's tests read the same variable.
const controlOffVariable = "TERMINAL_CHANNEL_CONTROL_OFF"

// guarded runs the assertion that a negative control is named for: the runner puts a fault in a scratch copy of the source and
// expects the test to fail in this assertion, and then switches it off and expects the same fault to pass undetected.
func guarded(t *testing.T, name string, assertion func()) {
	t.Helper()
	if slices.Contains(strings.Split(os.Getenv(controlOffVariable), ","), name) {
		return
	}
	assertion()
}

// Every binding of the wrapper is of one of three kinds: it names a shell inside a resource by its id and its attachment, for the window
// that opened it; it names a terminal by its capability; or it names none. A binding that is added has to be put in one of them, which is
// how a new way to reach a terminal by its id cannot slip in.
func bindingKinds() ([]string, []string, []string) {
	byAttachment := []string{"CheckResourceShell", "ReadResourceShell", "WriteResourceShell", "ResizeResourceShell", "CloseResourceShell"}
	byCapability := []string{"CloseChannelTerminal", "ChannelTerminalBusy", "ChannelTerminalCwd", "ChannelTerminalCommands", "ChannelTerminalResolveLink", "ChannelTerminalRevealFile", "ListChannelTerminals", "DismissChannelTerminal"}
	unrelated := []string{
		"ServiceStartup", "ServiceShutdown", "OpenNativeSession", "GetNativeTerminalSupport", "GetNativeTerminalApplications",
		"CreateTerminal", "ListTerminalShells", "GetHandler", "GetHandlers", "GetPluginHandlers", "ListPlugins", "HasPlugin",
		"CreateResourceShell", // Reserves a new ID; it cannot open the terminal already holding that ID.
	}
	return byAttachment, byCapability, unrelated
}

func TestEveryBindingOfTheWrapperIsClassified(t *testing.T) {
	byAttachment, byCapability, unrelated := bindingKinds()
	known := map[string]string{}
	for kind, names := range map[string][]string{"by attachment": byAttachment, "by capability": byCapability, "unrelated": unrelated} {
		for _, name := range names {
			require.NotContains(t, known, name, "%s is in two kinds", name)
			known[name] = kind
		}
	}
	wrapper := reflect.TypeOf(&ServiceWrapper{})
	var unclassified, vanished []string
	seen := map[string]bool{}
	for i := range wrapper.NumMethod() {
		name := wrapper.Method(i).Name
		seen[name] = true
		if _, ok := known[name]; !ok {
			unclassified = append(unclassified, name)
		}
	}
	for name := range known {
		if !seen[name] {
			vanished = append(vanished, name)
		}
	}
	sort.Strings(unclassified)
	sort.Strings(vanished)
	assert.Empty(t, unclassified, "a binding that is not classified: decide whether it names a terminal by its id, and test it in the isolation matrix")
	assert.Empty(t, vanished, "a classified binding that is no longer there: update the lists")
}

// The calls of a resource shell open no terminal of this machine, for the window that holds its id and its capability or for another: each
// answers what an id that never was gets.
func TestATerminalIsNotReachedAsAResourceShell(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newShellTest(t)
	t.Cleanup(s.ctrl.terminalManager.Shutdown)
	info, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{Command: append(shell(t), "-c", "exec sleep 60")}, terminal.Launch{})
	require.NoError(t, err)
	calls := map[string]func(id string) error{
		"WriteResourceShell":  func(id string) error { return s.w.WriteResourceShell(s.ctx, id, info.Cap, []byte("x\n")) },
		"ResizeResourceShell": func(id string) error { return s.w.ResizeResourceShell(s.ctx, id, info.Cap, 30, 90) },
		"CloseResourceShell":  func(id string) error { return s.w.CloseResourceShell(s.ctx, id, info.Cap) },
	}
	for name, call := range calls {
		got, ghost := call(info.ID), call("ghost")
		require.Error(t, got, name)
		assert.Equal(t, ghost.Error(), got.Error(), "%s: the words of an id that never was", name)
	}
	assert.False(t, s.w.CheckResourceShell(s.ctx, info.ID, info.Cap, ""))
	frame, err := s.w.ReadResourceShell(s.ctx, info.ID, info.Cap)
	require.NoError(t, err)
	assert.Equal(t, &ResourceShellRead{Data: []byte{}, State: shellDetached}, frame)
	assert.False(t, gone(info.PID))
}

func TestCreateResourceShellCannotClaimAChannelTerminalID(t *testing.T) {
	s := newShellTest(t)
	channel, err := s.w.CreateTerminal(s.ctx, execsdk.SessionOptions{ID: s.id, Command: append(shell(t), "-c", "exec sleep 60")}, terminal.Launch{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.w.CloseChannelTerminal(channel.Cap) })

	attachment, err := s.w.CreateResourceShell(s.ctx, fixturePlugin, s.encoded(map[string]string{"target": "a"}))
	require.Nil(t, attachment)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, apperror.TypeResourceConflict, app.Type)
	require.Zero(t, s.p.creates)
	listed, err := s.w.ListChannelTerminals([]string{channel.Cap})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, channel.PID, listed[0].PID)
	require.Nil(t, listed[0].Ended)
}

// The five calls of the lane: each answers its terminal for the capability that opens it, and the one not-found for any that opens
// nothing; the list answers only for the capabilities it is given, in the order it is given them, and a list that is too long is
// refused. No call uses a window.
func TestTheFiveNewBindingsAnswerTheOneNotFoundForACapabilityThatOpensNothing(t *testing.T) {
	fx := newTerminalFixture(t)
	a := fx.open(`stty -echo; printf 'up\n'; cat`)
	b := fx.open(`printf 'x\n'; exit 0`)
	require.Eventually(t, func() bool {
		kept, err := fx.wrapper.ListChannelTerminals([]string{b.Cap})
		return err == nil && len(kept) == 1 && kept[0].Ended != nil
	}, 30*time.Second, 2*time.Millisecond, "the end of b is kept")

	wrong := []string{"", "x", strings.Repeat("A", 43), a.Cap[:42], a.Cap + "A", a.ID}
	for _, capability := range wrong {
		for name, call := range map[string]func(string) error{
			"CloseChannelTerminal":       fx.wrapper.CloseChannelTerminal,
			"DismissChannelTerminal":     fx.wrapper.DismissChannelTerminal,
			"ChannelTerminalBusy":        func(c string) error { _, err := fx.wrapper.ChannelTerminalBusy(c); return err },
			"ChannelTerminalCwd":         func(c string) error { _, err := fx.wrapper.ChannelTerminalCwd(c); return err },
			"ChannelTerminalCommands":    func(c string) error { _, err := fx.wrapper.ChannelTerminalCommands(c); return err },
			"ChannelTerminalResolveLink": func(c string) error { _, err := fx.wrapper.ChannelTerminalResolveLink(c, "", "a.go"); return err },
			"ChannelTerminalRevealFile":  func(c string) error { _, err := fx.wrapper.ChannelTerminalRevealFile(c, "", "/a.go"); return err },
		} {
			err := call(capability)
			require.Error(t, err, "%s(%q)", name, capability)
			assert.Equal(t, terminal.ChannelNotFound().Error(), err.Error(), "%s: one answer", name)
			if capability != "" {
				assert.NotContains(t, err.Error(), capability, "%s: nothing the caller sent comes back", name)
			}
		}
		listed, err := fx.wrapper.ListChannelTerminals([]string{capability})
		require.NoError(t, err)
		assert.Empty(t, listed)
	}

	cwd, err := fx.wrapper.ChannelTerminalCwd(a.Cap)
	require.NoError(t, err)
	assert.NotEmpty(t, cwd.Path)
	listed, err := fx.wrapper.ListChannelTerminals([]string{b.Cap, "nope", a.Cap})
	require.NoError(t, err)
	require.Len(t, listed, 2, "only for the capabilities that open something, in the order given")
	assert.Equal(t, []string{b.ID, a.ID}, []string{listed[0].ID, listed[1].ID})
	require.NotNil(t, listed[0].Ended, "the end that b left is listed with how it ended")
	_, err = fx.wrapper.ListChannelTerminals(make([]string, terminal.MaxListedCaps+1))
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, "INVALID_REQUEST", app.Code)
	none, err := fx.wrapper.ListChannelTerminals(nil)
	require.NoError(t, err)
	assert.Empty(t, none, "a call that is given no capability answers nothing: nothing is enumerated")

	require.NoError(t, fx.wrapper.DismissChannelTerminal(b.Cap))
	assert.Equal(t, terminal.ChannelNotFound().Error(), fx.wrapper.DismissChannelTerminal(b.Cap).Error())
	require.NoError(t, fx.wrapper.CloseChannelTerminal(a.Cap))
	assert.Equal(t, terminal.ChannelNotFound().Error(), fx.wrapper.CloseChannelTerminal(a.Cap).Error(), "a terminal that was closed is not there to close")
	requireGoneWithin(t, a.PID)
}

func requireGoneWithin(t *testing.T, pid int) {
	t.Helper()
	require.Eventually(t, func() bool { return gone(pid) }, 20*time.Second, 5*time.Millisecond, "the shell (pid %d) is still alive", pid)
}

//nolint:gochecknoglobals // The package tracer binds to the first provider of the process, so every run of the test shares one exporter.
var (
	capabilitySpanOnce     sync.Once
	capabilitySpanExporter = tracetest.NewInMemoryExporter()
)

// captureSpans installs the process-wide provider once and empties the exporter for the run that asks: the package tracer binds
// to the first global provider only, so a test that made a provider of its own heard its spans in the first run of a process and
// none in the second (go test -count=2).
func captureSpans(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	capabilitySpanOnce.Do(func() {
		otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(capabilitySpanExporter)))
	})
	capabilitySpanExporter.Reset()
	return capabilitySpanExporter
}

// The capability is nowhere the host writes: not in a log line (fields and message), not in an error a call
// answered, not in a frame of the stream, not in a span. Whole, or in the parts of it that identify it.
func TestTheCapabilityAppearsNowhereInALogAnErrorAFrameOrASpan(t *testing.T) {
	spans := captureSpans(t)
	sink := &logtest.RecordingSink{}
	logger := logging.New(logging.Config{Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	fx := newTerminalFixtureLogged(t, logger)

	var seen []string
	note := func(what string, parts ...any) { seen = append(seen, what+": "+fmt.Sprint(parts...)) }
	info := fx.open(`stty -echo; printf 'one\n'; read x; printf 'two\n'; exit 2`)
	capability := info.Cap
	stream := fx.serve(capability)
	stream.waitText(t, "one")
	stream.page(append([]byte{0x02}, "go\n"...))
	stream.waitEnded(t)
	other := fx.open(`sleep 600`)

	for _, wrong := range []string{capability[:40] + "XYZ", capability + "A", capability[1:]} {
		for _, err := range []error{
			fx.wrapper.CloseChannelTerminal(wrong), fx.wrapper.DismissChannelTerminal(wrong),
			func() error { _, err := fx.wrapper.ChannelTerminalBusy(wrong); return err }(),
			func() error { _, err := fx.wrapper.ChannelTerminalCwd(wrong); return err }(),
			func() error { _, err := fx.wrapper.ChannelTerminalCommands(wrong); return err }(),
			func() error { _, err := fx.wrapper.ChannelTerminalResolveLink(wrong, "", "a.go"); return err }(),
			func() error { _, err := fx.wrapper.ChannelTerminalRevealFile(wrong, "", "/a.go"); return err }(),
		} {
			require.Error(t, err)
			note("an error", err)
		}
	}
	listed, err := fx.wrapper.ListChannelTerminals([]string{capability, other.Cap})
	require.NoError(t, err)
	encoded, err := json.Marshal(listed)
	require.NoError(t, err)
	note("a list", string(encoded))
	require.NoError(t, fx.wrapper.DismissChannelTerminal(capability))
	require.NoError(t, fx.wrapper.CloseChannelTerminal(other.Cap))

	for _, frame := range stream.frames() {
		note("a frame", string(frame))
	}
	for _, record := range sink.Records() {
		note("a log line", record.Message, record.Fields)
	}
	ended := spans.GetSpans() // the exporter is a syncer: a span is there when it ends
	require.NotEmpty(t, ended, "the spans of the calls were recorded: the test heard them")
	for _, span := range ended {
		note("a span", span.Name, span.Attributes, span.Status, span.Events, span.Links)
	}

	parts := []string{capability, capability[:16], capability[len(capability)-16:], other.Cap}
	guarded(t, "capability-appears-nowhere", func() {
		for _, line := range seen {
			for _, part := range parts {
				assert.NotContains(t, line, part, "the capability (or a piece of it) is in %.200s", line)
			}
		}
	})
	t.Logf("scanned %d lines of logs, errors, frames and spans", len(seen))
}
