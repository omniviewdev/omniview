package actions

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A create goes on after the page has its answer, and after a restart. What is known of it is its file ([runs.File]): each answer of
// the plugin is laid into the file, the file is saved, and what windows and the activity show is made from it.

// RunClock is the time that runs are followed by. Tests set it.
type RunClock interface {
	Now() time.Time
	// AfterFunc calls f in a goroutine of its own once d has passed. What it answers stops that.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) AfterFunc(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }

// RunSource is the plugins as a run is followed through them. None of it starts a connection, signs in or writes.
type RunSource interface {
	// LookAtRun asks the plugin how a run stands. An error says nothing of the run.
	LookAtRun(ctx context.Context, f runs.File) (resourcev2.RunAnswer, error)
	// RunNow is what the connection of a run is now.
	RunNow(ctx context.Context, f runs.File, account RunAccount) runs.Now
	// FindNamed reads the object of the name that the run was given: nil where there is none.
	FindNamed(ctx context.Context, f runs.File) (*resourcev2.ResourceReference, error)
	// RunWrote has the lists of the type read again.
	RunWrote(f runs.File)
}

// RunAccount is how RunNow finds out which account the connection reaches.
type RunAccount int

const (
	// AccountNotAsked asks the plugin nothing.
	AccountNotAsked RunAccount = iota
	// AccountHeard takes what the plugin said a moment ago, or asks it for the account and its catalog.
	AccountHeard
	// AccountAnew asks it now, whatever it said before.
	AccountAnew
)

// RunRows is where the activity keeps a row for each run.
type RunRows interface {
	PutRun(row hostactivity.RunRow) error
}

// RunMovesLost begins what stands in [runs.Now.Moved] for the moves that a damaged file lost: nobody knows whether there was one.
const RunMovesLost = "lost-"

// RunsChangedEvent tells windows to read runs again. It has no words. An empty member stands for any.
const RunsChangedEvent = "runs/changed"

// RunsChanged is the data of [RunsChangedEvent].
type RunsChanged struct {
	Plugin     string `json:"plugin"`
	Run        string `json:"run"`
	Connection string `json:"connection"`
	Type       string `json:"type"`
}

const (
	maxRunMemories = 64
	saidRunes      = 300
	expireEvery    = time.Hour
	firstRowAgain  = time.Minute
	latestRowAgain = time.Hour
)

// runMemory is what the host knows of a run and saves nowhere: the sentences of the plugin, which can repeat the input, and the texts of the input, which
// tell what else repeats it.
type runMemory struct {
	message string
	fields  map[string]string
	// byHost says that the message is the host's own, and no sentence of the plugin.
	byHost bool
	held   *runs.Held
}

// owedRow is a row that is tried again after a while, twice as long each time.
type owedRow struct {
	after time.Duration
	waits bool // For its timer.
}

// runFollow follows the runs. The zero value with a clock follows none.
type runFollow struct {
	files  *runs.Store
	clock  RunClock
	source RunSource
	rows   RunRows
	emit   func(string, any)

	mu       sync.Mutex
	memories map[string]runMemory
	recalled []string // The runs of memories, oldest first.
	// named is what a look by the name said, by run. A new state of the run ends it.
	named   map[string]string
	calling map[string]bool
	watches map[string]*runWatch
	atOnce  map[string]int
	// shown is what the row of each run last said, so that a row that a person cleared does not come back for nothing.
	shown map[string]hostactivity.RunRow
	// owed are the runs whose row could not be written.
	owed map[string]owedRow
	// rowing is held while a row is written, so that the newest state of a run is written last.
	rowing sync.Mutex
	// told is each run as windows were last told of it.
	told  map[string]runs.File
	ctx   context.Context //nolint:containedctx // The life of the following, not of a call.
	stop  context.CancelFunc
	timer func() bool
	// ticking is held from the read of the runs until the timer is set, so that an older list never takes the timer of a newer one away. It is taken
	// before every other lock.
	ticking sync.Mutex
	looks   sync.WaitGroup
}

// SetRunSource installs the plugins that runs are followed through, before the hub serves.
func (h *Hub) SetRunSource(source RunSource) { h.follow.source = source }

// SetRunClock installs the clock of the runs, for tests.
func (h *Hub) SetRunClock(clock RunClock) { h.follow.clock = clock }

// FollowRuns gives the hub the runs of the state folder, before it serves, and follows those that go on, until the function it answers is called. A
// nil store is a folder that cannot be used: nothing is created.
func (h *Hub) FollowRuns(files *runs.Store, rows RunRows, emit func(string, any)) func() {
	w := &h.follow
	w.files, w.rows, w.emit = files, rows, emit
	if files == nil {
		return func() {}
	}
	w.mu.Lock()
	w.ctx, w.stop = context.WithCancel(context.Background())
	w.mu.Unlock()
	h.expireRuns()
	unsubscribe := files.Subscribe(h.showRun)
	for _, f := range files.Runs("") {
		h.putRow(f.RunID, true)
	}
	h.spreadLooks()
	return sync.OnceFunc(func() {
		unsubscribe()
		w.mu.Lock()
		w.stop()
		if w.timer != nil {
			w.timer()
		}
		w.mu.Unlock()
		w.looks.Wait()
	})
}

func (h *Hub) expireRuns() {
	w := &h.follow
	for _, gone := range w.files.Expire(w.clock.Now()) {
		w.forget(gone)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx.Err() == nil {
		w.clock.AfterFunc(expireEvery, h.expireUnlessStopped)
	}
}

func (h *Hub) expireUnlessStopped() {
	if h.follow.running() {
		h.expireRuns()
	}
}

func (w *runFollow) running() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ctx != nil && w.ctx.Err() == nil
}

// showRun is told of each run after it was saved.
func (h *Hub) showRun(f runs.File) {
	w := &h.follow
	w.mu.Lock()
	last, told := w.told[f.RunID]
	if told && saysSame(f, last) {
		w.mu.Unlock()
		return
	}
	if w.told == nil {
		w.told = map[string]runs.File{}
	}
	w.told[f.RunID] = f
	delete(w.named, f.RunID)
	w.mu.Unlock()
	h.putRow(f.RunID, false)
	h.follow.tell(RunsChanged{Plugin: f.Plugin, Run: f.RunID, Connection: f.Head.Route.Connection, Type: f.Head.Target.Type})
}

func (w *runFollow) tell(changed RunsChanged) {
	if w.emit != nil {
		w.emit(RunsChangedEvent, changed)
	}
}

// putRow makes the row of a run in the activity from its file, with an ID that comes from the run's: a row that was lost is the same one again.
// kept says that the run is of an earlier host: its end does not come back where a person cleared the history.
// One that could not be written is written later, also where nothing more happens to the run.
func (h *Hub) putRow(run string, kept bool) {
	h.follow.rowing.Lock()
	defer h.follow.rowing.Unlock()
	f, known := h.follow.files.Run(run)
	if h.follow.rows == nil || !known {
		h.follow.owesNone(run)
		return
	}
	row := hostactivity.RunRow{
		RunID: f.RunID, Plugin: f.Plugin, Connection: f.Head.Route.Connection, Title: createLabel + " " + createKind("", f.Head.Target.Type),
		Words: h.plainView(f).Words, State: hostactivity.RunUnknown, Began: time.UnixMilli(f.Began), Ended: time.UnixMilli(f.Ended), Kept: kept,
	}
	if name := f.Called(); name != "" {
		row.Title = createLabel + " " + name
	}
	switch {
	case f.Open:
		row.State = hostactivity.RunGoesOn
	case f.Outcome == string(resourcev2.Succeeded):
		row.State = hostactivity.RunSucceeded
	case f.Outcome == string(resourcev2.Failed), f.Outcome == string(resourcev2.Refused):
		row.State = hostactivity.RunFailed
	}
	w := &h.follow
	w.mu.Lock()
	last, told := w.shown[f.RunID]
	w.mu.Unlock()
	if told && last.Title == row.Title && last.Words == row.Words && last.State == row.State {
		w.owesNone(run)
		return
	}
	if err := w.rows.PutRun(row); err != nil {
		h.logRun(context.Background(), "A run could not be shown in the activity", f.Plugin, err)
		h.owesRow(run, kept)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.shown == nil {
		w.shown = map[string]hostactivity.RunRow{}
	}
	w.shown[f.RunID] = row
	delete(w.owed, f.RunID)
}

func (w *runFollow) owesNone(run string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.owed, run)
}

// owesRow tries a row again, less often each time.
func (h *Hub) owesRow(run string, kept bool) {
	w := &h.follow
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.owed == nil {
		w.owed = map[string]owedRow{}
	}
	owed := w.owed[run]
	if owed.waits {
		return
	}
	owed.after, owed.waits = min(max(owed.after+owed.after, firstRowAgain), latestRowAgain), true
	w.owed[run] = owed
	w.clock.AfterFunc(owed.after, func() {
		w.mu.Lock()
		again, still := w.owed[run]
		if still {
			again.waits = false
			w.owed[run] = again
		}
		w.mu.Unlock()
		if still && w.running() {
			h.putRow(run, kept)
		}
	})
}

func (h *Hub) logRun(ctx context.Context, message, plugin string, err error) {
	h.host.Log(ctx, logging.LevelWarn, message, logging.String("pluginID", plugin), logging.String("errorClass", errorClassOf(err)))
}

func errorClassOf(err error) string {
	if code := resourcev2.ErrorCode(err); code != "" {
		return code
	}
	return reflect.TypeOf(err).String()
}

// plainView is a run without its sentences and its reference, and asks no plugin.
func (h *Hub) plainView(f runs.File) runs.View {
	return runs.ViewOf(f, h.runNow(context.Background(), f, AccountNotAsked), "", h.follow.clock.Now())
}

// viewOf is a run as the page of its plugin reads it.
func (h *Hub) viewOf(ctx context.Context, f runs.File) runs.View {
	// What a person can do with a run that nobody knows the end of asks for the account too.
	account := AccountNotAsked
	if f.Reference != nil || !f.Open && f.Outcome == string(resourcev2.Unknown) {
		account = AccountHeard
	}
	view := runs.ViewOf(f, h.runNow(ctx, f, account), h.follow.saidOf(f.RunID).pluginSaid(), h.follow.clock.Now())
	return h.withNamed(f, view)
}

// viewSent is the view of a run that was sent a moment ago. The account is what the door found right before the send, so that no page waits for a
// connection that says nothing any more.
func (h *Hub) viewSent(f runs.File) runs.View {
	now := h.runNow(context.Background(), f, AccountNotAsked)
	now.Place, now.Hint, now.Authority = f.Head.Place, f.Hint, f.Head.Target.Authority
	return runs.ViewOf(f, now, h.follow.saidOf(f.RunID).pluginSaid(), h.follow.clock.Now())
}

// plainViewOf is viewOf without the account, which nobody waits for: what needs it is missing until the page reads the run again.
func (h *Hub) plainViewOf(f runs.File) runs.View {
	return h.withNamed(f, runs.ViewOf(f, h.runNow(context.Background(), f, AccountNotAsked), h.follow.saidOf(f.RunID).pluginSaid(), h.follow.clock.Now()))
}

func (h *Hub) withNamed(f runs.File, view runs.View) runs.View {
	h.follow.mu.Lock()
	defer h.follow.mu.Unlock()
	if said := h.follow.named[f.RunID]; said != "" {
		view.Words += ". " + said
	}
	return view
}

func (h *Hub) runNow(ctx context.Context, f runs.File, account RunAccount) runs.Now {
	var now runs.Now
	if h.follow.source != nil {
		now = h.follow.source.RunNow(ctx, f, account)
	}
	now.PluginName = h.PluginName(f.Plugin)
	return now
}

// PluginName is what the host's records call a plugin, or its ID.
func (h *Hub) PluginName(plugin string) string {
	if h.pluginNames != nil {
		if name, shown := apperror.PublicText(h.pluginNames(plugin), subjectLabelRunes); shown {
			return name
		}
	}
	return plugin
}

// rememberRun keeps the input of a run that is about to begin. For it, that of a run that ended is let go first: what an open one still says is
// compared with its input.
func (h *Hub) rememberRun(run string, held *runs.Held) {
	w := &h.follow
	open := map[string]bool{run: true}
	for _, f := range w.files.Runs("") {
		open[f.RunID] = f.Open
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.memories == nil {
		w.memories = map[string]runMemory{}
	}
	w.memories[run] = runMemory{message: "", fields: nil, byHost: false, held: held}
	w.recalled = append(w.recalled, run)
	if len(w.recalled) > maxRunMemories {
		gone := max(slices.IndexFunc(w.recalled, func(one string) bool { return !open[one] }), 0)
		delete(w.memories, w.recalled[gone])
		w.recalled = slices.Delete(w.recalled, gone, gone+1)
	}
}

func (w *runFollow) forget(run string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.memories, run)
	delete(w.named, run)
	delete(w.watches, run)
	delete(w.shown, run)
	delete(w.told, run)
	delete(w.owed, run)
	w.recalled = slices.DeleteFunc(w.recalled, func(one string) bool { return one == run })
}

// pluginSaid is the sentence of the plugin alone.
func (m runMemory) pluginSaid() string {
	if m.byHost {
		return ""
	}
	return m.message
}

func (w *runFollow) saidOf(run string) runMemory {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.memories[run]
}

// say keeps the sentence that came with the outcome of a run, for the page whose person sent the input, for as long as this host runs. No reason is no
// sentence.
func (w *runFollow) say(run string, reason *resourcev2.Reason) {
	if reason == nil {
		reason = &resourcev2.Reason{Code: "", Word: "", Message: "", Fields: nil}
	}
	message, _ := apperror.PublicText(reason.Message, saidRunes) // Without one, the words of the run say what its code says.
	w.mu.Lock()
	defer w.mu.Unlock()
	if memory, ok := w.memories[run]; ok { // Another run is of an earlier host, or of long ago.
		memory.message, memory.fields = message, shownFields(reason.Fields)
		w.memories[run] = memory
	}
}

// saysItself says that what is said of the run from now on is the host's.
func (w *runFollow) saysItself(run string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if memory, ok := w.memories[run]; ok {
		memory.byHost = true
		w.memories[run] = memory
	}
}

// shownFields are the sentences of the fields that a plugin named, cleaned as those of an action are.
func shownFields(fields map[string]string) map[string]string {
	if len(fields) == 0 {
		return nil
	}
	return createProblem(&resourcev2.ResourceOperationError{Code: createInvalidInput, Message: "", Title: "", Suggestions: nil, Fields: fields, Err: nil}).Fields
}

func (w *runFollow) sending(run string, now bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !now {
		delete(w.calling, run)
		return
	}
	if w.calling == nil {
		w.calling = map[string]bool{}
	}
	w.calling[run] = true
}

// within waits for done, and no longer than d.
func (w *runFollow) within(d time.Duration, done <-chan struct{}) {
	late := make(chan struct{})
	stop := w.clock.AfterFunc(d, func() { close(late) })
	defer stop()
	select {
	case <-done:
	case <-late:
	}
}

// sendCreate makes the one send of a run that is saved, and lays the answer into its file. The channel is closed once the file says what
// became of the begin. over is called once, when nothing waits for the answer any more.
func (h *Hub) sendCreate(ctx context.Context, plan CreatePlan, place CreatePlace, pass writegate.Pass, f runs.File, over func()) <-chan struct{} {
	w := &h.follow
	settled := make(chan struct{})
	end := sync.OnceFunc(func() {
		w.sending(f.RunID, false)
		over()
		h.tick() // Before the page is answered: what it does next finds the first look decided.
		close(settled)
	})
	// A stop of ctx ends the call, but over stops ctx too: at the limit below the call is let go first.
	call, cancel := context.WithCancel(context.WithoutCancel(ctx))
	letGo := context.AfterFunc(ctx, cancel)
	var late func() bool
	if f.Lane == runs.LaneWrite {
		// The handler goes on without the call, and a look finds its answer.
		late = w.clock.AfterFunc(createBeginWithin, cancel)
	} else {
		// Nobody can look. The run ends, and an answer that comes later still is taken. No other limit covers this call: one that
		// is let go lasts until the plugin answers, or its connection or process stops.
		late = w.clock.AfterFunc(ExecutionDeadline, func() {
			h.changeRun(f.RunID, func(f *runs.File) {
				if f.Open {
					endUnknown(f, runs.EndedByHost, w.clock.Now())
				}
			})
			letGo()
			end()
		})
	}
	current := w.asking(f.RunID)
	go func() {
		defer cancel()
		answer, err := h.send(call, plan, place, pass, f)
		late()
		h.settleBegin(f, answer, err, current)
		end()
		h.tick()
	}()
	return settled
}

// settleBegin lays the answer to a begin into the file.
func (h *Hub) settleBegin(f runs.File, answer resourcev2.RunAnswer, err error, current func() bool) {
	if err != nil {
		reason := reasonOf(err)
		switch {
		case resourcev2.IsWriteRefused(err):
			var own unsentError
			if errors.As(err, &own) {
				h.follow.saysItself(f.RunID)
				current = func() bool { return true } // Nothing was sent, which stays true whatever came first.
			}
			answer = resourcev2.RunAnswer{Report: nil, Refused: &resourcev2.Refusal{Reason: reason, Asked: true}, Paused: ""}
		case f.Lane == runs.LaneWrite:
			answer = resourcev2.RunAnswer{Report: nil, Refused: nil, Paused: runs.PausedLooking}
		default:
			h.changeRun(f.RunID, func(f *runs.File) {
				if f.Open {
					endUnknown(f, runs.EndedByHost, h.follow.clock.Now())
				}
				if f.Outcome == string(resourcev2.Unknown) {
					f.Code, f.Paths = reason.Code, pathsOf(reason.Fields)
					h.follow.say(f.RunID, &reason)
				}
			})
			h.wroteRun(f.RunID)
			return
		}
	}
	h.layAnswer(f.RunID, answer, current)
}

// reasonOf is what a plugin said with an error. An error of another kind has a class and no sentence.
func reasonOf(err error) resourcev2.Reason {
	reason := resourcev2.Reason{Code: apperror.ForResource(err, "").Code, Word: "", Message: "", Fields: nil}
	var said *resourcev2.ResourceOperationError
	if errors.As(err, &said) {
		reason.Message, reason.Fields = said.Message, said.Fields
	}
	return reason
}

func pathsOf(fields map[string]string) []string {
	return slices.Sorted(maps.Keys(shownFields(fields)))
}

// changeRun changes a run and saves it. A save that fails is logged here and told by the view.
func (h *Hub) changeRun(run string, change func(*runs.File)) runs.File {
	held := h.follow.saidOf(run).held
	f, err := h.follow.files.Change(run, func(f *runs.File) {
		known := f.Reference
		change(f)
		f.StripInput(held)
		f.TakeName(known, held)
	})
	if err != nil && !errors.Is(err, runs.ErrNoRun) {
		h.logRun(context.Background(), "What became of a create could not be saved", f.Plugin, err)
	}
	return f
}

// wroteRun has the lists of a run's type read again.
func (h *Hub) wroteRun(run string) {
	if f, ok := h.follow.files.Run(run); ok && h.follow.source != nil {
		h.follow.source.RunWrote(f)
	}
}

// layAnswer lays an answer into the file of a run and saves it where it says something new. current is asked under the run's lock whether the
// answer still counts. It answers when the plugin wants to be asked again, and whether there was news.
func (h *Hub) layAnswer(run string, answer resourcev2.RunAnswer, current func() bool) (time.Duration, bool) {
	before, ok := h.follow.files.Run(run)
	if !ok {
		return 0, false
	}
	now := h.follow.clock.Now()
	held := h.follow.saidOf(run).held
	answer = withoutInput(before, answer, held)
	probe := before
	again := lay(&probe, answer, now)
	probe.StripInput(held)
	news := !saysSame(probe, before)
	counted := probe.Looks != before.Looks || probe.FirstLook != before.FirstLook
	const heardAnew = 30 * time.Second // The disk is not written for each look that says the same.
	if !news && !counted && time.Duration(probe.Heard-before.Heard)*time.Millisecond < heardAnew {
		current()
		return again, false
	}
	after := h.changeRun(run, func(f *runs.File) {
		if !current() {
			if f.Handle == nil {
				keepHandle(f, answer)
			}
			return
		}
		wasOpen, was := f.Open, f.Outcome
		lay(f, answer, now)
		switch {
		case f.Open:
			h.follow.say(run, nil)
		case wasOpen || was != f.Outcome:
			h.follow.say(run, reasonIn(answer))
		}
	})
	if before.Open && !after.Open || before.Outcome != after.Outcome || before.Effect != after.Effect {
		h.wroteRun(run)
	}
	return again, news
}

// reasonIn is why, in an answer that ends a run.
func reasonIn(answer resourcev2.RunAnswer) *resourcev2.Reason {
	switch {
	case answer.Refused != nil:
		return &answer.Refused.Reason
	case answer.Report != nil && answer.Report.End != nil:
		return answer.Report.End.Reason
	}
	return nil
}

// saysSame says that two states of a run differ at most in how often and when the plugin was heard, which no page and no row shows.
func saysSame(a, b runs.File) bool {
	a.Looks, a.FirstLook, a.Heard = b.Looks, b.FirstLook, b.Heard
	return reflect.DeepEqual(a, b)
}

// withoutInput is an answer with the texts that the file takes. They are cleaned before they are joined: an object whose label holds the input would
// else be a new object at each look.
func withoutInput(f runs.File, answer resourcev2.RunAnswer, held *runs.Held) resourcev2.RunAnswer {
	if answer.Report == nil {
		return answer
	}
	clean := func(facts resourcev2.RunFacts) resourcev2.RunFacts {
		said := f
		said.Objects, said.Warnings, said.Waits, said.Paths, said.Reference = slices.Clone(facts.Objects), facts.Warnings, nil, nil, facts.Reference
		said.StripInput(held)
		facts.Objects, facts.Warnings = said.Objects, said.Warnings
		return facts
	}
	report := *answer.Report
	switch {
	case report.Going != nil:
		going := *report.Going
		going.RunFacts = clean(going.RunFacts)
		report.Going = &going
	case report.End != nil:
		end := *report.End
		end.RunFacts = clean(end.RunFacts)
		report.End = &end
	case report.Cannot != nil:
		cannot := *report.Cannot
		cannot.Seen = clean(resourcev2.RunFacts{Reference: nil, Record: nil, Objects: cannot.Seen, More: 0, Complete: false, Warnings: nil}).Objects
		report.Cannot = &cannot
	}
	answer.Report = &report
	return answer
}

// diskReason is why a file could not be written, in the words of a person.
func diskReason(err error) string {
	const windowsDiskFull = syscall.Errno(112)
	switch {
	case errors.Is(err, syscall.ENOSPC), runtime.GOOS == "windows" && errors.Is(err, windowsDiskFull):
		return "disk full"
	case errors.Is(err, fs.ErrPermission):
		return "no permission"
	}
	return "the write failed"
}
