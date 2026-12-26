package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// DeleteActionID belongs to the host, never to a provider action handler. It is the host id form
// `ident.HostActionID{Area: "resource", Verb: "delete", Major: 1}` writes.
const DeleteActionID = toolcatalog.HostDeleteID

// retiredHostPrefix began the id of the host's delete before the host id form. Runs recorded under it stay in the history and mean the host's delete, so no
// provider may advertise an id that begins with it: that would make new rows under a string that names an action of the host. This is a tombstone, not an
// alias. Nothing accepts the retired id, and the host makes no request with it.
const retiredHostPrefix = "@" + "host/"

// reservedActionNamespace is the whole of the host's action namespace: every id that begins with it belongs to the host, whether or not the rest is a
// well-formed host id (see [ident.ParseHostActionID]). A provider declares no id in it.
const reservedActionNamespace = ident.HostPlugin + "/"

// reservedActionID reports whether a provider may not advertise id: it is in the host's namespace, or it begins with the retired prefix.
func reservedActionID(id string) bool {
	return inHostNamespace(id) || strings.HasPrefix(id, retiredHostPrefix)
}

// inHostNamespace reports whether id is in the host's action namespace, which a request of a provider's action may never name.
func inHostNamespace(id string) bool {
	return strings.HasPrefix(id, reservedActionNamespace)
}

// DeleteHubEntry is the host's delete as the catalog lists it. This is the one declaration of it: the window reads it through Service.ListHost. It has no parameters: the review a window
// shows supplies them, so the schema is closed and empty. The palette default of an instance action holds (a delete needs the verified page request that the
// review builds), and the relay's resource lane offers a delete to an agent by its own rule, so the entry opts out of the agent list.
func DeleteHubEntry() HubEntry {
	return HubEntry{Descriptor: sdkaction.Descriptor{
		ID: DeleteActionID, Label: deleteLabel, Description: "Delete the selected resources.", Icon: "trash", Scope: sdkaction.ScopeInstance, Streaming: false,
		Effect: sdkaction.EffectDestructive, ParamsSchema: sdkaction.Schema{Properties: nil, Required: nil, Description: "", AdditionalProperties: new(false)}.Ptr(),
		OutputSchema: nil, Hidden: false, Group: "", Order: 0,
		Confirmation: &sdkaction.Confirmation{Title: "Delete resources?", Message: "The selected resources will be deleted.", Label: deleteLabel},
		Availability: nil, Cancellation: "", DeadlineSeconds: 0, ProgressSchema: nil, Idempotent: false, OpenWorld: false, Keybinding: "",
		Presentation: &sdkaction.Presentation{Primary: false, Palette: nil, Agent: new(false)}, Bulk: true, Preview: "", Follows: nil, MinIntervalMs: 0, ConnectionOwner: "",
	}, Run: nil, NoConnection: false}
}

const (
	deleteAccepted      = "accepted"
	deleteFailed        = "failed"
	deleteUncertain     = "uncertain"
	deleteSkipped       = "skipped"
	deleteResourceTitle = "Delete resource"
	deleteIsFinal       = "This cannot be undone."
	deleteLabel         = "Delete"
)

// DeleteBatchRequest carries exact targets for one route. It cannot supply
// consent, presentation, arbitrary mutation input, or an activity parent.
type DeleteBatchRequest struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Targets []DeleteBatchTarget    `json:"targets"`
	// Token is the exact timestamp-prefixed UUIDv4 minted before submission.
	Token string `json:"token"`
}

// DeleteBatchTarget names an object by its incarnation and no version of it: a person deletes the object, whatever version it is at.
type DeleteBatchTarget struct {
	Reference resourcev2.ResourceReference `json:"reference"`
}

// UnmarshalJSON refuses case aliases and unknown fields.
func (t *DeleteBatchTarget) UnmarshalJSON(data []byte) error {
	if err := resourcev2.ValidateJSON(data); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return invalidDelete("Invalid deletion target.")
	}
	reference, ok := fields["reference"]
	if !ok {
		return invalidDelete("A deletion target must supply a reference.")
	}
	var result DeleteBatchTarget
	if err := json.Unmarshal(reference, &result.Reference); err != nil {
		return err
	}
	if len(fields) != 1 {
		return invalidDelete("Unknown deletion target field.")
	}
	*t = result
	return nil
}

type DeleteBatchOutcome struct {
	Target    DeleteBatchTarget             `json:"target"`
	Status    string                        `json:"status"`
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	Error     *apperror.AppError            `json:"error,omitempty"`
}

type DeleteBatchResult struct {
	Record   sdkactivity.Record   `json:"record"`
	Outcomes []DeleteBatchOutcome `json:"outcomes"`
}

