package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ApplyActionID belongs to the host, never to a provider action handler. It is the host id form
// `ident.HostActionID{Area: "resource", Verb: "apply", Major: 1}` writes.
const ApplyActionID = "omniview/resource.apply.v1"

// ApplyUncheckedWarning is what an apply's change list says when the host computed it itself, from the stored object and the edited copy:
// the plugin's server has not checked the change. ApplyNoPreviewWarning goes before it for a plugin that answers no dry run of the write, and
// ApplyStoresOtherWarning is what a dry run that does not answer the edited object is said to do.
const (
	ApplyUncheckedWarning   = "The server has not checked this change."
	ApplyNoPreviewWarning   = "This plugin cannot preview a write."
	ApplyStoresOtherWarning = "The server's dry run stores something other than these changes."
)

// ApplyWriteOnlyRefusal is why a write that would touch a stored write-only value is not made.
const ApplyWriteOnlyRefusal = "This write would remove, replace or move a value that can only be written, so it is not made."

// applyOperation names an apply's span and its refusals before admission.
const applyOperation = "resource.Apply"

const (
	applyLabel         = "Apply"
	applyResourceTitle = "Apply resource"
	applyWindowOnly    = "Apply requires an admitted window."
	applyObjectParam   = "object"
	applyRevisionParam = "expectedRevision"
	// applyBaseParam is the object as the caller read it at that revision: what tells its edit from what changed since.
	applyBaseParam = "base"
	// applyFormParam is the representation the caller says it read the object in: applyFormID and applyFormRevision, or nothing.
	applyFormParam    = "representation"
	applyFormID       = "id"
	applyFormRevision = "revision"
	// applyReadElsewhere is what an apply answers for an object that is no longer read in the representation its edit was made in.
	applyReadElsewhere = "The resource is now read in another form than the one this edit was made in."
	// applyParameters is what an apply refuses any other set of parameters with.
	applyParameters = "Apply takes an object, the revision it was read at and, if the caller says them, the form it was read in and the object as it was read."
	// applyMutation is the mutation an apply sends: the update operation the catalog admits under its mutationUpdate capability.
	applyMutation = "update"
	// applyAdmission is the operation a run of an apply is admitted as: the caller's own mutation of the target.
	applyAdmission  = "resource.Mutate"
	applyStringKind = "string"
	applyListKind   = "list"
	applyBoolKind   = "bool"
	applyIntKind    = "int64"
	applyUintKind   = "uint64"
	applyDoubleKind = "double"
	// surrogateBoundary is the last rune JSON writes as one \u escape; a rune past it takes two.
	surrogateBoundary = 0xFFFF
	// applyReplaces and applyPatches are what the question says of the write it asks about.
	applyReplaces = "Replaces the whole resource."
	applyPatches  = "Changes only the listed fields."
	// applyStoresOther is what the question adds where the server's dry run stores more, or something else, than is sent.
	applyStoresOther = "The server would store something else too."
)

// ApplyHubEntry is the host's apply as the catalog lists it: a write of one edited object, fenced by the revision it was read at. The window runs it
// through the apply lane of Service.Run and previews it through Service.Preview. It is asked every time. The relay's resource lane offers an update to an
// agent by its own rule, so the entry opts out of the agent list; a plugin page cannot run it.
func ApplyHubEntry() HubEntry {
	return HubEntry{Descriptor: sdkaction.Descriptor{
		ID: ApplyActionID, Label: applyLabel, Description: "Replace a resource with an edited copy of it.", Icon: "", Scope: sdkaction.ScopeInstance, Streaming: false,
		Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{
				applyObjectParam:   applyParam(sdkaction.SchemaObject, "The whole edited object."),
				applyRevisionParam: applyParam(sdkaction.SchemaString, "The revision the object was read at."),
				applyFormParam:     applyFormProperty(),
				applyBaseParam:     applyParam(sdkaction.SchemaObject, "The object as it was read at that revision. An edit of it is put onto a newer one."),
			},
			Required: []string{applyObjectParam, applyRevisionParam}, Description: "", AdditionalProperties: new(false),
		}.Ptr(),
		OutputSchema: nil, Hidden: false, Group: "", Order: 0,
		Confirmation: &sdkaction.Confirmation{Title: "Apply changes?", Message: "The resource will be replaced with the edited copy.", Label: applyLabel},
		Availability: nil, Cancellation: "", DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: false, OpenWorld: false, Keybinding: "",
		Presentation: &sdkaction.Presentation{Primary: false, Palette: nil, Agent: new(false)}, Bulk: false, Preview: sdkaction.PreviewDryRun, Follows: nil,
		MinIntervalMs: 0, ConnectionOwner: "",
	}, Run: nil, NoConnection: false}
}

func applyFormProperty() sdkaction.SchemaProperty {
	form := applyParam(sdkaction.SchemaObject, "The representation the object was read in.")
	form.Properties = map[string]sdkaction.SchemaProperty{
		applyFormID:       applyParam(sdkaction.SchemaString, "The representation's id."),
		applyFormRevision: applyParam(sdkaction.SchemaString, "The representation's revision."),
	}
	form.Required = []string{applyFormID, applyFormRevision}
	form.AdditionalProperties = new(false)
	return form
}

// applyReadIn is the representation the parameters say the object was read in, and whether they say one. A shape that is not one is refused.
func applyReadIn(params resourcev2.Value) (resourcev2.Representation, bool, error) {
	var none resourcev2.Representation
	form, said := params.Map[applyFormParam]
	if !said {
		return none, false, nil
	}
	id, revision := form.Map[applyFormID], form.Map[applyFormRevision]
	if form.Kind != mcpMapKind || len(form.Map) != 2 || id.Kind != applyStringKind || id.String == "" || revision.Kind != applyStringKind || revision.String == "" {
		return none, false, invalidApply("The form the object was read in needs its id and its revision.")
	}
	return resourcev2.Representation{ID: id.String, Revision: revision.String}, true, nil
}

