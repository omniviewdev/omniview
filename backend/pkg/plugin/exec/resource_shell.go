package exec

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// The page chooses a public session ID; the host issues an attachment only after verification.
// The provider uses a private, never-reused ID so delayed frames and operations cannot migrate.
const resourceProcessPrefix = "omniview-resource-shell/"

const resourceShellInputLimit = 64 << 10

// resourceShellEndWait is how long a launch waits, once the provider says the process is gone, for the frames in which it says why. The SDK sends them at once, after it drops the process
// from GetSession: the wait only ends a launch whose provider never sends them.
const resourceShellEndWait = 2 * time.Second

// shellRefusedTitle names a shell the provider ended before it started when the provider gave no title the host can show.
const shellRefusedTitle = "The shell could not start"

// errResourceProcessGone is what the launch of a shell finds when the provider no longer has the process it created: the process ended, and the provider's frames say why.
var errResourceProcessGone = errors.New("the provider no longer has the process")

func isResourceProcessID(id string) bool { return strings.HasPrefix(id, resourceProcessPrefix) }

// ResourceShellAttachment is returned only to the launching window. Read the provider's first
// attach replay before calling ReadResourceShell for later output. Neither ID is persisted.
// Shell is the provider's report of the shell it started, when the replay had it.
type ResourceShellAttachment struct {
	ID         string                 `json:"id"`
	Attachment string                 `json:"attachment"`
	Replay     []byte                 `json:"replay"`
	Shell      *ResourceShellIdentity `json:"shell,omitempty"`
}

type resourceShellRequest struct {
	ID     string                      `json:"id"`
	Root   resource.ExtensionRootProof `json:"root"`
	Params map[string]string           `json:"params"`
}

type resourceShellSources interface {
	AdmitExtensionRoot(context.Context, string, resource.ExtensionRootProof) (resourcev2.ResourceReference, resourcev2.AccessRoute, func(context.Context) error, error)
	GuardExtensionRootRoute(context.Context, string, resource.ExtensionRootProof) (func(context.Context) error, error)
}

var _ resourceShellSources = (resource.Controller)(nil)

type resourceShellController interface {
	createResourceShell(context.Context, shellOwner, string, resourceShellRequest) (*ResourceShellAttachment, error)
	checkResourceShell(context.Context, shellOwner, string, string, string) bool
	readResourceShell(context.Context, shellOwner, string, string) (*ResourceShellRead, error)
	writeResourceShell(context.Context, shellOwner, string, string, []byte) error
	resizeResourceShell(context.Context, shellOwner, string, string, uint16, uint16) error
	closeResourceShell(context.Context, shellOwner, string, string) error
	releaseResourceShells(shellOwner)
}

type shellOwner struct {
	window invocation.WindowIdentity
	scope  *invocation.Scope
}

type resourceShell struct {
	id, process, attachment string
	owner                   shellOwner
	plugin                  string
	reference               resourcev2.ResourceReference
	route                   resourcev2.AccessRoute
	target                  string                      // what the plugin calls the target in the resource, empty where it names none
	connection              string                      // the connection's name when it was launched
	elsewhere               string                      // what is said of a move of the connection where the resource controller has no words for it: the person had answered already
	guard                   func(context.Context) error // cheap route generation/authority check, independent of the launch view
	provider                Provider
	input                   chan sdkexec.StreamInput
	stream                  execProviderStream
	lifetime                context.Context
	cancel                  context.CancelFunc
	output                  shellOutput
	// created is set once, under controller.mu, when the verified attachment is published.
	// A zero value is a pending launch: that launch, not window release, owns its rollback.
	created time.Time
	// moved says that the shell is over because its connection was found to reach another system. controller.mu guards it.
	moved string
}

// name tells the shell from the others: "shell in web-0 (app) on North".
func (s *resourceShell) name() string {
	name := "shell in " + s.reference.Address.ID
	if s.target != "" {
		name += " (" + s.target + ")"
	}
	return name + " on " + cmp.Or(s.connection, s.route.Connection)
}