// DeleteEvidence is a bounded provider observation. Absence makes no claim
// about dependents, finalizers, or actual propagation policy.
type DeleteEvidence struct {
	Propagation string                         `json:"propagation,omitempty"`
	Finalizers  []string                       `json:"finalizers,omitempty"`
	Dependents  []resourcev2.ResourceReference `json:"dependents,omitempty"`
	Warnings    []string                       `json:"warnings,omitempty"`
	// DependentCounts is what the graph counted of what depends on the target, as the person who deletes it can read it. It is the graph's count and Dependents is the exact list that the
	// provider and the host's ownership walk could verify: the list names at most a few members and the count says how many there are of each type.
	DependentCounts *access.DependentCounts `json:"dependentCounts,omitempty"`
	// LinkedEvidence is the resources that keys link to the target, as the person who deletes it can read them. It is absent where all of them were read and there is none.
	LinkedEvidence *access.LinkedEvidence `json:"linkedEvidence,omitempty"`

	// The rest is no part of a question: it is what the next review of the target is compared by, of what a question does not show.

	// Owned holds a [DependentFingerprint] of every dependent the ownership walk found, the ones Dependents leaves out included.
	Owned []uint64 `json:"-"`
	// DependentsCut says that the walk met its bound: what it holds can then change while nothing is new.
	DependentsCut bool `json:"-"`
	// FinalizersDigest, WarningsDigest and PropagationDigest stand for all that the record named, shown or not.
	FinalizersDigest  Digest `json:"-"`
	WarningsDigest    Digest `json:"-"`
	PropagationDigest Digest `json:"-"`
	// FinalizersCut and WarningsCut say that Finalizers and Warnings do not hold all that the record named.
	FinalizersCut bool `json:"-"`
	WarningsCut   bool `json:"-"`
	// Limited says that the last of Warnings is the host's own, that not everything could be shown.
	Limited bool `json:"-"`
	// Unrecorded says that no read of the object gave its record, RecheckFailed that a later one did not, and DependentsUnread that the ownership walk did not end.
	Unrecorded       bool `json:"-"`
	RecheckFailed    bool `json:"-"`
	DependentsUnread bool `json:"-"`
}

// Digest stands for a whole list of which a question may show a part: the same values in any order give the same digest, and it holds none of them.
type Digest struct {
	Count int
	Sum   uint64
}

// Add takes one value of the list.
func (d *Digest) Add(value string) {
	d.Count++
	d.Sum += maphash.String(reviewSeed, value)
}

// reviewSeed makes the fingerprints of the reviews of one process comparable with each other, and with nothing else.
var reviewSeed = maphash.MakeSeed() //nolint:gochecknoglobals // one seed for the process, never written again.

// DependentFingerprint stands for one incarnation of a dependent in the comparison of two reviews. A dependent with no address key or incarnation has one too.
func DependentFingerprint(reference resourcev2.ResourceReference) uint64 {
	key, _ := resourcev2.AddressKey(reference.Address)
	var incarnation string
	if reference.Incarnation != nil {
		incarnation = *reference.Incarnation
	}
	return maphash.Comparable(reviewSeed, [2]string{key, incarnation})
}

// NativeDeletePlan is assembled by the resource controller, not decoded from a
// window. Context retains the admitted source for consent and run evidence.
// Dispatch calls its single-use gate with the final source fence before sending
// the exact mutation. Release drops the captured acquisition.
type NativeDeletePlan struct {
	Context     context.Context
	Lifetime    context.Context
	Generation  string
	Digest      string
	DisplayName string
	// DeletesContents says that the type is a container of separate things, which deleting one deletes with it ([resourcev2.ResourceType]): the person types a name before such a delete.
	DeletesContents bool
	Revision        uint64
	Evidence        []*DeleteEvidence
	// TypeName is the name a person knows a resource type of the provider by; a type it has none for keeps its own text.
	TypeName func(string) string
	Recheck  func(context.Context) (DeleteRecheck, error)
	Dispatch func(context.Context, resourcev2.MutationRequest, DeleteDispatchGate) (resourcev2.ResourceReference, error)
	Release  func()
}

// DeleteRecheck is what the resource controller reads after an answer.
type DeleteRecheck struct {
	// Evidence is what each target shows now.
	Evidence []*DeleteEvidence
	// Lost says why, for each target (by its place in the batch) that is no longer the object asked about.
	Lost map[int]error
}

// DeleteDispatchGate consumes one private child approval. The resource source
// fence runs after final authorization and quota reservation, before dispatch.
type DeleteDispatchGate func(context.Context, func() error) error

type deleteApprovalTarget struct {
	DeleteBatchTarget
	Evidence *DeleteEvidence `json:"evidence,omitempty"`
}

type deleteApprovalArguments struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Input   resourcev2.Value       `json:"input"`
	Targets []deleteApprovalTarget `json:"targets"`
}

func invalidDelete(message string) error {
	return resourcev2.NewError("INVALID_REQUEST", message)
}

func ownDeleteBatch(input DeleteBatchRequest) ([]resourcev2.MutationRequest, error) {
	if len(input.Targets) == 0 || len(input.Targets) > maxBulkTargets {
		return nil, invalidDelete("Select between 1 and 50 resources to delete.")
	}
	requests := make([]resourcev2.MutationRequest, len(input.Targets))
	seen := make(map[string]struct{}, len(input.Targets))
	first := input.Targets[0].Reference.Address
	for i, target := range input.Targets {
		address := target.Reference.Address
		if address.Provider != first.Provider || address.Authority != first.Authority || address.Type != first.Type {
			return nil, invalidDelete("All deletion targets must share a provider, authority, and resource type.")
		}
		if target.Reference.Incarnation == nil {
			return nil, invalidDelete("Deletion requires an exact incarnation for each target.")
		}
		var options resourcev2.Value
		options.Kind = "null"
		request := resourcev2.MutationRequest{
			Route: input.Route, Reference: target.Reference, Operation: "delete", Input: options, ExpectedRevision: nil, DryRun: false, Patch: nil,
		}
		if err := resourcev2.ValidateMutationRequest(request); err != nil {
			return nil, err
		}
		key, err := resourcev2.AddressKey(address)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[key]; exists {
			return nil, invalidDelete("Deletion targets must have distinct resource addresses.")
		}
		seen[key] = struct{}{}
		requests[i] = ownDelete(request)
	}
	return requests, nil
}

