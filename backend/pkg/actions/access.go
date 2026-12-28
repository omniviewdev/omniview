package actions

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// actionAccessDeadline bounds the host's wait for one answer from a provider. The SDK client holds the same bound on
// the wire; this one is the host's own and holds whether or not the provider honours its context. A caller's shorter
// deadline wins.
const actionAccessDeadline = 5 * time.Second

// bulkAccessDeadline is the whole pass over a batch's armed children: one shared bound, not one for each child.
const bulkAccessDeadline = 10 * time.Second

// ProviderAccessOperation is the operation a provider access question is admitted under: a person's menu, and the relay's
// look at an agent's exact action before it asks for consent. It is a read that changes nothing. [Hub.Access] refuses every
// kind but the host and a window; an automation's grant and a plugin's own rules do not list it; the relay's authority
// admits it for one agent call only, for the exact action that call resolved.
const ProviderAccessOperation = "resource.ActionAccess"

// valueKindNull is the kind of an empty input: the admission of a target needs a request, and a question has no parameters.
const valueKindNull = "null"

func nullInput() resourcev2.Value {
	var input resourcev2.Value
	input.Kind = valueKindNull
	return input
}

// accessTargetRefused is the one sentence for a target that is not the plugin's own on its route, whatever is wrong with it.
const accessTargetRefused = "The action target is not valid."

// Access asks the provider, once, whether the person's own credential allows the actions of one
// target that declare the provider arm of availability. It serves a menu: the UI asks it when a
// person opens one, for the arm-declaring items of that menu, and never for a row on screen.
//
// The answer is advisory. It can disable an item and say why, and it never enables one: the host's
// admission, policy and consent decide every run, and a run asks the provider again (see
// [Hub.checkProviderAccess]). One answer is returned for each named action that the cached catalog
// declares for the target's scope with the arm, in the order named. An action that is not declared,
// or declares no arm, gets no answer and is never put to the provider.
//
// The target is admitted against the named plugin's own catalog for the route, as a run of the action is (provider,
// authority, type and scope), before any provider call: a reference of another plugin, or of a route that is not this
// plugin's, is refused with one fixed sentence and the provider is never called.
//
// What the provider is sent: the route's connection, the one object or type of the target, and the
// ids of the arm-declaring actions. It is sent nothing of the person's other objects, no parameters
// and no record of what is on screen. It already holds the target: it listed it.
//
// A plugin that does not state the trait is sent nothing, and each answer is unknown. A provider
// that fails, times out or answers badly is unknown for each action, never denied. The host waits at most its own
// deadline, whatever the provider does, and a reply that comes later is dropped. The text of a denied answer is the
// plugin's: it is cleaned and bounded here, and the caller shows it as quoted data under the plugin's name.
func (h *Hub) Access(ctx context.Context, target Target, actionIDs []string) ([]resourcev2.ActionAccess, ActionObservation, error) {
	ctx, span := h.startAccess(ctx)
	var err error
	defer func() { endActionStage(span, err) }()
	request, err := target.accessRequest(actionIDs)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	ctx, err = h.host.Admit(ctx, ProviderAccessOperation, target.Invocation(""))
	if err != nil {
		return nil, ActionObservation{}, err
	}
	var answers []resourcev2.ActionAccess
	var observation ActionObservation
	func() {
		defer h.host.Finish(ctx, &err)
		if err = requireLocalCaller(ctx); err != nil {
			return
		}
		answers, observation, err = h.askArmed(ctx, target.PluginID, request)
	}()
	if err != nil {
		return nil, ActionObservation{}, err
	}
	return answers, observation, nil
}

// accessRequest is the SDK's request for the actions of the target. A plugin action has no
// provider arm, and a request the SDK refuses is refused here, before any admission or call.
func (t Target) accessRequest(actionIDs []string) (resourcev2.ActionAccessRequest, error) {
	if err := t.Validate(); err != nil {
		return resourcev2.ActionAccessRequest{}, err
	}
	if t.Scope() == sdkaction.ScopePlugin {
		return resourcev2.ActionAccessRequest{}, resourcev2.NewError("INVALID_REQUEST", "A plugin action has no provider access arm.")
	}
	request := t.accessRequestFor(actionIDs)
	if err := resourcev2.ValidateActionAccessRequest(request); err != nil {
		return resourcev2.ActionAccessRequest{}, err
	}
	return request, nil
}

