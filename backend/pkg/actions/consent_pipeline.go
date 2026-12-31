package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type providerGenerationKey struct{}

// WithProviderGeneration marks a native provider lifetime with its opaque ID.
func WithProviderGeneration(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, providerGenerationKey{}, id)
}

func humanInvocation(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && request.Principal().Kind() == invocation.KindWindow
}

// localKind says whether a caller of this kind is the host's own or a window's: a call with no relay in front of it.
// Whatever the pipeline refuses an agent session, it refuses every other kind.
func localKind(kind invocation.Kind) bool {
	return kind == invocation.KindHost || kind == invocation.KindWindow
}

// trackedKind says whether a caller of this kind may start an action that the host tracks as an activity: the host's own, a
// window's and an automation's. An agent's run is recorded as the relay's own, and every other kind is refused.
func trackedKind(kind invocation.Kind) bool {
	return localKind(kind) || kind == invocation.KindAutomation
}

// ruledKind says whether the pipeline has a rule for a caller of this kind: the host's, a window's, an automation's or an
// agent's. A plugin's UI and a plugin have none until a phase gives them one.
func ruledKind(kind invocation.Kind) bool {
	return trackedKind(kind) || kind == invocation.KindAgent
}

// askedKind says whether the hub itself puts a question to an approver before it runs an action of a caller of this kind:
// to the person for a window, and to the approver of its grant for an automation. The host's own call is never asked, and an
// agent's was asked by the relay before it reached the hub.
func askedKind(kind invocation.Kind) bool {
	return kind == invocation.KindWindow || kind == invocation.KindAutomation
}

// askedInvocation says whether the caller of an admitted call is of a kind the hub asks.
func askedInvocation(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && askedKind(request.Principal().Kind())
}

// automationRefusal is what an automation is told when its run is refused for what the action is, whoever its approver is.
const automationRefusal = "An automation may run only a finite action that changes its target and is not destructive."

// requireFiniteWrite refuses an automation's run of an action that is not a finite write: a stream, a read, an action that
// opens a view, and a destructive one, whatever the approver of its grant would say, and before the approver is asked. It reads
// the descriptor that the registry resolved and pinned for the run, never what the request says of the action, and it is
// called where every run takes its descriptor, so that no entry point skips it. A caller of any other kind is not held to it.
func requireFiniteWrite(ctx context.Context, descriptor *sdkaction.Descriptor) error {
	request, ok := invocation.FromContext(ctx)
	if !ok || request.Principal().Kind() != invocation.KindAutomation {
		return nil
	}
	if descriptor.Streaming || descriptor.Effect != sdkaction.EffectWrite {
		return resourcev2.NewError(actionForbiddenCode, automationRefusal)
	}
	return nil
}

// requireRuledCaller refuses an admitted caller of a kind with no rule, so that a step which only a window takes is
// never skipped for it, as it is for the host's own call. A call that was never admitted has no kind and is left to the
// admission that refuses it.
func requireRuledCaller(ctx context.Context) error {
	if request, ok := invocation.FromContext(ctx); ok && !ruledKind(request.Principal().Kind()) {
		return resourcev2.NewError(actionForbiddenCode, "Human confirmation requires an admitted window.")
	}
	return nil
}

func watchCancellation(lifetime context.Context, cancel context.CancelFunc) func() bool {
	if lifetime.Err() != nil {
		cancel()
	}
	return context.AfterFunc(lifetime, cancel)
}

// A pending consent owns the cancellation and durable pre-dispatch outcome
// until the native dispatch gate commits it.
type pendingConsent struct {
	hub      *Hub
	lifetime context.Context
	ctx      context.Context
	unlink   func()
	fence    *consentDispatchFence
	done     sync.Once
	// committed is set by commit, under the hub's consent lock: after it, the work was dispatched and nothing withdraws it.
	committed bool
	// refused is set, under the same lock, when the question was answered with anything but a yes (a decline, an expiry, a failure to ask): that answer
	// stands, with its own class, and nothing withdraws it.
	refused bool
	// approved is set by the person's yes: the window takes nothing back after it.
	approved bool
}

type consentDispatchKey struct{}

// The history may outlive the caller. This proof holds no request, context
// or activity row, and shutdown can read it without waiting on a provider.
type consentDispatchFence struct {
	shutdown  <-chan struct{}
	committed atomic.Bool
	outcome   sdkaction.Outcome
}

func (f *consentDispatchFence) revokedOutcome() sdkaction.Outcome {
	select {
	case <-f.shutdown:
		if !f.committed.Load() {
			return f.outcome
		}
	default:
	}
	return ""
}

func (f *consentDispatchFence) commit() {
	if f != nil {
		f.committed.Store(true)
	}
}

// Membership is installed during synchronous batch recording, before any
// child can dispatch. History only retains the fence for its own child.
type batchDispatchFences struct {
	shutdown <-chan struct{}
	children map[string]*consentDispatchFence
}

func revokedRunOutcome(ctx context.Context, runID string) func() sdkaction.Outcome {
	switch fences := ctx.Value(consentDispatchKey{}).(type) {
	case *consentDispatchFence:
		return fences.revokedOutcome
	case *batchDispatchFences:
		fence := &consentDispatchFence{shutdown: fences.shutdown, committed: atomic.Bool{}, outcome: runOutcomeSkipped}
		fences.children[runID] = fence
		return fence.revokedOutcome
	default:
		return nil
	}
}

func (h *Hub) hasRunHistory() bool {
	recorder, ok := h.recorder.(*nativeRecorder)
	return ok && recorder.history != nil
}

func (p *pendingConsent) recordingContext(ctx context.Context, outcome sdkaction.Outcome) context.Context {
	if !p.hub.hasRunHistory() {
		return ctx
	}
	p.fence = &consentDispatchFence{shutdown: p.hub.consentLifetime.Done(), committed: atomic.Bool{}, outcome: outcome}
	return context.WithValue(ctx, consentDispatchKey{}, p.fence)
}

func (h *Hub) beginConsent(ctx, lifetime context.Context) (*pendingConsent, error) {
	h.consentMu.Lock()
	if err := h.consentLifetime.Err(); err != nil {
		h.consentMu.Unlock()
		return nil, err
	}
	h.pendingConsent.Add(1)
	h.consentMu.Unlock()

	wait, unlink, _ := h.consentContext(ctx, lifetime)
	return &pendingConsent{hub: h, lifetime: lifetime, ctx: wait, unlink: unlink, fence: nil, done: sync.Once{}, committed: false, refused: false, approved: false}, nil
}

