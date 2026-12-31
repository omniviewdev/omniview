package actions

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// looksAtOnce is how many looks of its own the host has at once at the runs of a connection. A person's is not counted.
	looksAtOnce = 4
	// lookWithin is how long a look may take, a little more than the SDK gives it.
	lookWithin = 35 * time.Second
	// firstLooksIn is what the first looks are spread over after a start and after a sleep.
	firstLooksIn = 10 * time.Second
	// createNoneNamed is what a look by the name says that found nothing. It proves nothing either.
	createNoneNamed = "No object of this name is there now"
)

// runWatch is when a run is looked at. The run's lock is taken before [runFollow.mu], never after it.
type runWatch struct {
	due  time.Time
	wait time.Duration
	busy bool
	// woken says that something came while the run was looked at, which that look may not have seen: another follows at once.
	woken bool
	// stopped says that no look of the host's follows, until a person asks for one: a look that was due when they stopped it would else find it again.
	stopped bool
	// asked counts the looks. heard is the latest one that was answered, and void the latest one whose answer no longer counts.
	asked, heard, void uint64
}

func (w *runFollow) watchOf(run string) *runWatch {
	one := w.watches[run]
	if one == nil {
		if w.watches == nil {
			w.watches = map[string]*runWatch{}
		}
		one = &runWatch{due: w.clock.Now(), wait: firstLookIn, busy: false, woken: false, stopped: false, asked: 0, heard: 0, void: 0}
		w.watches[run] = one
	}
	return one
}

// asking numbers the begin of a run. What it answers says whether the answer still counts: not after a later one was
// answered, and not after a person stopped the checking.
func (w *runFollow) asking(run string) func() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	one := w.watchOf(run)
	one.stopped = false
	return w.numberLocked(one)
}

// numberLocked numbers one question to a plugin about a run, its begin or a look. The caller holds mu.
func (w *runFollow) numberLocked(one *runWatch) func() bool {
	one.asked++
	mine := one.asked
	return func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		if mine < one.heard || mine <= one.void {
			return false
		}
		one.heard = mine
		return true
	}
}

// decidedLook is a look from its decision to the plan of the one that follows it. Its limit runs from the decision, however late its goroutine begins.
type decidedLook struct {
	limited context.Context //nolint:containedctx // The life of the one look, which another goroutine makes.
	current func() bool
	// voided says that a stop or a removal came since the decision.
	voided func() bool
	over   func()
}

// decideLocked decides a look. The caller holds mu, and calls over when the next look is planned.
func (w *runFollow) decideLocked(one *runWatch) decidedLook {
	current := w.numberLocked(one)
	mine := one.asked
	limited, cancel := context.WithCancel(invocation.HostContext(w.ctx))
	stop := w.clock.AfterFunc(lookWithin, cancel)
	return decidedLook{
		limited: limited, current: current,
		voided: func() bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			return mine <= one.void
		},
		over: func() { stop(); cancel() },
	}
}

// tick starts the looks that are due and sets the timer for the next one. It is called whenever a run, a connection or the time changed.
func (h *Hub) tick() {
	w := &h.follow
	if w.files == nil {
		return
	}
	w.ticking.Lock()
	defer w.ticking.Unlock()
	followed := slices.DeleteFunc(w.files.Runs(""), func(f runs.File) bool { return !looksOn(f) })
	slices.SortStableFunc(followed, func(a, b runs.File) int { return cmp.Compare(a.Began, b.Began) })
	h.startLooks(followed)
}

