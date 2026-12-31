package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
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
type EndScope struct {
	PluginID, ConnectionID string
	// Removes says that the plugin does not run again after the end: what the windows keep for it goes with it.
	Removes bool
}

func (s EndScope) covers(plugin, connection string) bool {
	return (s.PluginID == "" || s.PluginID == plugin) && (s.ConnectionID == "" || s.ConnectionID == connection)
}

// stoppableRun is a run that the end of its plugin's process or connection cuts off: it changes its target, and its descriptor says that a
// stop reaches the work itself (CancellationStop), so the work lives in the plugin. A detachable run goes on without the host, and of one
// that declares neither the host cannot tell.
type stoppableRun struct {
	plugin, connection, label string
	// owner is the plugin whose connection it is, for a run on a borrowed one: the end of that connection cuts it off, and the end of either plugin's process.
	owner string
	// where names the connection for a person.
	where     string
	recording Recording
	// stopOpening ends an establishment that is not committed yet. It does nothing after the commit.
	stopOpening context.CancelFunc
	order       uint64 // Of the start, set by track or await.
	// awaited is a write whose answer is outstanding, which is all that is known of it.
	awaited bool
	// within is the batch that the run is a member of, or nil. It is part of what the batch is asked about, for as long as the batch counts.
	within *stoppableRun
}

func (s EndScope) cuts(run *stoppableRun) bool {
	return s.reaches(run.plugin, run.owner, run.connection)
}

// reaches says whether the end reaches a run of a plugin on a connection of owner, or on its own with none. The id of a connection is its owner's:
// the running plugin may have another connection of the same id, whose end is not this one's. The end of either process reaches the run.
func (s EndScope) reaches(plugin, owner, connection string) bool {
	return s.covers(cmp.Or(owner, plugin), connection) || s.ConnectionID == "" && s.covers(plugin, connection)
}

// endHold admits no run in its scope. It is decided once the person allowed the end, and settled once its operations were waited for.
type endHold struct {
	scope   EndScope
	settled bool
	// attempt is what the person was asked and said yes to in the end that holds the scope.
	attempt *discarding
}

// Draft is what a window holds unsaved: a tab's changes, or what is typed in a dialog or a form on no tab. Key says which, so that the same words
// for another are not taken for it.
// Plugin is the plugin whose page holds them: the end of its process drops them.
type Draft struct {
	Key, Title, Plugin, Owner string
	// Kept is text that a window keeps for a plugin. It outlasts an end of the plugin's process that is followed by a start.
	Kept bool
	// Stays is text that a window holds for a plugin's load: an end of its page's plugin that is followed by a start takes nothing of it.
	Stays bool
}

// RunningOperation is an operation that an end would cut off.
type RunningOperation struct {
	// ID is the id of its activity, empty for one that has none.
	ID, Title, State, Where string
	run                     *stoppableRun
}

func endsWithHost(d *sdkaction.Descriptor) bool {
	return d != nil && d.Cancellation == sdkaction.CancellationStop &&
		(d.Effect == sdkaction.EffectWrite || d.Effect == sdkaction.EffectDestructive)
}

func (r *stoppableRun) operation(accepted bool) RunningOperation {
	op := RunningOperation{ID: "", Title: r.label, State: "Starting", Where: r.where, run: r}
	if accepted {
		op.State = "Running"
	}
	if r.awaited {
		op.State = "Awaiting answer" // The row gives it a third of the window.
	}
	if r.recording == nil {
		return op
	}
	op.ID = r.recording.ID()
	record := r.recording.Current()
	if record.Presentation.Title != "" {
		op.Title = record.Presentation.Title
	}
	if record.Task != nil && record.Task.State == "paused" {
		op.State = "Paused"
	}
	return op
}

// track makes a pending run one that an end asks about, just before it is dispatched. It refuses a run in a scope that is ending.
func (r *Runs) track(reservation *actionReservation, run *stoppableRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[reservation]; !ok || reservation.closing {
		return r.noRunLocked()
	}
	if err := r.endingLocked(run.plugin, run.owner, run.connection); err != nil {
		return err
	}
	r.tracked++
	run.order = r.tracked
	reservation.stoppable = run
	r.changedLocked()
	return nil
}

// endingLocked refuses a run in a scope that ends. owner is the plugin whose connection the run borrows, or none.
func (r *Runs) endingLocked(plugin, owner, connection string) error {
	for hold := range r.ending {
		if hold.scope.reaches(plugin, owner, connection) {
			return resourcev2.NewError(apperror.CodeEnding, "Nothing was started: what it runs on is being stopped or updated. Try again.")
		}
	}
	return nil
}

// refuses says why a run cannot start now on the connection: its plugin stopped, or an end is under way.
func (r *Runs) refuses(plugin, owner, connection string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.blocked[plugin] {
		return r.noRunLocked()
	}
	return r.endingLocked(plugin, owner, connection)
}

// Refuses is refuses for a write of the host's own on the plugin's own connection.
func (r *Runs) Refuses(plugin, connection string) error { return r.refuses(plugin, "", connection) }

// refusesEnding is refuses for the target of a run that starts, whose plugin may still stop or start.
func (r *Runs) refusesEnding(target invocation.Target) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.endingLocked(target.Provider, "", target.Connection)
}

// holdScope admits no run in the scope until release.
func (r *Runs) holdScope(scope EndScope) *endHold {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.holdLocked(scope)
}

func (r *Runs) holdLocked(scope EndScope) *endHold {
	hold := &endHold{scope: scope, settled: false, attempt: nil}
	r.ending[hold] = struct{}{}
	// What the hold cuts is told before anybody can be refused for it: asking each run to stop comes later, and a write that was proven unsent
	// must not go out again in between.
	for _, run := range r.stoppableLocked(scope) {
		run.stopOpening()
	}
	return hold
}

// holdIdle holds the scope only if nothing runs there, with no moment between the look and the hold for a run to start in.
func (r *Runs) holdIdle(scope EndScope) *endHold {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.stoppableLocked(scope)) != 0 {
		return nil
	}
	hold := r.holdLocked(scope)
	hold.settled = true
	return hold
}

func (r *Runs) unhold(hold *endHold) func() {
	return func() {
		r.mu.Lock()
		delete(r.ending, hold)
		r.mu.Unlock()
	}
}