// accessSession is a plugin's cached descriptors for one route and type, held while the provider is asked.
type accessSession struct {
	source  Source
	entry   *descriptorSnapshot
	cleanup func()
	// holds says whether what the provider was asked under still holds: the source's stamp (its credential and profile epoch) and the
	// descriptors. An answer that comes back under anything else is not an answer.
	holds func(context.Context) bool
}

// openAccess reads the cached descriptors of the plugin's route and type. With admit set it first admits that exact target
// against the plugin's own catalog for the route, as a run of the action would, and refuses it with one fixed sentence.
//
// With pinned set, the source must carry exactly that stamp, as a batch's children were admitted under, or it is refused: nothing is asked
// of a source that is not the pinned one.
func (h *Hub) openAccess(ctx context.Context, pluginID string, request resourcev2.ActionAccessRequest, admit bool, pinned *Stamp) (accessSession, error) {
	if h.runs.Blocked(pluginID) {
		return accessSession{}, unavailableAction()
	}
	source, cleanup, err := h.host.Acquire(ctx, pluginID, request.Route)
	if err != nil {
		return accessSession{}, err
	}
	provider, advertised := source.Provider.(resourcev2.ActionCatalog)
	if !advertised {
		cleanup()
		return accessSession{}, actionRegistryUnsupported()
	}
	if source.Discovery {
		cleanup()
		return accessSession{}, errRegistryChanged
	}
	typ := accessType(request)
	if err = resourcev2.ValidateActionCatalogResponse(request.Route, typ, nil); err != nil {
		cleanup()
		return accessSession{}, err
	}
	var admitted *resourcev2.ActionRequest
	if admit {
		admitted = &resourcev2.ActionRequest{
			Route: request.Route, Reference: request.Reference, TypeTarget: request.TypeTarget,
			Action: request.Actions[0], Input: nullInput(),
			ExpectedDescriptor: nil, OperationID: "", DelegationToken: nil,
		}
	}
	entry, check, err := h.registry.listEntry(source.Context, source, provider, actionRegistryKey(source.Context, pluginID, request.Route, typ), admitted)
	if err != nil {
		cleanup()
		return accessSession{}, err
	}
	stamp, err := actionCatalogStamp(source.Context, source, request.Route)
	if err == nil && pinned != nil && stamp != *pinned {
		err = errRegistryChanged
	}
	if err != nil {
		cleanup()
		return accessSession{}, err
	}
	return accessSession{source: source, entry: entry, cleanup: cleanup, holds: stillHolds(source, request.Route, stamp, check)}, nil
}

// openAccessWithin is openAccess, bounded by ctx though the read it waits for is not: a catalog read that ignores its context is
// left to finish on its own, and its result is released when it does, as prepareBulkAction does for a child.
func (h *Hub) openAccessWithin(ctx context.Context, pluginID string, request resourcev2.ActionAccessRequest, pinned *Stamp) (accessSession, error) {
	type opened struct {
		session accessSession
		err     error
	}
	ready := make(chan opened)
	h.providerCalls.Add(1)
	go func() {
		defer h.providerCalls.Done()
		session, err := h.openAccess(ctx, pluginID, request, false, pinned)
		select {
		case ready <- opened{session: session, err: err}:
		case <-ctx.Done():
			if err == nil {
				session.cleanup()
			}
		}
	}()
	select {
	case o := <-ready:
		return o.session, o.err
	case <-ctx.Done():
		return accessSession{}, ctx.Err()
	}
}

// stillHolds is the check that the source of an answer still has the stamp it was asked under, and that its descriptors are the ones asked about.
func stillHolds(source Source, route resourcev2.AccessRoute, stamp Stamp, check func(context.Context) error) func(context.Context) bool {
	return func(ctx context.Context) bool {
		now, err := actionCatalogStamp(ctx, source, route)
		return err == nil && now == stamp && (check == nil || check(ctx) == nil)
	}
}