func invalidShellRequest() error {
	return resourcev2.NewError("INVALID_REQUEST", "Invalid resource shell request.")
}

func shellUnavailable() error {
	// In particular, do not distinguish a foreign window's attachment from a nonexistent one.
	return apperror.SessionNotFound("")
}

func (r resourceShellRequest) valid(owner string) bool {
	id, err := uuid.Parse(r.ID)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != r.ID ||
		owner == "" || owner == localPluginID || r.Root.Owner != owner || len(r.Params) > 8 {
		return false
	}
	for k, v := range r.Params {
		if len(k) == 0 || len(k) > 64 || len(v) == 0 || len(v) > 256 ||
			strings.IndexFunc(k, unicode.IsControl) >= 0 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

// startingCounts is how long a shell counts before the host has it. A lookup that hangs holds nothing for ever.
const startingCounts = 2 * time.Minute

// startingShell is a shell that was asked for and is still looked up and admitted.
type startingShell struct{ plugin, connection string }

// beginStarting counts a shell from now on, or refuses it: an end that was let through before it, as an automatic update is, would take it.
func (c *controller) beginStarting(shell *startingShell) error {
	c.mu.Lock()
	if c.refuses != nil {
		if ending := c.refuses(shell.plugin, shell.connection); ending != nil {
			c.mu.Unlock()
			return ending
		}
	}
	if c.starting == nil {
		c.starting = make(map[*startingShell]struct{})
	}
	c.starting[shell] = struct{}{}
	c.mu.Unlock()
	c.tellChanged()
	return nil
}

// endStarting takes a shell off the count that did not start, and does nothing for one that reserveShell has taken over.
func (c *controller) endStarting(shell *startingShell) {
	c.mu.Lock()
	_, counted := c.starting[shell]
	delete(c.starting, shell)
	c.mu.Unlock()
	if counted {
		c.tellChanged()
	}
}

func (c *controller) tellChanged() {
	if c.changed != nil {
		c.changed()
	}
}

func (c *controller) createResourceShell(ctx context.Context, owner shellOwner, plugin string, r resourceShellRequest) (*ResourceShellAttachment, error) {
	if !r.valid(plugin) {
		return nil, invalidShellRequest()
	}
	sources, ok := c.resourceClient.(resourceShellSources)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Resource shell admission unavailable.")
	}
	// Everything from here on can take long on a slow cluster.
	starting := &startingShell{plugin: plugin, connection: r.Root.Connection}
	if err := c.beginStarting(starting); err != nil {
		return nil, err
	}
	defer c.endStarting(starting)
	defer time.AfterFunc(startingCounts, func() { c.endStarting(starting) }).Stop()
	c.mu.RLock()
	closes := c.closes[[2]string{plugin, r.Root.Connection}]
	c.mu.RUnlock()
	ref, route, rootCurrent, err := sources.AdmitExtensionRoot(ctx, plugin, r.Root)
	if err != nil {
		return nil, err
	}
	if rootCurrent == nil || ref.Incarnation == nil || *ref.Incarnation == "" || route.Connection == "" || route.Connection != r.Root.Connection {
		return nil, invalidShellRequest()
	}
	routeCurrent, err := sources.GuardExtensionRootRoute(ctx, plugin, r.Root)
	if err != nil {
		return nil, err
	}
	if routeCurrent == nil {
		return nil, shellUnavailable()
	}
	// Root membership never grants exec. Use the reference admission of every exec session.
	admitted, err := c.admitSessionReference(ctx, plugin, route.Connection, &ref, &route)
	if err != nil {
		return nil, err
	}
	// Asked after closes was read, so that a move that is found after this question is seen by reserveShell.
	if err = c.notMoved(plugin, route.Connection); err != nil {
		return nil, err
	}
	pc := c.getConnectedCtx(admitted, plugin, route.Connection)
	if pc == nil {
		return nil, shellUnavailable()
	}
	labels, err := c.withRemoteShells(nil)
	if err != nil {
		return nil, err
	}
	// reserveShell binds the private ID and registered command. No legacy resource body is sent.
	opts := sdkexec.SessionOptions{
		Params:         r.Params,
		Labels:         labels,
		ID:             "",
		ResourcePlugin: "",
		ResourceKey:    "",
		ResourceData:   nil,
		Reference:      &ref,
		Route:          &route,
		Command:        nil,
		TTY:            true,
	}
	s, err := c.reserveShell(owner, starting, r.ID, pc.Connection, closes, routeCurrent, &opts)
	if err != nil {
		// A move that was found meanwhile says so itself.
		if moved := c.notMoved(plugin, route.Connection); moved != nil {
			return nil, moved
		}
		return nil, err
	}
	context.AfterFunc(s.lifetime, c.tellChanged) // Every end cancels it, also that of a launch that failed.
	return c.launchReservedResourceShell(pc, s, &opts, rootCurrent)
}

// Only the launch needs both the original row witness and the longer-lived route guard.
func (s *resourceShell) revalidateLaunch(ctx context.Context, rootCurrent func(context.Context) error) error {
	if err := rootCurrent(ctx); err != nil {
		return err
	}
	return s.guard(ctx)
}

func (c *controller) launchReservedResourceShell(
	pc *sdktypes.PluginContext, s *resourceShell, opts *sdkexec.SessionOptions, rootCurrent func(context.Context) error,
) (*ResourceShellAttachment, error) {
	caller := pc.Context
	launch, cancel := context.WithCancel(caller)
	stop := context.AfterFunc(s.lifetime, cancel)
	defer func() { stop(); cancel() }()
	pc.Context = launch // the SDK detaches the accepted process from its creation RPC
	var created time.Time
	attempted, published := false, false
	defer func() {
		if published {
			return
		}
		c.dropResourceShell(s)
		if attempted {
			// Even an ambiguous RPC failure can leave the requested private process running.
			// Never clean up an ID supplied by the provider in a mismatched response.
			c.cleanupResourceProcess(s, created)
		}
	}()
	if err := s.revalidateLaunch(launch, rootCurrent); err != nil {
		return nil, err
	}
	pass, err := c.gate.Ask(launch, s.plugin, s.route.Connection, writegate.Session)
	// A move ends the shell's lifetime, which cancels what was asked: the move is why, whatever the gate answered.
	c.mu.RLock()
	moved := s.moved
	c.mu.RUnlock()
	if moved != "" {
		return nil, resourcev2.NewError("CONFLICT", moved)
	}
	if err != nil {
		return nil, err
	}
	// The gate can take a while to answer: the row, the route or the connection may be gone by now.
	if s.lifetime.Err() != nil {
		return nil, c.launchFailure(caller, s, shellUnavailable())
	}
	if err = s.revalidateLaunch(launch, rootCurrent); err != nil {
		return nil, c.launchFailure(caller, s, err)
	}
	attempted = true
	session, err := createProviderSession(pc, pass, s.provider, s.plugin, *opts)
	if err != nil {
		return nil, c.launchFailure(caller, s, err)
	}
	if session == nil || session.ID != s.process || session.CreatedAt.IsZero() || session.Attached {
		return nil, shellUnavailable()
	}
	created = session.CreatedAt
	if s.lifetime.Err() != nil || launch.Err() != nil {
		return nil, c.launchFailure(caller, s, shellUnavailable())
	}
	replay, err := c.attachResourceProcess(pc, s, created)
	if err != nil {
		return nil, c.launchFailure(caller, s, err)
	}
	if err = s.revalidateLaunch(launch, rootCurrent); err != nil {
		return nil, c.launchFailure(caller, s, err)
	}
	c.mu.Lock()
	var shell *ResourceShellIdentity
	if c.resourceShells[s.id] == s && s.lifetime.Err() == nil && c.streams[s.plugin].done == s.stream.done && launch.Err() == nil {
		s.created = created
		shell = s.output.takeShell()
		published = true
	}
	c.mu.Unlock()
	if !published {
		return nil, c.launchFailure(caller, s, shellUnavailable())
	}
	if replay == nil {
		replay = []byte{} // always base64 text on the wire, including an empty replay
	}
	return &ResourceShellAttachment{ID: s.id, Attachment: s.attachment, Replay: replay, Shell: shell}, nil
}

func (c *controller) attachResourceProcess(pc *sdktypes.PluginContext, s *resourceShell, created time.Time) ([]byte, error) {
	c.mu.Lock()
	s.output.accepting = true
	c.mu.Unlock()
	attached, replay, err := s.provider.AttachSession(pc, s.process)
	if sessionGone(err) {
		return nil, errResourceProcessGone
	}
	if err != nil {
		return nil, err
	}
	if !s.sameProcess(attached, created) || !attached.Attached || len(replay) > sdkexec.DefaultOutputBufferSize {
		return nil, shellUnavailable()
	}
	if len(replay) > 0 {
		c.mu.Lock()
		s.output.produced = true
		s.output.reason = nil // an error frame that came before the host had the replay was taken for the end of a shell that wrote nothing
		// The replay is the start of the output. A report that it holds only part of goes back before the frames that came after it, and the reads wait for the rest.
		var ready bool
		if replay, ready = s.output.identify(replay, false); !ready {
			s.output.pending = append(slices.Clone(replay), s.output.pending...)
			replay = []byte{}
		}
		c.mu.Unlock()
	}
	// Attach also succeeds against the SDK's retained output after process exit. Prove the process independently.
	live, err := s.provider.GetSession(pc, s.process)
	if sessionGone(err) {
		return nil, errResourceProcessGone
	}
	if err != nil || !s.sameProcess(live, created) || !live.Attached {
		return nil, shellUnavailable()
	}
	return replay, nil
}

// launchFailure is the error of a launch that failed after the provider had a process for it. A provider that ends the process while the host is still admitting it (the runtime
// refused the command) says why in the frames it sends for the process, so a launch that finds the process gone says why the provider ended it, in the provider's words, and not that
// the session is gone. The SDK drops a process from GetSession BEFORE it sends those frames, so a launch told "gone" waits for them, no longer than the controller's wait. It waits for
// no other cause (a row that is gone says so at once) and not for a shell that wrote: the frames hold no reason for it. The provider's words replace only a loss (see lossOf).
func (c *controller) launchFailure(caller context.Context, s *resourceShell, cause error) error {
	c.mu.Lock()
	wrote := s.output.produced
	c.mu.Unlock()
	if errors.Is(cause, errResourceProcessGone) && !wrote && s.lifetime.Err() == nil {
		c.logger.Debugw(caller, "waiting for the provider to say why a shell ended", "pluginID", s.plugin)
		wait := time.NewTimer(c.endWait())
		defer wait.Stop()
		select {
		case <-s.lifetime.Done():
		case <-caller.Done():
		case <-wait.C:
		}
	}
	c.mu.Lock()
	reason := s.output.reason
	c.mu.Unlock()
	switch {
	case reason != nil && lossOf(cause):
		return shellRefused(reason)
	case errors.Is(cause, errResourceProcessGone):
		return shellUnavailable()
	default:
		return cause
	}
}

// lossOf says whether a launch failed because the shell, or the call that made it, was lost, and not because the host decided against it: the call was cancelled or timed out (the context's
// error in the host's process, the status Canceled or DeadlineExceeded across gRPC), or the process or the session is gone. The provider's account of why it ended the process explains a loss. It
// is no reason for a denial (a refused permission, a retired row), whose own words the person reads: provider text is never shown for a denial class (see apperror.PublicText).
func lossOf(cause error) bool {
	var app *apperror.AppError
	code := status.Code(cause)
	return errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || code == codes.Canceled || code == codes.DeadlineExceeded ||
		errors.Is(cause, errResourceProcessGone) || sessionGone(cause) || (errors.As(cause, &app) && app.Type == apperror.TypeSessionNotFound)
}

// endWait is how long a launch waits for the frames in which a provider says why it ended a process.
func (c *controller) endWait() time.Duration {
	if c.shellEndWait > 0 {
		return c.shellEndWait
	}
	return resourceShellEndWait
}

// shellRefused is the host's account of a shell the provider ended before it started, in the provider's words.
func shellRefused(reason *ResourceShellReason) error {
	title := reason.Title
	if title == "" {
		title = shellRefusedTitle
	}
	return apperror.New(apperror.TypeSessionFailed, http.StatusBadGateway, title, reason.Detail)
}

func (c *controller) reserveShell(
	owner shellOwner, starting *startingShell, id string, connection *sdktypes.Connection, closes uint64, guard func(context.Context) error,
	opts *sdkexec.SessionOptions,
) (*resourceShell, error) {
	plugin := starting.plugin
	process := resourceProcessPrefix + id + "/" + uuid.NewString()
	attachment := uuid.NewString()
	// Reserve before starting the process. The terminals of this machine check this same namespace.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idHeldLocked(id) {
		return nil, terminal.IDInUse(id)
	}
	if c.closes[[2]string{plugin, opts.Route.Connection}] != closes {
		// The shells of the connection were ended since this one was admitted. From here on, that end finds it.
		return nil, resourcev2.NewError("CONFLICT", resource.MovedSentence(*connection))
	}
	if len(c.resourceShells) >= resourceShellLimit {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Too many resource shell attachments.")
	}
	provider, stream, input := c.clients[plugin], c.streams[plugin], c.inChans[plugin]
	if provider == nil || stream.ctx == nil || stream.ctx.Err() != nil || stream.inputLock == nil || input == nil {
		return nil, shellUnavailable()
	}
	address := &opts.Reference.Address
	handler, ok := c.handlerMap[plugin][address.Type]
	if !ok || handler.Plugin != address.Provider || handler.Resource != address.Type || len(handler.DefaultCommand) == 0 {
		return nil, resourcev2.NewError("UNSUPPORTED", "The resource provider did not register a default shell.")
	}
	// Provider metadata defines both the argv and the selector vocabulary. Never interpret a value
	// as an argv, accept an alternate mode, or turn frontend fields into a resource body.
	if len(opts.Params) != len(handler.TargetBuilder.Selectors) {
		return nil, invalidShellRequest()
	}
	for key := range opts.Params {
		if _, registered := handler.TargetBuilder.Selectors[key]; !registered {
			return nil, invalidShellRequest()
		}
	}
	opts.ID, opts.Command = process, handler.DefaultCommand
	wake := make(chan struct{}, 1)
	lifetime, cancel := context.WithCancel(stream.ctx)
	s := &resourceShell{
		id:         id,
		process:    process,
		attachment: attachment,
		owner:      owner,
		plugin:     plugin,
		reference:  *opts.Reference,
		route:      *opts.Route,
		target:     opts.Params[handler.TargetBuilder.LabelSelector],
		connection: connection.Name,
		elsewhere:  resource.MovedSentence(*connection),
		guard:      guard,
		provider:   provider,
		input:      input,
		stream:     stream,
		lifetime:   lifetime,
		cancel:     cancel,
		output: shellOutput{
			wake:      wake,
			pending:   nil,
			reading:   false,
			accepting: false,
			produced:  false,
			final:     "",
			reason:    nil,
			expiry:    nil,
		},
		created: time.Time{},
	}
	c.resourceShells[id] = s // It counts from here on.
	delete(c.starting, starting)
	return s, nil
}

