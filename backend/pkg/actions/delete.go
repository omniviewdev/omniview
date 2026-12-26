package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"regexp"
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
	uncertainDeletion   = "It is not known whether this was deleted."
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
	// Users is who was read to use the target. Only the window's dialog says it, and no yes is held to it.
	Users Users `json:"-"`

	// The rest is no part of a question: it is what the next review of the target is compared by, of what a question does not show.

	// FinalizersDigest, WarningsDigest and PropagationDigest stand for all that the record named, shown or not.
	FinalizersDigest  Digest `json:"-"`
	WarningsDigest    Digest `json:"-"`
	PropagationDigest Digest `json:"-"`
	// FinalizersCut and WarningsCut say that Finalizers and Warnings do not hold all that the record named.
	FinalizersCut bool `json:"-"`
	WarningsCut   bool `json:"-"`
	// Limited says that the last of Warnings is the host's own, that not everything could be shown.
	Limited bool `json:"-"`
	// Unrecorded says that no read of the object gave its record.
	Unrecorded bool `json:"-"`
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
	// Evidence is what a question shows of each target. It is empty where no question is to be asked ([YesHolds]): each target is then read on its own, right before its DELETE.
	Evidence []*DeleteEvidence
	// TypeName is the name a person knows a resource type of the provider by; a type it has none for keeps its own text.
	TypeName func(string) string
	// Recheck reads the one target in that place of the batch after the yes, right before its DELETE. It is called for several targets at once.
	Recheck func(context.Context, int) (DeleteRecheck, error)
	// Lost reports whether the host tells the connection of the delete as lost. It may be nil.
	Lost     func() bool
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
	// Where the yes came with this call it was to the window's dialog, and is as old as the call; one given in the host's window was given just now, to what was read before it.
	yes, shown := time.Now(), plan.Evidence
	if given, dialog := ctx.Value(afterYesKey{}).(time.Time); dialog && approved(ctx) {
		yes = given
		shown, _ = ctx.Value(shownEvidenceKey{}).([]*DeleteEvidence)
	}
	runCtx, err := approval.commit()
	if err == nil {
		err = h.deletions.commit(ctx, key)
	}
	if err != nil {
		finishBatchRefusal(approval.ctx, parent, children, err)
		result.Record = parent.Current()
		return result, err
	}
	return h.runNativeDeleteChildren(runCtx, approval, plan, requests, everyEvidence(shown), yes, parent, children)
}

// askInDialog holds a window's yes to the declaration its dialog was asked under, and answers the call with the question where it has none for that: a delete's yes is to its question, and a form's button is
// none. What each target holds by the time of its DELETE is compared with what the question showed of it, one by one.
func (h *Hub) askInDialog(ctx context.Context, slot *questionSlot, plan NativeDeletePlan, confirmation access.Confirmation, targets int, key deleteFlightKey) error {
	if YesHolds(ctx, plan.Digest) {
		return nil
	}
	counts := make([]*access.DependentCounts, targets)
	for i, evidence := range plan.Evidence {
		if evidence != nil {
			counts[i] = evidence.DependentCounts
		}
	}
	confirmation.DependentCounts = totalDependents(counts)
	slot.shown = plan.Evidence
	asked := putToWindow(ctx, &confirmation, plan.TypeName)
	slot.question.Warning = deleteWarning(plan.Evidence)
	slot.question.UsedBy, slot.question.UsedByNames = usedBy(plan.Evidence, plan.TypeName)
	// The yes that came with this call was not to this: the delete waits for another.
	if actsOnYes(ctx) {
		if err := h.deletions.reopen(key); err != nil {
			return err
		}
	}
	return asked
}

// toldApart adds to every name that another user has too where its user is.
func toldApart(users []User, names []string) []string {
	said := make(map[string]int, len(names))
	for _, name := range names {
		said[name]++
	}
	for i, name := range names {
		if said[name] > 1 && users[i].In != "" {
			names[i] = name + " (" + users[i].In + ")"
		}
	}
	return names
}

