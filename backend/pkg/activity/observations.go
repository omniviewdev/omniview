package activity

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func uiOwned(owner string) bool {
	return owner == "ui" || strings.HasPrefix(owner, "ui:")
}

//nolint:gocognit // One refusal per rule over a presentation's actions, read in order.
func validatePresentation(p resourcev2.ActivityPresentation, owner string, legacyReplay bool) error {
	if err := resourcev2.ValidateActivityPresentation(p); err != nil {
		return err
	}
	if len(p.Actions) == 0 {
		return nil
	}
	ui := uiOwned(owner)
	pluginID, err := persistedOwnerPlugin(owner)
	if err != nil {
		return err
	}
	for _, action := range p.Actions {
		// A legacy UI record could carry a cancellation intent. Recovery drops
		// it before exposing the history; no producer may add one now.
		if action.Kind == "cancel-task" && (!legacyReplay || !ui) {
			return errors.New("producer cancellation intents are not accepted")
		}
		if target := action.Target; target != nil {
			if !ui && target.PluginID != pluginID {
				return errors.New("cross-plugin navigation intent")
			}
			if incarnationErr := validateNavigationIncarnation(target); incarnationErr != nil {
				return incarnationErr
			}
		}
		if action.Intent == nil {
			continue
		}
		if !ui && action.Intent.PluginID != pluginID {
			return errors.New("cross-plugin action intent")
		}
		if action.Intent.Request.OperationID != "" {
			return errors.New("action operation IDs are reserved for the host")
		}
		// A run started from a proposal is read and confirmed afresh: nothing holds it to an earlier preview.
		if action.Intent.Request.ExpectedRevision != nil {
			return errors.New("activity actions carry no previewed revision")
		}
		switch action.Intent.Request.Scope() {
		case sdkaction.ScopeInstance, sdkaction.ScopeType:
			continue
		case sdkaction.ScopeConnection, sdkaction.ScopePlugin:
		}
		return errors.New("activity actions require a resource instance or type target")
	}
	return nil
}

func validateSpec(spec sdk.Spec, owner string) error {
	pluginID, err := persistedOwnerPlugin(owner)
	if err != nil {
		return err
	}
	source := sdk.Source{}
	if spec.Source != nil {
		source = *spec.Source
	}
	switch {
	case uiOwned(owner) && (source.PluginID != "" || source.Resource != nil):
		return errors.New("frontend source claims plugin provenance")
	case strings.HasPrefix(owner, "plugin:") && source.PluginID != pluginID:
		return errors.New("plugin source provenance mismatch")
	case source.PluginID != "" && source.PluginID != pluginID:
		return errors.New("native source provenance mismatch")
	}
	switch spec.Severity {
	case "", "info", "success", "warning", "error":
	default:
		return errors.New("invalid severity")
	}
	if err = validateSourceResource(&source, pluginID); err != nil {
		return err
	}
	return validatePresentation(spec.Presentation, owner, false)
}

func validateSourceResource(source *sdk.Source, pluginID string) error {
	if source.Resource == nil {
		return nil
	}
	if err := validateNavigationIncarnation(source.Resource); err != nil {
		return err
	}
	presentation := resourcev2.ActivityPresentation{
		Title:    "Source",
		Message:  "",
		Details:  "",
		Progress: nil,
		Metrics:  nil,
		Actions: []resourcev2.ActivityAction{{
			ID:     "source",
			Kind:   "navigate-resource",
			Label:  "Source",
			Target: source.Resource,
			Intent: nil,
			TaskID: "",
		}},
	}
	if err := resourcev2.ValidateActivityPresentation(presentation); err != nil {
		return err
	}
	if source.Resource.PluginID != pluginID || source.Resource.PluginID != source.PluginID {
		return errors.New("source resource provenance mismatch")
	}
	if source.ConnectionID != source.Resource.Route.Connection {
		return errors.New("source resource connection mismatch")
	}
	return nil
}

// Navigation validation in the SDK checks route and address, but its strict
// reference decoder also requires a nonempty UTF-8 incarnation when present.
func validateNavigationIncarnation(target *resourcev2.ResourceNavigationIntent) error {
	if token := target.Reference.Incarnation; token != nil && (*token == "" || !utf8.ValidString(*token)) {
		return errors.New("invalid resource incarnation")
	}
	return nil
}