// RunNativeDeleteBatch runs the reserved destructive builtin for an admitted
// window. Ordinary provider action lanes cannot approve or dispatch it.
func (h *Hub) RunNativeDeleteBatch(ctx context.Context, pluginID string, input DeleteBatchRequest, prepare func(context.Context, []resourcev2.MutationRequest) (NativeDeletePlan, error)) (_ DeleteBatchResult, retErr error) {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), "resource.Mutate", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	defer func() {
		if retErr != nil {
			// Only failures before the dispatch loop escape as lane errors.
			request, _ := invocation.FromContext(ctx)
			problem := apperror.ForResource(retErr, request.ID())
			problem.NotDispatched = true
			retErr = problem
		}
	}()

	token, err := parseDeleteToken(input.Token)
	if err != nil {
		return DeleteBatchResult{}, err
	}
	requests, err := ownDeleteBatch(input)
	if err != nil {
		return DeleteBatchResult{}, err
	}
	first := requests[0]
	firstTarget := deleteTarget(pluginID, first).Invocation(first.Operation)
	ctx, err = h.host.Admit(ctx, "resource.Mutate", firstTarget)
	if err != nil {
		return DeleteBatchResult{}, err
	}
	if !humanInvocation(ctx) {
		return DeleteBatchResult{}, resourcev2.NewError(actionForbiddenCode, "Deletion requires an admitted window.")
	}
	if err = h.runs.refuses(pluginID, "", firstTarget.Connection); err != nil {
		return DeleteBatchResult{}, err
	}
	caller, _ := invocation.FromContext(ctx)
	key := deleteFlightKey{owner: caller.Principal(), plugin: pluginID, token: token}
	return h.runAdmittedDeleteBatch(ctx, requests, key, prepare)
}

func (h *Hub) runAdmittedDeleteBatch(ctx context.Context, requests []resourcev2.MutationRequest, key deleteFlightKey, prepare func(context.Context, []resourcev2.MutationRequest) (NativeDeletePlan, error)) (DeleteBatchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, ExecutionDeadline)
	defer cancel()
	// A yes comes with the token its question was asked with, however long the person read. One whose question has expired runs nothing and is asked again, so its token's age is no error either.
	answered, _ := ctx.Value(resentKey{}).(bool)
	if err := h.deletions.begin(ctx, key, cancel, answered); err != nil {
		return DeleteBatchResult{}, err
	}
	// A call that was only answered with the question spends no token: the person's yes comes with the same one.
	onlyAsked := false
	defer func() {
		if onlyAsked {
			h.deletions.release(key)
			return
		}
		h.deletions.finish(key)
	}()
	stopWindow := watchCancellation(key.owner.WindowLifetime(), cancel)
	defer stopWindow()
	stopHub := watchCancellation(h.consentLifetime, cancel)
	defer stopHub()
	if err := invocation.Recheck(ctx); err != nil {
		return DeleteBatchResult{}, err
	}
	// A yes to the window's dialog came with this call. It is given: a window that leaves no longer takes the delete back, and the read that follows is the one before the DELETE.
	yes := time.Now()
	if shown, _ := ctx.Value(shownEvidenceKey{}).([]*DeleteEvidence); shown != nil && approved(ctx) {
		if err := h.deletions.approve(key); err != nil {
			return DeleteBatchResult{}, err
		}
		ctx = afterYes(ctx, yes)
	}
	plan, err := observeDeleteCall(ctx, h.runs, cancel, func(*actionReservation) (NativeDeletePlan, error) {
		return prepare(ctx, requests)
	}, func(unclaimed NativeDeletePlan) { unclaimed.Release() })
	if err != nil {
		return DeleteBatchResult{}, err
	}
	defer plan.Release()
	result, err := h.confirmNativeDeleteBatch(plan, requests, key, cancel)
	onlyAsked = errors.Is(err, errAsked)
	return result, err
}

func (h *Hub) confirmNativeDeleteBatch(plan NativeDeletePlan, requests []resourcev2.MutationRequest, key deleteFlightKey, cancel context.CancelFunc) (DeleteBatchResult, error) {
	ctx := plan.Context
	var result DeleteBatchResult
	caller, _ := invocation.FromContext(ctx)
	confirmation, records, err := deleteBatchConfirmation(caller.Target(), plan, requests, "")
	if err != nil {
		return result, err
	}
	// Where a rail holds, the delete is asked once, apart. A window that draws its own dialog ahead of the question is told so first, so that the two do not stand together; the yes it sends back has the
	// host's window ask, whether or not the rail still holds: nobody saw anything yet. A caller that draws no dialog is asked apart below.
	sent, _ := ctx.Value(apartKey{}).(bool)
	if slot, asking := ctx.Value(questionSlotKey{}).(*questionSlot); asking && !sent {
		if h.unbacked() || h.bursting(ctx) {
			slot.question, slot.apart = apartQuestion(), true
			return result, errAsked
		}
		if err = h.askInDialog(ctx, slot, plan, confirmation, len(requests), key); err != nil {
			return result, err
		}
		h.burst(ctx)
	}
	parent, children, approval, err := h.confirmBatch(ctx, plan.Lifetime, confirmation, records, nil)
	if err == nil {
		// From here on a withdrawal from the window takes nothing back.
		if err = h.deletions.approve(key); err != nil {
			finishBatchRefusal(approval.ctx, parent, children, err)
			approval.end()
		}
	}
	if err != nil {
		if parent != nil {
			result.Record = parent.Current()
		}
		return result, err
	}
	defer approval.end()
	// Where the yes came with this call, the targets were read after it and hold nothing it did not show. A yes given in the host's window came after the read, so they are read again.
	var lost map[int]error
	if given, dialog := ctx.Value(afterYesKey{}).(time.Time); dialog && approved(ctx) {
		err = stillYes(given)
	} else {
		lost, err = h.settleDelete(approval, plan, requests, key, cancel)
	}
	var runCtx context.Context
	if err == nil {
		runCtx, err = approval.commit()
	}
	if err == nil {
		err = h.deletions.commit(ctx, key)
	}
	if err != nil {
		finishBatchRefusal(approval.ctx, parent, children, err)
		result.Record = parent.Current()
		return result, err
	}
	return h.runNativeDeleteChildren(runCtx, approval, plan, requests, lost, parent, children), nil
}

