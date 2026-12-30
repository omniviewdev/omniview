package exec

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/omniview/internal/nativeapps"
	"github.com/omniviewdev/omniview/internal/shellenv"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	execsdk "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// WindowRealm is what the wrapper needs of the host's window realm: provenance for a call, the
// admission of the window that makes it, and the signal that a window is gone.
type WindowRealm interface {
	invocation.ContextScope
	AdmitWindow(window application.Window) (*invocation.Scope, error)
	OnScopeRetire(fn func(invocation.WindowIdentity, *invocation.Scope))
}

// ServiceWrapper is an explicit delegation wrapper around exec.Controller.
// Excluded: OnPluginInit, OnPluginStart, OnPluginStop, OnPluginShutdown,
//
//	OnPluginDestroy
type ServiceWrapper struct {
	Ctrl  Controller
	Realm WindowRealm
	// retire subscribes to the realm's retirement signal once, before the first resource shell is made.
	retire sync.Once
}

func (s *ServiceWrapper) realmContext(ctx context.Context) context.Context {
	if s.Realm == nil {
		return ctx
	}
	return s.Realm.Context(ctx)
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if ss, ok := s.Ctrl.(interface {
		ServiceStartup(context.Context, application.ServiceOptions) error
	}); ok {
		return ss.ServiceStartup(ctx, options)
	}
	return nil
}
func (s *ServiceWrapper) ServiceShutdown() error {
	if ss, ok := s.Ctrl.(interface{ ServiceShutdown() error }); ok {
		return ss.ServiceShutdown()
	}
	return nil
}

// OpenNativeSession accepts only a bounded resource payload.
// Executables and launch commands are never accepted from the frontend.
func (s *ServiceWrapper) OpenNativeSession(ctx context.Context, plugin, connectionID, encoded string) error {
	var opts execsdk.SessionOptions
	if err := transportjson.Decode(encoded, &opts, plugin, connectionID); err != nil {
		_, end := telemetryutil.StartOp(ctx, tracer, "exec.OpenNativeSession",
			attribute.String("plugin_id", plugin), telemetryutil.ConnectionID(connectionID))
		end(&err)
		return err
	}
	return s.Ctrl.OpenNativeSession(s.realmContext(ctx), plugin, connectionID, opts)
}

func (s *ServiceWrapper) GetNativeTerminalSupport() bool {
	return s.Ctrl.GetNativeTerminalSupport()
}

// GetNativeTerminalApplications discovers installed applications with safe native launch adapters.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (s *ServiceWrapper) GetNativeTerminalApplications() (_ []nativeapps.Application, err error) {
	ctx, end := telemetryutil.StartOp(context.Background(), tracer, "exec.GetNativeTerminalApplications")
	defer end(&err)
	return nativeapps.Discover(ctx)
}

// CreateTerminal starts a shell on this machine. opts names it as for any session (its id, if the caller chose one, and its command;
// empty is the account's login shell) and launch says where it starts (empty is the user's home), the size the pty is opened at before
// the shell starts, and how long it is kept once no page holds it. The answer states the shell, the directory it started in and the
// size that was applied, and carries a capability, once: the terminal is reached by it and by one stream
// (docs/ui-next/terminal-channel-protocol.md), and by nothing that names it by its id. It belongs to no window, and nothing a window
// does ends it.
func (s *ServiceWrapper) CreateTerminal(ctx context.Context, opts execsdk.SessionOptions, launch terminal.Launch) (*terminal.Session, error) {
	if opts.HasResourceIntent() {
		return nil, resourcev2.NewError("INVALID_REQUEST", "A local terminal cannot execute a resource request.")
	}
	return s.Ctrl.CreateTerminal(ctx, terminal.Options{
		ID: opts.ID, Command: opts.Command, Cols: launch.Cols, Rows: launch.Rows, Cwd: launch.Cwd, Env: launch.Env,
		LeaseMs: launch.LeaseMs, Labels: opts.Labels, Params: opts.Params,
	})
}

func (s *ServiceWrapper) admitShellWindow(window application.Window) (*invocation.Scope, error) {
	if s.Realm == nil || window == nil {
		return nil, apperror.Forbidden("Access denied", "A shell in a resource belongs to the window that opens it.")
	}
	// Subscribe before admission: only the retired scope owns the resource shell.
	s.retire.Do(func() {
		s.Realm.OnScopeRetire(func(key invocation.WindowIdentity, scope *invocation.Scope) {
			s.Ctrl.releaseResourceShells(shellOwner{window: key, scope: scope})
		})
	})
	return s.Realm.AdmitWindow(window)
}
func (s *ServiceWrapper) GetHandler(plugin, resource string) *execsdk.Handler {
	return s.Ctrl.GetHandler(plugin, resource)
}
func (s *ServiceWrapper) GetHandlers() map[string]map[string]execsdk.Handler {
	return s.Ctrl.GetHandlers()
}
func (s *ServiceWrapper) GetPluginHandlers(plugin string) map[string]execsdk.Handler {
	return s.Ctrl.GetPluginHandlers(plugin)
}
func (s *ServiceWrapper) ListPlugins() ([]string, error) {
	return s.Ctrl.ListPlugins()
}
func (s *ServiceWrapper) HasPlugin(pluginID string) bool {
	return s.Ctrl.HasPlugin(pluginID)
}