// readElsewhere refuses an edit made in another representation than the stored object was read in: the same revision would mean something else there.
func readElsewhere(params resourcev2.Value, stored resourcev2.Representation) error {
	pinned, said, err := applyReadIn(params)
	if err != nil || !said || pinned == stored {
		return err
	}
	return resourcev2.NewError("CONFLICT", applyReadElsewhere)
}

func applyParam(typ sdkaction.SchemaType, description string) sdkaction.SchemaProperty {
	return sdkaction.SchemaProperty{
		Type: typ, Description: description, Enum: nil, Minimum: nil, Maximum: nil, MinLength: nil, Properties: nil, Required: nil,
		AdditionalProperties: nil, Items: nil,
	}
}

// ApplyRequest names one object and carries the parameters of the apply entry: the whole edited object, the revision it was read at and, where the
// caller has it, the object as it was read. A window
// cannot supply consent, an origin, a context or an operation id.
type ApplyRequest struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Input     resourcev2.Value             `json:"input"`
}

// ApplyPlan is assembled by the resource controller, not decoded from a window. Stored is the body of the whole stored record as it is when it is read,
// at StoredRevision: the controller refuses a projection of it. An edit of another revision is put onto it (see onto). Recheck runs after consent and before dispatch; Dispatch sends the exact
// update or patch. Release drops the captured provider generation.
type ApplyPlan struct {
	Context     context.Context
	Lifetime    context.Context
	Generation  string
	Digest      string
	DisplayName string
	Revision    uint64
	Stored      resourcev2.Value
	// StoredRevision is the revision of Stored.
	StoredRevision string
	Sensitive      bool
	// Representation is the one the stored object was read in.
	Representation resourcev2.Representation
	// Privacy is the scope of the body's root: what may be shown of each member beneath it. Nil hides nothing.
	Privacy ApplyScope
	// Covered lists the places of an object that may be secret, each by the steps to it: the host's one rule of what is not shown unasked.
	Covered func(resourcev2.Value) ([][]string, error)
	// Unmarked says that the plugin resolves no schema, so nothing but Covered judges what may be secret. The person who is asked may see what that lets
	// through; nothing of the object is saved by it.
	Unmarked bool
	// ReadOnly are the places the type says the server owns.
	ReadOnly []resourcev2.FieldPath
	// WriteOnly are the places the type's schema says hold values that can only be written.
	WriteOnly resourcecatalog.WriteOnly
	// Patches says that the plugin takes a field patch for this update, Previews that it answers a dry run of the whole-object update, and
	// PreviewsPatches a dry run of the patch. Each is true only for a plugin that states the trait and declares it for this object.
	Patches, Previews, PreviewsPatches bool
	// DryRun asks the plugin what a write would store; it writes nothing and is not recorded. It is set only when a preview flag is.
	DryRun func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error)
	// Reread reads the whole stored object again, at whatever revision it is by now: what is dispatched afterwards is held against that record.
	Reread func(context.Context) (resourcev2.Record, error)
	// Recheck runs after the person's answer and is the last fence before dispatch: it reads the catalog again and checks the caller, the catalog
	// revision and the connection's epoch after that read, for the request that is sent.
	Recheck func(context.Context, resourcev2.MutationRequest) error
	// Dispatch sends one write, for a pass of the gate that is its own.
	Dispatch func(context.Context, writegate.Pass, resourcev2.MutationRequest) (resourcev2.Record, error)
	Release  func()
	// unasked says that the write runs with no window: what bounds a question does not bound it.
	unasked bool
}

// applyDiff is the host's own change list of an apply, in path order: at most maxApplyChanges changes, and the count of the rest.
type applyDiff struct {
	changes []sdkaction.Change
	omitted int
	// unshown counts the changes at paths that cannot be shown as they are.
	unshown int
	// merged counts the changes of a patch beneath a hidden field that is already listed.
	merged int
	// sensitive withholds every value, so that every map and list is followed by what differs inside it.
	sensitive bool
	// server says that this is the list of the server's differences from the edit, in which a list of objects put in another order is one change.
	server bool
	// scopes and encodes count the diff's work: the scopes it asked for and the values it encoded.
	scopes, encodes int
}

