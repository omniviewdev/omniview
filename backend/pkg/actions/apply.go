package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ApplyActionID belongs to the host, never to a provider action handler. It is the host id form
// `ident.HostActionID{Area: "resource", Verb: "apply", Major: 1}` writes.
const ApplyActionID = "omniview/resource.apply.v1"

// ApplyUncheckedWarning is what an apply's change list says when the host computed it itself, from the stored object and the edited copy:
// the plugin's server has not checked the change.
const ApplyUncheckedWarning = "The server has not checked this change."

// applyOperation names an apply's span and its refusals before admission.
const applyOperation = "resource.Apply"

const (
	applyLabel         = "Apply"
	applyResourceTitle = "Apply resource"
	applyWindowOnly    = "Apply requires an admitted window."
	applyObjectParam   = "object"
	applyRevisionParam = "expectedRevision"
	// applyMutation is the mutation an apply sends: the update operation the catalog admits under its mutationUpdate capability.
	applyMutation = "update"
	// applyAdmission is the operation a run of an apply is admitted as: the caller's own mutation of the target.
	applyAdmission  = "resource.Mutate"
	applyStringKind = "string"
)

// ApplyHubEntry is the host's apply as the catalog lists it: a write of one whole edited object, fenced by the revision it was read at. The window runs it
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
			},
			Required: []string{applyObjectParam, applyRevisionParam}, Description: "", AdditionalProperties: new(false),
		}.Ptr(),
		OutputSchema: nil, Hidden: false, Group: "", Order: 0,
		Confirmation: &sdkaction.Confirmation{Title: "Apply changes?", Message: "The resource will be replaced with the edited copy.", Label: applyLabel},
		Availability: nil, Cancellation: "", DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: false, OpenWorld: false, Keybinding: "",
		Presentation: &sdkaction.Presentation{Primary: false, Palette: nil, Agent: new(false)}, Bulk: false, Preview: sdkaction.PreviewDryRun, Follows: nil,
		MinIntervalMs: 0, ConnectionOwner: "",
	}}
}

func applyParam(typ sdkaction.SchemaType, description string) sdkaction.SchemaProperty {
	return sdkaction.SchemaProperty{
		Type: typ, Description: description, Enum: nil, Minimum: nil, Maximum: nil, MinLength: nil, Properties: nil, Required: nil,
		AdditionalProperties: nil, Items: nil,
	}
}

// ApplyRequest names one object and carries the parameters of the apply entry: the whole edited object and the revision it was read at. A window
// cannot supply consent, an origin, a context or an operation id.
type ApplyRequest struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Input     resourcev2.Value             `json:"input"`
}

// ApplyPlan is assembled by the resource controller, not decoded from a window. Stored is the body of the whole stored record at the expected revision:
// the controller refuses a projection of it and a record with another revision. Recheck runs after consent and before dispatch; Dispatch sends the exact
// update. Release drops the captured provider generation.
type ApplyPlan struct {
	Context     context.Context
	Lifetime    context.Context
	Generation  string
	Digest      string
	DisplayName string
	Revision    uint64
	Stored      resourcev2.Value
	Sensitive   bool
	Recheck     func(context.Context) error
	Dispatch    func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error)
	Release     func()
}

// applyDiff is the host's own change list of an apply, in path order: at most sdkaction.MaxPreviewChanges changes, and the count of the rest.
type applyDiff struct {
	changes []sdkaction.Change
	omitted int
}