// userSaid is a user by its kind, where typeName has one, and its name.
func userSaid(user User, typeName func(string) string) string {
	if typeName != nil {
		// A type with no name of its own answers its own text, which says nothing to a person.
		if kind := typeName(user.Type); kind != "" && kind != user.Type {
			return kind + " " + user.Name
		}
	}
	return user.Name
}

// usedByListed is the most users a delete's question names.
const usedByListed = 10

// usedBy is how many use what a delete's targets are, each counted once, and who they are, each by its kind where typeName has one and its name; empty where none was read to, which is said neither
// as none nor as unknown.
func usedBy(evidence []*DeleteEvidence, typeName func(string) string) (string, []string) {
	counted := make(map[User]bool)
	var users []User
	var names []string
	more := false
	for _, target := range evidence {
		if target == nil {
			more = true
			continue
		}
		more = more || target.Users.More
		for _, user := range target.Users.Read {
			if !counted[user] {
				counted[user] = true
				users = append(users, user)
				names = append(names, userSaid(user, typeName))
			}
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	total := strconv.Itoa(len(names))
	if more {
		total = "at least " + total
	}
	names = toldApart(users, names)
	slices.Sort(names)
	if omitted := len(names) - usedByListed; omitted > 0 {
		names = append(names[:usedByListed], fmt.Sprintf("and %d more", omitted))
	}
	return "Used by " + total, names
}

// YesHolds reports whether a delete came with a yes to the window's dialog for the declaration of that digest. No question is asked then, so nothing is read before the yes is acted on: each target is read
// right before its own DELETE. A declaration that has changed asks again, and needs the targets read for that question.
func YesHolds(ctx context.Context, digest string) bool {
	shown, _ := ctx.Value(shownEvidenceKey{}).([]*DeleteEvidence)
	asked, _ := ctx.Value(approvedDigestKey{}).(string)
	return approved(ctx) && shown != nil && asked == digest
}

// stillYes refuses a delete whose yes is older than a delete may be sent after. now is also compared by the wall clock: the runtime's own clock stands while a computer sleeps.
func stillYes(yes, now time.Time) error {
	if time.Since(yes) >= deleteYesLife || now.Round(0).Sub(yes.Round(0)) >= deleteYesLife {
		return ErrNoAnswer()
	}
	return nil
}

// How many things of one kind of change a question asked again names; the rest it counts.
const deleteChangesNamed = 3

// deleteNews is one kind of change: what it names.
type deleteNews struct{ names []string }

// addNew names each value of after that before does not hold, once over all the targets.
func (n *deleteNews) addNew(before, after []string) {
	for _, value := range after {
		if !slices.Contains(before, value) && !slices.Contains(n.names, value) {
			n.names = append(n.names, value)
		}
	}
}

func (n deleteNews) sentence(one, many string) string {
	count := len(n.names)
	if count == 0 {
		return ""
	}
	label := one
	if count > 1 {
		label = many
	}
	named := n.names[:min(len(n.names), deleteChangesNamed)]
	text := strings.TrimSuffix(strings.Join(named, ", "), ".")
	if rest := count - len(named); rest > 0 {
		text = fmt.Sprintf("%s and %d more", text, rest)
	}
	return label + ": " + text + "."
}

// deleteDifference is what the targets hold that the last question did not show.
type deleteDifference struct {
	finalizers, removed, propagation, warnings deleteNews
	// What changed and cannot be named, and what was not read again.
	finalizersChanged, propagationChanged, warningsChanged, unread bool
}

// deleteChanges says what the targets hold now that the question did not show, and that a person has to see first: a finalizer that was added or removed, another propagation, a warning of the provider's,
// and a read that no longer gives what it gave. What depends on a target and what keys link to it are no such thing: the graph's count, its links and the ownership walk are a courtesy of the question that
// holds no delete. It compares all that the records said, shown or not, and is empty when there is nothing to say.
func deleteChanges(shown []*DeleteEvidence, now DeleteRecheck) string {
	var difference deleteDifference
	for i, before := range shown {
		if i < len(now.Evidence) && now.Lost[i] == nil {
			difference.add(before, now.Evidence[i])
		}
	}
	return difference.said()
}

func (d *deleteDifference) add(before, after *DeleteEvidence) {
	d.unread = d.unread || after.Unrecorded && !before.Unrecorded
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
		d.finalizers.sentence("New finalizer", "New finalizers"), d.removed.sentence("Finalizer removed", "Finalizers removed"),
		d.propagation.sentence("Propagation is now", "Propagation is now"), d.warnings.sentence("New warning", "New warnings"),
	}
	for _, one := range []struct {
		say      bool
		sentence string
	}{
		{d.finalizersChanged && len(d.finalizers.names)+len(d.removed.names) == 0, "Finalizers changed."},
		{d.propagationChanged, "Propagation changed."},
		{d.warningsChanged && len(d.warnings.names) == 0, "Warnings changed."},
		{d.unread, "The resource could not be read again."},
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

// deleteSends is how many targets of one batch are read and deleted at once: one that is slow holds only itself.
const deleteSends = 8

// errDeleteChanged is why a target that holds something its question did not show is left: the others are not asked about again for it.
func errDeleteChanged(changed string) error {
	return &resourcev2.ResourceOperationError{
		Code: actionResetRequired, Title: "Resource changed", Message: "Changed since you were asked: " + changed + " It was not deleted.", Suggestions: nil, Fields: nil, Err: nil,
	}
}

// runNativeDeleteChildren reads and deletes each target on its own, [deleteSends] at once. Where nothing was sent because of what was read, the first reason ends the delete.
func (h *Hub) runNativeDeleteChildren(
	ctx context.Context, approval *batchApproval, plan NativeDeletePlan, requests []resourcev2.MutationRequest, shown []*DeleteEvidence, yes time.Time, parent Recording, children []Recording,
) (DeleteBatchResult, error) {
	ctx, stop := context.WithTimeout(ctx, ExecutionDeadline)
	defer stop()
	recordActionSnapshot(parent, ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil},
		Terminal: false, ResultUnavailable: false,
	})
	results := make([]deleteSent, len(requests))
	run, ended := newDeleteRun(plan.Lost)
	defer ended()
	var sends sync.WaitGroup
	free := make(chan struct{}, deleteSends)
	for i, request := range requests {
		// A delete that was stopped sends no more; each one left is recorded as it is found.
		select {
		case free <- struct{}{}:
		case <-ctx.Done():
		}
		sends.Go(func() {
			results[i] = h.runNativeDeleteChild(ctx, approval, plan, i, request, shown, yes, run, children[i], stop)
			recordDeleteChild(children[i], results[i].outcome, results[i].snapshot)
			select {
			case <-free:
			default:
			}
		})
	}
	sends.Wait()
	outcomes := make([]DeleteBatchOutcome, len(requests))
	var tally batchTally
	held, byPerson := 0, stoppedByPerson(parent)
	left := batchReasons{total: len(requests), names: nil, order: nil}
	for i, one := range results {
		outcomes[i] = one.outcome
		if one.held != nil {
			held++
		}
		tally.addDelete(one.outcome)
		if one.outcome.Error != nil && (one.outcome.Status != deleteSkipped || !byPerson) {
			left.add(requests[i].Reference.Address.ID, one.outcome.Error.Detail)
		}
	}
	tally.reason = left.String()
	if tally.unknown > 0 {
		tally.reason += " Verify unconfirmed outcomes before trying again."
	}
	title := parent.Current().Presentation.Title
	// Where each was left for what was read of it, the delete as a whole was refused, and says why. One that a person stopped ends as any batch does.
	if held == len(requests) && !byPerson {
		request, _ := invocation.FromContext(approval.ctx)
		snapshot := predispatchSnapshot(results[0].held, request.ID())
		presentation := tally.presentation(title)
		snapshot.Event.Activity = &presentation
		recordPredispatchSnapshot(parent, snapshot)
		return DeleteBatchResult{Record: parent.Current(), Outcomes: outcomes}, results[0].held
	}
	tally.finish(parent, title)
	return DeleteBatchResult{Record: parent.Current(), Outcomes: outcomes}, nil
}

var quoted = regexp.MustCompile(`"[^"]*"`)

// batchReasons is why objects of a batch were left or failed: each reason once, with the names it holds for.
type batchReasons struct {
	total int
	names map[string][]string
	order []string
}

func (r *batchReasons) add(name, reason string) {
	if r.names == nil {
		r.names = make(map[string][]string)
	}
	reason = strings.TrimSuffix(agentout.Redact(reason), ".") + "."
	// A server's words often quote the object, or one it made for the run: among several, those that differ by that name alone are one reason. The names it holds for stand before it.
	if r.total > 1 && name != "" {
		reason = quoted.ReplaceAllStringFunc(reason, func(said string) string {
			if strings.Contains(said, name) {
				return `"…"`
			}
			return said
		})
	}
	if r.names[reason] == nil {
		r.order = append(r.order, reason)
	}
	r.names[reason] = append(r.names[reason], agentout.Redact(apperror.CleanDisplayText(name)))
}

// String names the first reasons and counts the objects of the rest. A record refuses a text that is too long, so each part has a bound.
func (r *batchReasons) String() string {
	const maxOnly, maxNames, maxReason = 3000, 500, 600
	if r.total == 1 {
		return cutText(strings.Join(r.order, " "), maxOnly)
	}
	var said []string
	// Where only the start is read, one reason is not taken to hold for all: how many there are comes first.
	if len(r.order) > 1 {
		said = append(said, fmt.Sprintf("%d reasons:", len(r.order)))
	}
	rest := 0
	for i, reason := range r.order {
		names := r.names[reason]
		if i >= deleteChangesNamed {
			rest += len(names)
			continue
		}
		more := ""
		if len(names) > deleteChangesNamed {
			names, more = names[:deleteChangesNamed], fmt.Sprintf(" and %d more", len(names)-deleteChangesNamed)
		}
		// Why comes before which: where a line has room for a part of it, the part is the reason.
		said = append(said, cutText(strings.TrimSuffix(reason, "."), maxReason)+" ("+cutText(strings.Join(names, ", "), maxNames)+more+").")
	}
	if rest > 0 {
		said = append(said, fmt.Sprintf("and %d more.", rest))
	}
	return strings.Join(said, " ")
}

// cutText is text in at most limit bytes, with a mark where it was cut.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit-len("…")], "") + "…"
}