type applyObjectSummary struct {
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// applyConsentArguments is what the question carries of the request. The object or the patch may hold secrets: the question shows its digest and size, and
// the change list says what differs.
type applyConsentArguments struct {
	Route            resourcev2.AccessRoute       `json:"route"`
	Reference        resourcev2.ResourceReference `json:"reference"`
	ExpectedRevision string                       `json:"expectedRevision"`
	Object           *applyObjectSummary          `json:"object,omitempty"`
	Patch            *applyObjectSummary          `json:"patch,omitempty"`
}

func invalidApply(message string) error {
	return resourcev2.NewError("INVALID_REQUEST", message)
}

// ownApply reads the parameters of an apply and builds the one update it sends: the whole object, fenced by its revision. It copies what it keeps.
func ownApply(input ApplyRequest) (resourcev2.MutationRequest, error) {
	params := input.Input
	_, pinned, err := applyReadIn(params)
	if err != nil {
		return resourcev2.MutationRequest{}, err
	}
	members := 2
	if pinned {
		members++
	}
	base, based := params.Map[applyBaseParam]
	if based {
		members++
	}
	object, hasObject := params.Map[applyObjectParam]
	revision, hasRevision := params.Map[applyRevisionParam]
	if params.Kind != mcpMapKind || len(params.Map) != members || !hasObject || !hasRevision {
		return resourcev2.MutationRequest{}, invalidApply(applyParameters)
	}
	if object.Kind != mcpMapKind || based && base.Kind != mcpMapKind {
		return resourcev2.MutationRequest{}, invalidApply("The applied object, and the one that was read, must be objects.")
	}
	if revision.Kind != applyStringKind || revision.String == "" {
		return resourcev2.MutationRequest{}, invalidApply("The applied object needs the revision it was read at.")
	}
	if input.Reference.Incarnation == nil {
		return resourcev2.MutationRequest{}, invalidApply("Apply needs the exact incarnation of the object that was read.")
	}
	request := ownDelete(resourcev2.MutationRequest{
		Route: input.Route, Reference: input.Reference, Operation: applyMutation, Input: object, ExpectedRevision: &revision.String,
	})
	if err := resourcev2.ValidateMutationRequest(request); err != nil {
		return resourcev2.MutationRequest{}, err
	}
	return request, nil
}

func applyTarget(pluginID string, request resourcev2.MutationRequest) Target {
	return Target{PluginID: pluginID, Subject: resourcev2.Subject{Route: request.Route, Reference: &request.Reference, Part: nil}, TypeTarget: nil}
}

// applyRunRequest is what the activity and the run history record of an apply: its target and its id. The object is not recorded.
func applyRunRequest(request resourcev2.MutationRequest) resourcev2.ActionRequest {
	var none resourcev2.Value
	none.Kind = valueKindNull
	return applyTarget("", request).Request(ApplyActionID, none)
}

// admitApply admits an apply or its preview as the caller's and refuses every caller but a window, before the plugin is read.
func (h *Hub) admitApply(ctx context.Context, pluginID, operation string, request resourcev2.MutationRequest) (context.Context, error) {
	action := request.Operation
	if operation != applyAdmission {
		action = ApplyActionID
	}
	ctx, err := h.host.Admit(ctx, operation, applyTarget(pluginID, request).Invocation(action))
	if err != nil {
		return ctx, err
	}
	if !humanInvocation(ctx) {
		return ctx, resourcev2.NewError(actionForbiddenCode, applyWindowOnly)
	}
	if originOf(ctx) != nil {
		return ctx, invalidApply("An apply cannot have a run origin.")
	}
	if err = h.runs.refuses(pluginID, "", request.Route.Connection); err != nil {
		return ctx, err
	}
	return ctx, nil
}

// applyProblem is the error an apply answers with: the resource's own class, the admitted request's ID, and whether the write was sent.
func applyProblem(ctx context.Context, err error, sent bool) error {
	request, _ := invocation.FromContext(ctx)
	problem := apperror.ForResource(err, request.ID())
	problem.NotDispatched = !sent
	problem.Unchanged = !sent || !unsettled(err)
	if !problem.Unchanged {
		problem.Err = MarkOutcomeUnknown(problem.Err)
		problem.Detail = UntoldChange(problem.Detail)
	}
	return problem
}

// RunNativeApply runs the host's apply for an admitted window: it reads the stored object through prepare, puts the edit onto it, holds the question's
// place, dry-runs the write where the plugin declares it, asks the person with every change, reads the object again (see settleApply), and sends one update
// or patch fenced by the revision read then. The run is recorded as an activity operation and an ActionRun. An edit that no longer holds on the object, one of what the server owns or one that cannot
// all be shown by the host, before anyone is asked; nothing is written without the person's yes.
func (h *Hub) RunNativeApply(ctx context.Context, pluginID string, input ApplyRequest, prepare func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error)) (sdkactivity.Record, error) {
	run := func(ctx context.Context) (sdkactivity.Record, error) {
		return h.runNativeApply(ctx, pluginID, input, prepare)
	}
	if pageLaneOf(ctx) == laneRun {
		return h.pageApply(ctx, pluginID, input, run)
	}
	return run(ctx)
}

func (h *Hub) runNativeApply(ctx context.Context, pluginID string, input ApplyRequest, prepare func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error)) (_ sdkactivity.Record, retErr error) {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), applyOperation, attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	var record sdkactivity.Record
	sent := false
	defer func() {
		if retErr != nil {
			retErr = applyProblem(ctx, retErr, sent)
		}
	}()
	request, err := ownApply(input)
	if err != nil {
		return record, err
	}
	ctx, err = h.admitApply(ctx, pluginID, applyAdmission, request)
	if err != nil {
		return record, err
	}
	// The person's own window saves without being asked. A page's save runs with no window only behind the rails (see pageRunsUnasked), and is asked otherwise.
	// As on every lane, a burst is asked, and so is any save while a plugin with no process of its own runs code in the window. The rails count each change once.
	var asks bool
	if pageLaneOf(ctx) == "" {
		asks = h.burst(ctx)
	} else {
		asks = !h.pageRunsUnasked(ctx)
	}
	// A caller of the plain run is asked as before: only a window that calls the asking way ([Service.RunAsking], [Service.RunApproved]) saves with no window.
	asks = asks || h.unbacked() || !hasDialog(ctx)
	if h.recorder == nil {
		return record, missingRecorder()
	}
	plan, err := prepare(ctx, request)
	if err != nil {
		return record, err
	}
	defer plan.Release()
	plan.unasked = !asks
	if err = readElsewhere(input.Input, plan.Representation); err != nil {
		return record, err
	}
	// draft is the edit as it came, of the revision the caller read.
	draft := request
	question, err := questionOf(plan, input.Input, draft)
	if err != nil {
		return record, err
	}
	// A question's place is held before the plugin is asked anything for it; a page's apply can be withdrawn from here on.
	var place *seat
	if asks {
		if place, err = h.reserveQuestion(plan.Context); err != nil {
			return record, err
		}
		defer place.release()
	}
	pending, err := h.beginApplyQuestion(plan)
	if err != nil {
		return record, err
	}
	defer pending.end()
	if err = dryRunQuestion(pending.ctx, &plan, input.Input, draft, &question); err != nil {
		return record, err
	}
	request = question.request
	recording, err := h.beginApplyRecording(pending, plan, request)
	if err != nil {
		return record, err
	}
	asked, write, review := question.write, question.write, question.review
	if asks {
		err = h.askApply(pending, recording, place, plan, write, &review)
		if err == nil {
			reread, cancel := context.WithTimeout(pending.ctx, ExecutionDeadline)
			write, err = settleApply(reread, plan, asked, request.Input, &review)
			if err == nil {
				err = plan.Recheck(reread, write.sent)
			}
			cancel()
			err = unsaved(err, applyUnsavedSentence)
		}
	} else {
		// The plan was just read: the write is checked as it goes.
		err = unsaved(plan.Recheck(pending.ctx, write.sent), applyUnsavedSentence)
	}
	if err == nil {
		err = h.runs.refuses(pluginID, "", request.Route.Connection)
	}
	answered := func() {}
	if err == nil {
		plan.Context, answered, err = h.AwaitWrite(plan.Context, pluginID, "", plan.DisplayName, recording)
	}
	defer answered()
	// Asked before the yes is used up and the write is kept: nothing below waits, so what ends the write until then sends nothing.
	var pass writegate.Pass
	if err == nil {
		pass, err = h.gate.Ask(plan.Context, pluginID, request.Route.Connection, writegate.Write)
	}
	if err == nil {
		err = pending.commit()
	}
	// What is about to be sent is not cut by the window that sent it going out of sight; a call that ended before sends nothing.
	if err == nil {
		err = KeepRunning(pending.ctx)
	}
	if err != nil {
		recordPredispatchFailure(pending.ctx, recording, err)
		return recording.Current(), err
	}
	markDispatched(recording)
	sent, err = h.dispatchApply(pluginID, pass, plan, asked, write, request.Input, &review)
	event := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if err != nil {
		caller, _ := invocation.FromContext(ctx)
		// A write that was sent ends as one: a refusal is a failure, and what nothing settles is unknown. One given up after a conflict is known not to be made.
		if event = failedActionEvent(err, caller.ID()); sent {
			event = nativeActionFailureEvent(err, caller.ID(), true)
			// The record says of an unknown save what the call answers.
			if event.Type == sdkaction.EventUnknown && resourcev2.ErrorCode(err) != actionCancelledCode {
				event.Error.Detail = UntoldChange(apperror.ForResource(err, caller.ID()).Detail)
			}
		} else if apperror.IsNotSent(err) && resourcev2.ErrorCode(err) == actionCancelledCode {
			event = cancelledActionEvent()
		}
	}
	recordActionSnapshot(recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
	return recording.Current(), err
}