// settleDelete reads the targets after each yes, and asks again while they hold something the last question did not show. It returns why each target that is no longer
// there to delete is not deleted; when none is left, the first of those reasons ends the delete.
func (h *Hub) settleDelete(
	approval *batchApproval, plan NativeDeletePlan, requests []resourcev2.MutationRequest, key deleteFlightKey, cancel context.CancelFunc,
) (map[int]error, error) {
	// A target once lost stays lost for this delete, whatever a later read says of it.
	lost := make(map[int]error)
	for {
		// The read is the whole review again: it is not charged the time the person took to answer.
		approval.renew()
		yes := time.Now()
		checking := afterYes(approval.ctx, yes)
		now, err := observeDeleteCall(checking, h.runs, cancel, func(*actionReservation) (DeleteRecheck, error) {
			return plan.Recheck(checking)
		}, nil)
		if late := stillYes(yes); late != nil || errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrNoAnswer()
		}
		if err != nil {
			return nil, err
		}
		maps.Copy(lost, now.Lost)
		now.Lost = lost
		if len(now.Lost) == len(requests) {
			return nil, now.Lost[0]
		}
		changed := deleteChanges(plan.Evidence, now, plan.TypeName)
		if changed == "" {
			return now.Lost, nil
		}
		for i, reason := range now.Lost {
			now.Evidence[i] = new(DeleteEvidence)
			now.Evidence[i].Warnings = []string{apperror.ForResource(reason, "").Detail}
		}
		plan.Evidence = now.Evidence
		caller, _ := invocation.FromContext(plan.Context)
		confirmation, _, err := deleteBatchConfirmation(caller.Target(), plan, requests, changed)
		if err != nil {
			return nil, err
		}
		approval.renew()
		if err = h.askDeleteAgain(approval.ctx, key, confirmation); err != nil {
			return nil, err
		}
	}
}

// askInDialog holds a window's yes to what its dialog showed, and answers the call with the question where it has none for that: a delete's yes is to its question, a form's button is none, and what has
// changed since is asked again.
func (h *Hub) askInDialog(ctx context.Context, slot *questionSlot, plan NativeDeletePlan, confirmation access.Confirmation, targets int, key deleteFlightKey) error {
	shown, _ := ctx.Value(shownEvidenceKey{}).([]*DeleteEvidence)
	changed := ""
	if shown != nil {
		changed = deleteChanges(everyEvidence(shown), DeleteRecheck{Evidence: everyEvidence(plan.Evidence), Lost: nil}, plan.TypeName)
	}
	// The declaration decides what a delete takes with it and what its question asks to be typed, so a yes holds only for the one it was asked under.
	digest, _ := ctx.Value(approvedDigestKey{}).(string)
	if approved(ctx) && shown != nil && changed == "" && digest == plan.Digest {
		return nil
	}
	counts := make([]*access.DependentCounts, targets)
	for i, evidence := range plan.Evidence {
		if evidence != nil {
			counts[i] = evidence.DependentCounts
		}
	}
	confirmation.DependentCounts = totalDependents(counts)
	if changed != "" {
		confirmation.Message = changed + " " + confirmation.Message
	}
	slot.shown = plan.Evidence
	asked := putToWindow(ctx, &confirmation, plan.TypeName)
	slot.question.Warning = deleteWarning(plan.Evidence)
	// Something is new, so a yes that came with this call was not to it: the delete waits for another.
	if AfterYes(ctx) {
		if err := h.deletions.reopen(key); err != nil {
			return err
		}
	}
	return asked
}

// stillYes refuses a delete whose yes is older than a delete may be sent after.
func stillYes(yes time.Time) error {
	if time.Since(yes) > deleteYesLife {
		return ErrNoAnswer()
	}
	return nil
}

// askDeleteAgain asks about what changed since the yes. Until this question is answered the window takes it back as it takes the first one back.
func (h *Hub) askDeleteAgain(ctx context.Context, key deleteFlightKey, confirmation access.Confirmation) error {
	if err := h.deletions.reopen(key); err != nil {
		return err
	}
	asking, answered, err := whileCalling(ctx)
	if err != nil {
		return err
	}
	defer answered()
	if err = h.askApprover(asking, confirmation); err != nil {
		return err
	}
	return h.deletions.approve(key)
}

// How many things of one kind of change a question asked again names; the rest it counts.
const deleteChangesNamed = 3

// deleteNews is one kind of change: what it can name, and how many more it can only count.
type deleteNews struct {
	names []string
	more  int
}