// startLooks is tick for runs that were read a moment ago: a person can have stopped one since.
func (h *Hub) startLooks(followed []runs.File) {
	w := &h.follow
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx == nil || w.ctx.Err() != nil || w.source == nil {
		return
	}
	now := w.clock.Now()
	var next time.Time
	for _, f := range followed {
		one := w.watchOf(f.RunID)
		if one.busy || one.stopped || w.calling[f.RunID] {
			continue
		}
		if one.due.After(now) {
			if next.IsZero() || one.due.Before(next) {
				next = one.due
			}
			continue
		}
		at := connectionOf(f)
		if w.atOnce[at] >= looksAtOnce {
			continue // The end of one of them ticks.
		}
		if w.atOnce == nil {
			w.atOnce = map[string]int{}
		}
		one.busy = true
		w.atOnce[at]++
		decided := w.decideLocked(one)
		w.looks.Go(func() { h.lookByItself(f, decided) })
	}
	if w.timer != nil {
		w.timer()
		w.timer = nil
	}
	if !next.IsZero() {
		w.timer = w.clock.AfterFunc(next.Sub(now), h.tick)
	}
}

func connectionOf(f runs.File) string { return f.Plugin + "\x00" + f.Head.Route.Connection }

func (h *Hub) lookByItself(f runs.File, decided decidedLook) {
	defer decided.over()
	again, news := h.look(f, decided)
	w := &h.follow
	after, _ := w.files.Run(f.RunID)
	w.mu.Lock()
	one, at := w.watchOf(f.RunID), connectionOf(f)
	if w.atOnce[at]--; w.atOnce[at] == 0 {
		delete(w.atOnce, at)
	}
	one.busy = false
	switch {
	case news:
		one.wait = firstLookIn
	default:
		one.wait = min(one.wait+one.wait, longestLookIn)
	}
	in := cmp.Or(again, one.wait)
	if !after.Open && after.Looks > 0 {
		in = firstLookIn << after.Looks
	}
	if one.woken {
		one.woken, one.wait, in = false, firstLookIn, 0
	}
	one.due = w.clock.Now().Add(in)
	w.mu.Unlock()
	h.tick()
}

// look asks the plugin once and lays the answer into the file. It asks nothing where the look was voided before it began: the connection can be removed.
func (h *Hub) look(f runs.File, decided decidedLook) (time.Duration, bool) {
	w := &h.follow
	if decided.voided() {
		return 0, false
	}
	answer, err := w.source.LookAtRun(decided.limited, f)
	if w.ctx.Err() != nil {
		return 0, false // The host quits, which says nothing of the run.
	}
	if err != nil {
		answer = resourcev2.RunAnswer{Report: nil, Refused: nil, Paused: resourcev2.PausedNoContact}
	}
	return h.layAnswer(f.RunID, answer, decided.current)
}

// spreadLooks spreads the looks at all runs that go on, after a start and after a sleep.
func (h *Hub) spreadLooks() {
	w := &h.follow
	followed := slices.DeleteFunc(w.files.Runs(""), func(f runs.File) bool { return !looksOn(f) })
	w.mu.Lock()
	now := w.clock.Now()
	for i, f := range followed {
		one := w.watchOf(f.RunID)
		one.due, one.wait, one.woken = now.Add(firstLooksIn*time.Duration(i)/time.Duration(len(followed))), firstLookIn, one.busy
	}
	w.mu.Unlock()
	h.tick()
}

// RunsAwake is told that the computer woke: how the runs stand is not known until they are looked at.
func (h *Hub) RunsAwake() {
	w := &h.follow
	if w.files == nil {
		return
	}
	for _, f := range w.files.Runs("") {
		w.mu.Lock()
		calling := w.calling[f.RunID]
		w.mu.Unlock()
		if f.Open && f.Lane == runs.LaneWrite && !calling {
			h.changeRun(f.RunID, func(f *runs.File) {
				if f.Open {
					f.Paused = runs.PausedRestart
				}
			})
		}
	}
	h.spreadLooks()
}

