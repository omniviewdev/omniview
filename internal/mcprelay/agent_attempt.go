package mcprelay

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	agentRecordUnavailable = "could not record the agent operation"
	resourceActionGroup    = "action"
	resourceWriteGroup     = "write"
	// placeStateWithin bounds what a question waits for to say whether the account is known.
	placeStateWithin = 5 * time.Second
)

var errAgentRecordUnavailable = errors.New(agentRecordUnavailable)

type agentAttemptKey struct{}

// agentAttempt stays with the bound call across group and exact admission.
// Starting a connection or reading its catalog does not dispatch the change.
type agentAttempt struct {
	// stop ends the call for a person who stops its write.
	stop func()
	// begun says that its write began.
	begun bool
	// limit ends the work of the call; nil before it begins.
	limit       *time.Timer
	call        *agentCall
	connection  *sdktypes.Connection
	run         *actions.AgentRun
	hostOutcome sdkaction.Outcome
	unresolved  bool
	dispatched  bool
	// title is what the run does, as a person reads it, and object the name of what it does it to, or "".
	title, object string
	// up says that the call was let go on because its connection was up: it does not start it.
	up bool
	// written are the arguments of an action that is not yet known to read or to write.
	written []byte
	// verb is the write of a resource that the call makes, empty for every other call.
	verb string
}

type agentClientKey struct{}

// agentClient is the program that sent a call.
type agentClient struct {
	// name is what it calls itself, which proves nothing.
	name  string
	stays bool
}

func clientName(session *mcp.ServerSession) string {
	if session == nil {
		return ""
	}
	if params := session.InitializeParams(); params != nil && params.ClientInfo != nil {
		return params.ClientInfo.Name
	}
	return ""
}

// waitsLong says that a yes much later means the same as one now: the object of the change is held to the one that was shown, or there is
// none yet, or the yes only lets the agent go on to the question about it.
func waitsLong(tool ToolInfo, exact *resourceInvocation) bool {
	if exact == nil {
		return tool.Group != ""
	}
	return exact.observed != nil || tool.Resource.Operation == opResourceMutate && tool.Resource.Verb == string(resourcev2.OperationCreate)
}

// limited is ctx for the work of the call, which ends after toolCallTimeout.
func (a *agentAttempt) limited(ctx context.Context) (context.Context, func()) {
	ctx, end := context.WithCancelCause(ctx)
	a.limit = time.AfterFunc(toolCallTimeout, func() { end(errToolCallTimedOut) })
	return ctx, func() { a.limit.Stop(); end(nil) }
}

// unlimited stops the time of the call until what it answers is called, which gives it anew.
func (a *agentAttempt) unlimited() func() {
	if a.limit == nil {
		return func() {}
	}
	a.limit.Stop()
	return func() { a.limit.Reset(toolCallTimeout) }
}

// connectionID is the id of the connection the call acts on, or "" for a call that acts on none.
func (a *agentAttempt) connectionID() string {
	if a.connection == nil {
		return ""
	}
	return a.connection.ID
}