// add names one thing, cleaned as the name of the question's subject is.
func (n *deleteNews) add(kind, name string) {
	name = agentout.Redact(apperror.CleanDisplayText(name))
	if kind != "" {
		name = agentout.Redact(apperror.CleanDisplayText(kind)) + " " + name
	}
	n.names = append(n.names, name)
}

// addNew names each value of after that before does not hold, once over all the targets.
func (n *deleteNews) addNew(before, after []string) {
	for _, value := range after {
		if !slices.Contains(before, value) && !slices.Contains(n.names, value) {
			n.names = append(n.names, value)
		}
	}
}

func (n deleteNews) sentence(one, many string) string {
	count := len(n.names) + n.more
	if count == 0 {
		return ""
	}
	label := one
	if count > 1 {
		label = many
	}
	named := n.names[:min(len(n.names), deleteChangesNamed)]
	if len(named) == 0 {
		return fmt.Sprintf("%s: %d more.", label, count)
	}
	text := strings.TrimSuffix(strings.Join(named, ", "), ".")
	if rest := count - len(named); rest > 0 {
		text = fmt.Sprintf("%s and %d more", text, rest)
	}
	return label + ": " + text + "."
}

// deleteDifference is what the targets hold that the last question did not show.
type deleteDifference struct {
	dependents, links, finalizers, removed, propagation, warnings, limited deleteNews
	// What changed and cannot be named, and what was not read again.
	finalizersChanged, propagationChanged, warningsChanged, unread, unlisted, uncounted, unchecked bool
}

// deleteChanges says what the targets hold now that the last question did not show, and that a person has to see first: a dependent, a linked resource, a finalizer
// that was added or removed, another propagation, a warning, and a read that no longer gives what it gave. Fewer dependents or links are not such a thing. It
// compares all that was read, shown or not, and is empty when there is nothing to ask about.
func deleteChanges(shown []*DeleteEvidence, now DeleteRecheck, typeName func(string) string) string {
	var difference deleteDifference
	for i, before := range shown {
		if i < len(now.Evidence) && now.Lost[i] == nil {
			difference.add(before, now.Evidence[i], typeName)
		}
	}
	return difference.said()
}

func (d *deleteDifference) add(before, after *DeleteEvidence, typeName func(string) string) {
	d.dependents.addDependents(before, after, typeName)
	d.links.addLinks(before.LinkedEvidence, after.LinkedEvidence, typeName)
	if after.Limited && !before.Limited {
		d.limited.addNew(nil, after.Warnings[len(after.Warnings)-1:])
	}
	d.unread = d.unread || (after.Unrecorded && !before.Unrecorded) || (after.RecheckFailed && !before.RecheckFailed)
	d.unlisted = d.unlisted || (after.DependentsUnread && !before.DependentsUnread)
	d.uncounted = d.uncounted || countLost(before.DependentCounts, after.DependentCounts)
	d.unchecked = d.unchecked || linksLost(before.LinkedEvidence, after.LinkedEvidence)
	// An object whose record was not read says nothing of its finalizers, propagation or warnings.
	if !after.Unrecorded {
		d.addRecord(before, after)
	}
}

func (d *deleteDifference) addRecord(before, after *DeleteEvidence) {
	if before.WarningsDigest != after.WarningsDigest {
		d.warningsChanged = true
		// The host's own warning is no part of the record's list.
		if !before.WarningsCut && !after.WarningsCut {
			d.warnings.addNew(before.recordWarnings(), after.recordWarnings())
		}
	}
	if before.FinalizersDigest != after.FinalizersDigest {
		d.finalizersChanged = true
		// Of a list that was not shown whole, what moved into view is not new.
		if !before.FinalizersCut && !after.FinalizersCut {
			d.finalizers.addNew(before.Finalizers, after.Finalizers)
			d.removed.addNew(after.Finalizers, before.Finalizers)
		}
	}
	switch {
	case before.Propagation != after.Propagation:
		d.propagation.addNew(nil, []string{cmp.Or(after.Propagation, "not stated")})
	case before.PropagationDigest != after.PropagationDigest:
		d.propagationChanged = true
	}
}

func (d *deleteDifference) said() string {
	said := []string{
		d.dependents.sentence("New dependent", "New dependents"), d.links.sentence("New linked resource", "New linked resources"),
		d.finalizers.sentence("New finalizer", "New finalizers"), d.removed.sentence("Finalizer removed", "Finalizers removed"),
		d.propagation.sentence("Propagation is now", "Propagation is now"), d.warnings.sentence("New warning", "New warnings"),
		d.limited.sentence("New warning", "New warnings"),
	}
	for _, one := range []struct {
		say      bool
		sentence string
	}{
		{d.finalizersChanged && len(d.finalizers.names)+len(d.removed.names) == 0, "Finalizers changed."},
		{d.propagationChanged, "Propagation changed."},
		{d.warningsChanged && len(d.warnings.names) == 0, "Warnings changed."},
		{d.unread, "The resource could not be read again."},
		{d.unlisted, "The dependents could not be read again."},
		{d.uncounted, "The dependents could not be counted again."},
		{d.unchecked && len(d.links.names)+d.links.more == 0, "Linked resources could not be checked again."},
	} {
		if one.say {
			said = append(said, one.sentence)
		}
	}
	return strings.Join(slices.DeleteFunc(said, func(sentence string) bool { return sentence == "" }), " ")
}