func (r *Runs) settle(hold *endHold) {
	r.mu.Lock()
	hold.settled = true
	r.mu.Unlock()
}

// decided says whether an end that the person allowed already covers the whole scope, and whether its operations were waited for.
func (r *Runs) decided(scope EndScope) (bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	decided, settled := false, false
	for hold := range r.ending {
		if hold.scope.covers(scope.PluginID, scope.ConnectionID) {
			decided, settled = true, settled || hold.settled
		}
	}
	return decided, settled
}

// attemptOf is the attempt of an end that was allowed and covers the whole scope, or a new one.
func (r *Runs) attemptOf(scope EndScope) *discarding {
	r.mu.Lock()
	defer r.mu.Unlock()
	for hold := range r.ending {
		if hold.attempt != nil && hold.scope.covers(scope.PluginID, scope.ConnectionID) {
			return hold.attempt
		}
	}
	return &discarding{named: nil, yeses: 0, all: false}
}

// carry has the hold remember the attempt that allowed it.
func (r *Runs) carry(hold *endHold, attempt *discarding) {
	r.mu.Lock()
	hold.attempt = attempt
	r.mu.Unlock()
}

// freeToDiscard says whether an end that was allowed and covers the scope may lose these.
func (r *Runs) freeToDiscard(scope EndScope, drafts []Draft) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for hold := range r.ending {
		if hold.attempt != nil && hold.scope.covers(scope.PluginID, scope.ConnectionID) && hold.attempt.free(drafts) {
			return true
		}
	}
	return false
}

// free is attempt.free, for an attempt that a hold may carry by now.
func (r *Runs) free(attempt *discarding, drafts []Draft) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return attempt.free(drafts)
}

// answered takes a yes into the attempt, which others read once a hold carries it.
func (r *Runs) answered(attempt *discarding, named []Draft, wholesale bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	attempt.yes(named, wholesale)
}

// changedLocked wakes whoever watches which runs an end would cut off.
func (r *Runs) changedLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
	r.idleLocked()
}

func (r *Runs) idleLocked() {
	close(r.idle)
	r.idle = make(chan struct{})
}

// stoppable lists the runs that an end of the scope would cut off, oldest first, and a channel that closes when one starts, is accepted or ends.
func (r *Runs) stoppable(scope EndScope) ([]endedRun, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stoppableLocked(scope), r.changed
}

type endedRun struct {
	*stoppableRun
	accepted bool
}

func (r *Runs) stoppableLocked(scope EndScope) []endedRun {
	var runs []endedRun
	cuts := func(run *stoppableRun) bool {
		_, counted := r.awaited[run.within]
		return !counted && scope.cuts(run)
	}
	for reservation := range r.pending {
		if run := reservation.stoppable; run != nil && cuts(run) {
			runs = append(runs, endedRun{run, false})
		}
	}
	for _, handle := range r.entries {
		if run := handle.stoppable; run != nil && !handle.closing && !handle.snapshot.Terminal && cuts(run) {
			runs = append(runs, endedRun{run, true})
		}
	}
	for run := range r.awaited {
		if cuts(run) {
			runs = append(runs, endedRun{run, true})
		}
	}
	slices.SortFunc(runs, func(a, b endedRun) int { return cmp.Compare(a.order, b.order) })
	return runs
}