// askArmed puts the arm-declaring actions of the request to the provider, once, and answers for those alone.
func (h *Hub) askArmed(ctx context.Context, pluginID string, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, ActionObservation, error) {
	session, err := h.openAccess(ctx, pluginID, request, true, nil)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	defer session.cleanup()
	asked := request
	asked.Actions = armedActions(session.entry, request)
	if len(asked.Actions) == 0 {
		return []resourcev2.ActionAccess{}, session.entry.observation, nil
	}
	answers, err := h.askProvider(session.source.Context, pluginID, session.source, session.entry.features.access, asked, session.holds)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	if err = invocation.Recheck(session.source.Context); err != nil {
		return nil, ActionObservation{}, err
	}
	return answers, session.entry.observation, nil
}

// accessType is the type whose catalog holds the target's actions: the resource's, the type target's, or none for a connection.
func accessType(request resourcev2.ActionAccessRequest) string {
	if request.TypeTarget != nil {
		return request.TypeTarget.Type
	}
	return request.Reference.Address.Type
}

// armedActions returns the named actions, in order, that the snapshot declares for the request's
// scope with a provider arm. The rest are not put to the provider.
func armedActions(entry *descriptorSnapshot, request resourcev2.ActionAccessRequest) []string {
	scope := request.Scope()
	armed := make([]string, 0, len(request.Actions))
	for _, id := range request.Actions {
		index, declared := entry.byID[id]
		if !declared {
			continue
		}
		d := &entry.list[index]
		if d.Scope == scope && d.Availability != nil && d.Availability.Provider != nil {
			armed = append(armed, id)
		}
	}
	return armed
}

// providerReply is what one provider call came to.
type providerReply struct {
	answers []resourcev2.ActionAccess
	err     error
}

// askProvider puts one request to the provider and returns one cleaned answer for each action it
// names, in order. It is the only place the host asks. Without the trait, when the caller already
// has the most provider calls in flight, or when the provider errs, answers badly or runs out of time, every
// answer is unknown: only the caller's own cancellation is an error, so that a menu that was closed
// does not look like an answer.
//
// The host stops waiting at its deadline whatever the provider does with its context, and a reply that comes
// after it is dropped, never read as an answer. The call keeps its slot until the provider returns, so a provider that
// never answers can hold the caller's few slots and no more.
func (h *Hub) askProvider(ctx context.Context, pluginID string, source Source, stated bool, request resourcev2.ActionAccessRequest, holds func(context.Context) bool) ([]resourcev2.ActionAccess, error) {
	accessor, ok := source.Provider.(resourcev2.ActionAccessor)
	if !ok || !stated {
		return unknownAccess(request.Actions), nil
	}
	release, reserved := h.runs.reserveAccess(ctx)
	if !reserved {
		h.host.Log(ctx, logging.LevelWarn, "Provider access calls are at their bound; action access unknown", logging.String("pluginID", pluginID))
		return unknownAccess(request.Actions), nil
	}
	call, cancel := context.WithTimeout(ctx, h.accessDeadline)
	defer cancel()
	// The provider checks which catalog the question is about, as it does for a run: without one it refuses every question.
	if stamp, err := actionCatalogStamp(ctx, source, request.Route); err == nil {
		call = catalogContext(call, request.Route, stamp.Revision)
	}
	// A window that retires ends the call and gives its slot back, though the caller's own context may live on.
	if caller, known := invocation.FromContext(ctx); known {
		defer context.AfterFunc(caller.Principal().WindowLifetime(), cancel)()
	}
	replies := make(chan providerReply, 1)
	h.providerCalls.Add(1)
	go func() {
		defer h.providerCalls.Done()
		defer release()
		answers, err := accessor.ActionAccess(call, request)
		replies <- providerReply{answers: answers, err: err}
	}()
	select {
	case reply := <-replies:
		if call.Err() != nil {
			// The deadline or the caller ended the call: whatever came back with it is not an answer.
			return h.lateAccess(ctx, pluginID, request)
		}
		if holds != nil && !holds(ctx) {
			// The credential or profile changed while the provider answered: the answer is about something that no longer holds.
			h.host.Log(ctx, logging.LevelWarn, "Provider access answer discarded; the source changed; action access unknown", logging.String("pluginID", pluginID))
			return unknownAccess(request.Actions), nil
		}
		return h.readAccess(ctx, pluginID, request, reply)
	case <-call.Done():
		return h.lateAccess(ctx, pluginID, request)
	}
}