func (r *Relay) runToolAttempt(ctx context.Context, tool ToolInfo, conn *sdktypes.Connection, args []byte) (*mcp.CallToolResult, error) {
	call, _ := ctx.Value(authorityContextKey{}).(*authorityCall) // Bind succeeded before the handler entered.
	client, _ := ctx.Value(agentClientKey{}).(agentClient)
	defer call.cancel()
	asks := r.requests.enter(request{session: call.session, tool: tool.MCPName, connection: call.connection, arguments: sha256.Sum256(args)}, client.name)
	defer r.requests.leave(asks)
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	attempt := &agentAttempt{stop: func() { r.requests.stop(asks); stop(errStoppedByPerson) }, begun: false, limit: nil, call: asks, connection: conn, run: nil, hostOutcome: "", unresolved: tool.Group == resourceActionGroup, dispatched: false, up: false, title: saidTitle(ctx, tool, nil), written: args, verb: writeVerb(tool, args)}
	if tool.Group != "" {
		ctx = context.WithValue(ctx, agentAttemptKey{}, attempt)
	}
	// A value the host hid is not one to write. It is refused before anyone is asked; the arguments are what is dispatched.
	// An action is checked once it is known to write (see [Relay.dispatchResolvedResource]).
	if !tool.ReadOnly && !attempt.unresolved {
		if refusal := r.refusedHidden(args); refusal != nil {
			r.authority.Record(ctx, string(sdkaction.OutcomeFailed))
			return refusal, toolResultError{code: codeInvalidRequest}
		}
	}
	// An update that the host already knows it cannot check is refused before anyone is asked about it.
	if r.updatesWriteOnly(ctx, tool, attempt, args) {
		r.authority.Record(ctx, string(sdkaction.OutcomeFailed))
		return r.refusalResult(resource.AgentWriteOnlySentence), toolResultError{code: resourcev2.ErrorCode(resource.ErrAgentWriteOnly)}
	}
	if !r.requests.stoppedAt(asks).IsZero() {
		r.authority.Insist(ctx)
	}
	confirm, authErr := r.authority.Confirm(ctx)
	if confirm {
		if refusal := r.cannotRun(tool, args); refusal != nil {
			r.authority.Record(ctx, string(sdkaction.OutcomeFailed))
			return refusal, toolResultError{code: codeInvalidRequest}
		}
		if refused := r.needsPerson(ctx, tool, attempt); refused != nil {
			r.authority.Record(ctx, string(sdkaction.OutcomeFailed))
			return nil, refused
		}
		confirm = !r.goesOn(ctx, tool, attempt, args)
	}
	ctx, err := r.prepareAgentAttempt(ctx, attempt, tool, nil, confirm, r.authority.Approve)
	if err == nil {
		err = authErr
	}
	var result *mcp.CallToolResult
	if err == nil && confirm && attempt.connection != nil {
		if refusal := r.recheckToolConnection(ctx, tool, attempt); refusal != "" {
			result, err = r.refusalResult(refusal), toolResultError{code: codeForbidden}
		}
	}
	if err == nil {
		result, err = r.dispatchTool(ctx, tool, attempt, args)
		err = r.explained(ctx, attempt, err)
		if err != nil && errors.Is(context.Cause(ctx), errStoppedByPerson) {
			result, err = nil, stoppedWriteError{cause: err, said: saidOfStopped(attempt.run)}
		}
	}

	if attempt.unresolved {
		// An action group can resolve to a quiet read. Record only a known
		// change or an attempt that ended without learning its effect.
		recordCtx := context.WithoutCancel(ctx)
		_, _ = r.beginAgentAttempt(recordCtx, attempt, r.authority.confirmation(recordCtx, false))
	}
	// The write is over before its record says so: who reads there that it ended, and asks for the same change, is not told that it runs.
	r.requests.ran(asks)
	r.finishAgentAttempt(ctx, attempt, err)
	return result, err
}

// updatesWriteOnly says that the call updates an object of a type that is known to have write-only values.
func (r *Relay) updatesWriteOnly(ctx context.Context, tool ToolInfo, attempt *agentAttempt, args []byte) bool {
	marks, ok := r.connections.(writeOnlyMarks)
	if !ok || tool.Group != resourceWriteGroup || attempt.connection == nil {
		return false
	}
	var call struct {
		Operation    string `json:"operation"`
		ResourceType string `json:"resource_type"`
	}
	return json.Unmarshal(args, &call) == nil && call.Operation == verbUpdate &&
		marks.KnowsWriteOnly(ctx, tool.PluginID, attempt.connection.ID, call.ResourceType)
}

// refusedHidden is the refusal of a write whose arguments hold the placeholder of a hidden value, nil for any other.
func (r *Relay) refusedHidden(args []byte) *mcp.CallToolResult {
	held, ok := hiddenWritten(args)
	if !ok {
		return nil
	}
	return r.refusalResult(hiddenRefusal(actions.FieldPointer(held)))
}

func (r *Relay) finishAgentAttempt(ctx context.Context, attempt *agentAttempt, err error) {
	outcome := attempt.hostOutcome
	if outcome == "" {
		outcome = agentOperationOutcome(err, attempt.dispatched || attempt.begun && errors.As(err, new(stoppedWriteError)) && !attestedNotDispatched(err))
	}
	if attempt.run != nil {
		if said := new(consentError); err != nil && outcome != sdkaction.OutcomeCancelled && !errors.As(err, said) && !errors.As(err, new(stoppedWriteError)) {
			switch {
			// A class's title alone would say that a write of which nobody knows the end failed.
			case outcome == sdkaction.OutcomeUnknown && (attempt.verb == verbCreate || attempt.verb == verbUpdate):
				attempt.run.Say(actions.UntoldChange(apperror.WriteSentence(attempt.verb, agentReplyCode(err))))
			case outcome == sdkaction.OutcomeUnknown && attempt.verb == verbDelete:
				problem := apperror.ForResource(err, "")
				// An agent's row holds no word of a plugin.
				problem.Detail = apperror.ResourceSentence(problem.Code)
				actions.UntoldDeletion(problem, err)
				attempt.run.Say(problem.Detail)
			// The plugin answered that it did not make the write: its row says what a person's says.
			case outcome == sdkaction.OutcomeFailed && (resourcev2.IsWriteRefused(err) || actions.PluginAnswered(err)):
				attempt.run.Say(apperror.WriteSentence(attempt.verb, agentReplyCode(err)))
			default:
				attempt.run.Failed(agentReplyCode(err))
			}
		}
		finishErr := attempt.run.Finish(outcome)
		// A precise native terminal may already have won. Audit it rather than
		// reconstructing an outcome from a transport error or record write.
		outcome, _ = attempt.run.Outcome()
		if finishErr != nil {
			r.authority.Record(ctx, "activity-finish-failed")
			r.log.Warnw(context.WithoutCancel(ctx), "MCP operation record could not be finished", errorLogFields(finishErr)...)
		}
	}
	r.authority.Record(ctx, string(outcome))
}