// beginApplyQuestion opens the question's lifetime before anything is asked of the plugin for it.
func (h *Hub) beginApplyQuestion(plan ApplyPlan) (*pendingConsent, error) {
	pending, err := h.beginConsent(h.withTraceStageFilter(plan.Context), plan.Lifetime)
	if err != nil {
		return nil, err
	}
	if flight, paged := plan.Context.Value(pageApplyFlightKey{}).(*pageApplyFlight); paged {
		// A page's apply can be withdrawn by its window until the person's yes commits it: the withdrawal cancels a dry run in flight.
		flight.attach(pending)
	}
	return pending, nil
}

// reviewDryRun adds what the plugin's dry run would store other than the edit, for a plugin that answers one of the write. A write the server refuses
// in its dry run is not asked about. However much the server would do on its own, it never refuses the edit: what is not listed is counted.
func reviewDryRun(ctx context.Context, plan ApplyPlan, write applyWrite, draft resourcev2.Value, review *applyReview) error {
	if !write.previews {
		return nil
	}
	would, err := dryRunApply(ctx, plan, write.sent, draft)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return err
	}
	review.server, review.checked = plan.serverDiff(draft, would), true
	return nil
}

// beginApplyRecording opens the run's recording, before the person is asked, as the host's delete does.
func (h *Hub) beginApplyRecording(pending *pendingConsent, plan ApplyPlan, request resourcev2.MutationRequest) (Recording, error) {
	caller, _ := invocation.FromContext(plan.Context)
	recordCtx := pending.recordingContext(pending.ctx, sdkaction.OutcomeCancelled)
	var presentation *resourcev2.ActivityPresentation
	if page := pageOf(plan.Context, caller.Target()) != ""; page || plan.unasked {
		run := applyRunRequest(request)
		presentation = new(actionRecordPresentation(&run))
		switch {
		case !page:
			presentation.Message = applySheetRecord
		case plan.unasked:
			presentation.Message = applyUnaskedRecord
		default:
			presentation.Message = applyPageRecord
		}
	}
	return h.recorder.Begin(recordCtx, caller.Target().Provider, applyRunRequest(request), presentation, "")
}

const (
	// applyTitle is the title of an apply, whoever asks: the action and the object first, and who asks on the line under it (PageOf).
	applyTitle = "Apply changes to " + namePlaceholder + "?"
	// applyPageRecord is what the activity operation of a page's apply says of where it came from.
	applyPageRecord = "Started by a page of the plugin."
	// applyUnaskedRecord is what it says where nobody was asked in a window.
	applyUnaskedRecord = "Started from the page."
	// applySheetRecord is what it says of the window's own save that nobody was asked about: the edit sheet's, the one caller of an apply in the window.
	applySheetRecord = "Started from the edit sheet."
)

// pageOf is the plugin whose page started this run, or empty for the window's own.
func pageOf(ctx context.Context, target invocation.Target) string {
	if pageLaneOf(ctx) == "" {
		return ""
	}
	return target.Provider
}