func recordDeleteChild(child Recording, outcome DeleteBatchOutcome, snapshot ActionSnapshot) {
	problem := outcome.Error
	if problem == nil {
		recordActionSnapshot(child, snapshot)
		return
	}
	presentation := child.Current().Presentation
	presentation.Message = problem.Detail
	if outcome.Status == deleteSkipped {
		presentation.Message = "Skipped before dispatch. " + presentation.Message
	}
	if problem.RequestID != "" {
		presentation.Message += " Request ID: " + problem.RequestID + "."
	}
	if outcome.Status == deleteSkipped {
		skipBatchRecording(child, presentation)
		return
	}
	if deniedUnsent(problem) {
		denyRecording(child, &presentation)
		return
	}
	snapshot.Event.Activity = &presentation
	snapshot.Event.Error = nil
	recordActionSnapshot(child, snapshot)
}

// deniedUnsent says that a delete was refused before it was sent: its record says denied. One the provider forbade was sent, and its record says failed.
func deniedUnsent(problem *apperror.AppError) bool {
	return problem.NotDispatched && deniedBeforeDispatch(problem.Code)
}

// addDelete counts the outcome of one delete of a batch.
func (t *batchTally) addDelete(outcome DeleteBatchOutcome) {
	switch outcome.Status {
	case deleteAccepted:
		t.succeeded++
	case deleteUncertain:
		t.unknown++
	case deleteSkipped:
		t.skipped++
	case deleteFailed:
		if deniedUnsent(outcome.Error) {
			t.denied++
		} else {
			t.failed++
		}
	}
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

// rereadForDelete reads one target right before its DELETE, for as long as the yes and the server's answers allow.
func (h *Hub) rereadForDelete(ctx context.Context, plan NativeDeletePlan, place int, yes time.Time, run *deleteRun, cancel context.CancelFunc) (DeleteRecheck, error) {
	checking, checked := context.WithDeadline(ctx, yes.Add(deleteYesLife))
	defer checked()
	defer context.AfterFunc(run.halted, checked)()
	now, err := observeDeleteCall(checking, h.runs, cancel, func(*actionReservation) (DeleteRecheck, error) {
		return plan.Recheck(checking, place)
	}, nil)
	// The end of the yes's own time says nothing of the server. A read that the server did not answer says the same of every object still to go; one that was refused is this object's alone.
	switch {
	case ctx.Err() != nil || stillYes(yes, h.registry.now()) != nil:
	case unanswered(err):
		run.halt()
	default:
		run.answered()
	}
	return now, err
}

// errNotSentInTime is a send that did not pass its gate before the time of its yes ran out, or before the server stopped answering.
var errNotSentInTime = errors.New("the delete was not sent in time")

// sendDelete puts one DELETE to the provider through its gate, and says whether it passed it. What stands before the gate ends with the time of the yes, and with the server's answers; what has passed it
// does not.
func (h *Hub) sendDelete(
	ctx context.Context, approval *batchApproval, plan NativeDeletePlan, request resourcev2.MutationRequest, yes time.Time, run *deleteRun, recording Recording, cancel context.CancelFunc,
) (resourcev2.ResourceReference, string, bool, error) {
	caller, _ := invocation.FromContext(ctx)
	var gate nativeDeleteGate
	gate.requestID, gate.yes, gate.silent, gate.now = caller.ID(), yes, run.silent, h.registry.now
	gate.runFence = approval.childFence(recording.ID())
	var reference resourcev2.ResourceReference
	send, answered, err := h.AwaitWrite(ctx, caller.Target().Provider, "", "Delete "+request.Reference.Address.ID, recording)
	defer answered()
	sending, unreached := context.WithCancel(send)
	defer unreached()
	expire := func() {
		if gate.expire() {
			unreached()
		}
	}
	defer time.AfterFunc(time.Until(yes.Add(deleteYesLife)), expire).Stop()
	defer context.AfterFunc(run.halted, expire)()
	if err == nil {
		reference, err = observeDeleteCall(sending, h.runs, cancel, func(reservation *actionReservation) (resourcev2.ResourceReference, error) {
			return plan.Dispatch(sending, request, func(child context.Context, fence func() error) error {
				return gate.commit(child, approval, request, reservation, fence)
			})
		}, nil)
	}
	passed := gate.seal()
	if passed.sent {
		markDispatched(recording)
	} else if ctx.Err() == nil && (passed.refused || passed.late && errors.Is(err, context.Canceled)) {
		// Ended by the time or the silence, and not by an answer of the provider's own.
		err = errNotSentInTime
	}
	return reference, passed.requestID, passed.sent, err
}

type deleteSent struct {
	outcome  DeleteBatchOutcome
	snapshot ActionSnapshot
	// held is why the target was left alone for what the read after the yes said of it, or did not say.
	held error
}

// runNativeDeleteChild reads one target after the yes and deletes it where it holds nothing its question did not show.
func (h *Hub) runNativeDeleteChild(
	ctx context.Context, approval *batchApproval, plan NativeDeletePlan, place int, request resourcev2.MutationRequest, shown []*DeleteEvidence, yes time.Time, run *deleteRun, recording Recording,
	cancel context.CancelFunc,
) deleteSent {
	caller, _ := invocation.FromContext(ctx)
	var none resourcev2.ResourceReference
	unsent := func(err, held error) deleteSent {
		outcome, snapshot := deleteChildOutcome(request, none, caller.ID(), false, err)
		return deleteSent{outcome: outcome, snapshot: snapshot, held: held}
	}
	// left is a target that is not deleted for what it is now, or for want of an answer.
	left := func(err error) deleteSent {
		one := unsent(err, err)
		one.outcome.Status = deleteSkipped
		return one
	}
	if err := h.consentLifetime.Err(); err != nil {
		return unsent(err, err)
	}
	if run.silent() {
		return left(ErrNoAnswer())
	}
	if stillYes(yes, h.registry.now()) != nil {
		// Where the server answered nothing at all the time went into waiting for it; else the other objects took it.
		if run.unheard() {
			return left(ErrNoAnswer())
		}
		return left(errNotReached())
	}
	now, err := h.rereadForDelete(ctx, plan, place, yes, run, cancel)
	switch {
	case run.silent() || stillYes(yes, h.registry.now()) != nil:
		return left(ErrNoAnswer())
	case err != nil:
		return unsent(err, err)
	case now.Lost[0] != nil:
		return left(now.Lost[0])
	}
	if place < len(shown) {
		if changed := deleteChanges(shown[place:place+1], now); changed != "" {
			return left(errDeleteChanged(changed))
		}
	}
	reference, requestID, sent, err := h.sendDelete(ctx, approval, plan, request, yes, run, recording, cancel)
	switch {
	case sent && unanswered(err):
		run.halt()
	case sent:
		run.answered()
	case errors.Is(err, errNotSentInTime):
		return left(ErrNoAnswer())
	}
	outcome, snapshot := deleteChildOutcome(request, reference, requestID, sent, err)
	if reason := refusalReason(err); sent && reason != "" {
		// A denial is worded by the host alone, so the plugin's sentence stands there only as its own.
		if code := outcome.Error.Code; code == actionForbiddenCode || code == actionUnauthorizedCode {
			reason = h.speaker(caller.Target().Provider) + " says: " + reason
		}
		outcome.Error.Detail = reason
	}
	return deleteSent{outcome: outcome, snapshot: snapshot, held: nil}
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
	// yes is when the person said yes; late says that nothing may be sent for it any more.
	yes  time.Time
	late bool
	// silent reports that the server does not answer.
	silent func() bool
	// now is the clock the life of the yes is read by.
	now func() time.Time
	// refused says that the gate itself refused for the time or the silence.
	refused bool
}

// expire ends the wait for a delete that has not passed its gate, and reports whether it had not.
func (g *nativeDeleteGate) expire() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.late = !g.sent
	return g.late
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
	// Nothing goes to a server that does not answer.
	if g.silent() {
		g.expire()
		g.refuse()
		return ErrNoAnswer()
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
	// The last thing before the send: what stood before it may have answered late.
	if g.late = g.late || stillYes(g.yes, g.now()) != nil; g.late {
		g.refused = true
		return ErrNoAnswer()
	}
	if err := approval.commitChild(g.runFence); err != nil {
		return err
	}
	g.sent = true
	return nil
}

// The observer seals the gate before deciding whether cancellation lost an
// outcome or prevented dispatch. No provider call holds the gate lock.
func (g *nativeDeleteGate) seal() sealedGate {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sealed = true
	return sealedGate{sent: g.sent, late: g.late, refused: g.refused, requestID: g.requestID}
}

// sealedGate is what a gate let through once nothing more passes it.
type sealedGate struct {
	sent, late, refused bool
	requestID           string
}

func (g *nativeDeleteGate) refuse() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refused = true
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
		if outcome.Status == deleteUncertain {
			// The words of the class alone would say that nothing was deleted: the sentence for what nobody knows comes first, and why follows it where the provider's answer says so.
			why := outcome.Error.Detail
			outcome.Error.Title, outcome.Error.Detail, outcome.Error.Suggestions = "Action outcome unknown", uncertainDeletion, nil
			switch {
			case outcome.Error.Code == actionCancelledCode:
				outcome.Error.Detail = stoppedMayBeDone
			case unmarkedAnswer(err) && why != "":
				outcome.Error.Detail += " " + why
			}
		}
	}
	return outcome, ActionSnapshot{
		// The record says of a delete what it says of any other write: whether the provider refused it.
		Sequence: 1, Event: ActionEventDTO{Type: event, Data: nil, Error: nil, Activity: nil, Run: nil, refused: sent && refused(err)}, Terminal: true, ResultUnavailable: false,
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