func (r *Runs) awaitStopped(ctx context.Context, scope EndScope) error {
	for {
		runs, changed := r.stoppable(scope)
		if len(runs) == 0 {
			return nil
		}
		select {
		case <-changed:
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
	// Certain says that the end must not depend on a window that asks: with none, the operations are stopped and it goes on. What is unsaved is lost on the person's
	// yes alone: with something unsaved and no window that could ask about it, the end is refused. A build that has no window at all goes on.
	Certain bool
	// Unattended says that no person asked for it: where nobody can be asked, it ends no terminal.
	Unattended bool
	// Cures says that a person ends it to have it work again, as they reload a plugin that hangs: where no operation runs, a question that cannot
	// be shown does not keep them from it.
	Cures bool
}

// EndWindow is the host's window for the question of an end. It follows what changes while it is open, and fails rather than answer for a
// window that shows nothing.
type EndWindow interface {
	ApproveEnd(ctx context.Context, question access.Confirmation, changes <-chan access.EndChange) (bool, error)
}

// AlsoEnds counts what an end ends beside its operations, by kind.
type AlsoEnds []AlsoEnd

// AlsoEnd is one kind of it, such as 2 of "terminal".
type AlsoEnd struct {
	Noun  string
	Count int
}

// String words it as "2 terminals, 1 port forward", empty where nothing ends.
func (a AlsoEnds) String() string {
	var ends []string
	for _, kind := range a {
		switch kind.Count {
		case 0:
		case 1:
			ends = append(ends, "1 "+kind.Noun)
		default:
			ends = append(ends, fmt.Sprintf("%d %ss", kind.Count, kind.Noun))
		}
	}
	return strings.Join(ends, ", ")
}

// covers says that a yes to this is one to what would end now: no more of any kind.
func (a AlsoEnds) covers(now AlsoEnds) bool {
	return !slices.ContainsFunc(now, func(kind AlsoEnd) bool {
		at := slices.IndexFunc(a, func(named AlsoEnd) bool { return named.Noun == kind.Noun })
		return kind.Count > 0 && (at < 0 || a[at].Count < kind.Count)
	})
}

func (e *Endings) alsoEnds(scope EndScope) AlsoEnds {
	if e.AlsoEnds == nil {
		return nil
	}
	return e.AlsoEnds(scope.PluginID, scope.ConnectionID)
}

// Endings asks the person before an end cuts off running operations, stops them, and waits for them.
type Endings struct {
	runs *Runs
	ask  EndWindow
	// AlsoEnds is what else the end of a connection ends, with no connection named that of the plugin's process, and with neither that of the
	// host. Nil: nothing is said. Set during native composition.
	AlsoEnds func(pluginID, connectionID string) AlsoEnds
	// PluginName is what the host's records call a plugin. Without a name that can be shown a question says the id. Set as AlsoEnds is.
	PluginName func(pluginID string) string
	// Unsaved is what the windows hold that an end of the host would lose: their tabs with unsaved changes. It is read again after every answer
	// and before what cannot be undone, for the windows stay in use: a yes covers only what its question named. Set as AlsoEnds is.
	Unsaved func() []Draft
	// Agreed, where it is set, is told the drafts that a question about an end named and a person said yes to losing, before anything of the end is done.
	Agreed func(drafts []Draft)
	// Warn takes what an end loses without a yes, where no window could ask. Set as AlsoEnds is.
	Warn func(message string)
	// connectionName is what a question calls a connection, with its id where the name does not say which one it is.
	connectionName func(pluginID, connectionID string) string

	mu sync.Mutex
	// named is what the last dialog of an uninstall said of each plugin, until its uninstall. mu guards it.
	named map[string]uninstallAnswer
	open  *openEnd
	line  []*waitingEnd // In the order they came.
}

type uninstallAnswer struct {
	also AlsoEnds
	at   time.Time
}

// NewEndings asks through the host's window. A build that has none gives nil: the operations are then stopped and not asked about.
func NewEndings(hub *Hub, ask EndWindow) *Endings {
	return &Endings{runs: hub.runs, ask: ask, AlsoEnds: nil, PluginName: nil, Unsaved: nil, Agreed: nil, Warn: nil, connectionName: hub.namedConnection, mu: sync.Mutex{}, named: map[string]uninstallAnswer{}, open: nil, line: nil}
}

// GoesOn counts the actions on a connection that go on without the app, such as a restart that rolls out. An end of the connection asks nothing about them,
// and what becomes of them is not heard after it.
func (e *Endings) GoesOn(pluginID, connectionID string) int {
	return e.runs.goesOn(EndScope{PluginID: pluginID, ConnectionID: connectionID, Removes: false})
}

func (r *Runs) goesOn(scope EndScope) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, handle := range r.entries {
		target := handle.request.Target()
		if handle.detachOnly && handle.record != nil && !handle.closing && !handle.snapshot.Terminal && scope.covers(target.Provider, target.Connection) {
			count++
		}
	}
	return count
}

// Running lists the operations that an end of the scope would cut off, oldest first.
func (e *Endings) Running(scope EndScope) []RunningOperation {
	runs, _ := e.runs.stoppable(scope)
	return operationsOf(runs)
}

func operationsOf(runs []endedRun) []RunningOperation {
	operations := make([]RunningOperation, len(runs))
	for i, run := range runs {
		operations[i] = run.operation(run.accepted)
	}
	return operations
}

// EndIdle admits no run any more, if nothing runs that an end of the host would cut off.
func (e *Endings) EndIdle() bool {
	everything := EndScope{PluginID: "", ConnectionID: "", Removes: false}
	return !e.uncovered(everything) && AlsoEnds(nil).covers(e.alsoEnds(everything)) && e.runs.holdIdle(everything) != nil
}

// ConfirmDiscard asks before a window is closed with unsaved changes in it, and says whether it may close. One call is one attempt: unsaved
// reads what the window holds, again after each answer. The question takes the one window of the questions about an end: a quit takes its place,
// and asks about these changes with the rest. No answer keeps the window; a question that no window could show is an error.
func (e *Endings) ConfirmDiscard(ctx context.Context, window string, unsaved func() []Draft) (bool, error) {
	// The end of one window: no run is in this scope.
	ending := Ending{Scope: EndScope{PluginID: "", ConnectionID: "window:" + window, Removes: false}, Verb: "Close", Do: "close", Certain: false}
	var place *waitingEnd
	defer func() { e.leaveLine(place) }()
	for {
		var everything EndScope
		if decided, _ := e.runs.decided(everything); decided {
			return false, nil // The host ends, with its windows: the person was asked about that.
		}
		now, waits, err := e.next(ending, place)
		place = waits
		switch {
		case err != nil:
			return false, nil // A close that found no place in the line is not made, as after a no.
		case now.joined != nil:
			join(ctx, now.joined) // It was asked again. The one that asked first closes the window.
			return false, nil
		case now.over != nil:
			if place.wait(ctx, now.over) != nil {
				return false, nil
			}
		default:
			closed, unasked := e.askToClose(ctx, now.open, unsaved)
			e.rise(now.open, endDeclined()) // Those who joined close nothing.
			return closed, unasked
		}
	}
}

// PrepareRestart is PrepareConnection for a stop that a start follows, which asks also where nothing runs and something else ends, such as terminals. A yes
// covers what its question named: where more would end by now, the person is asked anew, and nothing ended.
func (e *Endings) PrepareRestart(ctx context.Context, pluginID, connectionID, verb, do string) (func(), error) {
	ending := Ending{Scope: EndScope{PluginID: pluginID, ConnectionID: connectionID, Removes: false}, Verb: verb, Do: do, Certain: false}
	var named AlsoEnds
	for {
		if decided, _ := e.runs.decided(ending.Scope); decided {
			return nil, apperror.ForResource(endDeclined(), uuid.NewString()) // A larger end is under way.
		}
		if now := e.alsoEnds(ending.Scope); !named.covers(now) && len(e.Running(ending.Scope)) == 0 {
			if err := e.confirmAlsoEnds(ctx, ending, now, nil); err != nil {
				return nil, apperror.ForResource(err, uuid.NewString())
			}
			named = now
			continue
		}
		release, asked, _, err := e.prepare(ctx, ending, nil)
		if err != nil {
			return nil, apperror.ForResource(err, uuid.NewString())
		}
		if asked != nil {
			named = asked
		}
		if named.covers(e.alsoEnds(ending.Scope)) {
			return release, nil
		}
		release()
	}
}

// Raise brings the open question about the end of a connection to the front. Without one it does nothing.
func (e *Endings) Raise(pluginID, connectionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.open == nil || e.open.ending.Scope != (EndScope{PluginID: pluginID, ConnectionID: connectionID, Removes: false}) {
		return
	}
	select {
	case e.open.raise <- struct{}{}:
	default:
	}
}

// confirmAlsoEnds asks about what else ends, with nothing running. Without a yes it is an error, except of an end that must happen where
// no window can ask, of one that cures, and of a plugin's in a build that has none.
func (e *Endings) confirmAlsoEnds(ctx context.Context, ending Ending, also AlsoEnds, again <-chan struct{}) error {
	if e.ask == nil {
		if ending.Certain {
			return nil
		}
		if ending.Scope.PluginID == "" || ending.Scope.ConnectionID != "" {
			return apperror.ConfirmationUnavailable()
		}
		e.endsUnasked(also) // Such a build ends a plugin over its operations too.
		return nil
	}
	var place *waitingEnd
	defer func() { e.leaveLine(place) }()
	for {
		if decided, _ := e.runs.decided(ending.Scope); decided {
			return endDeclined() // It ends by a larger end, which the person was asked about.
		}
		now, waits, err := e.next(ending, place)
		place = waits
		switch {
		case err != nil:
			return err
		case now.joined != nil:
			join(ctx, now.joined) // It was asked again. The one that asked first goes on with the answer.
			return endDeclined()
		case now.over != nil:
			if err = place.wait(ctx, now.over); err != nil {
				return err
			}
			continue
		}
		asked, cancel := context.WithTimeout(ctx, endQuestionLimit)
		answer := e.present(asked, now.open, again, func() bool { return false }, func(c *access.Confirmation, _ []RunningOperation) {
			c.Title, c.Label, c.AlsoEnds = e.verbOf(ending)+"?", "End and "+ending.Do, also.String()
		})
		cancel()
		e.rise(now.open, endDeclined())
		switch answer {
		case endApproved:
			return nil
		case endUnasked:
			if ending.Certain {
				return nil
			}
			if ending.Cures {
				e.endsUnasked(also)
				return nil
			}
			return apperror.ConfirmationUnavailableOver(also.String())
		case endDenied, endRestate:
		}
		return endDeclined()
	}
}

// askToClose asks about the drafts of one window until the attempt is free to close it, or ends with no yes.
func (e *Endings) askToClose(ctx context.Context, open *openEnd, unsaved func() []Draft) (bool, error) {
	var attempt discarding
	for {
		named := unsaved()
		if attempt.free(named) {
			return true, nil
		}
		wholesale := attempt.wholesale()
		asked, cancel := context.WithTimeout(ctx, endQuestionLimit)
		answer := e.present(asked, open, nil, func() bool { return false }, func(c *access.Confirmation, _ []RunningOperation) {
			c.Title = "Discard " + discards(named, wholesale) + "?"
			c.Label = "Discard"
			c.Unsaved, c.Discards = true, listedNames(named)
		})
		cancel()
		switch answer {
		case endApproved:
			attempt.yes(named, wholesale)
		case endUnasked:
			if e.Warn != nil {
				e.Warn("no window could ask about unsaved changes: the window stays open")
			}
			return false, apperror.ConfirmationUnavailable()
		case endDenied, endRestate:
			return false, nil
		}
	}
}

// discards words what a question would lose.
func discards(named []Draft, wholesale bool) string {
	if wholesale {
		return "all unsaved changes"
	}
	return "the changes in " + namesOf(titlesOf(named))
}

// drafts is what an end of the scope would lose, read now: the end of the host takes every window's, and the end of a plugin's process those
// that its pages hold, without the text that a window keeps for a plugin that runs again, or holds for another plugin on such a page. An end of one connection drops no page.
func (e *Endings) drafts(scope EndScope) []Draft {
	if e.Unsaved == nil || scope.ConnectionID != "" {
		return nil
	}
	drafts := e.Unsaved()
	if scope.PluginID == "" {
		return drafts
	}
	return slices.DeleteFunc(drafts, func(d Draft) bool {
		if !scope.Removes && (d.Kept || d.Stays && d.Plugin != scope.PluginID) {
			return true
		}
		return d.Plugin != scope.PluginID && d.Owner != scope.PluginID
	})
}

// uncovered says whether an end of the scope would lose what no yes of an allowed end covers.
func (e *Endings) uncovered(scope EndScope) bool {
	drafts := e.drafts(scope)
	return len(drafts) != 0 && !e.runs.freeToDiscard(scope, drafts)
}

// namesOf words the drafts of a question in its title: one by its name, quoted as a plugin chose it, and more by their number, as places: a draft
// is a tab's, or a dialog's or a form's that is on none. Their names are
// then listed in the body (listedNames): a title is cut after two lines.
func namesOf(titles []string) string {
	if len(titles) == 1 {
		if name := consentText(unquoted(titles[0]), pluginNameRunes); name != "" {
			return "“" + name + "”"
		}
	}
	return countOfPlaces(len(titles))
}

// maxListedDrafts is the most names that the body of a question lists: the rest are counted.
const maxListedDrafts = 64

// listedNames is the names that the body of a question lists: of more than one tab.
func listedNames(drafts []Draft) []string {
	if len(drafts) < 2 { //nolint:mnd // One is named by the title.
		return nil
	}
	listed := min(len(drafts), maxListedDrafts)
	names := make([]string, listed, listed+1)
	for i := range names {
		if names[i] = consentText(drafts[i].Title, pluginNameRunes); names[i] == "" {
			names[i] = "A place with no title"
		}
	}
	if more := len(drafts) - listed; more > 0 {
		names = append(names, "and "+strconv.Itoa(more)+" more")
	}
	return names
}

// unquoted takes the quotation marks out of a name: they would end the quotation that it stands in.
func unquoted(name string) string {
	return strings.NewReplacer("“", "", "”", "", "\"", "").Replace(name)
}

func titlesOf(drafts []Draft) []string {
	titles := make([]string, len(drafts))
	for i, draft := range drafts {
		titles[i] = draft.Title
	}
	return titles
}

func countOfPlaces(n int) string {
	if n == 1 {
		return "1 place"
	}
	return strconv.Itoa(n) + " places"
}

// Prepare makes the end of a scope possible. It asks the person once about the operations that run there. While they think, runs go on and
// start, and the question follows them. A yes is about all of them: from then on no run starts in the scope, and those that are there are
// stopped and waited for, at most endStopLimit. Runs start again only after the returned function, which follows the end. An error means
// that the scope must not end. A signal on again is a person who asked again: the open window comes to the front.
func (e *Endings) Prepare(ctx context.Context, ending Ending, again <-chan struct{}) (func(), error) {
	return e.prepareNaming(ctx, ending, again, nil)
}

// PrepareNamed is Prepare for an end whose person has said yes to some of what ends beside its operations, in a question of the caller's
// own: nothing that yes covers is asked about again.
func (e *Endings) PrepareNamed(ctx context.Context, ending Ending, named AlsoEnds) (func(), error) {
	return e.prepareNaming(ctx, ending, nil, named)
}

func (e *Endings) prepareNaming(ctx context.Context, ending Ending, again <-chan struct{}, named AlsoEnds) (func(), error) {
	for {
		// The end of the host or of a plugin's process asks also where nothing runs and something else ends. A yes covers what its question
		// named: where more would end by now, the person is asked anew.
		decided, _ := e.runs.decided(ending.Scope)
		whole := !decided && ending.Scope.ConnectionID == ""
		if whole {
			now := e.alsoEnds(ending.Scope)
			if e.ask == nil && ending.Unattended && !named.covers(now) {
				return nil, apperror.ConfirmationUnavailableOver(now.String())
			}
			if !named.covers(now) && len(e.Running(ending.Scope)) == 0 && !e.uncovered(ending.Scope) {
				if err := e.confirmAlsoEnds(ctx, ending, now, again); err != nil {
					return nil, err
				}
				named = now
				continue
			}
		}
		release, asked, _, err := e.prepare(ctx, ending, again)
		if err != nil || !whole {
			return release, err
		}
		if asked != nil {
			named = asked
		}
		if named.covers(e.alsoEnds(ending.Scope)) {
			return release, nil
		}
		release()
	}
}

// endingWaitLimit is how many ends of one plugin wait for the one that is asked about, and how many join it. A page can ask for ends without
// limit.
const endingWaitLimit = 8

// openEnd is the one end that has a window: it asks, and then shows the wait.
type openEnd struct {
	ending Ending
	// seated ends when an end that matters more takes the window. A question is then asked again later; a wait goes on without a window.
	seated context.Context //nolint:containedctx // It is the life of the seat, not of a call.
	leave  context.CancelFunc
	raise  chan struct{} // A person asked for the same end again.
	joined []chan endOutcome
	over   chan struct{} // Closed once it has its outcome.
	also   AlsoEnds      // What the question named beside the operations, once it has a yes.
}

type endOutcome struct {
	release func()
	also    AlsoEnds
	err     error
}

// errEndReplaced says that another end took the window before the person answered.
var errEndReplaced = errors.New("another end is asked about first")

// waitingEnd is an end that waits for its turn. It keeps its place until then.
type waitingEnd struct {
	ending Ending
	out    chan struct{} // Closed when an end that covers it takes its place.
}

func (s EndScope) contains(other EndScope) bool { return s.covers(other.PluginID, other.ConnectionID) }

// replaces says whether the end, when it is asked for, takes the window of another: a quit always, and any other end that of what it covers.
func (ending Ending) replaces(other Ending) bool {
	return ending.Certain || !other.Certain && ending.Scope.contains(other.Scope)
}

func tooManyEnds() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many confirmations are waiting.")
}