// askApply puts the question to the person, in the place held for it. It always carries every change that is sent, host-built, and after a dry run every
// difference of the server's.
func (h *Hub) askApply(pending *pendingConsent, recording Recording, place *seat, plan ApplyPlan, write applyWrite, review *applyReview) error {
	caller, _ := invocation.FromContext(plan.Context)
	target := caller.Target()
	sent := write.sent
	arguments := applyConsentArguments{
		Route: sent.Route, Reference: sent.Reference, ExpectedRevision: *sent.ExpectedRevision, Object: nil, Patch: nil,
	}
	body, summary := any(sent.Input), &arguments.Object
	if sent.Patch != nil {
		body, summary = sent.Patch, &arguments.Patch
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	*summary = &applyObjectSummary{SHA256: hex.EncodeToString(digest[:]), Bytes: len(encoded)}
	argumentsJSON, err := json.Marshal(arguments)
	if err != nil {
		return invalidApply("The apply cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: "Apply changes", Message: review.message(write), Label: applyLabel}
	confirmation := humanConfirmation(target, plan.Generation, plan.Digest, string(argumentsJSON), plan.Revision, sdkaction.EffectWrite, text, sent.Reference.Incarnation)
	confirmation.Subject = resourceSubject(target, plan.DisplayName, 1)
	SetPlainTitle(&confirmation, applyTitle, text.Title, confirmation.Subject.Name)
	confirmation.PageOf = pageOf(plan.Context, target)
	reason := access.RunContext{
		CheckID: "", CheckTitle: "", Message: "", Evidence: nil, Verification: "",
		Changes: applyRows(review.sent.changes), OmittedChanges: 0, PreviewedAt: new(time.Now().UTC()), Unchecked: !review.checked,
		ServerChanges: applyRows(review.server.changes), OmittedServerChanges: review.server.unlisted(),
	}
	confirmation.Context = &reason
	err = h.askSeated(askingAbout(pending.ctx, recording), place, confirmation)
	pending.answered(err == nil)
	if err == nil {
		err = KeepRunning(pending.ctx)
	}
	return err
}

// ApplyPreview is what Service.Preview answers for an apply: the changes the write makes of what was read and, after a dry run, where what the server would
// store differs from the edit. In Server, before is what was asked for and after what the server would store.
type ApplyPreview struct {
	Preview sdkaction.Preview
	Server  []sdkaction.Change
}

// MarshalJSON writes the preview's three lists and, when there is any, the server's differences.
func (p ApplyPreview) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Changes  []sdkaction.Change `json:"changes"`
		Warnings []string           `json:"warnings"`
		Blockers []string           `json:"blockers"`
		Server   []sdkaction.Change `json:"server,omitempty"`
	}{p.Preview.Changes, p.Preview.Warnings, p.Preview.Blockers, p.Server})
}

// PreviewNativeApply answers what an apply would change, for an admitted window, without asking, recording or writing: the host's own list of what the
// write sends and, for a plugin that answers a dry run of it, where what that one dry run would store differs from the edit; otherwise it is marked as
// not checked by the server. What a run would refuse is a blocker. It reads the stored object as the run does, so a stale revision is refused here too.
// A window has at most actionRealmQuota previews in flight, of any kind.
func (h *Hub) PreviewNativeApply(ctx context.Context, pluginID string, input resourcev2.ActionRequest, prepare func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error)) (_ ApplyPreview, retErr error) {
	var none ApplyPreview
	ctx, span := h.startPreview(ctx)
	defer func() {
		if retErr != nil {
			retErr = applyProblem(ctx, retErr, false)
		}
		endActionStage(span, retErr)
	}()
	if input.Action != ApplyActionID || input.TypeTarget != nil || input.OperationID != "" || input.ExpectedDescriptor != nil {
		return none, invalidApply("Invalid apply preview.")
	}
	request, err := ownApply(ApplyRequest{Route: input.Route, Reference: input.Reference, Input: input.Input})
	if err != nil {
		return none, err
	}
	ctx, err = h.admitApply(ctx, pluginID, "resource.ActionPreview", request)
	if err != nil {
		return none, err
	}
	release, err := h.runs.reservePreview(ctx)
	if err != nil {
		return none, err
	}
	defer release()
	plan, err := prepare(ctx, request)
	if err != nil {
		return none, err
	}
	defer plan.Release()
	if err = readElsewhere(input.Input, plan.Representation); err != nil {
		return none, err
	}
	var preview ApplyPreview
	err = whileMoved(plan.Context, &plan, func() error {
		onNow, _, ontoErr := writeOnto(plan, input.Input, request)
		if ontoErr != nil {
			return ontoErr
		}
		preview, ontoErr = h.previewApplyPlan(plan, onNow)
		return ontoErr
	})
	if err != nil {
		return none, err
	}
	return preview, nil
}

func (h *Hub) previewApplyPlan(plan ApplyPlan, request resourcev2.MutationRequest) (ApplyPreview, error) {
	var none ApplyPreview
	write := applyWriteOf(plan, request)
	var review applyReview
	review.sent = write.diff(plan)
	var blockers, warnings []string
	for _, refusal := range []string{ownedRefusal(plan, request.Input), WriteOnlyRefusal(plan.WriteOnly, plan.Stored, write.sent.Patch), review.sent.refusal()} {
		if refusal != "" {
			blockers = append(blockers, refusal)
		}
	}
	// An edit a run would refuse sends the plugin nothing.
	if write.previews && len(blockers) == 0 {
		would, err := dryRunApply(plan.Context, plan, write.sent, request.Input)
		if err != nil {
			return none, err
		}
		review.server, review.checked = plan.serverDiff(request.Input, would), true
	}
	if !write.previews {
		warnings = append(warnings, ApplyNoPreviewWarning)
	}
	if !review.checked {
		warnings = append(warnings, ApplyUncheckedWarning)
	}
	server, err := applyPreview(review.server, plan.Sensitive, nil)
	if err != nil {
		return none, err
	}
	if more := review.server.unlisted() + len(review.server.changes) - len(server.Changes); more > 0 {
		warnings = append(warnings, strconv.Itoa(more)+applyServerSuffix)
	}
	preview, err := applyPreview(review.sent, plan.Sensitive, blockers, warnings...)
	if err != nil {
		return none, err
	}
	return ApplyPreview{Preview: preview, Server: server.Changes}, nil
}

const (
	applyOmittedSuffix = " more changes are not listed."
	applyUnshownSuffix = " changes are at paths that cannot be shown."
	applyMergedSuffix  = " more changes are inside hidden fields that are already listed."
	applyServerSuffix  = " more differences of the server's are not listed."
)