func (s *Service) upsertAlert(owner string, req sdk.AlertRequest) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Key == "" || len(req.Key) > maxAlertKeyBytes {
		return sdk.Record{}, errors.New("invalid alert key")
	}
	if _, err := time.Parse(time.RFC3339Nano, req.ObservedAt); err != nil {
		return sdk.Record{}, err
	}
	if s.producerUnavailableLocked(owner) {
		return sdk.Record{}, errors.New("producer retired")
	}
	if err := validateSpec(req.Spec, owner); err != nil {
		return sdk.Record{}, err
	}
	for _, v := range s.state.Records {
		if producer(v.Owner) != producer(owner) || v.Record.Alert == nil || v.Record.Alert.Key != req.Key {
			continue
		}
		source := sdk.Source{}
		if req.Source != nil {
			source = *req.Source
		}
		oldSource, _ := json.Marshal(v.Record.Source)
		newSource, _ := json.Marshal(source)
		if string(oldSource) != string(newSource) {
			return sdk.Record{}, errors.New("alert key must include stable connection/resource identity")
		}
		if !newer(req.ObservedAt, v.Record.ObservedAt) {
			return cloneRecord(v.Record), nil
		}
		if v.Record.Alert.State == stateResolved {
			if err := s.admitRecordsLocked(owner, kindAlert, 1); err != nil {
				return sdk.Record{}, err
			}
		}
		v = detach(v)
		v.Owner = owner
		v.Record.Alert.State = stateFiring
		v.Record.Alert.Occurrences++
		v.Record.ObservedAt = req.ObservedAt
		v.Record.Presentation = storedPresentation(req.Presentation)
		if req.Severity != "" {
			v.Record.Severity = req.Severity
		}
		if err := s.fitOpenLocked(owner, &v); err != nil {
			return sdk.Record{}, err
		}
		return s.commitLocked(v)
	}
	if err := s.admitRecordsLocked(owner, kindAlert, 1); err != nil {
		return sdk.Record{}, err
	}
	r, err := s.specLocked(owner, req.Spec, now())
	if err != nil {
		return r, err
	}
	r.Kind = kindAlert
	r.ObservedAt = req.ObservedAt
	r.Alert = &sdk.Alert{
		Key:            req.Key,
		State:          stateFiring,
		Occurrences:    1,
		AcknowledgedAt: "",
		SnoozedUntil:   "",
	}
	v := storedRecord{Record: r, Owner: owner, Actor: nil, Origin: nil, PreImage: nil, NativeAction: nil}
	if err = s.fitOpenLocked(owner, &v); err != nil {
		return sdk.Record{}, err
	}
	return s.commitLocked(v)
}

func (s *Service) resolveAlert(owner string, req sdk.ResolveAlertRequest) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.producerUnavailableLocked(owner) {
		return sdk.Record{}, errors.New("producer retired")
	}
	if _, err := time.Parse(time.RFC3339Nano, req.ObservedAt); err != nil {
		return sdk.Record{}, err
	}
	for _, v := range s.state.Records {
		if producer(v.Owner) != producer(owner) || v.Record.Alert == nil || v.Record.Alert.Key != req.Key {
			continue
		}
		if !newer(req.ObservedAt, v.Record.ObservedAt) {
			return cloneProjectedRecord(v.Record, v.Owner != owner), nil
		}
		v = detach(v)
		if v.Owner != owner {
			// A resolution reports an outcome, not fresh presentation.
			v.Record.Presentation.Actions = actionsWithoutProposals(v.Record.Presentation.Actions)
		}
		v.Owner = owner
		v.Record.Alert.State = stateResolved
		v.Record.ObservedAt = req.ObservedAt
		return s.commitLocked(v)
	}
	return sdk.Record{}, errors.New("alert unavailable")
}

func (s *Service) SetPresentation(req sdk.SetPresentationRequest) (Record, error) {
	return s.setPresentationFor(req, invocation.Principal{})
}

func (s *Service) setPresentationFor(req sdk.SetPresentationRequest, principal invocation.Principal) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.state.Records[req.ID]
	if !ok {
		return Record{}, errors.New("activity unavailable")
	}
	v = detach(v)
	if req.Collapsed != nil {
		v.Record.Visibility.Collapsed = *req.Collapsed
	}
	if req.ToastDismissed != nil {
		v.Record.Visibility.ToastDismissed = *req.ToastDismissed
	}
	if req.Read != nil {
		v.Record.Visibility.Read = *req.Read
	}
	if req.SnoozedUntil != nil || req.Acknowledged != nil {
		if err := setAlertPresentation(v.Record.Alert, req.SnoozedUntil, req.Acknowledged); err != nil {
			return Record{}, err
		}
	}
	return s.commitViewLocked(v, principal)
}

