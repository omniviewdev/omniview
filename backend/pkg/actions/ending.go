package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// endQuestionLimit is the longest a question stays open. No answer is a no.
	endQuestionLimit = 5 * time.Minute
	// endStopLimit is the longest that the end of a process, a plugin or a connection waits for operations that were asked to stop.
	endStopLimit = 15 * time.Second
	// endStoppingDelay holds the window that shows the wait back from operations that stop at once.
	endStoppingDelay = 300 * time.Millisecond
)

// EndScope is what is about to end: a connection of a plugin, a plugin, or with no member the host itself.
type EndScope struct{ PluginID, ConnectionID string }

func (s EndScope) covers(plugin, connection string) bool {
	return (s.PluginID == "" || s.PluginID == plugin) && (s.ConnectionID == "" || s.ConnectionID == connection)
}

// stoppableRun is a run that the end of its plugin's process or connection cuts off: it changes its target, and its descriptor says that a
// stop reaches the work itself (CancellationStop), so the work lives in the plugin. A detachable run goes on without the host, and of one
// that declares neither the host cannot tell.
type stoppableRun struct {
	plugin, connection, label string
	recording                 Recording
	// stopOpening ends an establishment that is not committed yet. It does nothing after the commit.
	stopOpening context.CancelFunc
	order       uint64 // Of the start, set by track.
}

// RunningOperation is an operation that an end would cut off.
type RunningOperation struct {
	// ID is the id of its activity, empty for one that has none.
	ID, Title, State string
	run              *stoppableRun
}

func endsWithHost(d *sdkaction.Descriptor) bool {
	return d != nil && d.Cancellation == sdkaction.CancellationStop &&
		(d.Effect == sdkaction.EffectWrite || d.Effect == sdkaction.EffectDestructive)
}

func (r *stoppableRun) operation() RunningOperation {
	op := RunningOperation{ID: "", Title: r.label, State: "Running", run: r}
	if r.recording == nil {
		return op
	}
	op.ID = r.recording.ID()
	record := r.recording.Current()
	if record.Presentation.Title != "" {
		op.Title = record.Presentation.Title
	}
	if record.Task != nil {
		switch record.Task.State {
		case "starting":
			op.State = "Starting"
		case "paused":
			op.State = "Paused"
		}
	}
	return op
}

// track makes a pending run one that an end asks about, just before it is dispatched. It refuses a run in a scope that is ending.
func (r *Runs) track(reservation *actionReservation, run *stoppableRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[reservation]; !ok || reservation.closing || r.endingLocked(run.plugin, run.connection) {
		return unavailableAction()
	}
	r.tracked++
	run.order = r.tracked
	reservation.stoppable = run
	return nil
}

func (r *Runs) endingLocked(plugin, connection string) bool {
	for scope := range r.ending {
		if scope.covers(plugin, connection) {
			return true
		}
	}
	return false
}

// holdScope admits no run in the scope until the returned function is called.
func (r *Runs) holdScope(scope EndScope) func() {
	held := &scope
	r.mu.Lock()
	r.ending[held] = struct{}{}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.ending, held)
		r.mu.Unlock()
	}
}

// settledLocked wakes whoever waits for runs to end.
func (r *Runs) settledLocked() {
	close(r.settled)
	r.settled = make(chan struct{})
}

// stoppable lists the runs that an end of the scope would cut off, oldest first, and a channel that closes when a run ends.
func (r *Runs) stoppable(scope EndScope) ([]*stoppableRun, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var runs []*stoppableRun
	add := func(run *stoppableRun) {
		if run != nil && scope.covers(run.plugin, run.connection) {
			runs = append(runs, run)
		}
	}
	for reservation := range r.pending {
		add(reservation.stoppable)
	}
	for _, handle := range r.entries {
		if !handle.closing && !handle.snapshot.Terminal {
			add(handle.stoppable)
		}
	}
	slices.SortFunc(runs, func(a, b *stoppableRun) int { return cmp.Compare(a.order, b.order) })
	return runs, r.settled
}