// recordWarnings is what the record warned of, as far as Warnings holds it.
func (e *DeleteEvidence) recordWarnings() []string {
	if e.Limited {
		return e.Warnings[:len(e.Warnings)-1]
	}
	return e.Warnings
}

// countLost says whether the graph counted before and does not now, or not all that it counted then.
func countLost(before, after *access.DependentCounts) bool {
	return before != nil && before.Total != nil && (after == nil || after.Total == nil || (after.Partial && !before.Partial))
}

// linksLost says whether the linked resources were read before and are not now, or not all of them.
func linksLost(before, after *access.LinkedEvidence) bool {
	if after == nil || (before != nil && before.Reason != "") {
		return false
	}
	return after.Reason != "" || (after.Partial && (before == nil || !before.Partial))
}

// addDependents adds what a target has more of: the dependents that were not known, and those that the graph alone counts. Of a walk that met its bound, what moved
// into it is not new, so the counts alone say.
func (n *deleteNews) addDependents(before, after *DeleteEvidence, typeName func(string) string) {
	named, unlisted := 0, 0
	if !before.DependentsCut {
		known := make(map[uint64]bool, len(before.Owned)+len(before.Dependents))
		for _, one := range before.Owned {
			known[one] = true
		}
		for _, reference := range before.Dependents {
			known[DependentFingerprint(reference)] = true
		}
		for _, reference := range after.Dependents {
			if one := DependentFingerprint(reference); !known[one] {
				n.add(typeName(reference.Address.Type), reference.Address.ID)
				known[one] = true
				named++
			}
		}
		for _, one := range after.Owned {
			if !known[one] {
				unlisted++
			}
		}
	}
	n.more += unlisted + max(countGrown(before.DependentCounts, after.DependentCounts)-named-unlisted, 0)
}

// countGrown is how many more dependents the graph counts, in all or of single types. Where the types an earlier count left out of its list are not held, one of
// them may have been there already.
func countGrown(before, after *access.DependentCounts) int {
	if before == nil || after == nil || before.Total == nil || after.Total == nil {
		return 0
	}
	earlier, all := before.EveryType, true
	if earlier == nil {
		earlier, all = before.ByType, before.OmittedTypes == 0
	}
	later := after.EveryType
	if later == nil {
		later = after.ByType
	}
	counted := make(map[string]int, len(earlier))
	for _, one := range earlier {
		counted[one.Type] = one.N
	}
	byType := 0
	for _, one := range later {
		if was, listed := counted[one.Type]; one.N > was && (listed || all) {
			byType += one.N - was
		}
	}
	return max(after.Total.N-before.Total.N, byType, 0)
}

// addLinks adds the linked resources that were not there before. Links that were not read before say nothing of what is new. Which are new is decided over all of
// them, listed or not; hidden links of one plugin, type and relationship are equal values, so how many there are of each counts.
func (n *deleteNews) addLinks(before, after *access.LinkedEvidence, typeName func(string) string) {
	if after == nil || (before != nil && before.Reason != "") {
		return
	}
	var earlier access.LinkedEvidence
	if before != nil {
		earlier = *before
	}
	unlisted := notAmong(earlier.Items, after.Items)
	count := len(unlisted) + max(after.Omitted-earlier.Omitted, 0)
	if after.Every != nil {
		count = len(notAmong(earlier.Every, after.Every))
	}
	// Of a list that was cut, what moved into view is not new: the new ones are counted and not named.
	if earlier.Omitted > 0 {
		unlisted = nil
	}
	unlisted = unlisted[:min(len(unlisted), count)]
	for _, one := range unlisted {
		if one.Name == "" {
			n.add("", typeName(one.Type)+" (hidden)")
		} else {
			n.add(typeName(one.Type), one.Name)
		}
	}
	n.more += count - len(unlisted)
}

// notAmong is what after holds that before does not, each value as many times as it is there more often.
func notAmong[T comparable](before, after []T) []T {
	held := make(map[T]int, len(before))
	for _, one := range before {
		held[one]++
	}
	var out []T
	for _, one := range after {
		if held[one] > 0 {
			held[one]--
		} else {
			out = append(out, one)
		}
	}
	return out
}

func (h *Hub) runNativeDeleteChildren(ctx context.Context, approval *batchApproval, plan NativeDeletePlan, requests []resourcev2.MutationRequest, lost map[int]error, parent Recording, children []Recording) DeleteBatchResult {
	ctx, stop := context.WithTimeout(ctx, ExecutionDeadline)
	defer stop()
	recordActionSnapshot(parent, ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil},
		Terminal: false, ResultUnavailable: false,
	})
	outcomes := make([]DeleteBatchOutcome, len(requests))
	var tally batchTally
	for i, request := range requests {
		var outcome DeleteBatchOutcome
		var snapshot ActionSnapshot
		if reason := lost[i]; reason != nil {
			var none resourcev2.ResourceReference
			caller, _ := invocation.FromContext(ctx)
			outcome, snapshot = deleteChildOutcome(request, none, caller.ID(), false, reason)
			outcome.Status = deleteSkipped
		} else {
			outcome, snapshot = h.runNativeDeleteChild(ctx, approval, plan, request, children[i], stop)
		}
		outcomes[i] = outcome
		switch outcome.Status {
		case deleteAccepted:
			tally.succeeded++
		case deleteUncertain:
			tally.unknown++
		case deleteSkipped:
			tally.skipped++
		case deleteFailed:
			if outcome.Error.Code == actionForbiddenCode {
				tally.denied++
			} else {
				tally.failed++
			}
		}
		if outcome.Status == deleteFailed && tally.reason == "" {
			tally.reason = outcome.Error.Detail
		}
		recordDeleteChild(children[i], outcome, snapshot)
	}
	tally.finish(parent, parent.Current().Presentation.Title)
	return DeleteBatchResult{Record: parent.Current(), Outcomes: outcomes}
}