// lateAccess ends a wait: the caller's own cancellation is an error, the host's deadline is unknown.
func (h *Hub) lateAccess(ctx context.Context, pluginID string, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if caller, known := invocation.FromContext(ctx); known && caller.Principal().WindowLifetime().Err() != nil {
		return nil, context.Canceled
	}
	h.host.Log(ctx, logging.LevelWarn, "Provider access answer timed out; action access unknown", logging.String("pluginID", pluginID))
	return unknownAccess(request.Actions), nil
}

func (h *Hub) readAccess(ctx context.Context, pluginID string, request resourcev2.ActionAccessRequest, reply providerReply) ([]resourcev2.ActionAccess, error) {
	if reply.err != nil {
		h.host.Log(ctx, logging.LevelWarn, "Provider access answer failed; action access unknown",
			logging.String("pluginID", pluginID), logging.String("code", resourcev2.ErrorCode(reply.err)))
		return unknownAccess(request.Actions), nil //nolint:nilerr // A failed call is unknown for the person, never an error and never a denial.
	}
	answers := resourcev2.DropUnsolicitedActionAccess(request, reply.answers)
	if resourcev2.ValidateActionAccessAnswers(request, answers) != nil {
		h.host.Log(ctx, logging.LevelWarn, "Provider access answer invalid; action access unknown", logging.String("pluginID", pluginID))
		return unknownAccess(request.Actions), nil //nolint:nilerr // An invalid answer is unknown for the person, never an error and never a denial.
	}
	return cleanedAccess(request.Actions, answers), nil
}

func unknownAccess(ids []string) []resourcev2.ActionAccess {
	out := make([]resourcev2.ActionAccess, len(ids))
	for i, id := range ids {
		out[i] = resourcev2.ActionAccess{Action: id, State: resourcev2.AccessUnknown, Reason: ""}
	}
	return out
}

// cleanedAccess returns one answer for each id, in order. An action the provider did not answer is
// unknown. Only a denial keeps its text, cleaned by the rule that gates provider text before a
// person sees it; a sentence that rule refuses is dropped, and the action's own declared reason
// stands in the UI.
func cleanedAccess(ids []string, answers []resourcev2.ActionAccess) []resourcev2.ActionAccess {
	out := unknownAccess(ids)
	for _, answer := range answers {
		for i := range out {
			if out[i].Action != answer.Action {
				continue
			}
			out[i].State = answer.State
			if answer.State == resourcev2.AccessDenied {
				out[i].Reason, _ = apperror.PublicText(answer.Reason, resourcev2.MaxActionAccessReasonBytes)
			}
		}
	}
	return out
}

// providerDeniedError is the error of a run or batch that the provider said its credential cannot do. It is FORBIDDEN, and
// it carries the plugin's sentence and the host's counts for [apperror.ForResource] to put in the structured field.
type providerDeniedError struct {
	error
	denial apperror.ProviderAccessDenial
}

func (d providerDeniedError) Unwrap() error { return d.error }

func (d providerDeniedError) ProviderAccessDenial() apperror.ProviderAccessDenial { return d.denial }