// errWindowClosed is why a question ended whose window closed.
var errWindowClosed = errors.New("the window that asked was closed")

// The last result stops it ending with the window, and nothing else of it.
func (h *Hub) consentContext(ctx, lifetime context.Context) (context.Context, func(), func() bool) {
	wait, end := context.WithCancelCause(ctx)
	cancel := func() { end(nil) }
	stopLifetime := watchCancellation(lifetime, func() { end(context.Cause(lifetime)) })
	stopWindow := watchCancellation(invocation.WindowLifetime(ctx), func() { end(errWindowClosed) })
	stopHub := watchCancellation(h.consentLifetime, cancel)
	return wait, func() {
		stopLifetime()
		stopWindow()
		stopHub()
		cancel()
	}, stopWindow
}

func (p *pendingConsent) end() {
	if p != nil {
		p.done.Do(func() {
			p.unlink()
			p.hub.pendingConsent.Done()
		})
	}
}

// Acknowledging a tracked unary launch ends the request lifetime, but the
// window, provider and controller still own any pre-dispatch validation.
func (p *pendingConsent) detachCaller() error {
	if p == nil {
		return nil
	}
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if err := p.hub.consentLifetime.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	wait, unlink, _ := p.hub.consentContext(context.WithoutCancel(p.ctx), p.lifetime)
	p.unlink()
	p.ctx, p.unlink = wait, unlink
	return wait.Err()
}

func (p *pendingConsent) commit() error {
	if p == nil {
		return nil
	}
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if err := p.hub.consentLifetime.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	// Shutdown holds the same lock when it revokes consent. A committed
	// gate cannot be reported as undispatched even if observation stops.
	p.fence.commit()
	p.committed = true
	p.end()
	return nil
}

// answered marks the question answered: the answer stands, and a withdrawal after it withdraws nothing.
func (p *pendingConsent) answered(yes bool) {
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	p.approved = p.approved || yes
	p.refused = p.refused || !yes
}

// withdraw revokes the question and the work it gates, unless it was answered or the work committed: it says whether it withdrew. It takes the lock
// that commit takes, so the work is either committed or withdrawn, never both.
func (p *pendingConsent) withdraw() bool {
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if p.committed || p.refused || p.approved {
		return false
	}
	p.unlink()
	return true
}

// askApprover puts a question to whoever answers for the admitted caller. The caller never fills in who asks: the kind, the session
// and the grant come from the principal the host admitted, and the broker sends the question of an automation to the approver of
// its grant and every other to the person's.
func (h *Hub) askApprover(ctx context.Context, confirmation access.Confirmation) error {
	return h.askSeated(ctx, nil, confirmation)
}

type questionRecordingKey struct{}

// askingAbout names the record of the run that a question asked with the context is about.
func askingAbout(ctx context.Context, recording Recording) context.Context {
	if recording == nil {
		return ctx
	}
	return context.WithValue(ctx, questionRecordingKey{}, recording)
}

// markAsking says in the record of the run which question of it is open, and its turn in the line, until the answer it returns is called.
func markAsking(ctx context.Context, question string, turn uint64) func() {
	recording, ok := ctx.Value(questionRecordingKey{}).(interface {
		setAsking(question string, turn uint64)
	})
	if run := agentRunFromContext(ctx); !ok && run != nil {
		recording, ok = run, true
	}
	if !ok {
		return func() {}
	}
	recording.setAsking(question, turn)
	return func() { recording.setAsking("", 0) }
}

// openQuestion says in the record of a run that it asks, in the line and before the person. The asker ends it when it has its answer or gives up, and the window may let go
// of the question later than that, or only then get to it.
type openQuestion struct {
	// turn is the question's place in the line: the lowest goes first. Its owner sets it.
	turn     uint64
	mu       sync.Mutex
	ended    bool
	answered func()
}

func (q *openQuestion) begin(ctx context.Context, question string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.ended {
		q.answered = markAsking(ctx, question, q.turn)
	}
}

func (q *openQuestion) end() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ended = true
	if q.answered != nil {
		q.answered()
	}
}

// reserveQuestion takes the place of the caller's question before the work it is about is prepared, or says why none can be asked.
func (h *Hub) reserveQuestion(ctx context.Context) (*seat, error) {
	request, _ := invocation.FromContext(ctx)
	place, reason := h.broker.reserve(ctx, string(request.Principal().Kind()), request.Principal().Holder())
	if reason != "" {
		return nil, consentRefusal(reason)
	}
	return place, nil
}