// placeState is what a connection says of the account that it reaches, as types.ConnectionStatus has it. It is empty where nobody says so in time.
func (r *Relay) placeState(ctx context.Context, tool ToolInfo, connection string) string {
	ctx, cancel := context.WithTimeout(invocation.HostContext(ctx), placeStateWithin)
	defer cancel()
	status, err := r.connections.CheckConnection(ctx, cmp.Or(tool.ConnectionOwner, tool.PluginID), connection)
	if err != nil {
		return ""
	}
	return status.PlaceState
}

func (r *Relay) prepareAgentAttempt(ctx context.Context, attempt *agentAttempt, tool ToolInfo, exact *resourceInvocation, confirm bool, approve func(context.Context) error) (context.Context, error) {
	begin := !tool.ReadOnly && !attempt.unresolved && attempt.run == nil
	var req access.Confirmation
	if begin || confirm {
		req = r.authority.confirmation(ctx, confirm)
	}
	if confirm && tool.Group == "" && tool.creates() {
		req.Facts = append(req.Facts, actions.NothingToldOfCreate(cmp.Or(req.PluginName, req.PluginID), r.placeState(ctx, tool, req.ConnectionID)))
	}
	if begin {
		var err error
		recorded := ctx
		if tool.ConnectionOwner != "" && attempt.connection != nil {
			// The row says which connection of the owner the run used, by the name the person gave it.
			recorded = actions.WithRecordedOwner(ctx, tool.ConnectionOwner, attempt.connection.ID, r.shownName(ctx, tool, *attempt.connection))
		}
		ctx, err = r.beginAgentAttempt(recorded, attempt, req)
		if err != nil {
			return ctx, err
		}
	}
	// A write group's row may already exist. Only this resolution can add
	// resource evidence, even when policy does not require another question.
	if exact != nil && attempt.run != nil && !tool.ReadOnly {
		attempt.run.NameObject(attempt.object)
		if err := attempt.run.Retitle(attempt.title); err != nil {
			r.log.Warnw(ctx, "MCP operation keeps the title of its group", errorLogFields(err)...)
		}
		if request, ok := tool.Resource.runEvidence(exact); ok {
			attempt.run.BindEvidence(ctx, tool.PluginID, request)
		}
	}
	if !confirm {
		return ctx, r.explained(ctx, attempt, r.beginWrite(ctx, attempt, tool, exact))
	}
	// Without a name for the connection the question says its id.
	req.ShowConnectionID = req.ConnectionID != ""
	if attempt.connection != nil {
		req.ConnectionName, req.ShowConnectionID = r.askedName(ctx, tool, *attempt.connection)
	}
	if at := r.requests.stoppedAt(attempt.call); !at.IsZero() && req.Stage == stageExact {
		req.StoppedAt = &at
	}
	if exact != nil && exact.again != nil {
		if err := r.authority.asks(ctx, exact.observed != nil); err != nil {
			return ctx, r.explained(ctx, attempt, err)
		}
	}
	limit := attempt.unlimited()
	asked := ctx
	if client, _ := ctx.Value(agentClientKey{}).(agentClient); client.stays && waitsLong(tool, exact) && r.requests.waitsLong(attempt.call) {
		asked = actions.WithLongQuestion(ctx)
	}
	err := r.askConsent(asked, attempt.call, req, approve)
	limit()
	if err != nil {
		return ctx, r.explained(ctx, attempt, err)
	}
	// A write on an object is run from here; a plain action looks its connection up again where it is dispatched.
	if exact != nil && attempt.connection != nil && !r.stillListed(ctx, tool, attempt.connection.ID) {
		return ctx, r.explained(ctx, attempt, r.endConsent(ctx, errConsentUnread))
	}
	if exact != nil && exact.again != nil {
		if ctx, err = r.settle(ctx, exact); err != nil {
			return ctx, r.explained(ctx, attempt, err)
		}
	}
	return ctx, r.explained(ctx, attempt, r.beginWrite(ctx, attempt, tool, exact))
}