func (r *Runs) awaitStopped(ctx context.Context, scope EndScope) error {
	for {
		runs, settled := r.stoppable(scope)
		if len(runs) == 0 {
			return nil
		}
		select {
		case <-settled:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// requestStop asks the plugin to stop the run, as its own Stop does.
func (r *Runs) requestStop(run *stoppableRun) error {
	run.stopOpening()
	r.mu.Lock()
	var id string
	for _, handle := range r.entries {
		if handle.stoppable == run {
			id = handle.id
		}
	}
	r.mu.Unlock()
	if id == "" {
		return nil
	}
	return r.requestCancellation(id)
}

// Ending words one kind of end: "Quit", "quit".
type Ending struct {
	Scope EndScope
	Verb  string // Starts the question.
	Do    string // Ends the command.
	// Certain says that the end must not depend on a window that asks: with none, the operations are stopped and it goes on.
	Certain bool
}

// Endings asks the person before an end cuts off running operations, stops them, and waits for them.
type Endings struct {
	runs *Runs
	ask  access.Approver
}

// NewEndings asks through the host's native window. A build that has none gives nil: the operations are then stopped and not asked about.
func NewEndings(hub *Hub, ask access.Approver) *Endings {
	return &Endings{runs: hub.runs, ask: ask}
}

// Running lists the operations that an end of the scope would cut off, oldest first.
func (e *Endings) Running(scope EndScope) []RunningOperation {
	runs, _ := e.runs.stoppable(scope)
	operations := make([]RunningOperation, len(runs))
	for i, run := range runs {
		operations[i] = run.operation()
	}
	return operations
}

// Prepare makes the end of a scope possible: it asks the person about the operations that run there, stops them, and waits for them, at
// most endStopLimit. It then admits no new run in the scope until the returned function is called, after the end. An error means that the
// scope must not end. A signal on again draws the open window anew, for a person who asked again.
func (e *Endings) Prepare(ctx context.Context, ending Ending, again <-chan struct{}) (func(), error) {
	asked := make(map[*stoppableRun]bool)
	for {
		release := e.runs.holdScope(ending.Scope)
		running := e.Running(ending.Scope)
		if !slices.ContainsFunc(running, func(op RunningOperation) bool { return !asked[op.run] }) {
			e.stop(ctx, ending, running, again)
			return release, nil
		}
		// The person can be asked for longer than a new run can wait. What starts meanwhile is asked about next.
		release()
		answer := e.question(ctx, ending, running, again)
		switch {
		case answer == endApproved, answer == endUnasked && (ending.Certain || e.ask == nil):
			for _, op := range running {
				asked[op.run] = true
			}
		case answer == endDenied:
			return nil, resourcev2.NewError(actionDeclinedCode, "The request was not approved.")
		case answer == endUnasked:
			return nil, apperror.ConfirmationUnavailable()
		}
	}
}

// StopNow stops the operations of a scope without a question and waits for them until ctx ends.
func (e *Endings) StopNow(ctx context.Context, scope EndScope) {
	e.runs.holdScope(scope)
	e.requestStops(e.Running(scope))
	_ = e.runs.awaitStopped(ctx, scope) // What is left is cut off, as the end of ctx says.
}

func (e *Endings) requestStops(operations []RunningOperation) {
	for _, op := range operations {
		go func() { _ = e.runs.requestStop(op.run) }() // A plugin that refuses is waited for as one that does not answer.
	}
}

type endAnswer uint8

const (
	endSettled endAnswer = iota // The operations ended, or the window is to be drawn again.
	endApproved
	endDenied
	endUnasked
)

func (e *Endings) question(ctx context.Context, ending Ending, running []RunningOperation, again <-chan struct{}) endAnswer {
	c := endConfirmation(ending, running)
	c.Title = fmt.Sprintf("%s and stop %s?", ending.Verb, countOf(running, "running operation"))
	c.Label = "Stop and " + ending.Do
	ctx, cancel := context.WithTimeout(ctx, endQuestionLimit)
	defer cancel()
	return e.present(ctx, ending.Scope, c, again)
}

// present shows one window until the person answers, the operations end, or the person asks for the end again.
func (e *Endings) present(ctx context.Context, scope EndScope, c access.Confirmation, again <-chan struct{}) endAnswer {
	if e.ask == nil {
		return endUnasked
	}
	shown, hide := context.WithCancel(ctx)
	defer hide()
	settled := make(chan struct{})
	go func() {
		defer close(settled)
		if e.runs.awaitStopped(shown, scope) == nil {
			hide()
		}
	}()
	redraw := make(chan struct{})
	go func() {
		defer close(redraw)
		select {
		case <-again:
			hide()
		case <-shown.Done():
		}
	}()
	approved, err := e.ask.Approve(shown, c)
	closed := shown.Err() != nil
	hide()
	<-settled
	<-redraw
	switch {
	case err == nil && approved:
		return endApproved
	case ctx.Err() != nil:
		return endDenied
	case closed:
		return endSettled
	case err != nil:
		return endUnasked
	}
	return endDenied
}

func (e *Endings) stop(ctx context.Context, ending Ending, running []RunningOperation, again <-chan struct{}) {
	if len(running) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, endStopLimit)
	defer cancel()
	e.requestStops(running)
	quick, stopQuick := context.WithTimeout(ctx, endStoppingDelay)
	err := e.runs.awaitStopped(quick, ending.Scope)
	stopQuick()
	for err != nil && ctx.Err() == nil {
		left := e.Running(ending.Scope)
		for i := range left {
			left[i].State = "Stopping"
		}
		c := endConfirmation(ending, left)
		c.Title = "Stopping " + countOf(left, "operation")
		c.Label = ending.Verb + " now"
		c.Stopping = true
		answer := e.present(ctx, ending.Scope, c, again)
		if answer == endApproved {
			return
		}
		if answer != endSettled {
			_ = e.runs.awaitStopped(ctx, ending.Scope) // The window is gone; the wait is not.
			return
		}
		err = e.runs.awaitStopped(quick, ending.Scope)
	}
}

func countOf(operations []RunningOperation, noun string) string {
	if len(operations) == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", len(operations), noun)
}

func endConfirmation(ending Ending, running []RunningOperation) access.Confirmation {
	var c access.Confirmation
	c.ID = uuid.NewString()
	c.SessionID = c.ID
	c.RequestedAt = time.Now()
	c.Kind = string(invocation.KindWindow)
	c.Stage = "end-operations"
	c.Effect = string(sdkaction.EffectWrite)
	c.Target.Provider, c.Target.Connection, c.Target.Action = ending.Scope.PluginID, ending.Scope.ConnectionID, "end"
	c.Operations = make([]access.EndedOperation, len(running))
	for i, op := range running {
		c.Operations[i] = access.EndedOperation{Title: op.Title, State: op.State}
	}
	return c
}

// PreparePlugin is Prepare for the process of a plugin.
func (e *Endings) PreparePlugin(ctx context.Context, pluginID, verb, do string) (func(), error) {
	return e.prepareCall(ctx, Ending{Scope: EndScope{PluginID: pluginID, ConnectionID: ""}, Verb: verb, Do: do, Certain: false})
}

// PrepareConnection is Prepare for a connection of a plugin.
func (e *Endings) PrepareConnection(ctx context.Context, pluginID, connectionID, verb, do string) (func(), error) {
	return e.prepareCall(ctx, Ending{Scope: EndScope{PluginID: pluginID, ConnectionID: connectionID}, Verb: verb, Do: do, Certain: false})
}

func (e *Endings) prepareCall(ctx context.Context, ending Ending) (func(), error) {
	release, err := e.Prepare(ctx, ending, nil)
	if err != nil {
		return nil, apperror.ForResource(err, uuid.NewString())
	}
	return release, nil
}