// ListTerminalShells says which shells of this machine a terminal can be started with (bash, zsh, fish and pwsh where they are installed,
// and the default shell wherever it is), and marks the one that starts when CreateTerminal is given no command: the setting terminal.defaultShell
// when it is a shell the host starts, else the first of the stated order.
func (s *ServiceWrapper) ListTerminalShells() []shellenv.Shell {
	return s.Ctrl.ListTerminalShells()
}

// CloseChannelTerminal ends the terminal that the capability names, as the user pressing Close does, and returns
// when the terminal is gone. Whatever the reason a capability opens nothing (it is wrong, the terminal ended and was
// dismissed, it is closing) the answer is the one `omniview:session/not-found`, and its words hold nothing the caller sent.
func (s *ServiceWrapper) CloseChannelTerminal(capability string) error {
	return s.Ctrl.CloseChannelTerminal(capability)
}

// ChannelTerminalBusy says whether something other than the shell holds the foreground of the terminal that the
// capability names: idle, busy (with the program's name where the platform gives it) or unknown.
func (s *ServiceWrapper) ChannelTerminalBusy(capability string) (terminal.Foreground, error) {
	return s.Ctrl.ChannelTerminalBusy(capability)
}

// ChannelTerminalCwd says which directory the shell of the terminal that the capability names is in now.
func (s *ServiceWrapper) ChannelTerminalCwd(capability string) (terminal.Directory, error) {
	return s.Ctrl.ChannelTerminalCwd(capability)
}

// ChannelTerminalCommands reads the record of the terminal that the capability names: the commands its shell's integration told of
// (at most 512, oldest first), each with the offsets of the output it printed in the terminal's output stream, its exit status, its directory and
// the times the host read its marks. A command line is there only when the shell sent it with the session's nonce.
func (s *ServiceWrapper) ChannelTerminalCommands(capability string) (terminal.Commands, error) {
	return s.Ctrl.ChannelTerminalCommands(capability)
}

// ChannelTerminalResolveLink says what a candidate link in the output of the terminal that the capability names is on this machine: the real
// path of the file or directory that `text` (as a program printed it: `src/a.go:12:3`) names, with its line and column, or kind `unknown` with a
// reason. `rowDirectory` is the directory of the command that printed the row (from ChannelTerminalCommands) or empty for where the shell is now; the
// host resolves against it only when the shell proved it. It never opens a file, never looks at /dev, /proc or /sys, and answers within a bound.
func (s *ServiceWrapper) ChannelTerminalResolveLink(capability, rowDirectory, text string) (terminal.LinkResolution, error) {
	return s.Ctrl.ChannelTerminalResolveLink(capability, rowDirectory, text)
}

// ChannelTerminalRevealFile shows a file in the system's file manager: the one that `path` names, which must be a real path that the host resolves for the terminal the
// capability names (`ChannelTerminalResolveLink` answered it; `rowDirectory` is as there). The host checks it again and shows nothing else: a path outside the directory of the
// row and the terminal's roots, under /dev, /proc or /sys, relative, through a link, or that does not exist is refused with a typed reason. It never starts a program that opens
// or runs the file: macOS `open -R`, Windows `explorer.exe /select,`, Linux the file manager's D-Bus `ShowItems` (the parent directory with `xdg-open` when none answers). A
// server has no desktop: `server-mode`.
func (s *ServiceWrapper) ChannelTerminalRevealFile(capability, rowDirectory, path string) (terminal.RevealResult, error) {
	return s.Ctrl.ChannelTerminalRevealFile(capability, rowDirectory, path)
}

// ListChannelTerminals says what the capabilities a page holds open: one entry for each of those that names a terminal
// (or the end of one that is kept), in the order given, naming the terminal by its id. A capability that opens nothing has no
// entry, and nothing lists a terminal for a capability that was not given, so a page cannot enumerate terminals it was not given.
// More than 1,024 capabilities are refused.
func (s *ServiceWrapper) ListChannelTerminals(capabilities []string) ([]terminal.ChannelListed, error) {
	return s.Ctrl.ListChannelTerminals(capabilities)
}

// DismissChannelTerminal forgets the end that a terminal that ended by itself left, which the host keeps until it is
// dismissed or its lease would have run out. A terminal that is alive is not dismissed: it is closed.
func (s *ServiceWrapper) DismissChannelTerminal(capability string) error {
	return s.Ctrl.DismissChannelTerminal(capability)
}