// applyPreview is the change list as a preview: the host's warnings first, then the count of what it does not list, bounded and redacted as a plugin's
// preview is. A list longer than a preview's, and a full list of long values past the byte budget, lose whole changes from the end, which are counted,
// with the count's own warning inside the budget. A blocker is never dropped.
func applyPreview(diff applyDiff, sensitive bool, blockers []string, lead ...string) (sdkaction.Preview, error) {
	changes := diff.changes
	if changes == nil {
		changes = []sdkaction.Change{}
	}
	omitted := diff.omitted
	if more := len(changes) - sdkaction.MaxPreviewChanges; more > 0 {
		changes, omitted = changes[:sdkaction.MaxPreviewChanges], omitted+more
	}
	for {
		warnings := append([]string{}, lead...)
		if omitted > 0 {
			warnings = append(warnings, strconv.Itoa(omitted)+applyOmittedSuffix)
		}
		if diff.unshown > 0 {
			warnings = append(warnings, strconv.Itoa(diff.unshown)+applyUnshownSuffix)
		}
		if diff.merged > 0 {
			warnings = append(warnings, strconv.Itoa(diff.merged)+applyMergedSuffix)
		}
		preview := sdkaction.Preview{Changes: changes, Warnings: warnings, Blockers: append([]string{}, blockers...)}
		err := resourcev2.ValidateActionPreview(preview)
		if err == nil {
			// The values that may be secrets were taken out of the diff (see [ApplyPlan.scope]).
			return redactPreview(preview, sensitive, nil)
		}
		if !errors.Is(err, sdkaction.ErrLimit) || len(changes) == 0 {
			return sdkaction.Preview{}, err
		}
		changes = changes[:len(changes)-1]
		omitted++
	}
}

// ApplyScope is what the host may show of the value at one pointer of an applied object. The resource controller builds it from the host's rules for
// the names of secrets and from the type's schema; the diff asks it only about the pointers it lists.
type ApplyScope interface {
	// Member is the scope of the member or element that token names.
	Member(token string) ApplyScope
	// Hidden says that the value here, and every value beneath it, is never shown.
	Hidden() bool
	// Declares says that the type's schema declares a member of this name here, set or not.
	Declares(name string) bool
	// Secret says that the name of this member, or of one on the way to it, is a secret's: a key of a value beneath it may be the secret itself.
	Secret() bool
}

// diffApply compares the stored body with the edited copy. Objects are compared member by member and lists element by element, in order, with what a list
// gains or loses at its tail; any other difference replaces the value. A body that differs in any way lists or counts at least one change. scope is the
// scope of the body (nil: nothing is hidden): a change to a hidden member lists where and how, with no value. Past the display bound the rest is counted,
// one for each member that differs, with no scope asked and no value encoded. A change at a path that cannot be shown as it is, or that is past the
// path bound, is counted apart. A side of a change that is a map or a list and shows nothing is followed by what differs inside it.
func diffApply(stored, draft resourcev2.Value, scope ApplyScope) applyDiff {
	var diff applyDiff
	diff.walk("", scope, stored, draft)
	return diff
}

// diff is diffApply under the plan's privacy.
func (plan ApplyPlan) diff(before, after resourcev2.Value) applyDiff {
	var diff applyDiff
	scope, sensitive := plan.scope(before, after)
	diff.sensitive = sensitive
	diff.walk("", scope, before, after)
	return diff
}

// serverDiff is diff of what was asked for and what the server would store.
func (plan ApplyPlan) serverDiff(asked, would resourcev2.Value) applyDiff {
	var diff applyDiff
	scope, sensitive := plan.scope(asked, would)
	diff.sensitive, diff.server = sensitive, true
	diff.walk("", scope, asked, would)
	return diff
}

func (d *applyDiff) full() bool { return len(d.changes) == maxApplyChanges }

// unlisted counts the changes the list does not show.
func (d *applyDiff) unlisted() int { return d.omitted + d.unshown }

func (d *applyDiff) add(change sdkaction.Change) {
	if d.full() {
		d.omitted++
		return
	}
	d.changes = append(d.changes, change)
}

func (d *applyDiff) memberScope(scope ApplyScope, token string) ApplyScope {
	if scope == nil {
		return nil
	}
	d.scopes++
	return scope.Member(token)
}

func (d *applyDiff) walk(path string, scope ApplyScope, before, after resourcev2.Value) {
	switch {
	case before.Kind == mcpMapKind && after.Kind == mcpMapKind:
		d.walkMap(path, scope, before.Map, after.Map)
	case before.Kind == applyListKind && after.Kind == applyListKind:
		if d.server && reordered(before.List, after.List) {
			shownBefore, shownAfter := d.sides(scope, before, after)
			d.add(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: shownBefore, After: shownAfter})
			return
		}
		d.walkList(path, scope, before.List, after.List)
	case !sameValue(before, after):
		d.replace(path, scope, before, after)
	}
}