func (s *resourceShell) sameProcess(result *sdkexec.Session, created time.Time) bool {
	return result != nil && result.ID == s.process && !created.IsZero() && result.CreatedAt.Equal(created)
}

func (c *controller) shellFor(owner shellOwner, id, attachment string) *resourceShell {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := c.resourceShells[id]
	if s == nil || s.owner != owner || s.attachment != attachment || s.created.IsZero() || s.lifetime.Err() != nil || c.streams[s.plugin].done != s.stream.done {
		return nil
	}
	return s
}

func (c *controller) checkResourceShell(ctx context.Context, owner shellOwner, id, attachment, encodedRoot string) bool {
	s := c.shellFor(owner, id, attachment)
	if s == nil || s.guard(ctx) != nil {
		return false
	}
	var currentRoot func(context.Context) error
	if encodedRoot != "" {
		var proof resource.ExtensionRootProof
		if len(encodedRoot) > resourceShellRequestLimit || transportjson.Decode(encodedRoot, &proof, id, attachment) != nil ||
			proof.Owner != s.plugin || !s.matchesRoot(proof.Reference, resourcev2.AccessRoute{Connection: proof.Connection}) {
			return false
		}
		sources, ok := c.resourceClient.(resourceShellSources)
		if !ok {
			return false
		}
		ref, route, witness, err := sources.AdmitExtensionRoot(ctx, s.plugin, proof)
		if err != nil || witness == nil || !s.matchesRoot(ref, route) {
			return false
		}
		currentRoot = witness
	}
	// Membership and Get authority never substitute for ordinary exec authorization.
	admitted, err := c.admitSessionReference(ctx, s.plugin, s.route.Connection, &s.reference, &s.route)
	if err != nil {
		return false
	}
	pc := c.getConnectedCtx(admitted, s.plugin, s.route.Connection)
	if pc == nil {
		return false
	}
	live, err := s.provider.GetSession(pc, s.process)
	if currentRoot != nil && currentRoot(ctx) != nil {
		// The captured native witness rechecks the same member revision, reference and route,
		// including Get authorization, after the provider's independent attachment observation.
		return false
	}
	if err != nil || !s.sameProcess(live, s.created) || !live.Attached {
		switch {
		case sessionGone(err):
			c.resourceProcessGone(s)
		case err == nil:
			c.dropResourceShell(s) // different process or attachment: never transfer ownership
		}
		return false
	}
	return s.guard(ctx) == nil && c.shellFor(owner, id, attachment) == s
}