func setAlertPresentation(alert *sdk.Alert, snoozedUntil *string, acknowledged *bool) error {
	if alert == nil {
		return errors.New("presentation control requires alert")
	}
	if snoozedUntil != nil {
		if *snoozedUntil != "" {
			if _, err := time.Parse(time.RFC3339Nano, *snoozedUntil); err != nil {
				return err
			}
		}
		alert.SnoozedUntil = *snoozedUntil
	}
	if acknowledged != nil {
		alert.AcknowledgedAt = ""
		if *acknowledged {
			alert.AcknowledgedAt = now()
		}
	}
	return nil
}

func (s *Service) ClearHistory() error {
	cleared := false
	defer func() {
		if cleared {
			s.writeRuns() // What a person cleared does not wait for a checkpoint to leave the disk.
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	old := diskState{Version: s.state.Version, Revision: s.state.Revision, Records: maps.Clone(s.state.Records)}
	removed := []string{}
	for id, v := range s.state.Records {
		if eligible(v.Record) {
			delete(s.state.Records, id)
			removed = append(removed, id)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	before := s.runsClearedLocked()
	if s.followed != nil {
		// Kept first: without it the rows of ended runs would come back at the next start.
		if err := s.keepClearedLocked(time.Now().UTC()); err != nil {
			s.state = old
			return err
		}
	}
	s.tally = nil
	s.state.Revision++
	if err := s.persistStateLocked(); err != nil {
		s.state = old
		if s.followed != nil {
			_ = s.keepClearedLocked(before) // The rows are all still there, so a time that is too late hides none of them.
		}
		return err
	}
	s.publishLocked(removed)
	cleared = true
	return nil
}

var errCancellationUnavailable = errors.New("cancellation unavailable")

func (s *Service) RequestCancellation(id string) (Record, error) {
	return s.requestCancellation(id, invocation.Principal{}, nil, false)
}

// requestCancellation asks once to stop a task. byHost says that the host's own interface asks, which stops a run that another window started.
func (s *Service) requestCancellation(id string, principal invocation.Principal, current func() bool, byHost bool) (Record, error) {
	s.mu.Lock()
	v, ok := s.state.Records[id]
	cancel := s.cancellations[id]
	if !ok || !s.mayStopLocked(&v, cancel, principal, current, byHost) {
		s.mu.Unlock()
		return Record{}, errCancellationUnavailable
	}
	state := v.Record.Task.Cancellation
	if cancel.actionState != "" {
		state = cancel.actionState
	}
	if state == cancellationRequested {
		r := s.viewRecordLocked(v, principal, asReply)
		s.mu.Unlock()
		return r, nil
	}

	if cancel.actionState != "" {
		// Commit the revision, not the grant or the requested state. Stage
		// the projection so the matching subscriber sees it in this commit.
		requested := cancel
		requested.actionState = cancellationRequested
		s.cancellations[id] = requested
		s.setPendingLocked(id, true)
	} else {
		v = detach(v)
		v.Record.Task.Cancellation = cancellationRequested
	}
	r, err := s.commitViewLocked(v, principal)
	if err != nil && cancel.actionState != "" {
		s.cancellations[id] = cancel
		delete(s.pendingStops, id)
	}
	s.mu.Unlock()
	if err != nil {
		return r, err
	}
	// The provider may finish concurrently, including inside the callback.
	// Only the producer's terminal observation acknowledges cancellation.
	stopErr := cancel.run()
	if cancel.actionState != "" && notGiven(stopErr) {
		heard := stopCode(stopErr) == stopTimedOut
		if !s.tryStop(id, heard) {
			return r, stopErr // The run has ended, or the host does.
		}
		go s.giveStop(id, cancel.run, heard)
		return r, nil
	}
	if stopErr == nil && cancel.actionState != "" {
		r.StopPending = false
		if given := s.stopGiven(id, principal); given != nil {
			r = *given
		}
	}
	if stopErr != nil && cancel.actionState != "" {
		if restoreErr := s.restoreFailedActionStop(id); restoreErr != nil {
			return r, errors.Join(stopErr, restoreErr)
		}
	}
	return r, stopErr
}

func (s *Service) mayStopLocked(v *storedRecord, cancel taskCancellation, principal invocation.Principal, current func() bool, byHost bool) bool {
	return active(v.Record) && cancel.run != nil &&
		(cancel.allowed(v.NativeAction.isBatch(), principal, current) || byHost && s.offeredLocked(cancel, principal) && current())
}

// stopLeavesAllLocked says whether a stop keeps no work from being done: what the run started goes on by itself, and of a batch every member was sent. It is what
// the host found when it started the run ([Service.StopLeavesWork]), so a run that it knows nothing of is one whose work a stop interrupts.
func (s *Service) stopLeavesAllLocked(v *storedRecord) bool {
	if !s.leaves[v.Record.ID] || v.NativeAction == nil {
		return false
	}
	unsent := v.NativeAction.BatchSize
	if unsent == 0 {
		return true
	}
	for _, member := range s.state.Records {
		if member.Record.ParentID == v.Record.ID && member.NativeAction != nil && member.NativeAction.BatchChild && member.Record.Task.State != stateStarting {
			unsent--
		}
	}
	return unsent == 0
}

// stoppable is the record that a window of the host may stop, before anybody is asked.
func (s *Service) stoppable(id string, principal invocation.Principal, current func() bool) (Record, StopCaller, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.state.Records[id]
	cancel := s.cancellations[id]
	by := StopCaller{
		OfHost: s.hostWindows != nil && s.hostWindows.HostWindow(principal), Elsewhere: cancel.ofHost || cancel.caller.Owner() != "" && !cancel.matchesWindow(principal),
		Watching: ok && s.stopLeavesAllLocked(&v),
	}
	if !ok || !s.mayStopLocked(&v, cancel, principal, current, true) {
		return Record{}, by, errCancellationUnavailable
	}
	return s.viewRecordLocked(v, principal, asReply), by, nil
}

// ended is the record of a run that has ended, for a window that asked to stop it.
func (s *Service) ended(id string, principal invocation.Principal) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.state.Records[id]
	if !ok || v.Record.Task == nil || active(v.Record) {
		var none Record
		return none, false
	}
	return s.viewRecordLocked(v, principal, asReply), true
}

// whileStoppable is ctx until the run has ended or was asked to stop, by whichever window.
func (s *Service) whileStoppable(ctx context.Context, id string) (context.Context, func()) {
	ctx, end := context.WithCancel(ctx)
	wait := &stopWait{id: id, end: end}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopWaits == nil {
		s.stopWaits = make(map[*stopWait]struct{})
	}
	s.stopWaits[wait] = struct{}{}
	s.endStopWaitsLocked()
	return ctx, func() {
		s.mu.Lock()
		delete(s.stopWaits, wait)
		s.mu.Unlock()
		end()
	}
}

type stopWait struct {
	id  string
	end context.CancelFunc
}

func (s *Service) endStopWaitsLocked() {
	for wait := range s.stopWaits {
		v, ok := s.state.Records[wait.id]
		if !ok || !active(v.Record) || v.Record.Task.Cancellation == cancellationRequested || s.cancellations[wait.id].actionState == cancellationRequested {
			wait.end()
		}
	}
}

// restoreFailedActionStop offers a stop again that the provider refused, whoever asked: that window may have closed, and the others still can.
func (s *Service) restoreFailedActionStop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	v, ok := s.state.Records[id]
	cancel := s.cancellations[id]
	if !ok || !active(v.Record) || s.stopping || cancel.actionState != cancellationRequested {
		delete(s.pendingStops, id)
		return nil
	}
	cancel.actionState = cancellationAvailable
	s.cancellations[id] = cancel
	delete(s.pendingStops, id)
	if _, err := s.persistAndPublishLocked(v); err != nil {
		s.withdrawActionStopLocked(&v)
		return fmt.Errorf("restore action stop availability: %w", err)
	}
	return nil
}

// Fence a stop without retaining its callback or allowing rebinding. The
// durable record may still describe active work after a failed commit.
func (s *Service) withdrawActionStopLocked(v *storedRecord) {
	id := v.Record.ID
	cancel := s.cancellations[id]
	s.cancellations[id] = taskCancellation{run: nil, caller: invocation.Principal{}, actionState: "", ofHost: false}
	if cancel.actionState != "" {
		s.publishWithdrawnLocked(v)
	}
}

func (c taskCancellation) matchesWindow(principal invocation.Principal) bool {
	return c.caller.Owner() != "" && c.caller == principal && c.caller.WindowLifetime().Err() == nil
}

// offeredLocked says whether a window is shown the stop of a run that a window or an agent started: the one that started it, and every window of the host.
func (s *Service) offeredLocked(c taskCancellation, principal invocation.Principal) bool {
	return c.matchesWindow(principal) || (c.ofHost || c.caller.Owner() != "") && s.hostWindows != nil && s.hostWindows.HostWindow(principal)
}

func (c taskCancellation) allowed(batch bool, principal invocation.Principal, current func() bool) bool {
	if c.caller.Owner() == "" {
		return !c.ofHost && (current == nil || !batch)
	}
	return current != nil && c.matchesWindow(principal) && current()
}

// RetireProducer fences late reports and records lost observations as unknown.
func (s *Service) RetireProducer(pluginID, generation string) error {
	owner := "plugin:" + pluginID + ":" + generation
	err := s.retire(owner)
	s.endProducerLogs(owner)
	return err
}

func (s *Service) retire(owner string) error {
	s.mu.Lock()
	originalRevision := s.state.Revision
	producersRevoked := s.producers[owner] || (owner == "" && len(s.producers) != 0)
	type progressFailure struct {
		owner, id string
		err       error
	}
	var failures []progressFailure
	defer func() {
		if producersRevoked {
			s.publishWithdrawnAlertActionsLocked(owner, originalRevision)
		}
		handler := s.onActionProgressError
		s.mu.Unlock()
		for _, failure := range failures {
			notifyActionProgressError(handler, failure.owner, failure.id, failure.err)
		}
	}()
	why := PluginStopped
	if owner == "" {
		why = HostStopped
		s.stopping = true
		clear(s.producers)
	} else {
		delete(s.producers, owner)
	}
	// Fence every affected timer before committing. A failed commit keeps
	// pending progress for a retirement retry, not a later timer write.
	for id, pending := range s.actionProgress {
		if owner == "" || s.state.Records[id].Owner == owner {
			pending.stop()
		}
	}
	at := time.Now().UTC() // All of it is lost at once: no member outlives its batch.
	for id, v := range s.state.Records {
		if owner != "" && v.Owner != owner {
			continue
		}
		lost := ""
		switch {
		case active(v.Record) && s.isFollowed(id):
			continue
		case active(v.Record):
			lost = why
			v = detach(v)
			markObservationLost(v.Record.Task)
		case v.Record.Alert != nil && v.Record.Alert.State == stateFiring:
			v = detach(v)
			v.Record.Alert.State = stateUnknown
		default:
			continue
		}
		_, progressErr, err := s.commitObservationEndLocked(v, false, lost, at)
		if err != nil {
			s.withdrawRetiredActionStopsLocked(owner)
			return err
		}
		if progressErr != nil {
			failures = append(failures, progressFailure{owner: v.Owner, id: id, err: progressErr})
		}
		delete(s.cancellations, id)
		delete(s.asking, id)
		delete(s.turns, id)
	}
	return nil
}

// Successfully retired tasks already published a terminal record. Withdraw
// only the remaining local stops when retirement could not reach those tasks.
func (s *Service) withdrawRetiredActionStopsLocked(owner string) {
	var withdrawn []*storedRecord
	for id, cancel := range s.cancellations {
		if cancel.actionState == "" {
			continue
		}
		v := s.state.Records[id]
		if owner != "" && v.Owner != owner {
			continue
		}
		delete(s.cancellations, id)
		if s.emit != nil && active(v.Record) {
			withdrawn = append(withdrawn, &v)
		}
	}
	s.publishWithdrawnLocked(withdrawn...)
}

// Failure to record an observation loss cannot keep an executable proposal
// live. Reproject alerts not already republished by a successful commit; their
// durable record, revision, and remaining controls are unchanged.
func (s *Service) publishWithdrawnAlertActionsLocked(owner string, through uint64) {
	if s.emit == nil {
		return
	}
	var withdrawn []*storedRecord
	for _, v := range s.state.Records {
		r := v.Record
		if (owner == "" || v.Owner == owner) && s.producerUnavailableLocked(v.Owner) &&
			r.Alert != nil && r.Revision <= through && slices.ContainsFunc(r.Presentation.Actions, isResourceProposal) {
			withdrawn = append(withdrawn, &v)
		}
	}
	s.publishWithdrawnLocked(withdrawn...)
}

// Withdraw projected controls without inventing a durable revision.
func (s *Service) publishWithdrawnLocked(withdrawn ...*storedRecord) {
	if len(withdrawn) == 0 {
		return
	}
	if len(withdrawn) > 1 {
		slices.SortFunc(withdrawn, func(a, b *storedRecord) int {
			return cmp.Compare(a.Record.Revision, b.Record.Revision)
		})
	}
	s.publishLocked(nil, withdrawn...)
}

func (s *Service) Shutdown() error {
	err := errors.Join(s.retire(""), s.writeWaiting())
	s.writeRuns()
	return err
}

// writeWaiting writes what waits for a checkpoint.
func (s *Service) writeWaiting() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checkpoint == nil {
		return nil
	}
	return s.persistStateLocked()
}

type reporter struct {
	s               *Service
	owner, pluginID string
}

// KeepsActivityRuns tells the SDK that this host takes the run out of what it records, see takeRunLocked. Without it no run comes.
func (*reporter) KeepsActivityRuns() {}

var _ sdk.RunKeeper = (*reporter)(nil)

func (s *Service) Reporter(pluginID, generation string) sdk.Reporter {
	owner := "plugin:" + pluginID + ":" + generation
	_ = s.ActivateProducer(owner)
	return &reporter{s: s, owner: owner, pluginID: pluginID}
}

func (r *reporter) spec(spec sdk.Spec) (sdk.Spec, error) {
	if spec.Source == nil {
		spec.Source = &sdk.Source{}
	} else {
		source := cloneSource(*spec.Source)
		spec.Source = &source
	}
	if spec.Source.PluginID != "" && spec.Source.PluginID != r.pluginID {
		return spec, errors.New("plugin provenance mismatch")
	}
	spec.Source.PluginID = r.pluginID
	if spec.Source.Resource != nil && spec.Source.Resource.PluginID != r.pluginID {
		return spec, errors.New("resource provenance mismatch")
	}
	return spec, nil
}

func validateReportOnlyBeginTask(req sdk.BeginTaskRequest) error {
	if req.Cancellation != "" || req.OnCancel != nil {
		return errors.New("producer task cancellation is not supported")
	}
	return nil
}

func (r *reporter) BeginTask(_ context.Context, req sdk.BeginTaskRequest) (sdk.Record, error) {
	if err := validateReportOnlyBeginTask(req); err != nil {
		return sdk.Record{}, err
	}
	spec, err := r.spec(req.Spec)
	if err != nil {
		return sdk.Record{}, err
	}
	return r.s.BeginOwnedTask(r.owner, spec, nil)
}

func (r *reporter) ReportTask(ctx context.Context, req sdk.ReportTaskRequest) (sdk.Record, error) {
	return r.s.ReportOwnedTask(r.owner, req)
}

func (r *reporter) FinishTask(ctx context.Context, req sdk.FinishTaskRequest) (sdk.Record, error) {
	return r.s.FinishOwnedTask(r.owner, req)
}

func (r *reporter) PublishMessage(ctx context.Context, spec sdk.Spec) (sdk.Record, error) {
	spec, err := r.spec(spec)
	if err != nil {
		return sdk.Record{}, err
	}
	return r.s.publishMessage(r.owner, spec)
}

func (r *reporter) UpsertAlert(ctx context.Context, req sdk.AlertRequest) (sdk.Record, error) {
	spec, err := r.spec(req.Spec)
	if err != nil {
		return sdk.Record{}, err
	}
	req.Spec = spec
	return r.s.upsertAlert(r.owner, req)
}

func (r *reporter) ResolveAlert(ctx context.Context, req sdk.ResolveAlertRequest) (sdk.Record, error) {
	return r.s.resolveAlert(r.owner, req)
}

func producer(owner string) string {
	if strings.HasPrefix(owner, "plugin:") {
		return owner[:strings.LastIndex(owner, ":")]
	}
	return owner
}

func detach(v storedRecord) storedRecord {
	if v.Record.Task != nil {
		task := *v.Record.Task
		v.Record.Task = &task
	}
	if v.Record.Alert != nil {
		alert := *v.Record.Alert
		v.Record.Alert = &alert
	}
	return v
}