type applyObjectSummary struct {
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// applyConsentArguments is what the question carries of the request. The object may hold secrets: the question shows its digest and size, and the change
// list says what differs.
type applyConsentArguments struct {
	Route            resourcev2.AccessRoute       `json:"route"`
	Reference        resourcev2.ResourceReference `json:"reference"`
	ExpectedRevision string                       `json:"expectedRevision"`
	Object           applyObjectSummary           `json:"object"`
}

func invalidApply(message string) error {
	return resourcev2.NewError("INVALID_REQUEST", message)
}

// ownApply reads the parameters of an apply and builds the one update it sends: the whole object, fenced by its revision. It copies what it keeps.
func ownApply(input ApplyRequest) (resourcev2.MutationRequest, error) {
	params := input.Input
	if params.Kind != mcpMapKind || len(params.Map) != 2 {
		return resourcev2.MutationRequest{}, invalidApply("Apply takes exactly an object and the revision it was read at.")
	}
	object, hasObject := params.Map[applyObjectParam]
	revision, hasRevision := params.Map[applyRevisionParam]
	if !hasObject || !hasRevision {
		return resourcev2.MutationRequest{}, invalidApply("Apply takes exactly an object and the revision it was read at.")
	}
	if object.Kind != mcpMapKind {
		return resourcev2.MutationRequest{}, invalidApply("The applied object must be an object.")
	}
	if revision.Kind != applyStringKind || revision.String == "" {
		return resourcev2.MutationRequest{}, invalidApply("The applied object needs the revision it was read at.")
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
	if h.runs.Blocked(pluginID) {
		return ctx, unavailableAction()
	}
	return ctx, nil
}

// applyProblem is the error an apply answers with: the resource's own class, the admitted request's ID, and whether the write was sent.
func applyProblem(ctx context.Context, err error, sent bool) error {
	request, _ := invocation.FromContext(ctx)
	problem := apperror.ForResource(err, request.ID())
	problem.NotDispatched = !sent
	if sent {
		problem.Err = MarkOutcomeUnknown(problem.Err)
	}
	return problem
}

// RunNativeApply runs the host's apply for an admitted window: it reads the stored object through prepare, asks the person with the change list, and
// sends one update fenced by the revision the object was read at. The run is recorded as an activity operation and an ActionRun. A stale revision is
// refused by prepare before anyone is asked; nothing is written without the person's yes.
func (h *Hub) RunNativeApply(ctx context.Context, pluginID string, input ApplyRequest, prepare func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error)) (_ sdkactivity.Record, retErr error) {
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
	if h.recorder == nil {
		return record, missingRecorder()
	}
	plan, err := prepare(ctx, request)
	if err != nil {
		return record, err
	}
	defer plan.Release()
	diff := diffApply(plan.Stored, request.Input)
	preview, err := applyPreview(diff, plan.Sensitive)
	if err != nil {
		return record, err
	}
	consent, err := h.beginApply(plan, request)
	if err != nil {
		return record, err
	}
	defer consent.pending.end()
	// The question lists what the preview lists. What the diff or the preview's bound left out is counted.
	omitted := diff.omitted + len(diff.changes) - len(preview.Changes)
	err = h.askApply(consent.pending.ctx, plan, request, preview.Changes, omitted)
	if err == nil {
		err = plan.Recheck(consent.pending.ctx)
	}
	if err == nil && h.runs.Blocked(pluginID) {
		err = unavailableAction()
	}
	if err == nil {
		err = consent.pending.commit()
	}
	if err != nil {
		recordPredispatchFailure(consent.pending.ctx, consent.recording, err)
		return consent.recording.Current(), err
	}
	sent = true
	markDispatched(consent.recording)
	_, err = plan.Dispatch(plan.Context, request)
	event := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if err != nil {
		// A failed reply does not say whether the plugin wrote: the outcome is unknown.
		caller, _ := invocation.FromContext(ctx)
		event = unobservedActionEvent(err, caller.ID())
	}
	recordActionSnapshot(consent.recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
	return consent.recording.Current(), err
}

type applyConsent struct {
	pending   *pendingConsent
	recording Recording
}

// beginApply opens the question's lifetime and the run's recording, before the person is asked, as the host's delete does.
func (h *Hub) beginApply(plan ApplyPlan, request resourcev2.MutationRequest) (*applyConsent, error) {
	caller, _ := invocation.FromContext(plan.Context)
	pending, err := h.beginConsent(h.withTraceStageFilter(plan.Context), plan.Lifetime)
	if err != nil {
		return nil, err
	}
	recordCtx := pending.recordingContext(pending.ctx, sdkaction.OutcomeCancelled)
	recording, err := h.recorder.Begin(recordCtx, caller.Target().Provider, applyRunRequest(request), nil, "")
	if err != nil {
		pending.end()
		return nil, err
	}
	return &applyConsent{pending: pending, recording: recording}, nil
}

// askApply puts the question to the person. It always carries the change list, host-built and bounded, marked as not checked by the server.
func (h *Hub) askApply(ctx context.Context, plan ApplyPlan, request resourcev2.MutationRequest, changes []sdkaction.Change, omitted int) error {
	caller, _ := invocation.FromContext(plan.Context)
	target := caller.Target()
	encoded, err := request.Input.MarshalJSON()
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	arguments, err := json.Marshal(applyConsentArguments{
		Route: request.Route, Reference: request.Reference, ExpectedRevision: *request.ExpectedRevision,
		Object: applyObjectSummary{SHA256: hex.EncodeToString(digest[:]), Bytes: len(encoded)},
	})
	if err != nil {
		return invalidApply("The apply cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: "Apply changes", Message: "This replaces the resource with the edited copy.", Label: applyLabel}
	confirmation := humanConfirmation(target, plan.Generation, plan.Digest, string(arguments), plan.Revision, sdkaction.EffectWrite, text, request.Reference.Incarnation)
	confirmation.Subject = resourceSubject(target, plan.DisplayName, 1)
	reason := access.RunContext{
		CheckID: "", CheckTitle: "", Message: "", Evidence: nil, Verification: "",
		Changes: nil, OmittedChanges: 0, PreviewedAt: new(time.Now().UTC()), Unchecked: true,
	}
	reason.Changes, reason.OmittedChanges = consentChanges(changes)
	reason.OmittedChanges += omitted
	confirmation.Context = &reason
	return h.askApprover(ctx, confirmation)
}

// PreviewNativeApply answers what an apply would change, for an admitted window, without asking, recording or writing: the host's own diff of the stored
// object and the edited copy, marked as not checked by the server. It reads the stored object as the run does, so a stale revision is refused here too.
func (h *Hub) PreviewNativeApply(ctx context.Context, pluginID string, input resourcev2.ActionRequest, prepare func(context.Context, resourcev2.MutationRequest) (ApplyPlan, error)) (_ sdkaction.Preview, retErr error) {
	ctx, span := h.startPreview(ctx)
	defer func() {
		if retErr != nil {
			retErr = applyProblem(ctx, retErr, false)
		}
		endActionStage(span, retErr)
	}()
	if input.Action != ApplyActionID || input.TypeTarget != nil || input.OperationID != "" || input.ExpectedDescriptor != nil {
		return sdkaction.Preview{}, invalidApply("Invalid apply preview.")
	}
	request, err := ownApply(ApplyRequest{Route: input.Route, Reference: input.Reference, Input: input.Input})
	if err != nil {
		return sdkaction.Preview{}, err
	}
	ctx, err = h.admitApply(ctx, pluginID, "resource.ActionPreview", request)
	if err != nil {
		return sdkaction.Preview{}, err
	}
	release, err := h.runs.reservePreview(ctx)
	if err != nil {
		return sdkaction.Preview{}, err
	}
	defer release()
	plan, err := prepare(ctx, request)
	if err != nil {
		return sdkaction.Preview{}, err
	}
	defer plan.Release()
	return applyPreview(diffApply(plan.Stored, request.Input), plan.Sensitive)
}

const applyOmittedSuffix = " more changes are not listed."

// applyPreview is the change list as a preview: the host's warning first, then the count of what it does not list, bounded and redacted as a plugin's
// preview is.
func applyPreview(diff applyDiff, sensitive bool) (sdkaction.Preview, error) {
	preview := sdkaction.Preview{Changes: diff.changes, Warnings: []string{ApplyUncheckedWarning}, Blockers: []string{}}
	if preview.Changes == nil {
		preview.Changes = []sdkaction.Change{}
	}
	omitted := diff.omitted
	// A full list of long values can pass the byte budget of a preview. Drop whole changes from the end and count them.
	for {
		err := resourcev2.ValidateActionPreview(preview)
		if err == nil {
			break
		}
		if !errors.Is(err, sdkaction.ErrLimit) || len(preview.Changes) == 0 {
			return sdkaction.Preview{}, err
		}
		preview.Changes = preview.Changes[:len(preview.Changes)-1]
		omitted++
	}
	if omitted > 0 {
		preview.Warnings = append(preview.Warnings, strconv.Itoa(omitted)+applyOmittedSuffix)
	}
	return redactPreview(preview, sensitive)
}

// diffApply compares the stored body with the edited copy. Objects are compared member by member, in key order; any other value, a list included, is
// replaced whole. A value is shown as its JSON text only when it fits the preview's bound and holds nothing a person would not see; a member whose key
// cannot be shown moves its change to the parent.
func diffApply(stored, draft resourcev2.Value) applyDiff {
	var diff applyDiff
	diff.walk("", stored, draft)
	return diff
}

func (d *applyDiff) add(change sdkaction.Change) {
	if len(d.changes) == sdkaction.MaxPreviewChanges {
		d.omitted++
		return
	}
	d.changes = append(d.changes, change)
}

func (d *applyDiff) walk(path string, before, after resourcev2.Value) {
	if before.Kind != mcpMapKind || after.Kind != mcpMapKind {
		if !reflect.DeepEqual(before, after) {
			d.add(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: shownValue(before), After: shownValue(after)})
		}
		return
	}
	keys := slices.Collect(maps.Keys(before.Map))
	for key := range after.Map {
		if _, stored := before.Map[key]; !stored {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	type member struct {
		path          string
		before, after resourcev2.Value
		stored, kept  bool
	}
	members := make([]member, 0, len(keys))
	for _, key := range keys {
		b, stored := before.Map[key]
		a, kept := after.Map[key]
		if stored && kept && reflect.DeepEqual(b, a) {
			continue
		}
		child, ok := childPointer(path, key)
		if !ok {
			d.add(sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: "", After: ""})
			return
		}
		members = append(members, member{path: child, before: b, after: a, stored: stored, kept: kept})
	}
	for _, m := range members {
		switch {
		case !m.stored:
			d.add(sdkaction.Change{Path: m.path, Op: sdkaction.ChangeAdd, Before: "", After: shownValue(m.after)})
		case !m.kept:
			d.add(sdkaction.Change{Path: m.path, Op: sdkaction.ChangeRemove, Before: shownValue(m.before), After: ""})
		default:
			d.walk(m.path, m.before, m.after)
		}
	}
}

// childPointer is the JSON Pointer of a member. A key that is not plain text, or a path past the preview's bound, has none.
func childPointer(parent, key string) (string, bool) {
	if !displayable(key) {
		return "", false
	}
	child := parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
	return child, len(child) <= sdkaction.MaxPreviewPathBytes
}

// shownValue is the JSON text of a value, or nothing when the value is larger than the preview's bound or holds a character a person would not see.
// The size is estimated first, so that no large value is encoded only to be withheld.
func shownValue(value resourcev2.Value) string {
	budget := sdkaction.MaxPreviewValueBytes
	if !withinShownBudget(value, &budget) {
		return ""
	}
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return ""
	}
	encoded, err := json.Marshal(native)
	if err != nil || len(encoded) > sdkaction.MaxPreviewValueBytes || !displayable(string(encoded)) {
		return ""
	}
	return string(encoded)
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

// displayable says whether text is UTF-8 with no control or format character: what a person reads is what it holds.
func displayable(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}