// checkProviderAccess asks the provider again, before any question and before dispatch, for an
// action that declares the arm. denied ends the run with FORBIDDEN; unknown, an error, a timeout,
// a full slot and a missing trait run on, because the arm is advisory and the provider's own check
// at write time is the authority: unknown never blocks a run and never widens one. An action with
// no arm is not asked, and costs nothing here.
func (h *Hub) checkProviderAccess(ctx context.Context, pluginID string, action *preparedAction) error {
	d := action.Request.ExpectedDescriptor
	if d == nil || d.Availability == nil || d.Availability.Provider == nil {
		return nil
	}
	request := TargetOfRequest(pluginID, action.Request).accessRequestFor([]string{d.ID})
	holds := func(context.Context) bool { return false }
	if stamp, err := actionCatalogStamp(ctx, action.source, request.Route); err == nil {
		holds = stillHolds(action.source, request.Route, stamp, func(ctx context.Context) error {
			if checkErr := action.Check(ctx); checkErr != nil {
				return checkErr
			}
			if !action.observation.current(d.ID) {
				return errRegistryChanged // another window replaced this action's descriptor evidence
			}
			return nil
		})
	}
	answers, err := h.askProvider(ctx, pluginID, action.source, action.ActionAccess, request, holds)
	if err != nil {
		return err
	}
	return deniedRun(answers)
}

// deniedRun is the error of a run whose one answer is a denial, and nil for any other answer.
func deniedRun(answers []resourcev2.ActionAccess) error {
	if len(answers) != 1 || answers[0].State != resourcev2.AccessDenied {
		return nil
	}
	reason := answers[0].Reason
	message := reason
	if message == "" {
		message = "The provider does not allow this action."
	}
	return providerDeniedError{
		error:  resourcev2.NewError(actionForbiddenCode, message),
		denial: apperror.ProviderAccessDenial{Reason: reason, Denied: 1, Targets: 1},
	}
}

// ProviderAccessTarget is the target that a provider access admission names for the run target of an action and the incarnation of
// the object it is for ("" for a type or connection action): the run target, and the incarnation, which the run target does not carry.
// An authorizer that admits the question for one run admits it for exactly this.
func ProviderAccessTarget(run invocation.Target, incarnation string) invocation.Target {
	scope := maps.Clone(run.Scope)
	if scope == nil {
		scope = map[string]string{}
	}
	scope["incarnation"] = incarnation
	run.Scope = scope
	return run
}

// CheckProviderAccess asks the provider about an exact, pinned unary request before the caller asks a person or records a
// run: the relay runs it before an agent's exact consent and before its record. A denial is FORBIDDEN; it is the same
// question the run puts later, from the same admission, and it grants nothing. A request whose descriptor declares no arm
// costs nothing. The caller must not show the plugin's reason to an agent.
func (h *Hub) CheckProviderAccess(ctx context.Context, pluginID string, request resourcev2.ActionRequest) error {
	if err := refuseCallerRevision(&request); err != nil {
		return err
	}
	d := request.ExpectedDescriptor
	if d == nil || d.Availability == nil || d.Availability.Provider == nil {
		return nil
	}
	if d.ID != request.Action {
		// The question is about the action that was admitted, and the descriptor pinned on the request is that action's.
		return resourcev2.NewError("INVALID_REQUEST", accessTargetRefused)
	}
	target, err := RunTarget(pluginID, request)
	if err != nil {
		return err
	}
	incarnation := ""
	if request.Reference.Incarnation != nil {
		incarnation = *request.Reference.Incarnation
	}
	ctx, err = h.host.Admit(ctx, ProviderAccessOperation, ProviderAccessTarget(target, incarnation))
	if err != nil {
		return err
	}
	func() {
		defer h.host.Finish(ctx, &err)
		var answers []resourcev2.ActionAccess
		answers, _, err = h.askArmed(ctx, pluginID, TargetOfRequest(pluginID, request).accessRequestFor([]string{d.ID}))
		if err == nil {
			err = deniedRun(answers)
		}
	}()
	return err
}

// checkBulkProviderAccess puts every child of a batch whose action declares the arm to the provider, before the batch's
// question. One pass, one deadline for all of it, and it ends with the caller. A denial of any child refuses the whole
// batch, counted, so that no part of a batch runs on a credential the provider says cannot do it. unknown, a failed
// call, a plugin that states no trait and a pass that ran out of time run on, as a single run does.
func (h *Hub) checkBulkProviderAccess(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin ActionObservation) error {
	denied, err := h.deniedChildren(ctx, pluginID, requests, pin)
	if err != nil || len(denied) == 0 {
		return err
	}
	return providerDeniedError{
		error:  resourcev2.NewError(actionForbiddenCode, fmt.Sprintf("The provider does not allow this action for %d of %d selected targets.", len(denied), len(requests))),
		denial: apperror.ProviderAccessDenial{Reason: "", Denied: len(denied), Targets: len(requests)},
	}
}