// beginWrite has the call run what it asked for. A group of tools is still to find that, and a read changes nothing when it is done twice.
func (r *Relay) beginWrite(ctx context.Context, attempt *agentAttempt, tool ToolInfo, exact *resourceInvocation) error {
	if tool.ReadOnly || exact == nil && tool.Group != "" {
		return nil
	}
	if !r.authority.begins(ctx) {
		return r.withdrawn(ctx)
	}
	if attempt.run != nil {
		r.requests.records(attempt.call, attempt.run.Ended)
	}
	if err := r.requests.begin(attempt.call); err != nil {
		return err
	}
	attempt.begun = true
	if attempt.run != nil {
		if err := attempt.run.Began(attempt.stop); err != nil {
			r.log.Warnw(ctx, "MCP operation is not shown as running, and cannot be stopped from Activity", errorLogFields(err)...)
		}
	}
	if attempt.limit != nil {
		// What was spent on finding the change and asking about it is not the write's.
		attempt.limit.Reset(toolCallTimeout)
	}
	return nil
}

// explained has the activity of an attempt say why it did not begin.
func (r *Relay) explained(ctx context.Context, attempt *agentAttempt, err error) error {
	if attempt.run == nil || err == nil {
		return err
	}
	why := whyConsentEnded(err)
	ended := !attempt.dispatched && (errors.Is(err, errAuthority) || errors.Is(err, errResultRetired) || errors.Is(err, context.Canceled))
	if outcome, known := attempt.run.Outcome(); why == "" && ended && (!known || outcome == sdkaction.OutcomeCancelled) && r.authority.left(ctx) {
		why = agentLeft
	}
	if why != "" {
		attempt.run.Explain(why)
	}
	return err
}

// The most that a title has of one word of a plugin, and of a plugin's name beside the title of an entry. Both together
// are within what a record takes.
const (
	maxTitleRunes      = 100
	maxTitleOwnerRunes = 24
	// maxTitleBytes is the most that a record takes of a title.
	maxTitleBytes = 512
)

// entryTitle is what the question and the record of a call of the catalog say it does: the title of the entry with the
// name of its plugin, both cleaned and capped. It is "" where the title has no words that can be shown.
func entryTitle(title, plugin string) string {
	does := titleWord(title)
	if does == "" {
		return ""
	}
	return withPlugin(does, plugin)
}

// withPlugin is a title with the name of the plugin beside it, where the name can be shown and both fit a record.
func withPlugin(does, plugin string) string {
	name, _ := apperror.PublicText(plugin, maxTitleOwnerRunes)
	if name == "" || len(does)+len(" ()")+len(name) > maxTitleBytes {
		return does
	}
	return does + " (" + name + ")"
}

// say keeps what the record of the call says of it: what it does, and the object it does it to.
func (a *agentAttempt) say(ctx context.Context, tool ToolInfo, exact *resourceInvocation) {
	a.title, a.object = saidTitle(ctx, tool, exact), runObject(exact)
}

// runObject is the name of the object of a call: as the host read it, else as the arguments of the call name it, which is
// what the call is sent to. It is cleaned as a word of a title is, and "" where the call names no object.
func runObject(exact *resourceInvocation) string {
	var name string
	switch {
	case exact.observed != nil:
		name = exact.observed.Reference.Address.ID
	case exact.args.Reference != nil:
		name = exact.args.Reference.Address.ID
	}
	return agentout.Redact(titleWord(name))
}

// saidTitle is what the record of the call of ctx says it does: the words of [runTitle]. A call of the catalog says those
// of its entry until the object of the call is known, and from then on names it, with the plugin.
func saidTitle(ctx context.Context, tool ToolInfo, exact *resourceInvocation) string {
	said := calledFrom(ctx)
	switch {
	case said.digest == "":
		return runTitle(tool, exact)
	case exact == nil:
		return cmp.Or(said.title, runTitle(tool, exact))
	}
	return withPlugin(runTitle(tool, exact), tool.PluginName)
}