func (s *resourceShell) matchesRoot(ref resourcev2.ResourceReference, route resourcev2.AccessRoute) bool {
	a, b := s.reference.Address, ref.Address
	return route == s.route && a.Provider == b.Provider && a.Authority == b.Authority && a.Type == b.Type &&
		a.ID == b.ID && slices.Equal(a.Scope, b.Scope) && ref.Incarnation != nil && *ref.Incarnation == *s.reference.Incarnation
}

// guardSend is the guard on what the window sends a shell. A connection that has gone takes its shell with it, so the send is answered as to any shell that has ended.
func (s *resourceShell) guardSend(ctx context.Context) error {
	err := s.guard(ctx)
	if resourcev2.ErrorCode(err) == "RESET_REQUIRED" {
		return shellUnavailable()
	}
	return err
}

func (c *controller) writeResourceShell(ctx context.Context, owner shellOwner, id, attachment string, data []byte) error {
	s := c.shellFor(owner, id, attachment)
	if s == nil {
		return shellUnavailable()
	}
	if len(data) == 0 || len(data) > resourceShellInputLimit {
		return invalidShellRequest()
	}
	s.stream.inputLock.RLock()
	defer s.stream.inputLock.RUnlock()
	if s.lifetime.Err() != nil {
		return shellUnavailable()
	}
	if err := s.guardSend(ctx); err != nil {
		return err
	}
	select {
	case <-s.lifetime.Done():
		return shellUnavailable()
	case <-ctx.Done():
		return ctx.Err()
	case s.input <- sdkexec.StreamInput{SessionID: s.process, Data: data}:
		return nil
	}
}