// deniedChildren are the places among requests, which run one action, of those that the provider says may not run it.
// The pass is that of [Hub.checkBulkProviderAccess].
func (h *Hub) deniedChildren(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin ActionObservation) ([]int, error) {
	d := requests[0].ExpectedDescriptor
	if d == nil || d.Availability == nil || d.Availability.Provider == nil {
		return nil, nil
	}
	// The one bound of the pass starts here, before the catalog is read, and ends with the window and the host's consent lifetime.
	pass, cancel := context.WithTimeout(ctx, h.bulkAccessDeadline)
	defer cancel()
	stop := watchCancellation(h.consentLifetime, cancel)
	defer stop()
	if caller, known := invocation.FromContext(ctx); known {
		defer context.AfterFunc(caller.Principal().WindowLifetime(), cancel)()
	}
	first := TargetOfRequest(pluginID, requests[0]).accessRequestFor([]string{d.ID})
	// Under the source the batch was admitted under, and no other: the children were pinned to this stamp.
	session, err := h.openAccessWithin(pass, pluginID, first, &pin.key.stamp)
	if err != nil {
		if ctx.Err() == nil && h.consentLifetime.Err() == nil && pass.Err() != nil {
			return nil, nil // The pass ran out of time before it began: unknown for every child.
		}
		return nil, err
	}
	defer session.cleanup()
	denied, err := h.askEachChild(ctx, pass, pluginID, session, requests)
	if err != nil {
		return nil, err
	}
	if len(denied) == 0 || !session.holds(ctx) {
		// No denial, or the source changed during the pass: nothing is refused on an answer about a source that no longer holds.
		return nil, nil
	}
	return denied, nil
}

// askEachChild asks the provider about each child of a batch, in order, and keeps the places of those denied. A call that ran out of the pass's time ends
// the pass: the children not asked are unknown. A caller or a consent that ended is an error, as for any other wait.
func (h *Hub) askEachChild(ctx, pass context.Context, pluginID string, session accessSession, requests []resourcev2.ActionRequest) ([]int, error) {
	var denied []int
	for i := range requests {
		if !session.holds(pass) {
			break // The source or the descriptors changed under the pass: the children not yet asked are unknown.
		}
		request := TargetOfRequest(pluginID, requests[i]).accessRequestFor([]string{requests[0].ExpectedDescriptor.ID})
		answers, err := h.askProvider(pass, pluginID, session.source, session.entry.features.access, request, session.holds)
		if err != nil {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			return denied, h.consentLifetime.Err()
		}
		if len(answers) == 1 && answers[0].State == resourcev2.AccessDenied {
			denied = append(denied, i)
		}
	}
	return denied, nil
}

// targetOfAccessRequest returns the target that an access request is about. A zero Reference is no reference.
func targetOfAccessRequest(pluginID string, request resourcev2.ActionAccessRequest) Target {
	target := Target{PluginID: pluginID, Subject: routeSubject(request.Route), TypeTarget: request.TypeTarget}
	if !zeroReference(request.Reference) {
		target.Reference = &request.Reference
	}
	return target
}

// accessRequestFor is the SDK's access request for the named actions of the target, unchecked.
func (t Target) accessRequestFor(actionIDs []string) resourcev2.ActionAccessRequest {
	return resourcev2.ActionAccessRequest{Route: t.Route, Reference: t.bare().Reference, TypeTarget: t.TypeTarget, Actions: actionIDs}
}

func requireLocalCaller(ctx context.Context) error {
	if request, ok := invocation.FromContext(ctx); ok && localKind(request.Principal().Kind()) {
		return nil
	}
	return resourcev2.NewError(actionForbiddenCode, "Provider access is asked for a window only.")
}