// titleWord is a word of a plugin as a title has it, or "" for one that is left out: it may hold a secret, or reads as a tool of the host.
func titleWord(said string) string {
	word, _ := apperror.PublicText(said, maxTitleRunes)
	if strings.HasPrefix(strings.ToLower(word), "omniview_") {
		return ""
	}
	return word
}

// runTitle is [runWords] without a credential that two of its words hold together: each is looked at alone, and a
// title joins them.
func runTitle(tool ToolInfo, exact *resourceInvocation) string {
	return agentout.Redact(runWords(tool, exact))
}

// runWords says what a call does: "Restart Deployment api". The words are the plugin's declared ones, and the name is of the object that the
// host read. Without that, the title has no word of the agent's: "Restart a Deployment". A group says its own title until it knows more.
func runWords(tool ToolInfo, exact *resourceInvocation) string {
	if tool.Resource == nil || exact == nil {
		return titleWord(tool.Title)
	}
	does := titleWord(tool.Title)
	switch {
	case tool.isResourceAction():
		does = titleWord(tool.Resource.ActionDescriptor.Label)
	case tool.Resource.Operation == opResourceMutate:
		does = strings.ToUpper(tool.Resource.Verb[:1]) + tool.Resource.Verb[1:]
	}
	kind := titleWord(tool.Resource.declared(exact.args).DisplayName)
	switch {
	case kind == "":
		return cmp.Or(does, "Run an action")
	case does == "":
		does = "Run an action on"
	}
	if exact.observed != nil {
		if name := titleWord(exact.observed.Reference.Address.ID); name != "" {
			return does + " " + kind + " " + name
		}
	}
	switch {
	case exact.args.Reference == nil:
		return does + " " + kind
	case strings.ContainsRune("AEIOUaeiou", []rune(kind)[0]):
		return does + " an " + kind
	}
	return does + " a " + kind
}

func (r *Relay) beginAgentAttempt(ctx context.Context, attempt *agentAttempt, req access.Confirmation) (context.Context, error) {
	recordCtx, run, err := r.recorder.Begin(actions.WithRecordedObject(actions.WithRecordedTitle(ctx, attempt.title), attempt.object), req)
	if err != nil {
		r.authority.Record(ctx, "activity-begin-failed")
		r.log.Warnw(context.WithoutCancel(ctx), "MCP operation record could not be started", errorLogFields(err)...)
		return ctx, errAgentRecordUnavailable
	}
	attempt.run = run
	return recordCtx, nil
}

// Only the host's app error can attest that native admission rejected a call.
func attestedNotDispatched(err error) bool {
	var problem *apperror.AppError
	return errors.As(err, &problem) && problem != nil && problem.NotDispatched
}

func agentOperationOutcome(err error, dispatched bool) sdkaction.Outcome {
	if err == nil {
		return sdkaction.OutcomeSucceeded
	}
	var refusal consentError
	if errors.As(err, &refusal) {
		return refusal.outcome()
	}
	if errors.Is(err, errAgentRecordUnavailable) {
		return sdkaction.OutcomeDenied
	}
	if unknownEnd(err) {
		return sdkaction.OutcomeUnknown
	}
	// The proof that nothing was written settles a write, whatever its class says.
	if dispatched && resourcev2.IsWriteRefused(err) {
		if agentReplyCode(err) == codeCancelled {
			return sdkaction.OutcomeCancelled
		}
		return sdkaction.OutcomeFailed
	}
	if errors.Is(err, errAuthority) || errors.Is(err, errResultRetired) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if dispatched {
			return sdkaction.OutcomeUnknown
		}
		return sdkaction.OutcomeCancelled
	}
	return agentReplyOutcome(agentReplyCode(err), dispatched)
}

func agentReplyCode(err error) string {
	var result toolResultError
	if errors.As(err, &result) {
		return result.code
	}
	var problem *apperror.AppError
	if errors.As(err, &problem) && problem != nil && resourcev2.IsErrorCode(problem.Code) {
		return problem.Code
	}
	return resourcev2.ErrorCode(err)
}

func agentReplyOutcome(code string, dispatched bool) sdkaction.Outcome {
	switch code {
	case codeCancelled:
		return sdkaction.OutcomeCancelled
	case codeForbidden, "GRANT_DENIED", codeUnauthorized, "PERMISSION_DENIED":
		if !dispatched {
			return sdkaction.OutcomeDenied
		}
	case "INTERNAL", codeTimeout, codeUnavailable:
		if dispatched {
			return sdkaction.OutcomeUnknown
		}
	}
	return sdkaction.OutcomeFailed
}