func recordDeleteChild(child Recording, outcome DeleteBatchOutcome, snapshot ActionSnapshot) {
	problem := outcome.Error
	if problem == nil {
		recordActionSnapshot(child, snapshot)
		return
	}
	presentation := child.Current().Presentation
	presentation.Message = problem.Detail
	switch outcome.Status {
	case deleteUncertain:
		presentation.Message = "Deletion outcome is unknown. " + presentation.Message
	case deleteSkipped:
		presentation.Message = "Skipped before dispatch. " + presentation.Message
	}
	if problem.RequestID != "" {
		presentation.Message += " Request ID: " + problem.RequestID + "."
	}
	if outcome.Status == deleteSkipped {
		skipBatchRecording(child, presentation)
		return
	}
	if problem.NotDispatched && deniedBeforeDispatch(problem.Code) {
		denyRecording(child, &presentation)
		return
	}
	snapshot.Event.Activity = &presentation
	snapshot.Event.Error = nil
	recordActionSnapshot(child, snapshot)
}

// everyEvidence is the evidence of each target, empty where a target has none.
func everyEvidence(evidence []*DeleteEvidence) []*DeleteEvidence {
	every := slices.Clone(evidence)
	for i := range every {
		if every[i] == nil {
			every[i] = new(DeleteEvidence)
		}
	}
	return every
}

// deleteBatchConfirmation is the question of a delete. changed, for a question asked again, says what differs from the last one.
func deleteBatchConfirmation(target invocation.Target, plan NativeDeletePlan, requests []resourcev2.MutationRequest, changed string) (access.Confirmation, []resourcev2.ActionRequest, error) {
	first := requests[0]
	text := sdkaction.Confirmation{Title: deleteResourceTitle, Message: deleteIsFinal, Label: deleteLabel}
	incarnation := first.Reference.Incarnation
	if len(requests) > 1 {
		target.Object, target.Scope, incarnation = "", nil, nil
		text.Title = "Delete resources"
	}
	if changed != "" {
		text.Title = "Changed since you were asked"
		text.Message = changed + " " + text.Message
	}
	target.Action = DeleteActionID
	args := deleteApprovalArguments{Route: first.Route, Input: first.Input, Targets: make([]deleteApprovalTarget, len(requests))}
	records := make([]resourcev2.ActionRequest, len(requests))
	for i, request := range requests {
		args.Targets[i] = deleteApprovalTarget{DeleteBatchTarget: DeleteBatchTarget{Reference: request.Reference}, Evidence: plan.Evidence[i]}
		records[i] = deleteRunRequest(request)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return access.Confirmation{}, nil, invalidDelete("Deletion arguments cannot be confirmed.")
	}
	if err = resourcev2.ValidateJSON(encoded); err != nil {
		return access.Confirmation{}, nil, err
	}
	confirmation := humanConfirmation(target, plan.Generation, plan.Digest, string(encoded), plan.Revision, sdkaction.EffectDestructive, text, incarnation)
	confirmation.Stage = "resource-delete"
	confirmation.Subject = resourceSubject(target, plan.DisplayName, len(requests))
	// Typing is for deletes: many at once types the count, a container its name. The window's dialog and the host's ask for the same word.
	if len(requests) > manyTargets || plan.DeletesContents {
		confirmation.TypedName = strconv.Itoa(len(requests))
		if len(requests) == 1 {
			confirmation.TypedName = confirmation.Subject.Name
		}
	}
	if changed == "" {
		titleDelete(&confirmation, len(requests))
	}
	return confirmation, records, nil
}

// titleDelete says in the title what is deleted: the action and the object first.
func titleDelete(confirmation *access.Confirmation, count int) {
	// The object is named as the window names it, in the title's own style and with no quotes.
	title, name := "Delete "+confirmation.Subject.Kind+" "+namePlaceholder+"?", confirmation.Subject.Name
	if count > 1 {
		title, name = "Delete "+name+"?", ""
	}
	SetPlainTitle(confirmation, title, deleteResourceTitle, name)
}

// deleteTarget is the resource that a deletion is about.
func deleteTarget(pluginID string, input resourcev2.MutationRequest) Target {
	return Target{PluginID: pluginID, Subject: resourcev2.Subject{Route: input.Route, Reference: &input.Reference, Part: nil}, TypeTarget: nil}
}

func deleteRunRequest(input resourcev2.MutationRequest) resourcev2.ActionRequest {
	return deleteTarget("", input).Request(DeleteActionID, input.Input)
}