// RunsConnection is told that a connection was started, stopped or moved, or with no connection that the plugin ended: its runs are due at once, whatever they waited for, and windows read them again. It
// waits for nothing, so it may be called under any lock.
func (h *Hub) RunsConnection(plugin, connection string) {
	w := &h.follow
	if w.files == nil {
		return
	}
	go func() {
		all := w.files.Runs(plugin)
		w.mu.Lock()
		for _, f := range all {
			if (connection == "" || f.Head.Route.Connection == connection) && looksOn(f) {
				one := w.watchOf(f.RunID)
				one.due, one.wait, one.woken = w.clock.Now(), firstLookIn, one.busy
			}
		}
		w.mu.Unlock()
		w.tell(RunsChanged{Plugin: plugin, Run: "", Connection: connection, Type: ""})
		h.tick()
	}()
}

// RunsRemoved is told that a person deleted a connection. What it answers ends its open runs, of those that had begun by now: a connection that is only
// missing from a list ends nothing.
func (h *Hub) RunsRemoved(plugin, connection string) func() error {
	before := h.follow.clock.Now().UnixMilli()
	return func() error {
		if h.follow.files == nil {
			return nil
		}
		for _, f := range h.follow.files.Runs(plugin) {
			if f.Head.Route.Connection == connection && f.Began <= before {
				h.stopFollowing(f, runs.EndedByRemoved)
			}
		}
		return nil
	}
}

// ForgetRuns ends the open runs of a plugin that a person removed. What finds their work again goes too, and the facts stay.
func (h *Hub) ForgetRuns(plugin string) error {
	if h.follow.files == nil {
		return nil
	}
	for _, f := range h.follow.files.Runs(plugin) {
		h.stopFollowing(f, runs.EndedByRemoved)
	}
	return h.follow.files.Forget(plugin)
}

// stopFollowing ends an open run as not known. With its connection removed, one that ended is not looked at any more either. What is on its way for it no longer counts, but for its handle.
func (h *Hub) stopFollowing(f runs.File, by string) {
	stops := func(f *runs.File) bool {
		return f.Lane == runs.LaneWrite && (f.Open || by == runs.EndedByRemoved && looksOn(*f))
	}
	if !stops(&f) {
		return
	}
	w := &h.follow
	h.changeRun(f.RunID, func(f *runs.File) {
		if !stops(f) {
			return
		}
		w.mu.Lock()
		one := w.watchOf(f.RunID)
		one.void, one.stopped = one.asked, true
		w.mu.Unlock()
		switch {
		case f.Open:
			endUnknown(f, by, w.clock.Now())
		case f.Outcome == string(resourcev2.Unknown) && f.EndedBy == runs.EndedByHost:
			f.EndedBy, f.Code = by, ""
		default: // Its end is the plugin's, and stays. What it left open is looked at no more.
			f.Looks = looksAfterEnd
		}
	})
}

// PageRun is one run as a page lists it.
type PageRun struct {
	Run        runs.View `json:"run"`
	Connection string    `json:"connection"`
	Type       string    `json:"type"`
	PluginName string    `json:"pluginName"`
	// AgainMS is when the words change by themselves.
	AgainMS int `json:"againMs,omitempty"`
}

// PageRunsQuery names one run, or those of a type on a connection.
type PageRunsQuery struct{ Run, Connection, Type string }

func (q PageRunsQuery) takes(run, connection, typ string) bool {
	if q.Run != "" {
		return q.Run == run
	}
	return q.Connection == connection && q.Type == typ
}