// turn is what an end does next: ask, take the outcome of the same end, or wait until the open one is over.
type turn struct {
	open   *openEnd
	joined <-chan endOutcome
	over   <-chan struct{}
}

// next gives the end its turn. waiting is its place from an earlier turn, or nil: only a new end replaces another.
func (e *Endings) next(ending Ending, waiting *waitingEnd) (turn, *waitingEnd, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var now turn
	switch open := e.open; {
	case open != nil && open.ending == ending:
		if len(open.joined) == endingWaitLimit {
			open.joined[0] <- endOutcome{release: nil, also: nil, err: tooManyEnds()}
			open.joined = open.joined[1:]
		}
		outcome := make(chan endOutcome, 1)
		open.joined = append(open.joined, outcome)
		select {
		case open.raise <- struct{}{}:
		default:
		}
		now.joined = outcome
	case open == nil, waiting == nil && ending.replaces(open.ending):
		if open != nil {
			open.leave()
		}
		now.open = &openEnd{ending: ending, seated: nil, leave: nil, raise: make(chan struct{}, 1), joined: nil, over: make(chan struct{}), also: nil}
		now.open.seated, now.open.leave = context.WithCancel(context.Background())
		e.open = now.open
	default:
		if waiting == nil {
			var err error
			if waiting, err = e.lineUpLocked(ending); err != nil {
				return now, nil, err
			}
		}
		now.over = open.over
		return now, waiting, nil
	}
	e.leaveLineLocked(waiting)
	return now, nil, nil
}