// askSeated is askApprover in a place already held for the question; nil takes one now.
func (h *Hub) askSeated(ctx context.Context, place *seat, confirmation access.Confirmation) error {
	if err := h.completeQuestion(ctx, &confirmation); err != nil {
		return err
	}

	var approved bool
	var reason string
	if place == nil {
		approved, reason = h.broker.Ask(ctx, confirmation)
	} else {
		approved, reason = h.broker.askIn(ctx, place, confirmation)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if approved {
		return heedCall(ctx)
	}
	return consentRefusal(reason)
}

// completeQuestion says in a question whose it is, and cleans what it names.
func (h *Hub) completeQuestion(ctx context.Context, confirmation *access.Confirmation) error {
	request, _ := invocation.FromContext(ctx)
	principal := request.Principal()
	confirmation.Kind = string(principal.Kind())
	confirmation.SessionID = principal.Owner()
	confirmation.InvocationID = request.ID()
	confirmation.GrantID, _, _ = principal.Grant()
	return h.cleanSubject(confirmation)
}

// expiredConfirmationError is the error of a question that nobody answered in time. It is a TIMEOUT to every caller that reads only the class; a page's run tells it
// from a deadline of the host's own work by its type, since the person's silence is the person's answer and the host's slowness is not.
type expiredConfirmationError struct{ error }

func (e expiredConfirmationError) Unwrap() error { return e.error }

// heldBackConfirmationError is the error of a page's question that was not put to the person (confirmationPaused). It is a DECLINED to every caller that reads only
// the class; the record says that nobody was asked.
type heldBackConfirmationError struct{ error }

func (e heldBackConfirmationError) Unwrap() error { return e.error }

// consentRefusal is the error a question that was not approved ends its run with, by the reason the broker gives.
func consentRefusal(reason string) error {
	switch reason {
	case confirmationDenied:
		return resourcev2.NewError(actionDeclinedCode, hostactivity.QuestionDeclined)
	case confirmationPaused:
		return heldBackConfirmationError{resourcev2.NewError(actionDeclinedCode, "The request was not approved.")}
	case confirmationCancelled:
		return context.Canceled
	case confirmationTimedOut:
		return expiredConfirmationError{resourcev2.NewError("TIMEOUT", hostactivity.QuestionExpired)}
	case confirmationUnseen:
		return resourcev2.NewError("RESOURCE_LIMIT", "The confirmation was not shown in time.")
	case confirmationChanged:
		return resourcev2.NewError("CONFLICT", "What was asked about has changed. Nothing was run.")
	case confirmationBusy:
		return resourcev2.NewError("RESOURCE_LIMIT", "Too many confirmations are waiting.")
	case confirmationInternal:
		return resourcev2.NewError("INTERNAL", "The confirmation does not match its caller.")
	default:
		return apperror.ConfirmationUnavailable()
	}
}

const subjectLabelRunes = 128

// pluginSubjectKind is what a question calls a plugin that an action is of.
const pluginSubjectKind = "Plugin"

func (h *Hub) cleanSubject(confirmation *access.Confirmation) error {
	subject := confirmation.Subject
	if subject == nil {
		return nil
	}
	if h.pluginNames != nil && subject.Kind == pluginSubjectKind && subject.Name == confirmation.PluginID && isOfPlugin(confirmation.Target) {
		if name, shown := apperror.PublicText(h.pluginNames(confirmation.PluginID), subjectLabelRunes); shown {
			subject.Name = name
		}
	}
	// Do not shorten an admitted identifier the person may need to type.
	const maxIdentityBytes = 4096
	if len(subject.Name) > maxIdentityBytes || len(subject.Kind) > maxIdentityBytes || len(subject.Meta) > maxIdentityBytes {
		return resourcev2.NewError("INVALID_REQUEST", "The confirmation target is too long.")
	}
	subject.Name = apperror.SpelledDisplayText(subject.Name)
	if subject.Name == "" {
		return resourcev2.NewError("INVALID_REQUEST", "The confirmation target cannot be displayed safely.")
	}
	subject.Kind = consentName(subject.Kind, maxIdentityBytes)
	meta := apperror.SpelledDisplayText(subject.Meta)
	if meta == "" && subject.Meta != "" {
		return resourcev2.NewError("INVALID_REQUEST", "The confirmation target cannot be displayed safely.")
	}
	subject.Meta = meta
	// A command's connection is not the asking plugin's: its subject names it already, where it has one.
	if confirmation.ConnectionID == "" || confirmation.Stage == "command" {
		return nil
	}
	owner := confirmation.PluginID
	if confirmation.Borrowed != nil {
		owner = confirmation.Borrowed.OwnerID
	}
	subject.Meta, confirmation.ShowConnectionID = h.connectionLabel(owner, confirmation.ConnectionID)
	if confirmation.Borrowed != nil {
		// The person knows the lent connection by its name, which is then the subject.
		subject.Name = subject.Meta
	}
	return nil
}

// connectionLabel is a connection as a question says it, and whether its id must stand beside that ([ConnectionLabel]).
func (h *Hub) connectionLabel(plugin, connection string) (string, bool) {
	names, ok := h.host.(interface {
		ConsentConnectionLabel(plugin, connection string) (string, bool)
	})
	if !ok {
		return connection, true
	}
	return names.ConsentConnectionLabel(plugin, connection)
}

// namedConnection is connectionLabel as one text, with the id behind a name that does not say which connection it is.
func (h *Hub) namedConnection(plugin, connection string) string {
	label, showID := h.connectionLabel(plugin, connection)
	if showID && label != connection {
		label += " (" + connection + ")"
	}
	return label
}

// shownTypeName is the name of a type as a question says it.
func shownTypeName(typ *resourcev2.ResourceType) string {
	name, _ := apperror.PublicText(typ.DisplayName, subjectLabelRunes)
	return name
}

// SharedTypeNames are the ids of the types that a question shows under the name of another of them.
func SharedTypeNames(types []resourcev2.ResourceType) map[string]bool {
	first := make(map[string]string, len(types))
	shared := make(map[string]bool)
	for i := range types {
		name := shownTypeName(&types[i])
		if other, taken := first[name]; taken {
			shared[other], shared[types[i].Type] = true, true
		} else {
			first[name] = types[i].Type
		}
	}
	return shared
}

// NameTypeTarget says which type a question is about, where its target is a type and no object of it. shared says that another type has the name ([SharedTypeNames]):
// the question then says the id beside it.
func NameTypeTarget(confirmation *access.Confirmation, typ *resourcev2.ResourceType, shared bool) {
	if confirmation.Target.Object != "" || confirmation.Target.ResourceType == "" {
		return
	}
	name := shownTypeName(typ)
	about := &access.TypeTarget{Name: name, ID: "", IDDimension: ""}
	// A type with no name to show is called by its id already.
	if shared && name != "" {
		about.ID = typ.Type
	}
	about.IDDimension = IDDimension(typ)
	confirmation.TypeTarget = about
	if confirmation.Subject != nil {
		confirmation.Subject.Kind = "Type"
		if name != "" {
			confirmation.Subject.Name = name
		}
	}
}

// IDDimension is the dimension of a list's scope that selects one object of the type by its id, or empty.
func IDDimension(typ *resourcev2.ResourceType) string {
	for _, dimension := range typ.QueryDimensions {
		if dimension.SelectsID {
			return dimension.Name
		}
	}
	return ""
}

// isOfPlugin says whether a question is about the plugin itself: no connection, type or object is its target.
func isOfPlugin(target invocation.Target) bool {
	return target.Connection == "" && target.ResourceType == "" && target.Object == ""
}

func resourceSubject(target invocation.Target, displayName string, count int) *access.Subject {
	kind, ok := apperror.PublicText(displayName, subjectLabelRunes)
	many := fmt.Sprintf("%d resources", count)
	if ok {
		many = counted(strconv.Itoa(count), kind)
	} else {
		kind = target.ResourceType
	}
	name := target.Object
	switch {
	case count > 1:
		name = many
	case name != "":
	case target.ResourceType != "":
		name = target.ResourceType
	case target.Connection != "":
		name, kind = target.Connection, "Connection"
	default:
		name, kind = target.Provider, pluginSubjectKind
	}
	return &access.Subject{Name: name, Kind: kind, Meta: target.Connection}
}

func humanConfirmation(target invocation.Target, generation, digest, arguments string, revision uint64, effect sdkaction.Effect, text sdkaction.Confirmation, incarnation *string) access.Confirmation {
	var instance string
	if incarnation != nil {
		instance = *incarnation
	}
	return access.Confirmation{
		ID: "", MCPName: "", PluginID: target.Provider, PluginName: "", ConnectionID: target.Connection, ConnectionName: "",
		ArgumentsJSON: arguments, RequestedAt: time.Time{}, Kind: "", CredentialID: "", SessionID: "", InvocationID: "",
		Target: target, PolicyRevision: 0, CatalogRevision: revision,
		Title: text.Title, Message: text.Message, Label: text.Label, Effect: string(effect), DescriptorDigest: digest, Generation: generation,
		Stage: "exact", ProviderDeclared: false, Incarnation: instance, GrantID: "", Subject: nil, Origin: nil, Context: nil, DependentCounts: nil, LinkedEvidence: nil, Parameters: nil,
	}
}

type actionConsentArguments struct {
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	TypeTarget *resourcev2.TypeActionTarget  `json:"typeTarget,omitempty"`
	Input      resourcev2.Value              `json:"input"`
}

func actionConfirmation(action *preparedAction, target invocation.Target, revision uint64) (access.Confirmation, error) {
	request := &action.Request
	descriptor := request.ExpectedDescriptor
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	if err != nil {
		return access.Confirmation{}, actionProtocolError("The admitted action cannot be confirmed.")
	}
	display := actionConsentArguments{Reference: nil, TypeTarget: request.TypeTarget, Input: request.Input}
	if descriptor.Scope == sdkaction.ScopeInstance {
		display.Reference = &request.Reference
	}
	arguments, err := json.Marshal(display)
	if err != nil {
		return access.Confirmation{}, resourcev2.NewError("INVALID_REQUEST", "The action arguments cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: descriptor.Label, Message: descriptor.Description, Label: "Continue"}
	var title []access.TitlePart
	if confirmation := descriptor.Confirmation; confirmation != nil {
		text = *confirmation
		if title, err = questionTitle(descriptor, target.Object, request.Input); err != nil {
			return access.Confirmation{}, err
		}
		text.Message = strings.ReplaceAll(text.Message, namePlaceholder, target.Object)
	}
	generation, _ := action.source.Lifetime.Value(providerGenerationKey{}).(string)
	confirmation := humanConfirmation(target, generation, digest, string(arguments), revision, descriptor.Effect, text, request.Reference.Incarnation)
	confirmation.Subject = resourceSubject(target, action.Type.DisplayName, 1)
	NameTypeTarget(&confirmation, &action.Type, action.TypeNameShared())
	if title != nil {
		setTitle(&confirmation, title)
	}
	confirmation.ProviderDeclared = true
	if confirmation.Parameters, err = QuestionParameters(descriptor, request.Input); err != nil {
		return access.Confirmation{}, err
	}
	return confirmation, nil
}

// admitCaller refuses a caller that no rule covers, and an agent's fix run. A fix run is held to the revision of the preview that was
// approved. The relay asks a person before the hub takes a preview, so an agent's approval is of no revision: its run with an origin is
// refused until C8 takes the pinned preview BEFORE the relay asks.
func admitCaller(ctx context.Context) error {
	if err := requireRuledCaller(ctx); err != nil {
		return err
	}
	if request, _ := invocation.FromContext(ctx); originOf(ctx) != nil && request.Principal().Kind() == invocation.KindAgent {
		return resourcev2.NewError("FORBIDDEN", "An agent cannot run a fix yet: its approval is not of a previewed object.")
	}
	return nil
}

//nolint:gocognit // The steps of one admission are read in the order they run.
func (h *Hub) admitExecution(lifetime context.Context, plugin string, action *preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, pending *actionReservation) (Recording, error) {
	original := action.Context
	ctx := original
	var err error
	if err = admitCaller(ctx); err != nil {
		return nil, err
	}
	// Before any question, record or dispatch: a person is not asked to confirm what the provider
	// says their credential cannot do. The answer only ever refuses; it never skips a step below.
	if err = h.checkProviderAccess(ctx, plugin, action); err != nil {
		return nil, err
	}
	who := h.whoIsAsked(ctx, action.Request.ExpectedDescriptor)
	yes, kept := h.readYesKeyOf(ctx, plugin, action)
	if who == askApart && kept && h.readStands(ctx, yes) {
		who = askNobody
	}
	// A yes to a question about another connection than the one the action would now run on is asked again.
	if asked, _ := ctx.Value(askedStampKey{}).(string); who == askNobody && asked != "" {
		if stamp, stampErr := sourceStamp(ctx, action.source); stampErr == nil && stampKey(stamp, &action.Request) != asked {
			who = askWindow
		}
	}
	if who == askWindow {
		if err = h.askInWindow(ctx, plugin, action); err != nil {
			return nil, err
		}
		// What the small dialog cannot list whole is asked apart.
		who = askApart
	}
	ask := who == askApart
	// The person's yes came with the call: the window takes nothing back after it, as after a yes given to a question.
	// A call that ended before the yes was read has withdrawn it.
	if !ask && approvedCall(ctx) {
		if err = keepWrite(ctx, *action); err != nil {
			return nil, err
		}
	}
	origin := originOf(ctx)
	if ask || origin != nil {
		action.consent, err = h.beginConsent(ctx, lifetime)
		if err != nil {
			return nil, err
		}
		ctx = action.consent.ctx
	}
	var fix *fixRun
	if origin != nil {
		fix, err = h.prepareFix(ctx, plugin, action, origin)
		if err != nil {
			defer action.consent.end()
			if lostPreviewReply(err) {
				// A VALUE may be a write. Record the observation even if the
				// request has since been revoked; this path cannot dispatch.
				return h.recordLostPreview(ctx, plugin, action, presentation, parentID, err), err
			}
			return nil, err
		}
	}
	var recording Recording
	if action.writes() {
		// A run on a borrowed connection keeps its label: the window knows such a run, which pins no action, by its title.
		if ask && loanOf(ctx) == nil {
			caller, _ := invocation.FromContext(ctx)
			if title := questionRecordTitle(action.Request.ExpectedDescriptor, caller.Target().Object, action.Request.Input); title != "" {
				named := actionRecordPresentation(&action.Request)
				if presentation != nil {
					named = *presentation
				}
				named.Title = title
				presentation = &named
			}
		}
		// The record of a change that no window apart was asked about says where the yes came from.
		if said := saidYes(ctx); !ask && said != "" {
			named := actionRecordPresentation(&action.Request)
			if presentation != nil {
				named = *presentation
			}
			named.Message = said
			presentation = &named
		}
		recordCtx := ctx
		if action.consent != nil {
			recordCtx = action.consent.recordingContext(ctx, sdkaction.OutcomeCancelled)
		}
		recording, err = h.beginRecording(recordCtx, plugin, action, presentation, parentID, pending)
		if err != nil {
			action.consent.end()
			return nil, err
		}
	}
	if ask {
		shown := action.observation.key.stamp.Revision
		asking := askingAbout(ctx, recording)
		if kept {
			asking = h.withEarlierReadYes(asking, plugin, yes, action)
		}
		err = h.approveAction(asking, plugin, action, fix)
		// Refresh can replace the plan. Execution still owns the original context
		// and catalog pin, not the revocable pre-dispatch approval lifetime.
		action.Context = original
		if now := action.observation.key.stamp.Revision; now != shown {
			action.Context = catalogContext(original, action.Request.Route, now)
		}
	}
	// What the run was bound to is looked at again after the approval, with no lock held; its refusal is one of the run.
	if err == nil && fix != nil && fix.fence != nil {
		if err = h.runHook(ctx, action.Request.Action, fix.fence); err != nil && ctx.Err() == nil {
			denyRecording(recording, nil)
			action.consent.end()
			return recording, err
		}
	}
	if err == nil && fix != nil {
		err = h.recheckFix(ctx, plugin, action, fix, recording)
		if resourcev2.ErrorCode(err) == "CONFLICT" {
			denyRecording(recording, nil)
			action.consent.end()
			return recording, err
		}
	}
	if err == nil && fix != nil && fix.final != nil {
		if err = h.runHook(ctx, action.Request.Action, fix.final); err != nil && ctx.Err() == nil {
			denyRecording(recording, nil)
			action.consent.end()
			return recording, err
		}
	}
	if err != nil {
		recordPredispatchFailure(ctx, recording, err)
		action.consent.end()
	}
	return recording, err
}

// actionQuestion is what the person is asked about an action, as it is now.
func (h *Hub) actionQuestion(ctx context.Context, plugin string, action *preparedAction, fix *fixRun, stamp Stamp) (access.Confirmation, error) {
	request, _ := invocation.FromContext(ctx)
	confirmation, err := actionConfirmation(action, request.Target(), stamp.Changes)
	if err != nil {
		return access.Confirmation{}, err
	}
	confirmation.PageOf = pageOf(ctx, request.Target())
	if _, kept := h.readYesKeyOf(ctx, plugin, action); kept && h.recorder != nil {
		confirmation.Facts = readYesFacts(request.Target().Object)
	}
	if lent := loanOf(ctx); lent != nil {
		confirmation.Borrowed = new(lent.plugins)
		if confirmation.Borrowed.Given = confirmation.Parameters; confirmation.Borrowed.Given == nil {
			if confirmation.Borrowed.Given, err = givenParameters(action.Request.Input); err != nil {
				return access.Confirmation{}, err
			}
		}
		confirmation.Parameters = nil
	}
	if fix != nil {
		confirmation.Origin = new(*originOf(ctx))
		confirmation.Context = &fix.reason
	}
	if asksDependents(ctx, action.Request.ExpectedDescriptor) {
		evidence := h.Evidence(ctx, plugin, action.Request.Route, action.Request.Reference)
		confirmation.DependentCounts, confirmation.LinkedEvidence = &evidence.Counts, evidence.Linked
	}
	return confirmation, nil
}

func (h *Hub) approveAction(ctx context.Context, plugin string, action *preparedAction, fix *fixRun) error {
	stamp, err := sourceStamp(ctx, action.source)
	if err != nil {
		return err
	}
	if err = h.checkStart(ctx, plugin, *action); err != nil {
		return err
	}
	if err = action.observation.checkAgainst(action.observation, action.Request.Action); err != nil {
		return err
	}
	confirmation, err := h.actionQuestion(ctx, plugin, action, fix, stamp)
	if err != nil {
		return err
	}
	ctx = withFreshQuestion(ctx, func(ctx context.Context) (access.Confirmation, error) {
		// A yes is held to the source as it was first shown.
		current, readErr := sourceStamp(ctx, action.source)
		if readErr != nil {
			return access.Confirmation{}, readErr
		}
		if stampKey(current, &action.Request) != stampKey(stamp, &action.Request) {
			return access.Confirmation{}, errRegistryChanged
		}
		fresh, readErr := h.actionQuestion(ctx, plugin, action, fix, stamp)
		if readErr == nil {
			readErr = h.completeQuestion(ctx, &fresh)
		}
		return fresh, readErr
	})
	if err = h.askApprover(ctx, confirmation); err != nil {
		return err
	}
	if err = keepWrite(ctx, *action); err != nil {
		return err
	}
	if err = recheckActionPolicy(ctx); err != nil {
		return err
	}
	return h.refreshApprovedAction(ctx, plugin, action, stamp)
}

// askInWindow puts an action's question to the window: what a confirmation apart would say, with nothing run and nothing recorded.
func (h *Hub) askInWindow(ctx context.Context, plugin string, action *preparedAction) error {
	stamp, err := sourceStamp(ctx, action.source)
	if err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	confirmation, err := actionConfirmation(action, request.Target(), stamp.Changes)
	if err != nil {
		return err
	}
	if action.Request.ExpectedDescriptor.Confirmation == nil && request.Target().Object != "" {
		confirmation.Title += " " + request.Target().Object + "?"
		confirmation.Label = action.Request.ExpectedDescriptor.Label
	}
	if asksDependents(ctx, action.Request.ExpectedDescriptor) {
		counting, stop := dialogCountingContext(ctx)
		defer stop()
		evidence := h.Evidence(counting, plugin, action.Request.Route, action.Request.Reference)
		confirmation.DependentCounts = &evidence.Counts
	}
	// The catalog names the type of what is changed; a dependent of another type is a resource.
	if _, whole := showable(&confirmation); !whole {
		return nil
	}
	if slot, ok := ctx.Value(questionSlotKey{}).(*questionSlot); ok {
		slot.stamp = stampKey(stamp, &action.Request)
	}
	return putToWindow(ctx, &confirmation, func(id string) string {
		if id == action.Type.Type {
			return action.Type.DisplayName
		}
		return ""
	})
}

type batchRecorder interface {
	beginBatch(context.Context, string, string, []resourcev2.ActionRequest, func() error) (Recording, []Recording, error)
}

// batchApproval is issued only after the native approver approves. Its pending
// context owns the original caller; its run context retains the window and native
// generation, and can be cancelled only by their retirement or the owner task.
type batchApproval struct {
	hub      *Hub
	lifetime context.Context
	pending  *pendingConsent
	parent   Recording
	ctx      context.Context
	runCtx   context.Context
	// leaveWindow stops the run of the whole batch ending with its window.
	leaveWindow func() bool
	batch       *countedBatch
	principal   invocation.Principal
	target      invocation.Target
	fences      *batchDispatchFences
	cleanup     func()
	release     func()
	done        sync.Once
}

// batchRecordTitle calls the record of a batch by what is done, as its question does not: "Restart 10 Deployments". One object keeps the words of its question, which name it.
func batchRecordTitle(confirmation access.Confirmation, first *resourcev2.ActionRequest, count int) string {
	// A plan's subject is its connection: its record is named by the objects it writes.
	if p := confirmation.Planned; p != nil && len(p.Targets) == count {
		return plannedRecordTitle(actionRecordTitle(first), p.Targets)
	}
	if count == 1 {
		return strings.TrimSuffix(confirmation.Title, "?")
	}
	verb := actionRecordTitle(first)
	if first.Action == DeleteActionID {
		verb = deleteLabel
	}
	// A type without a name of its own is subjected by its identifier (`resourceSubject`), which is no word for it.
	if s := confirmation.Subject; s != nil && s.Kind != "" && s.Kind != confirmation.Target.ResourceType {
		return verb + " " + counted(strconv.Itoa(count), s.Kind)
	}
	return fmt.Sprintf("%s %d objects", verb, count)
}

func plannedRecordTitle(verb string, targets []access.PlannedTarget) string {
	kind := targets[0].Kind
	if len(targets) == 1 {
		return verb + " " + kind + " " + visibleText(targets[0].ID)
	}
	if slices.ContainsFunc(targets, func(t access.PlannedTarget) bool { return t.Kind != kind }) {
		return fmt.Sprintf("%s %d objects", verb, len(targets))
	}
	return verb + " " + counted(strconv.Itoa(len(targets)), kind)
}

// confirmBatch atomically records the parent and its immutable membership
// before presenting one private native confirmation shared by action and delete.
func (h *Hub) confirmBatch(ctx, lifetime context.Context, confirmation access.Confirmation, requests []resourcev2.ActionRequest, cancel func() error) (Recording, []Recording, *batchApproval, error) {
	if len(requests) == 0 {
		return nil, nil, nil, resourcev2.NewError("INVALID_REQUEST", "A batch must name at least one resource.")
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || request.Principal().Kind() != invocation.KindWindow {
		return nil, nil, nil, resourcev2.NewError("FORBIDDEN", "Batch confirmation requires an admitted native window.")
	}
	if originOf(ctx) != nil {
		return nil, nil, nil, resourcev2.NewError("INVALID_REQUEST", "A batch cannot have a run origin.")
	}
	target := request.Target()
	if confirmation.Target.Provider != target.Provider || confirmation.Target.Connection != target.Connection ||
		confirmation.Target.ResourceType != target.ResourceType {
		return nil, nil, nil, resourcev2.NewError("FORBIDDEN", "The batch does not match the admitted invocation.")
	}
	if !approved(ctx) {
		ctx = invocation.Unconfirmed(ctx) // It is asked now.
	}
	batch := &countedBatch{run: nil, answered: func() {}, stopped: atomic.Bool{}, gentle: atomic.Pointer[func()]{}, cut: nil, last: atomic.Bool{}}
	ctx = h.withTraceStageFilter(context.WithValue(ctx, countedBatchKey{}, batch))
	if err := recheckActionPolicy(ctx); err != nil {
		return nil, nil, nil, err
	}
	owner := ""
	if lent := loanOf(ctx); lent != nil {
		owner = lent.record.owner
	}
	if err := h.runs.refuses(target.Provider, owner, target.Connection); err != nil {
		return nil, nil, nil, err
	}
	recorder, ok := h.recorder.(batchRecorder)
	if !ok {
		return nil, nil, nil, missingRecorder()
	}

	// Build the owner lifetime now so the same cancellation callback covers
	// both the pending question and the admitted batch. No provider work uses
	// it before commit consumes the still-live caller-bound gate.
	runCtx, stopRun, leaveWindow := h.consentContext(context.WithoutCancel(ctx), lifetime)
	pending, err := h.beginConsent(ctx, runCtx)
	if err != nil {
		stopRun()
		return nil, nil, nil, err
	}
	batch.cut = stopRun
	wait, stopWait := context.WithTimeout(pending.ctx, confirmationTimeout)
	approval := &batchApproval{
		hub: h, lifetime: lifetime, pending: pending, parent: nil, ctx: wait, runCtx: runCtx, leaveWindow: leaveWindow, batch: batch,
		principal: request.Principal(), target: target, fences: nil,
		cleanup: func() {
			batch.answered()
			pending.end()
			stopWait()
			stopRun()
		},
		release: nil, done: sync.Once{},
	}
	requestCancel := func() error {
		batch.stop()
		if cancel != nil {
			return cancel()
		}
		return nil
	}
	if !validActionRecordTitle(confirmation.Title) {
		confirmation.Title = actionRecordTitle(&requests[0])
	}
	recordCtx := wait
	if h.hasRunHistory() {
		approval.fences = &batchDispatchFences{
			shutdown: h.consentLifetime.Done(), children: make(map[string]*consentDispatchFence, len(requests)),
		}
		recordCtx = context.WithValue(wait, consentDispatchKey{}, approval.fences)
	}
	// A closed window's caller has a record only where its yes stands.
	if err = recheckActionPolicy(recordCtx); err != nil {
		approval.end()
		return nil, nil, nil, err
	}
	parent, children, err := recorder.beginBatch(recordCtx, target.Provider, batchRecordTitle(confirmation, &requests[0], len(requests)), requests, requestCancel)
	if err != nil {
		approval.end()
		return nil, nil, nil, err
	}
	approval.parent, approval.ctx = parent, askingAbout(wait, parent)
	// The person's yes to the window's dialog was for this batch: nothing is asked apart. An approval with no yes is the approver's.
	if !approved(ctx) {
		err = h.askApprover(approval.ctx, confirmation)
	}
	if err == nil {
		// Before what the yes rests on is read again, which an end would cut without a question.
		descriptor := requests[0].ExpectedDescriptor
		err = batch.count(approval.ctx, h, target.Provider, cmp.Or(owner, ownerOf(descriptor)), parent.Current().Presentation.Title, parent)
	}
	if err != nil {
		finishBatchRefusal(wait, parent, children, err)
		approval.end()
		return parent, children, nil, err
	}
	if err = KeepRunning(approval.ctx); err != nil {
		finishBatchRefusal(wait, parent, children, err)
		approval.end()
		return parent, children, nil, err
	}
	return parent, children, approval, nil
}

func (a *batchApproval) checkOwner(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.runCtx.Err(); err != nil {
		return err
	}
	// The batch hears of a press's Stop a moment after the press does.
	if a.batch.stopped.Load() || PressStopped(ctx) {
		return context.Canceled
	}
	if err := a.hub.consentLifetime.Err(); err != nil {
		return err
	}
	if err := a.lifetime.Err(); err != nil {
		return err
	}
	if err := invocation.WindowLifetime(ctx).Err(); err != nil {
		return err
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || request.Principal() != a.principal {
		return resourcev2.NewError("FORBIDDEN", "Batch approval belongs to a different invocation owner.")
	}
	target := request.Target()
	if target.Provider != a.target.Provider || target.Connection != a.target.Connection || target.ResourceType != a.target.ResourceType {
		return resourcev2.NewError("FORBIDDEN", "Batch approval does not cover this target.")
	}
	return nil
}

func (a *batchApproval) check(ctx context.Context) error {
	if err := a.checkOwner(ctx); err != nil {
		return err
	}
	return recheckActionPolicy(ctx)
}

// commit must follow a recheck of the whole set. Parent task cancellation
// remains effective even after the request can no longer revoke admission.
func (a *batchApproval) commit() (context.Context, error) {
	if err := a.check(a.ctx); err != nil {
		return nil, err
	}
	a.hub.consentMu.Lock()
	defer a.hub.consentMu.Unlock()
	if err := a.checkOwner(a.ctx); err != nil {
		return nil, err
	}
	// What is sent runs to its end though the window closes. What is not sent is refused by checkOwner, but for a batch that outlives its window.
	a.leaveWindow()
	a.hub.activeBatches.Add(1)
	a.release = a.hub.activeBatches.Done
	a.pending.end()
	return a.runCtx, nil
}

// outliveWindow has the batch go on when the window that asked closes, as it does when a tab or the main window is closed: the person's yes was to the whole of
// it, and any window can stop it. It holds for the objects of the batch, and for reads of their connection. A window that has closed by now took its yes with it.
func (a *batchApproval) outliveWindow(requests []resourcev2.ActionRequest) {
	covers := coversBatch(a.target, requests)
	run, alive := invocation.Confirm(a.runCtx, a.runCtx, covers)
	if !alive {
		return
	}
	a.runCtx = run
	a.leaveWindow()
	// What is read again before the first write goes on too, with its own time.
	a.pending.ctx, _ = invocation.Confirm(a.pending.ctx, run, covers)
	if err := a.pending.detachCaller(); err != nil {
		return
	}
	wait, stopWait := context.WithTimeout(a.pending.ctx, confirmationTimeout)
	cleanup := a.cleanup
	a.ctx, a.cleanup = askingAbout(wait, a.parent), func() { stopWait(); cleanup() }
}

// confirmedInDialog takes up a yes that came with the call, from the window's own dialog: what is read before the batch has its record goes on without the window
// too. A yes that turns out to be to another question is asked again, which needs the window. The function it answers ends it.
func (h *Hub) confirmedInDialog(ctx context.Context, group invocation.Target, requests []resourcev2.ActionRequest) (context.Context, func(), error) {
	if !approved(ctx) {
		return ctx, func() {}, nil
	}
	if err := KeepRunning(ctx); err != nil {
		h.recordUnseenRefusal(ctx, requests, errWindowClosed)
		return ctx, func() {}, err
	}
	until, done := context.WithCancel(context.WithoutCancel(ctx))
	ctx, _ = invocation.Confirm(ctx, until, coversBatch(group, requests))
	return ctx, done, nil
}

// coversBatch is what the yes to a batch covers: its action on its objects, and reads.
func coversBatch(group invocation.Target, requests []resourcev2.ActionRequest) func(string, invocation.Target) bool {
	object := func(target invocation.Target) string {
		return target.ResourceType + "\x00" + target.Object + "\x00" + target.Scope["resource-scope"] + "\x00" + target.Scope[invocationAuthority]
	}
	objects := make(map[string]struct{}, len(requests))
	for i := range requests {
		objects[object(TargetOfRequest(group.Provider, requests[i]).Invocation(""))] = struct{}{}
	}
	deletes := requests[0].Action == DeleteActionID
	return func(operation string, target invocation.Target) bool {
		if target.Provider != group.Provider || target.Connection != group.Connection {
			return false
		}
		switch operation {
		case applyAdmission, planOperation, "resource.StreamAction":
			if target.Action != group.Action || (operation == applyAdmission) != deletes {
				return false
			}
			_, confirmed := objects[object(target)]
			return confirmed
		case "resource.Catalog", "resource.Enumerate", "resource.Get", "resource.GetActions", "resource.GetRelated", "resource.GetRelationships":
			return true
		}
		return false
	}
}

func (a *batchApproval) childFence(runID string) *consentDispatchFence {
	if a.fences == nil {
		return nil
	}
	return a.fences.children[runID]
}

// Opening the batch does not commit any child's dispatch. Only the child's
// final native gate may consume its fence, under the lock that revokes it.
func (a *batchApproval) commitChild(fence *consentDispatchFence) error {
	h := a.hub
	h.consentMu.Lock()
	defer h.consentMu.Unlock()
	if err := h.consentLifetime.Err(); err != nil {
		return err
	}
	fence.commit()
	return nil
}

func (a *batchApproval) end() {
	a.done.Do(func() {
		a.cleanup()
		if a.release != nil {
			a.release()
		}
	})
}

func recordPredispatchFailure(ctx context.Context, recording Recording, err error) {
	if recording == nil {
		return
	}
	// The record of an agent's run keeps no detail that could say why it ended: silence ends it as a refusal does.
	var expired expiredConfirmationError
	if run, agent := recording.(*AgentRun); agent && errors.As(err, &expired) {
		denyRecording(run, nil)
		return
	}
	var heldBack heldBackConfirmationError
	if errors.As(err, &heldBack) {
		presentation := recording.Current().Presentation
		presentation.Details = questionHeldBack
		denyRecording(recording, &presentation)
		return
	}
	request, _ := invocation.FromContext(ctx)
	recordPredispatchSnapshot(recording, predispatchSnapshot(err, request.ID()))
}

func predispatchSnapshot(err error, requestID string) ActionSnapshot {
	if lostPreviewReply(err) {
		return ActionSnapshot{Sequence: 1, Event: actionObservationLostEvent(requestID), Terminal: true, ResultUnavailable: false}
	}
	snapshot := failedActionSnapshot(err, requestID)
	if snapshot.Event.Error.Code == "CANCELLED" {
		snapshot.Event = cancelledActionEvent()
	}
	return snapshot
}

func recordPredispatchSnapshot(recording Recording, snapshot ActionSnapshot) {
	// What the host itself did not send is denied too, whatever its class: the reason is the host's to say.
	if snapshot.Event.Error != nil && (snapshot.Event.notSent || deniedBeforeDispatch(snapshot.Event.Error.Code)) {
		denyRecording(recording, deniedPresentation(recording, snapshot))
		return
	}
	recordActionSnapshot(recording, snapshot)
}

// deniedPresentation is what the record of a run that was denied says, nil for what it says already.
func deniedPresentation(recording Recording, snapshot ActionSnapshot) *resourcev2.ActivityPresentation {
	presentation := snapshot.Event.Activity
	if snapshot.Event.Error.Code == actionDeclinedCode {
		// The saved reason is what tells the person's own no from a policy's.
		said := recording.Current().Presentation
		if presentation != nil {
			said = *presentation
		}
		said.Details = hostactivity.QuestionDeclined
		return &said
	}
	if presentation != nil {
		return presentation
	}
	said := recording.Current().Presentation
	switch {
	case hostactivity.SaidYes(said.Message):
		said.Message, said.Details = snapshot.Event.Error.Detail, said.Message
	case snapshot.Event.notSent:
		// The host's own reason: the record, and that of a batch, is all that says it of a run whose caller was answered before.
		said.Message = snapshot.Event.Error.Detail
	default:
		return nil
	}
	return &said
}

func cancelledActionEvent() ActionEventDTO {
	return ActionEventDTO{Type: sdkaction.EventCancelled, Data: nil, Error: nil, Activity: nil}
}

// DeleteConsent retains a pending native deletion and its durable activity.
type DeleteConsent struct {
	pending   *pendingConsent
	recording Recording
}

// Context owns pre-dispatch validation after the user approves the request.
func (c *DeleteConsent) Context() context.Context { return c.pending.ctx }

// Commit transfers the approved operation to native execution. Use the original
// mutation context for dispatch, not the pre-dispatch validation context.
func (c *DeleteConsent) Commit() error { return c.pending.commit() }

// ConfirmDelete owns the exact admitted mutation while a native window asks for
// consent. The caller must finish any returned attempt, including local refusal.
func (h *Hub) ConfirmDelete(ctx, lifetime context.Context, generation, digest, displayName string, deletesContents bool, revision uint64, input resourcev2.MutationRequest) (resourcev2.MutationRequest, *DeleteConsent, error) {
	if !humanInvocation(ctx) {
		return input, nil, resourcev2.NewError("FORBIDDEN", "Human confirmation requires an admitted window.")
	}
	if originOf(ctx) != nil {
		return input, nil, resourcev2.NewError("INVALID_REQUEST", "A raw deletion cannot have a run origin.")
	}
	request, _ := invocation.FromContext(ctx)
	target := request.Target()
	if h.recorder == nil {
		return input, nil, missingRecorder()
	}
	if err := h.runs.refuses(target.Provider, "", target.Connection); err != nil {
		return input, nil, err
	}
	pending, err := h.beginConsent(h.withTraceStageFilter(ctx), lifetime)
	if err != nil {
		return input, nil, err
	}
	input = ownDelete(input)
	recordCtx := pending.recordingContext(pending.ctx, sdkaction.OutcomeCancelled)
	recording, err := h.recorder.Begin(recordCtx, target.Provider, deleteRunRequest(input), nil, "")
	if err != nil {
		pending.end()
		return input, nil, err
	}
	attempt := &DeleteConsent{pending: pending, recording: recording}
	if err = h.askDelete(askingAbout(pending.ctx, recording), input, target, generation, digest, displayName, deletesContents, revision); err != nil {
		attempt.Finish(err, false)
		return input, nil, err
	}
	return input, attempt, nil
}

func ownDelete(input resourcev2.MutationRequest) resourcev2.MutationRequest {
	input.Reference.Address.Scope = slices.Clone(input.Reference.Address.Scope)
	if input.Reference.Incarnation != nil {
		input.Reference.Incarnation = new(*input.Reference.Incarnation)
	}
	if input.ExpectedRevision != nil {
		input.ExpectedRevision = new(*input.ExpectedRevision)
	}
	input.Input = ownActionValue(input.Input)
	return input
}

func (h *Hub) askDelete(ctx context.Context, input resourcev2.MutationRequest, target invocation.Target, generation, digest, displayName string, deletesContents bool, revision uint64) error {
	arguments, err := json.Marshal(input)
	if err != nil {
		return resourcev2.NewError("INVALID_REQUEST", "The deletion arguments cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: deleteResourceTitle, Message: deleteIsFinal, Label: "Delete"}
	confirmation := humanConfirmation(target, generation, digest, string(arguments), revision, sdkaction.EffectDestructive, text, input.Reference.Incarnation)
	confirmation.Subject = resourceSubject(target, displayName, 1)
	// A container takes its name here as on the batch lane.
	if deletesContents {
		confirmation.TypedName = confirmation.Subject.Name
	}
	titleDelete(&confirmation, 1)
	evidence := h.Evidence(ctx, target.Provider, input.Route, input.Reference)
	confirmation.DependentCounts, confirmation.LinkedEvidence = &evidence.Counts, evidence.Linked
	err = h.askApprover(ctx, confirmation)
	if err == nil {
		err = KeepRunning(ctx)
	}
	return err
}

// Finish records the outcome before releasing an undispatched consent attempt.
func (c *DeleteConsent) Finish(err error, sent bool) {
	defer c.pending.end()
	ctx := c.pending.ctx
	if !sent {
		recordPredispatchFailure(ctx, c.recording, err)
		return
	}
	event := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if err != nil {
		// A refusal of the provider's is the outcome, as for a delete of the host's own. Anything else may be a lost reply,
		// or a catalog fence that failed after the native change.
		request, _ := invocation.FromContext(ctx)
		event = unobservedActionEvent(err, request.ID())
		var problem *apperror.AppError
		switch {
		case refused(err):
			event = failedActionEvent(err, request.ID())
			event.refused = true
		case errors.As(err, &problem):
			// The record says what the call answers of a delete that nobody knows of, as a member of a batch does.
			said := c.recording.Current().Presentation
			said.Message = problem.Detail
			event.Activity, event.Error = &said, nil
		}
	}
	recordActionSnapshot(c.recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
}