// PageRuns are the runs that a page asked for, newest first: those of its plugin that a person began, while their files live. An unknown one is none.
func (h *Hub) PageRuns(ctx context.Context, plugin string, query PageRunsQuery) ([]PageRun, error) {
	if _, err := createCaller(ctx); err != nil {
		return nil, err
	}
	out := []PageRun{}
	if h.follow.files == nil {
		return out, nil
	}
	all := h.follow.files.Runs(plugin)
	slices.SortStableFunc(all, func(a, b runs.File) int { return cmp.Compare(b.Began, a.Began) })
	for _, f := range all {
		if f.By == runs.ByPerson && (!f.Dismissed || query.Run != "") && query.takes(f.RunID, f.Head.Route.Connection, f.Head.Target.Type) {
			out = append(out, h.pageRun(ctx, f))
		}
	}
	// A file that cannot be read does not say what it was of, so it is one of each type of the plugin.
	for _, unread := range h.follow.files.Unread(plugin) {
		if query.Run == "" || query.Run == unread.ID {
			out = append(out, PageRun{Run: runs.ViewOfUnread(unread), Connection: query.Connection, Type: query.Type, PluginName: h.PluginName(plugin), AgainMS: 0})
		}
	}
	for _, newer := range h.follow.files.Newer(plugin) {
		view := runs.ViewOfNewer(newer)
		// One that warns is listed whoever began it, else nobody could end the warning.
		if (newer.By == runs.ByPerson || slices.Contains(view.Can, doDismiss)) && query.takes(view.ID, newer.Connection, newer.Type) {
			out = append(out, PageRun{Run: view, Connection: newer.Connection, Type: newer.Type, PluginName: h.PluginName(plugin), AgainMS: 0})
		}
	}
	return out, nil
}

func (h *Hub) pageRun(ctx context.Context, f runs.File) PageRun {
	return h.pageRunOf(f, h.viewOf(ctx, f))
}

func (h *Hub) pageRunOf(f runs.File, view runs.View) PageRun {
	one := PageRun{Run: view, Connection: f.Head.Route.Connection, Type: f.Head.Target.Type, PluginName: h.PluginName(f.Plugin), AgainMS: 0}
	if f.Open && f.Paused == "" {
		again := time.Second
		if h.follow.clock.Now().Sub(time.UnixMilli(f.Began)) >= time.Minute {
			again = time.Minute
		}
		one.AgainMS = int(again.Milliseconds())
	}
	return one
}

// What a person can do with a run. None of it writes in the backend.
const (
	doCheck        = "check"
	doLook         = "look"
	doStopChecking = "stopChecking"
	doDismiss      = runs.CanDismiss
)

// DismissRun takes away the line of one run of the page's plugin that ended, or of one file that cannot be read, with the warning of it. The file and its
// press stay, and so does the warning of an ended run that can have made something. A page is trusted with it as with the
// other things that are done with a run: a script of the plugin can end its own warning without a press.
func (h *Hub) DismissRun(ctx context.Context, plugin, id string) error {
	if _, err := createCaller(ctx); err != nil {
		return err
	}
	files := h.follow.files
	if files == nil {
		return resourcev2.NewError(actionNotFoundCode, createNoSuchRun)
	}
	if f, ok := files.Run(id); ok && f.By != runs.ByPerson {
		return resourcev2.NewError(actionNotFoundCode, createNoSuchRun)
	}
	err := files.DismissOne(plugin, id)
	switch {
	case errors.Is(err, runs.ErrNoRun):
		return resourcev2.NewError(actionNotFoundCode, createNoSuchRun)
	case errors.Is(err, runs.ErrOpen):
		return resourcev2.NewError(applyConflictCode, createStillOpen)
	}
	h.follow.tell(RunsChanged{Plugin: plugin, Run: id, Connection: "", Type: ""})
	if err != nil {
		h.logRun(ctx, "A line that was dismissed could not be saved", plugin, err)
		return resourcev2.NewError("UNAVAILABLE", "Omniview could not write to its folder: "+diskReason(err)+".")
	}
	return nil
}

// DoRun does one of these for a page, on a run of its own plugin only.
func (h *Hub) DoRun(ctx context.Context, plugin, run, do string) (PageRun, error) {
	if _, err := createCaller(ctx); err != nil {
		return PageRun{}, err
	}
	var f runs.File
	var ok bool
	if h.follow.files != nil {
		f, ok = h.follow.files.Run(run)
	}
	if !ok || f.Plugin != plugin || f.By != runs.ByPerson {
		return PageRun{}, resourcev2.NewError(actionNotFoundCode, createNoSuchRun)
	}
	switch do {
	case doCheck:
		h.lookNow(ctx, f)
	case doLook:
		if err := h.lookForNamed(ctx, f); err != nil {
			return PageRun{}, err
		}
	case doStopChecking:
		h.stopFollowing(f, runs.EndedByPerson)
		// The person wants to wait no longer, so neither does the answer.
		f, _ = h.follow.files.Run(run)
		return h.pageRunOf(f, h.plainViewOf(f)), nil
	default:
		return PageRun{}, invalidApply("A run can be checked, looked for or no longer checked.")
	}
	f, _ = h.follow.files.Run(run)
	return h.pageRun(ctx, f), nil
}