// lineUpLocked gives the end a place. In a full line it takes the place of the first end of its plugin that it covers.
func (e *Endings) lineUpLocked(ending Ending) (*waitingEnd, error) {
	count, covered := 0, (*waitingEnd)(nil)
	for _, other := range e.line {
		if other.ending.Scope.PluginID != ending.Scope.PluginID {
			continue
		}
		count++
		if covered == nil && ending.Scope.contains(other.ending.Scope) {
			covered = other
		}
	}
	if count >= endingWaitLimit {
		if covered == nil {
			return nil, tooManyEnds()
		}
		close(covered.out)
		e.leaveLineLocked(covered)
	}
	place := &waitingEnd{ending: ending, out: make(chan struct{})}
	e.line = append(e.line, place)
	return place, nil
}

func (e *Endings) leaveLineLocked(place *waitingEnd) {
	e.line = slices.DeleteFunc(e.line, func(other *waitingEnd) bool { return other == place })
}

func (e *Endings) leaveLine(place *waitingEnd) {
	e.mu.Lock()
	e.leaveLineLocked(place)
	e.mu.Unlock()
}

// rise gives the window back and the outcome to all that joined. Each holds the scope itself: they end it in their own time.
func (e *Endings) rise(open *openEnd, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	open.leave()
	if e.open == open {
		e.open = nil
	}
	for _, joined := range open.joined {
		outcome := endOutcome{release: nil, also: open.also, err: err}
		if err == nil {
			hold := e.runs.holdScope(open.ending.Scope)
			e.runs.settle(hold)
			outcome.release = e.runs.unhold(hold)
		}
		joined <- outcome
	}
	close(open.over)
}

// join waits for the outcome of the end that was joined.
func join(ctx context.Context, joined <-chan endOutcome) endOutcome {
	select {
	case outcome := <-joined:
		return outcome
	case <-ctx.Done():
		go func() { // The outcome still comes, and may hold the scope.
			if outcome := <-joined; outcome.release != nil {
				outcome.release()
			}
		}()
		return endOutcome{release: nil, err: endDeclined()}
	}
}