// memberKeys are the members of either map, in order.
func memberKeys(before, after map[string]resourcev2.Value) []string {
	keys := slices.Collect(maps.Keys(before))
	for key := range after {
		if _, stored := before[key]; !stored {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func (d *applyDiff) walkMap(path string, scope ApplyScope, before, after map[string]resourcev2.Value) {
	for _, key := range memberKeys(before, after) {
		b, stored := before[key]
		a, kept := after[key]
		if stored && kept && sameValue(b, a) {
			continue
		}
		if d.full() {
			d.countKey(len(path), key, b, a, stored, kept)
			continue
		}
		child, ok := childPointer(path, key)
		if !ok {
			// A key that cannot be read as it is could read like another: its change is counted, and its siblings are listed as they are.
			d.unshown++
			continue
		}
		d.member(child, scope, key, b, a, stored, kept)
	}
}

func (d *applyDiff) walkList(path string, scope ApplyScope, before, after []resourcev2.Value) {
	shared := min(len(before), len(after))
	element := func(i int, b, a resourcev2.Value, stored, kept bool) {
		if d.full() {
			d.countElement(len(path), i, b, a, stored, kept)
			return
		}
		index := strconv.Itoa(i)
		child := path + "/" + index
		if len(child) > sdkaction.MaxPreviewPathBytes {
			d.unshown++
			return
		}
		d.member(child, scope, index, b, a, stored, kept)
	}
	for i := range shared {
		if !sameValue(before[i], after[i]) {
			element(i, before[i], after[i], true, true)
		}
	}
	for i := shared; i < len(before); i++ {
		element(i, before[i], noValue(), true, false)
	}
	for i := shared; i < len(after); i++ {
		element(i, noValue(), after[i], false, true)
	}
}

// noValue stands for the side of a change that has none: the element a list gains has no value before, and the one it loses none after.
func noValue() resourcev2.Value {
	var none resourcev2.Value
	return none
}

// member lists the change of one member or element of parent. A hidden one says only where and how it changes. Past the display bound it is counted.
func (d *applyDiff) member(path string, parent ApplyScope, token string, before, after resourcev2.Value, stored, kept bool) {
	if d.full() {
		d.count(len(path), before, after, stored, kept)
		return
	}
	scope := d.memberScope(parent, token)
	hidden := scope != nil && scope.Hidden()
	switch {
	case !stored:
		change := sdkaction.Change{Path: path, Op: sdkaction.ChangeAdd, Before: "", After: ""}
		if hidden {
			d.add(change)
			return
		}
		change.After = d.shown(scope, after)
		d.list(change, scope, noValue(), after)
	case !kept:
		change := sdkaction.Change{Path: path, Op: sdkaction.ChangeRemove, Before: "", After: ""}
		if hidden {
			d.add(change)
			return
		}
		change.Before = d.shown(scope, before)
		d.list(change, scope, before, noValue())
	case hidden:
		d.beneath(before, after)
		d.add(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: "", After: ""})
	default:
		d.walk(path, scope, before, after)
	}
}

// beneath counts what differs under a hidden field beyond the one row that says it changes.
func (d *applyDiff) beneath(before, after resourcev2.Value) {
	if before.Kind != after.Kind || !isContainer(before) {
		return
	}
	var under applyDiff
	under.server = d.server
	under.count(0, before, after, true, true)
	d.merged += max(under.omitted+under.unshown-1, 0)
}

// count counts the changes the diff would list for a member that differs, at a path of pathLen bytes, by structure alone: no scope is asked, no value
// encoded and no path built. A key that cannot be shown, or a path past the bound, is counted apart, as the listing does.
func (d *applyDiff) count(pathLen int, before, after resourcev2.Value, stored, kept bool) {
	switch {
	case !stored || !kept:
		d.omitted++
	case before.Kind == mcpMapKind && after.Kind == mcpMapKind:
		d.countMap(pathLen, before.Map, after.Map)
	case before.Kind == applyListKind && after.Kind == applyListKind && (!d.server || !reordered(before.List, after.List)):
		d.countList(pathLen, before.List, after.List)
	default:
		d.omitted++
	}
}

func (d *applyDiff) countMap(pathLen int, before, after map[string]resourcev2.Value) {
	for key, b := range before {
		a, remains := after[key]
		if !remains || !sameValue(b, a) {
			d.countKey(pathLen, key, b, a, true, remains)
		}
	}
	for key, a := range after {
		if _, existed := before[key]; !existed {
			d.countKey(pathLen, key, noValue(), a, false, true)
		}
	}
}

func (d *applyDiff) countList(pathLen int, before, after []resourcev2.Value) {
	shared := min(len(before), len(after))
	for i := range shared {
		if !sameValue(before[i], after[i]) {
			d.countElement(pathLen, i, before[i], after[i], true, true)
		}
	}
	for i := shared; i < len(before); i++ {
		d.countElement(pathLen, i, before[i], noValue(), true, false)
	}
	for i := shared; i < len(after); i++ {
		d.countElement(pathLen, i, noValue(), after[i], false, true)
	}
}

func (d *applyDiff) countKey(parentLen int, key string, before, after resourcev2.Value, stored, kept bool) {
	childLen := parentLen + 1 + len(key) + strings.Count(key, "~") + strings.Count(key, "/")
	if !plainKey(key) || childLen > sdkaction.MaxPreviewPathBytes {
		d.unshown++
		return
	}
	d.count(childLen, before, after, stored, kept)
}

func (d *applyDiff) countElement(parentLen, index int, before, after resourcev2.Value, stored, kept bool) {
	digits := 1
	for rest := index; rest >= 10; rest /= 10 {
		digits++
	}
	childLen := parentLen + 1 + digits
	if childLen > sdkaction.MaxPreviewPathBytes {
		d.unshown++
		return
	}
	d.count(childLen, before, after, stored, kept)
}

// replace lists a value replaced whole. Two sides that would read the same while the values differ (a number of another kind, a timestamp for a string)
// are both withheld: no change shows two sides that read alike.
func (d *applyDiff) replace(path string, scope ApplyScope, before, after resourcev2.Value) {
	shownBefore, shownAfter := d.sides(scope, before, after)
	d.list(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: shownBefore, After: shownAfter}, scope, before, after)
}

// sides is what a person reads of the two sides of a value replaced whole.
func (d *applyDiff) sides(scope ApplyScope, before, after resourcev2.Value) (string, string) {
	shownBefore, shownAfter := d.shown(scope, before), d.shown(scope, after)
	if shownBefore != "" && shownBefore == shownAfter {
		return "", ""
	}
	return shownBefore, shownAfter
}

// reordered says that a list of objects of the same length holds one of them unchanged at another place: compared place by place it would read as a
// change of every member of every element. A list that grows or shrinks is compared place by place, so that what it gains is read.
func reordered(before, after []resourcev2.Value) bool {
	if len(before) != len(after) || !allObjects(before) || !allObjects(after) {
		return false
	}
	places := make(map[string]int, len(before))
	for i := range before {
		encoded, err := json.Marshal(before[i])
		if err != nil {
			return false
		}
		places[string(encoded)] = i
	}
	for i := range after {
		if sameValue(before[i], after[i]) {
			continue
		}
		encoded, err := json.Marshal(after[i])
		if err != nil {
			return false
		}
		if from, stored := places[string(encoded)]; stored && from != i {
			return true
		}
	}
	return false
}

func allObjects(values []resourcev2.Value) bool {
	return !slices.ContainsFunc(values, func(value resourcev2.Value) bool { return value.Kind != mcpMapKind })
}

// list lists a change of a value that is not hidden, and then what is inside a side of it that is a map or a list and shows nothing: no change hides
// what it does because one side of it is too large, or holds something private.
func (d *applyDiff) list(change sdkaction.Change, scope ApplyScope, before, after resourcev2.Value) {
	d.add(change)
	withheldBefore := change.Before == "" && isContainer(before)
	withheldAfter := change.After == "" && isContainer(after)
	switch {
	case !withheldBefore && !withheldAfter:
	case before.Kind == after.Kind:
		d.walk(change.Path, scope, before, after)
	default:
		if withheldBefore {
			d.walk(change.Path, scope, before, emptyLike(before))
		}
		if withheldAfter {
			d.walk(change.Path, scope, emptyLike(after), after)
		}
	}
}

func isContainer(value resourcev2.Value) bool {
	return value.Kind == mcpMapKind || value.Kind == applyListKind
}

func emptyLike(value resourcev2.Value) resourcev2.Value {
	empty := noValue()
	empty.Kind = value.Kind
	return empty
}

// sameValue compares two values as the SDK keeps them: by kind, and a double by its bits, so that 0 and -0 differ.
func sameValue(a, b resourcev2.Value) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case applyBoolKind:
		return a.Bool == b.Bool
	case applyStringKind:
		return a.String == b.String
	case applyIntKind:
		return a.Int == b.Int
	case applyUintKind:
		return a.Uint == b.Uint
	case applyDoubleKind:
		return math.Float64bits(a.Double) == math.Float64bits(b.Double)
	case "timestamp":
		return a.Timestamp == b.Timestamp
	case applyListKind:
		return slices.EqualFunc(a.List, b.List, sameValue)
	case mcpMapKind:
		return maps.EqualFunc(a.Map, b.Map, sameValue)
	default:
		return true
	}
}