// lookNow is a look that a person asked for: it waits for none of the host's.
func (h *Hub) lookNow(ctx context.Context, f runs.File) {
	w := &h.follow
	if f.Lane != runs.LaneWrite || !w.running() || w.source == nil {
		return
	}
	done := make(chan struct{})
	w.mu.Lock()
	one := w.watchOf(f.RunID)
	one.stopped = false
	decided := w.decideLocked(one) // Now, so that a stop that follows voids it.
	w.mu.Unlock()
	w.looks.Go(func() {
		defer close(done)
		defer decided.over()
		h.look(f, decided)
		h.tick() // It can have opened the run again.
	})
	select {
	case <-done:
	case <-ctx.Done(): // The look goes on, and its answer is shown.
	}
}

// reachesRun refuses a look by the name where the connection does not reach what the run was sent to, or nobody can tell and something was known then: the
// answer would be about another account. One that is not connected says so itself.
func reachesRun(f runs.File, now runs.Now) error {
	proof := runs.Same(f, now)
	switch {
	case !now.Up && !now.Moving, proof == runs.SameAccount:
		return nil
	case proof == runs.Another, now.Moving, movedSince(f, now):
		return resourcev2.NewError(actionResetRequired, createLooksElsewhere)
	case runs.Lost(f, now):
		return resourcev2.NewError("UNAVAILABLE", createLookUnchecked)
	}
	return nil
}

// movedSince says that a person answered a move of the connection after the run began. What a removed plugin, a damaged file or a full disk took is no
// answer.
func movedSince(f runs.File, now runs.Now) bool {
	return f.Moved != now.Moved && now.Moved != "" && now.Moved != runs.MovedUnsaved && !strings.HasPrefix(now.Moved, RunMovesLost) &&
		f.Moved != runs.MovedUnsaved && !f.Forgotten()
}

// lookForNamed reads the name that the run was given. That an object has it does not say that this run made it, so what was found is told beside the run for
// as long as this host runs, and is not in its file.
func (h *Hub) lookForNamed(ctx context.Context, f runs.File) error {
	if f.Head.Name == "" || h.follow.source == nil {
		h.lookNow(ctx, f)
		return nil
	}
	now := h.runNow(ctx, f, AccountHeard)
	if err := reachesRun(f, now); err != nil {
		return err
	}
	found, err := h.follow.source.FindNamed(ctx, f)
	if err != nil {
		return err
	}
	// What was heard before the read can be of a moment ago, and the account can have changed since.
	after := h.runNow(ctx, f, AccountAnew)
	switch {
	case after.Moving, after.Moved != now.Moved, after.System != now.System:
		return resourcev2.NewError(actionResetRequired, createLooksElsewhere) // It moved while it was read.
	case !after.Up:
		return resourcev2.NewError("UNAVAILABLE", createLookUnchecked)
	}
	if err = reachesRun(f, after); err != nil {
		return err
	}
	said := createNoneNamed
	if found != nil {
		said = runs.WordsSameName
	}
	w := &h.follow
	w.mu.Lock()
	if w.named == nil {
		w.named = map[string]string{}
	}
	w.named[f.RunID] = said
	w.mu.Unlock()
	w.tell(RunsChanged{Plugin: f.Plugin, Run: f.RunID, Connection: f.Head.Route.Connection, Type: f.Head.Target.Type})
	return nil
}