func (c *controller) resizeResourceShell(ctx context.Context, owner shellOwner, id, attachment string, rows, cols uint16) error {
	s := c.shellFor(owner, id, attachment)
	if s == nil {
		return shellUnavailable()
	}
	if rows == 0 || cols == 0 {
		return invalidShellRequest()
	}
	pc := c.getConnectedCtx(ctx, s.plugin, s.route.Connection)
	if pc == nil || s.lifetime.Err() != nil {
		return shellUnavailable()
	}
	if err := s.guardSend(ctx); err != nil {
		return err
	}
	err := s.provider.ResizeSession(pc, s.process, int32(cols), int32(rows))
	if sessionGone(err) {
		// The process ended under the resize: the window is told what any send to an ended shell is told, and the read says how it ended.
		c.resourceProcessGone(s)
		return shellUnavailable()
	}
	return err
}

func (c *controller) closeResourceShell(ctx context.Context, owner shellOwner, id, attachment string) error {
	c.mu.Lock()
	s := c.resourceShells[id]
	if s == nil || s.owner != owner || s.attachment != attachment || s.created.IsZero() {
		c.mu.Unlock()
		return shellUnavailable()
	}
	s.cancel() // fence writes and origin immediately, including while a failed close is retried
	created := s.created
	c.mu.Unlock()
	if err := c.closeResourceProcess(ctx, s, created); err != nil {
		return err
	}
	c.dropResourceShell(s)
	return nil
}