func endDeclined() error {
	return resourcev2.NewError(actionDeclinedCode, "The request was not approved.")
}

// prepare also says what the question named beside the operations, and whether anything ran there when it began, which is when the person was asked. One end at a time has a window. An end that
// another replaced waits for that one, and is asked about again if it still can cut anything off.
//
//nolint:gocognit // One loop over the turns of an end; splitting it would hide which of them ends it.
func (e *Endings) prepare(ctx context.Context, ending Ending, again <-chan struct{}) (func(), AlsoEnds, bool, error) {
	var place *waitingEnd
	defer func() { e.leaveLine(place) }()
	for asked := false; ; asked = true {
		decided, settled := e.runs.decided(ending.Scope)
		unnamed := e.uncovered(ending.Scope)
		if settled && !unnamed {
			return func() {}, nil, true, nil
		}
		if !decided && !unnamed {
			if hold := e.runs.holdIdle(ending.Scope); hold != nil {
				return e.runs.unhold(hold), nil, asked, nil
			}
		}
		now, waits, err := e.next(ending, place)
		place = waits
		switch {
		case err != nil:
		case now.over != nil:
			err = place.wait(ctx, now.over)
		default:
			var outcome endOutcome
			if now.joined != nil {
				outcome = join(ctx, now.joined)
			} else {
				outcome.release, outcome.err = e.conduct(ctx, now.open, again, decided)
				outcome.also = now.open.also
				e.rise(now.open, outcome.err)
			}
			if !errors.Is(outcome.err, errEndReplaced) {
				return outcome.release, outcome.also, true, outcome.err
			}
			place, err = e.lineUp(ending)
		}
		if err != nil {
			return nil, nil, true, err
		}
	}
}

func (e *Endings) lineUp(ending Ending) (*waitingEnd, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lineUpLocked(ending)
}

func (w *waitingEnd) wait(ctx context.Context, over <-chan struct{}) error {
	select {
	case <-over:
		return nil
	case <-w.out:
		return tooManyEnds()
	case <-ctx.Done():
		return endDeclined()
	}
}

// conduct asks, unless the end is decided, and then stops what runs. What cannot be undone follows it, so it last reads again what is unsaved.
func (e *Endings) conduct(ctx context.Context, open *openEnd, again <-chan struct{}, decided bool) (func(), error) {
	ending := open.ending
	attempt := e.runs.attemptOf(ending.Scope)
	var hold *endHold
	if !decided {
		answer, idle := endRestate, (*endHold)(nil)
		for answer == endRestate {
			answer, idle = e.question(ctx, open, again, attempt, e.drafts(ending.Scope))
		}
		switch {
		case idle != nil && answer != endDenied:
			hold = idle
		case answer == endApproved, answer == endUnasked && (e.ask == nil || ending.Certain && e.runs.free(attempt, e.drafts(ending.Scope))):
			if answer == endUnasked {
				// It goes on over these. Without that they would be asked about again after every wait for an operation that does not stop.
				open.also = e.alsoEnds(ending.Scope)
				e.endsUnasked(open.also)
			}
			hold = e.runs.holdScope(ending.Scope)
			e.runs.carry(hold, attempt)
			e.stop(ctx, open, again)
			e.runs.settle(hold)
		case answer == endUnasked:
			return nil, e.unasked(ending)
		default:
			if idle != nil {
				e.runs.unhold(idle)()
			}
			return nil, declinedOrReplaced(ctx, open)
		}
	} else {
		hold = e.runs.holdScope(ending.Scope)
		e.stop(ctx, open, again)
		e.runs.settle(hold)
	}
	e.runs.carry(hold, attempt)
	if err := e.confirmUnsaved(ctx, open, again, attempt); err != nil {
		e.runs.unhold(hold)()
		return nil, err
	}
	return e.runs.unhold(hold), nil
}

// declinedOrReplaced says what a question that was not answered with yes comes to.
func declinedOrReplaced(ctx context.Context, open *openEnd) error {
	if ctx.Err() == nil && open.seated.Err() != nil {
		return errEndReplaced
	}
	return endDeclined()
}

// unasked is the refusal of an end that no window could ask about. A quit refused so is said in the log: it was asked for, and the app stays open.
func (e *Endings) unasked(ending Ending) error {
	if ending.Certain && e.Warn != nil {
		e.Warn("no window could ask about unsaved changes: the app stays open")
	}
	return apperror.ConfirmationUnavailable()
}

// endsUnasked says what else an end ends that goes on because no window could ask.
func (e *Endings) endsUnasked(also AlsoEnds) {
	if words := also.String(); words != "" && e.Warn != nil {
		e.Warn("no window could ask about what else ends: " + words)
	}
}

// takeAll has an end of a build that has no window to ask in lose whatever there is, and says so.
func (e *Endings) takeAll(attempt *discarding, drafts []Draft) {
	if len(drafts) == 0 {
		return
	}
	if e.Warn != nil {
		e.Warn("no window could ask about unsaved changes: they are lost")
	}
	e.runs.answered(attempt, nil, true)
}

// confirmUnsaved asks until the attempt is free to lose what is unsaved: what is typed while a question is open, or while operations stop, was in
// no question.
func (e *Endings) confirmUnsaved(ctx context.Context, open *openEnd, again <-chan struct{}, attempt *discarding) error {
	for {
		named := e.drafts(open.ending.Scope)
		if e.runs.free(attempt, named) {
			return nil
		}
		answer, idle := e.question(ctx, open, again, attempt, named)
		if idle != nil {
			e.runs.unhold(idle)() // The end holds its scope already.
		}
		switch {
		case answer == endRestate || answer == endApproved || idle != nil && answer != endDenied:
		case answer == endUnasked && e.ask == nil:
		case answer == endUnasked:
			return e.unasked(open.ending)
		default:
			return declinedOrReplaced(ctx, open)
		}
	}
}

// StopNow stops every operation without a question and waits for them until ctx ends. Nothing starts after it.
func (e *Endings) StopNow(ctx context.Context) {
	var everything EndScope
	hold := e.runs.holdScope(everything)
	e.requestStops(everything)
	_ = e.runs.awaitStopped(ctx, everything) // What is left is cut off, as the end of ctx says.
	e.runs.settle(hold)
}

