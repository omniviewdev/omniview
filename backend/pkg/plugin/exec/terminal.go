package exec

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
)

// startTerminals makes the local terminal manager. It is made before any goroutine that reads
// c.terminalManager starts.
func (c *controller) startTerminals(ctx context.Context) {
	c.terminalManager = terminal.NewManager(ctx, c.logger)
	c.terminalManager.SetIntegration(c.shellIntegrationOn)
}

// shellIntegrationOn is the user's opt-out of the shell integration, asked for every terminal that starts so that a change
// in Settings applies to the next one. The integration is on by default: with no settings to ask, or a value that cannot be
// read, the manager is told so and leaves the shell alone.
func (c *controller) shellIntegrationOn() (bool, error) {
	if c.settingsProvider == nil {
		return true, nil
	}
	return c.settingsProvider.GetBool("terminal.shellIntegration")
}

// CreateTerminal starts a shell on this machine. The page reaches it by the capability in the answer, which is never logged or put in a
// span. Its id is held from the check to the manager's own hold, under the one lock that decides an id (idHeldLocked): an id that a
// terminal or a resource shell has, or that is being made, is refused.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) CreateTerminal(ctx context.Context, opts terminal.Options) (_ *terminal.Session, err error) {
	ctx, end := telemetryutil.StartOp(ctx, tracer, "exec.CreateTerminal")
	defer end(&err)
	if isResourceProcessID(opts.ID) {
		return nil, invalidShellRequest()
	}
	if opts.ID == "" {
		opts.ID = uuid.NewString()
	}
	opts.Command = withDefaultShell(opts.Command, c.defaultShellSetting)
	c.mu.Lock()
	if c.idHeldLocked(opts.ID) {
		c.mu.Unlock()
		return nil, terminal.IDInUse(opts.ID)
	}
	c.channelMaking[opts.ID] = true
	c.mu.Unlock()
	info, err := c.terminalManager.Start(opts)
	c.mu.Lock()
	delete(c.channelMaking, opts.ID)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("session_id", info.ID))
	c.logger.Infow(ctx, "terminal created", "sessionID", info.ID)
	return &info, nil
}

// ServeTerminalChannel serves one stream of the terminal channel until it ends: the stream's first frame names the
// terminal by its capability, and the connection is the terminal's holder for as long as it lasts. It opens no span: a
// stream lives as long as a page does.
func (c *controller) ServeTerminalChannel(ch terminal.Channel) { c.terminalManager.ServeChannel(ch) }

// CloseChannelTerminal ends the terminal that the capability names. The capability is never an attribute of
// the span, and the answer for a capability that opens nothing holds nothing the caller sent.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) CloseChannelTerminal(capability string) (err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.CloseChannelTerminal")
	defer end(&err)
	err = c.terminalManager.CloseChannel(capability)
	if errors.Is(err, terminal.ErrCloseTimeout) {
		c.logger.Warnw(context.Background(), "a terminal was still ending when its close stopped waiting")
	}
	return err
}

// ChannelTerminalBusy says whether something other than the shell holds the foreground of a terminal.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ChannelTerminalBusy(capability string) (_ terminal.Foreground, err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ChannelTerminalBusy")
	defer end(&err)
	return c.terminalManager.ChannelBusy(capability)
}

// ChannelTerminalCwd says which directory the shell of a terminal is in now.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ChannelTerminalCwd(capability string) (_ terminal.Directory, err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ChannelTerminalCwd")
	defer end(&err)
	return c.terminalManager.ChannelCwd(capability)
}

// ChannelTerminalCommands reads the record of the commands the shell of a terminal told of.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ChannelTerminalCommands(capability string) (_ terminal.Commands, err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ChannelTerminalCommands")
	defer end(&err)
	return c.terminalManager.ChannelCommands(capability)
}

// ChannelTerminalResolveLink says what a candidate link in a terminal's output names on this machine. The span has no attribute and nothing is
// logged: the text and the paths are the user's data.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ChannelTerminalResolveLink(capability, rowDirectory, text string) (_ terminal.LinkResolution, err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ChannelTerminalResolveLink")
	defer end(&err)
	return c.terminalManager.ChannelResolveLink(capability, rowDirectory, text)
}

// ChannelTerminalRevealFile shows a file the host resolved for a terminal in the system's file manager. The span has no attribute and nothing is logged: the path is the user's data.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) ChannelTerminalRevealFile(capability, rowDirectory, path string) (_ terminal.RevealResult, err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.ChannelTerminalRevealFile")
	defer end(&err)
	shown, reason, err := c.terminalManager.ChannelRevealPath(capability, rowDirectory, path)
	if err != nil || reason != "" {
		return terminal.RevealResult{Revealed: false, Reason: reason}, err
	}
	switch answer := c.revealer.Reveal(shown); {
	case answer.Revealed:
		return terminal.RevealResult{Revealed: true, Reason: ""}, nil
	default:
		return terminal.RevealResult{Revealed: false, Reason: revealReasonOf(answer.Reason)}, nil
	}
}

// revealReasonOf is the typed reason of a reveal that was refused or failed, as the terminal's answer says it.
func revealReasonOf(reason reveal.Reason) terminal.RevealReason {
	switch reason {
	case reveal.ReasonServerMode:
		return terminal.RevealServerMode
	case reveal.ReasonUnsupported:
		return terminal.RevealUnsupported
	case reveal.ReasonInvalid:
		return terminal.RevealInvalid
	case reveal.ReasonTimeout:
		return terminal.RevealTimeout
	case reveal.ReasonFailed:
		return terminal.RevealFailed
	default:
		return terminal.RevealFailed
	}
}

// ListChannelTerminals lists the terminals of the capabilities given, and only those, in the order given. It
// opens no span: a page asks it once as it loads.
func (c *controller) ListChannelTerminals(capabilities []string) ([]terminal.ChannelListed, error) {
	return c.terminalManager.ListChannels(capabilities)
}

// DismissChannelTerminal forgets the end that a terminal left.
//
//nolint:nonamedreturns // The deferred span records the returned error.
func (c *controller) DismissChannelTerminal(capability string) (err error) {
	_, end := telemetryutil.StartOp(context.Background(), tracer, "exec.DismissChannelTerminal")
	defer end(&err)
	return c.terminalManager.DismissChannel(capability)
}