// childPointer is the JSON Pointer of a member. Only a key of printable ASCII with single inner spaces is written as it is: any other key could read
// like another, so it has none. A path past the preview's bound has none either.
func childPointer(parent, key string) (string, bool) {
	if !plainKey(key) {
		return "", false
	}
	child := parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
	return child, len(child) <= sdkaction.MaxPreviewPathBytes && agentout.Redact(child) == child
}

func plainKey(key string) bool {
	if key == "" || key[0] == ' ' || key[len(key)-1] == ' ' || strings.Contains(key, "  ") {
		return false
	}
	for i := range len(key) {
		if key[i] < ' ' || key[i] > '~' {
			return false
		}
	}
	return true
}

// shown is what a person reads of a value: its JSON text with every character outside printable ASCII, and every space that follows a space, written
// as an escape, so that two values never read alike. It is empty, and the value withheld, when the value holds a private member, does not fit the
// preview's bound, or holds what the redactor would change.
func (d *applyDiff) shown(scope ApplyScope, value resourcev2.Value) string {
	budget := sdkaction.MaxPreviewValueBytes
	if d.sensitive || !withinShownBudget(value, &budget) || d.hiddenWithin(scope, value) {
		return ""
	}
	d.encodes++
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return ""
	}
	encoded, err := json.Marshal(native)
	if err != nil {
		return ""
	}
	text := escapedText(encoded)
	probe := sdkaction.Preview{Changes: []sdkaction.Change{{Path: "", Op: sdkaction.ChangeReplace, Before: text, After: ""}}, Warnings: nil, Blockers: nil}
	if len(text) > sdkaction.MaxPreviewValueBytes || probe.Validate() != nil || agentout.Redact(text) != text {
		return ""
	}
	return text
}

// hiddenWithin says whether a value about to be shown holds a member that is never shown. It is asked only of a value within the display bound.
func (d *applyDiff) hiddenWithin(scope ApplyScope, value resourcev2.Value) bool {
	if scope == nil {
		return false
	}
	switch value.Kind {
	case mcpMapKind:
		for key, member := range value.Map {
			if child := d.memberScope(scope, key); child.Hidden() || d.hiddenWithin(child, member) {
				return true
			}
		}
	case applyListKind:
		for i, element := range value.List {
			if child := d.memberScope(scope, strconv.Itoa(i)); child.Hidden() || d.hiddenWithin(child, element) {
				return true
			}
		}
	}
	return false
}

func escapedText(encoded []byte) string {
	var b strings.Builder
	b.Grow(len(encoded))
	space := false
	for _, r := range string(encoded) {
		switch {
		case r == ' ' && !space:
			b.WriteByte(' ')
			space = true
			continue
		case r > ' ' && r <= '~':
			b.WriteRune(r)
		case r > surrogateBoundary:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		space = false
	}
	return b.String()
}

// withinShownBudget spends the budget on a lower bound of the value's JSON size and stops as soon as it runs out.
func withinShownBudget(value resourcev2.Value, budget *int) bool {
	const separators = 2
	*budget -= separators + len(value.String) + len(value.Int) + len(value.Uint) + len(value.Timestamp)
	if *budget < 0 {
		return false
	}
	for i := range value.List {
		if !withinShownBudget(value.List[i], budget) {
			return false
		}
	}
	for key, member := range value.Map {
		*budget -= len(key)
		if *budget < 0 || !withinShownBudget(member, budget) {
			return false
		}
	}
	return true
}