func (e *Endings) requestStops(scope EndScope) {
	runs, _ := e.runs.stoppable(scope)
	for _, run := range runs {
		go func() { _ = e.runs.requestStop(run.stoppableRun) }() // A plugin that refuses is waited for as one that does not answer.
	}
}

type endAnswer uint8

const (
	endDenied endAnswer = iota
	endApproved
	endUnasked // No window could ask.
	endRestate // What is unsaved is not what the question named: it is asked again.
)

// question asks about what runs and the drafts that the attempt is not free of yet, until the person answers or nothing runs there any more: the
// scope is then held if the attempt is free, and there is nothing to answer. With a draft that the question did not name by then, it is to be
// asked again. A yes is taken into the attempt, and so is everything where the build has no window to ask in.
func (e *Endings) question(ctx context.Context, open *openEnd, again <-chan struct{}, attempt *discarding, named []Draft) (endAnswer, *endHold) {
	if e.runs.free(attempt, named) {
		named = nil
	}
	if e.ask == nil {
		e.takeAll(attempt, named)
		return endUnasked, nil
	}
	ending := open.ending
	ctx, cancel := context.WithTimeout(ctx, endQuestionLimit)
	defer cancel()
	verb := e.verbOf(ending)
	also := e.alsoEnds(ending.Scope)
	var idle *endHold
	wholesale := len(named) != 0 && attempt.wholesale()
	// The words of a question about operations that then ended are of them no more. One about drafts alone says nothing that goes stale: what
	// is typed while it is open is read at its answer.
	restate, asked := false, discarding{named: nil, yeses: 0, all: false}
	asked.yes(named, wholesale)
	ran := len(e.Running(ending.Scope)) != 0
	answer := e.present(ctx, open, again, func() bool {
		switch now := e.drafts(ending.Scope); {
		case e.runs.free(attempt, now):
			idle = e.runs.holdIdle(ending.Scope)
			return idle != nil
		case ran && !asked.free(now):
			restate = true
		}
		return restate
	}, func(c *access.Confirmation, running []RunningOperation) {
		c.AlsoEnds, c.Unsaved, c.Discards = also.String(), len(named) != 0, listedNames(named)
		stops := "stop " + countOf(running, "running activity", "running activities")
		switch loses := "discard " + discards(named, wholesale); {
		case len(named) == 0:
			c.Title, c.Label = verb+" and "+stops+"?", "Stop and "+ending.Do
		case len(running) == 0:
			c.Title, c.Label = verb+" and "+loses+"?", "Discard and "+ending.Do
		default:
			c.Title, c.Label = verb+", "+stops+" and "+loses+"?", "Stop, discard and "+ending.Do
		}
	})
	switch {
	case restate && answer != endDenied:
		return endRestate, nil
	case idle != nil:
	case answer == endApproved && !also.covers(e.alsoEnds(ending.Scope)):
		return endRestate, nil // More would end than the question named.
	case answer == endApproved:
		open.also = also
		e.runs.answered(attempt, named, wholesale)
		if e.Agreed != nil && len(named) != 0 {
			e.Agreed(named)
		}
	}
	return answer, idle
}

// present shows one window until the person answers or idle allows its end, which is asked whenever nothing runs. The window follows the runs.
func (e *Endings) present(
	ctx context.Context, open *openEnd, again <-chan struct{}, idle func() bool, word func(*access.Confirmation, []RunningOperation),
) endAnswer {
	ending := open.ending
	ctx, end := context.WithCancel(ctx)
	defer end()
	defer context.AfterFunc(open.seated, end)()
	runs, changed := e.runs.stoppable(ending.Scope)
	question := e.endConfirmation(ending, operationsOf(runs), word)
	shown, hide := context.WithCancel(ctx)
	defer hide()
	changes, followed := make(chan access.EndChange), make(chan struct{})
	go func() {
		defer close(followed)
		last, raise := question, false
		for {
			if len(runs) == 0 && idle() {
				hide()
				return
			}
			next := e.endConfirmation(ending, operationsOf(runs), word)
			var send chan<- access.EndChange
			// A question about unsaved changes, or about what else ends, is one with no operation too.
			if (len(runs) != 0 || next.Unsaved || next.AlsoEnds != "") && (raise || next.Title != last.Title || !slices.Equal(next.Operations, last.Operations)) {
				send = changes
			}
			select {
			case send <- access.EndChange{Raise: raise, Title: next.Title, Operations: next.Operations}:
				last, raise = next, false
			case <-again:
				raise = true
			case <-open.raise:
				raise = true
			case <-changed:
				runs, changed = e.runs.stoppable(ending.Scope)
			case <-shown.Done():
				return
			}
		}
	}()
	approved, err := e.ask.ApproveEnd(shown, question, changes)
	hide()
	<-followed
	switch {
	case ctx.Err() != nil:
		return endDenied
	case err != nil:
		return endUnasked
	case approved:
		return endApproved
	}
	return endDenied
}

// stop asks the operations of a held scope to stop and waits for them. A window shows the wait, and can end it.
func (e *Endings) stop(ctx context.Context, open *openEnd, again <-chan struct{}) {
	ending := open.ending
	ctx, cancel := context.WithTimeout(ctx, endStopLimit)
	defer cancel()
	e.requestStops(ending.Scope)
	quick, stopQuick := context.WithTimeout(ctx, endStoppingDelay)
	err := e.runs.awaitStopped(quick, ending.Scope)
	stopQuick()
	if err == nil || ctx.Err() != nil {
		return
	}
	if e.ask != nil && e.present(ctx, open, again, func() bool { return true }, func(c *access.Confirmation, running []RunningOperation) {
		c.Title = "Stopping " + countOf(running, "activity", "activities")
		c.Label = ending.Verb + " now"
		c.Stopping = true
		for i := range c.Operations {
			c.Operations[i].State = "Stopping"
		}
	}) == endApproved {
		return
	}
	_ = e.runs.awaitStopped(ctx, ending.Scope) // The window is gone; the wait is not.
}

func countOf(operations []RunningOperation, one, many string) string {
	if len(operations) == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", len(operations), many)
}

// pluginNameRunes keeps the name of a plugin on one line of a question.
const pluginNameRunes = 48

// uninstallAnswerLife is how long the answer of an uninstall's dialog stands for the press that follows it. After that the host asks itself.
const uninstallAnswerLife = time.Minute