func (c *controller) closeResourceProcess(ctx context.Context, s *resourceShell, created time.Time) error {
	// Closing remains possible after connection loss. This addresses only our process on our
	// captured provider. It does not fetch connection credentials, start a shell, or reattach.
	pc := c.getUnconnectedCtx(ctx, s.plugin)
	live, err := s.provider.GetSession(pc, s.process)
	if sessionGone(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if live == nil || live.ID != s.process || (!created.IsZero() && !s.sameProcess(live, created)) {
		return nil // no longer our process
	}
	err = s.provider.CloseSession(pc, s.process)
	if sessionGone(err) {
		return nil
	}
	return err
}

func (c *controller) cleanupResourceProcess(s *resourceShell, created time.Time) {
	ctx := invocation.HostContext(context.Background())
	if err := c.closeResourceProcess(ctx, s, created); err != nil {
		c.logger.Warnw(ctx, "could not close retired resource shell", "pluginID", s.plugin, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// Drop exactly the retiring attachment. A delayed callback must never release its replacement.
func (c *controller) dropResourceShell(s *resourceShell) {
	c.mu.Lock()
	if c.resourceShells[s.id] == s {
		c.forgetResourceShellLocked(s)
	}
	c.mu.Unlock()
}

func (c *controller) releaseResourceShells(owner shellOwner) {
	c.retireResourceShells(func(s *resourceShell) bool { return s.owner == owner })
}

func (c *controller) endResourceShellStream(plugin string, done <-chan struct{}) {
	c.retireResourceShells(func(s *resourceShell) bool { return s.plugin == plugin && s.stream.done == done })
}

// Cancel attachments before waiting for any provider to close. A pending launch cleans up on
// its own return, even if accepted during retirement. Unexpected stream loss must not orphan a PTY.
func (c *controller) retireResourceShells(retired func(*resourceShell) bool) {
	var shells []*resourceShell
	c.mu.Lock()
	for _, s := range c.resourceShells {
		if retired(s) {
			c.forgetResourceShellLocked(s)
			shells = append(shells, s)
		}
	}
	c.mu.Unlock()
	for _, s := range shells {
		if !s.created.IsZero() {
			c.cleanupResourceProcess(s, s.created)
		}
	}
}

// sessionGone says whether a plugin's answer about a session is that it has no such session. Over gRPC that is
// the status NotFound (the SDK's server sends its SESSION_NOT_FOUND so); a provider in the host's process
// returns the SDK's own error, and a provider that classifies its errors says NOT_FOUND.
func sessionGone(err error) bool {
	if err == nil {
		return false
	}
	return status.Code(err) == codes.NotFound || errors.Is(err, sdkexec.ErrSessionNotFound) || resourcev2.ErrorCode(err) == "NOT_FOUND"
}

// createProviderSession makes the call that opens a shell in a plugin.
func createProviderSession(pctx *sdktypes.PluginContext, pass writegate.Pass, client Provider, plugin string, opts sdkexec.SessionOptions) (*sdkexec.Session, error) {
	if err := pass.Take(plugin, pctx.Connection.ID); err != nil {
		return nil, err
	}
	return client.CreateSession(pctx, opts)
}