func (h *Hub) runNativeDeleteChild(ctx context.Context, approval *batchApproval, plan NativeDeletePlan, request resourcev2.MutationRequest, recording Recording, cancel context.CancelFunc) (DeleteBatchOutcome, ActionSnapshot) {
	caller, _ := invocation.FromContext(ctx)
	if err := h.consentLifetime.Err(); err != nil {
		var noReply resourcev2.ResourceReference
		return deleteChildOutcome(request, noReply, caller.ID(), false, err)
	}
	var gate nativeDeleteGate
	gate.requestID = caller.ID()
	gate.runFence = approval.childFence(recording.ID())
	var reference resourcev2.ResourceReference
	send, answered, err := h.AwaitWrite(ctx, caller.Target().Provider, "", "Delete "+request.Reference.Address.ID, recording)
	defer answered()
	if err == nil {
		reference, err = observeDeleteCall(send, h.runs, cancel, func(reservation *actionReservation) (resourcev2.ResourceReference, error) {
			return plan.Dispatch(send, request, func(child context.Context, fence func() error) error {
				return gate.commit(child, approval, request, reservation, fence)
			})
		}, nil)
	}
	sent, requestID := gate.seal()
	if sent {
		markDispatched(recording)
	}
	outcome, snapshot := deleteChildOutcome(request, reference, requestID, sent, err)
	if reason := refusalReason(err); sent && reason != "" {
		// A denial is worded by the host alone, so the plugin's sentence stands there only as its own.
		if code := outcome.Error.Code; code == actionForbiddenCode || code == actionUnauthorizedCode {
			reason = h.speaker(caller.Target().Provider) + " says: " + reason
		}
		outcome.Error.Detail = reason
	}
	return outcome, snapshot
}

// speaker is what a plugin is called where its words are quoted: its name, else its id.
func (h *Hub) speaker(pluginID string) string {
	if h.pluginNames != nil {
		if name, shown := apperror.PublicText(h.pluginNames(pluginID), subjectLabelRunes); shown {
			return name
		}
	}
	return pluginID
}

type nativeDeleteGate struct {
	mu        sync.Mutex
	attempted bool
	sent      bool
	sealed    bool
	requestID string
	runFence  *consentDispatchFence
}

func (g *nativeDeleteGate) begin(requestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sealed {
		return context.Canceled
	}
	if g.attempted {
		return resourcev2.NewError(actionForbiddenCode, "The deletion approval has already been consumed.")
	}
	g.attempted = true
	g.requestID = requestID
	return nil
}

func (g *nativeDeleteGate) commit(ctx context.Context, approval *batchApproval, request resourcev2.MutationRequest, reservation *actionReservation, fence func() error) error {
	admitted, _ := invocation.FromContext(ctx)
	if err := g.begin(admitted.ID()); err != nil {
		return err
	}
	if err := approval.check(ctx); err != nil {
		return err
	}
	target := admitted.Target()
	exact := deleteTarget(target.Provider, request).Invocation("")
	if admitted.Operation() != "resource.Mutate" || target.Action != request.Operation || target.Object != exact.Object ||
		target.Scope["resource-scope"] != exact.Scope["resource-scope"] || target.Scope[invocationAuthority] != exact.Scope[invocationAuthority] {
		return resourcev2.NewError(actionForbiddenCode, "The approval does not cover this deletion target.")
	}
	if err := fence(); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sealed {
		return context.Canceled
	}
	runs := approval.hub.runs
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if _, current := runs.pending[reservation]; !current || reservation.closing {
		return unavailableAction()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := approval.commitChild(g.runFence); err != nil {
		return err
	}
	g.sent = true
	return nil
}

// The observer seals the gate before deciding whether cancellation lost an
// outcome or prevented dispatch. No provider call holds the gate lock.
func (g *nativeDeleteGate) seal() (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sealed = true
	return g.sent, g.requestID
}

func deleteChildOutcome(request resourcev2.MutationRequest, reference resourcev2.ResourceReference, requestID string, sent bool, err error) (DeleteBatchOutcome, ActionSnapshot) {
	outcome := DeleteBatchOutcome{
		Target: DeleteBatchTarget{Reference: request.Reference},
		Status: deleteFailed, Reference: nil, Error: nil,
	}
	event := sdkaction.EventError
	switch {
	case sent && err == nil:
		outcome.Status, outcome.Reference, event = deleteAccepted, &reference, sdkaction.EventComplete
	case sent && refused(err):
		// The server answered that it did not delete: that is the outcome, with its reason.
	case sent:
		outcome.Status, event = deleteUncertain, sdkaction.EventUnknown
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		outcome.Status, event = deleteSkipped, sdkaction.EventCancelled
	case err == nil:
		err = unavailableAction()
	}
	if err != nil {
		var problem *apperror.AppError
		// The native adapter normalizes its errors before returning. Its
		// request ID is available even when the child never reaches the gate.
		if errors.As(err, &problem) && problem.RequestID != "" {
			requestID = problem.RequestID
		}
		outcome.Error = apperror.ForResource(err, requestID)
		outcome.Error.NotDispatched = !sent
	}
	return outcome, ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: event, Data: nil, Error: nil, Activity: nil}, Terminal: true, ResultUnavailable: false,
	}
}

type deleteCallResult[T any] struct {
	value T
	err   error
}

// Retain the slot until the native call returns, even if the observer has
// already finalized cancellation. Late replies cannot update activity.
func observeDeleteCall[T any](ctx context.Context, runs *Runs, cancel context.CancelFunc, call func(*actionReservation) (T, error), discard func(T)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	caller, _ := invocation.FromContext(ctx)
	reservation, err := runs.reserve(caller, cancel)
	if err != nil {
		return zero, err
	}
	done := make(chan deleteCallResult[T])
	go func() {
		value, callErr := call(reservation)
		runs.release(reservation)
		select {
		case done <- deleteCallResult[T]{value: value, err: callErr}:
		case <-ctx.Done():
			if callErr == nil && discard != nil {
				discard(value)
			}
		}
	}()
	select {
	case result := <-done:
		return result.value, result.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