// nameOf is the name of a plugin without quotation marks: they would end the quotation that it stands in.
func (e *Endings) nameOf(pluginID string) string {
	if e.PluginName != nil {
		if name := consentText(unquoted(e.PluginName(pluginID)), pluginNameRunes); name != "" {
			return name
		}
	}
	return pluginID
}

// verbOf starts a question: the end of a plugin's process names the plugin.
func (e *Endings) verbOf(ending Ending) string {
	if ending.Scope.PluginID == "" || ending.Scope.ConnectionID != "" {
		return ending.Verb
	}
	return ending.Verb + " “" + e.nameOf(ending.Scope.PluginID) + "”"
}

func (e *Endings) endConfirmation(ending Ending, running []RunningOperation, word func(*access.Confirmation, []RunningOperation)) access.Confirmation {
	var c access.Confirmation
	c.ID = uuid.NewString()
	c.SessionID = c.ID
	c.RequestedAt = time.Now()
	c.Kind = string(invocation.KindWindow)
	c.Stage = "end-operations"
	c.Effect = string(sdkaction.EffectWrite)
	c.Target.Provider, c.Target.Connection, c.Target.Action = ending.Scope.PluginID, ending.Scope.ConnectionID, "end"
	if ending.Scope.PluginID != "" && ending.Scope.ConnectionID != "" {
		c.ConnectionName = e.connectionName(ending.Scope.PluginID, ending.Scope.ConnectionID)
	}
	c.Operations = make([]access.EndedOperation, len(running))
	for i, op := range running {
		c.Operations[i] = access.EndedOperation{Title: op.Title, State: op.State, Plugin: e.nameOf(op.run.plugin), Where: cmp.Or(c.ConnectionName, op.Where), // An end of a connection reaches the runs on it alone.
			Connection: access.ConnectionRef{Plugin: cmp.Or(op.run.owner, op.run.plugin), Connection: op.run.connection}, Tile: nil, Environment: nil}
	}
	word(&c, running)
	return c
}

// NameForUninstall is what the end of a plugin ends beside its operations, for the dialog that asks a person about an uninstall. The yes of that
// dialog covers it, for one uninstall.
func (e *Endings) NameForUninstall(pluginID string) AlsoEnds {
	also := e.alsoEnds(EndScope{PluginID: pluginID, ConnectionID: "", Removes: true})
	e.mu.Lock()
	defer e.mu.Unlock()
	e.named[pluginID] = uninstallAnswer{also, time.Now()}
	return also
}

// PreparePlugin is Prepare for the process of a plugin. `do` is what ends it: a plugin that is disabled, uninstalled or unlinked does not run again.
// An uninstall asks of what ends beside the operations only where that is more than its dialog named (NameForUninstall).
func (e *Endings) PreparePlugin(ctx context.Context, pluginID, verb, do string) (func(), error) {
	scope := EndScope{PluginID: pluginID, ConnectionID: "", Removes: do == "disable" || do == "uninstall" || do == "unlink"}
	person, again := invocation.IsByPerson(ctx), do == "reload" || do == "restart"
	ending := Ending{
		Scope: scope, Verb: verb, Do: do, Certain: false,
		Unattended: !person && (again || do == "rebuild" || do == "stop"), Cures: person && again,
	}
	var named AlsoEnds
	if do == "uninstall" {
		e.mu.Lock()
		if answer := e.named[pluginID]; time.Since(answer.at) <= uninstallAnswerLife {
			named = answer.also
		}
		delete(e.named, pluginID)
		e.mu.Unlock()
	}
	release, err := e.prepareNaming(ctx, ending, nil, named)
	if err != nil {
		return nil, apperror.ForResource(err, uuid.NewString())
	}
	return release, nil
}

// EndPluginIdle admits no run of a plugin until release, if the end of its process would lose nothing: nothing runs that it would cut off, it ends
// no terminal or port forward, and no page of it holds unsaved changes. Otherwise release is nil, it says how many operations run, how many tabs
// hold changes and, in words, what else would end, and the channel closes when that may have changed. It asks nobody.
func (e *Endings) EndPluginIdle(pluginID string) (func(), int, int, string, <-chan struct{}) {
	scope := EndScope{PluginID: pluginID, ConnectionID: "", Removes: false}
	e.runs.mu.Lock()
	runs, changed := e.runs.stoppableLocked(scope), e.runs.idle
	e.runs.mu.Unlock()
	// Read after the channel was taken: what is said from here on closes it.
	if operations, tabs, also := len(runs), len(e.drafts(scope)), e.alsoEnds(scope).String(); operations+tabs != 0 || also != "" {
		return nil, operations, tabs, also, changed
	}
	hold := e.runs.holdIdle(scope)
	if hold == nil {
		return nil, 1, 0, "", changed // An operation started in between, so changed is closed.
	}
	release := e.runs.unhold(hold)
	// A terminal that began before the hold is counted now, and one that begins after it is refused (Refuses).
	if also := e.alsoEnds(scope).String(); also != "" {
		release()
		return nil, 0, 0, also, changed
	}
	return release, 0, 0, "", changed
}

// Refuses says why nothing can be opened on the connection now that would end with it: an end is under way that takes the plugin or the connection.
func (e *Endings) Refuses(pluginID, connectionID string) error {
	e.runs.mu.Lock()
	defer e.runs.mu.Unlock()
	return e.runs.endingLocked(pluginID, "", connectionID)
}

// PrepareConnection is Prepare for a connection of a plugin. It also says whether operations ran there: only then was the person asked.
func (e *Endings) PrepareConnection(ctx context.Context, pluginID, connectionID, verb, do string) (func(), bool, error) {
	release, _, ran, err := e.prepare(ctx, Ending{Scope: EndScope{PluginID: pluginID, ConnectionID: connectionID, Removes: false}, Verb: verb, Do: do, Certain: false}, nil)
	if err != nil {
		return nil, ran, apperror.ForResource(err, uuid.NewString())
	}
	return release, ran, nil
}

// LossesChanged says that what an end would lose may have changed: what the windows hold unsaved, or a terminal or port forward.
func (e *Endings) LossesChanged() {
	e.runs.mu.Lock()
	defer e.runs.mu.Unlock()
	e.runs.idleLocked()
}
