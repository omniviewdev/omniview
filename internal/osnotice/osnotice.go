// Package osnotice tells of runs through the notifications of the system while Omniview is not in front: of those that a person started and
// that ended badly, and of open questions. It looks at how things stand at each change, and so what is read, answered or cleared in any
// window is taken back.
package osnotice

import (
	"cmp"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// Notice is one notification. It has no text of a plugin.
type Notice struct{ ID, Title, Body string }

// System shows notifications.
type System interface {
	// Allowed says whether the person allowed them. It asks nobody, and answers at once.
	Allowed() bool
	// Show puts a notice up, in the place of the one with its ID. It is to answer within two seconds: a window asks for an end for about ten.
	Show(notice Notice) error
	// Remove takes one back, if it is there.
	Remove(id string)
}

// Runs is where the runs are.
type Runs interface {
	AwayRuns() []activity.AwayRun
	TakeAway(id string) bool
	SettleAway(id string, told bool)
	HoldNotices(since time.Time)
}

// Host is what the notices ask of the application.
type Host struct {
	Runs Runs
	// On is the person's switch.
	On func() bool
	// Front says whether Omniview is the application in front.
	Front func() bool
	// Place is the name of a connection, or empty.
	Place func(plugin, connection string) string
}

const (
	// gather is how long what is new is waited for: more may come with it, and a window may have it read.
	gather = time.Second
	// single ends are up one by one. With more, all are one notice. It counts what comes while it is up: it is put up
	// again after spacing, and then after twice as long each time, up to longest.
	single  = 3
	spacing = 10 * time.Second
	longest = 10 * time.Minute
	// closing is how long the end of the host waits for a system that does not answer.
	closing = time.Second
)

// Notices tells of the runs of a host.
type Notices struct {
	system  System
	host    Host
	changed chan struct{}
	ending  chan struct{}
	ended   chan struct{}
	once    sync.Once

	// What follows is of the one goroutine.

	// told is what each notice that is up tells of: of [manyID] the runs, of any other its run with the question.
	told map[string]map[string]string
	// first is when what is not told yet was seen first.
	first map[string]time.Time
	// many is when the notice of many was put up last, pause how long it stays as it is, and stale says that more ended since.
	many  time.Time
	pause time.Duration
	stale bool
	// since is from when on there is to tell, and zero while there is nothing: what ended before is the windows'.
	since time.Time
}

// New starts to tell. Close ends it.
func New(system System, host Host) *Notices {
	n := &Notices{ //nolint:exhaustruct // The rest is empty at first.
		system: system, host: host, changed: make(chan struct{}, 1), ending: make(chan struct{}), ended: make(chan struct{}),
		told: map[string]map[string]string{}, first: map[string]time.Time{},
	}
	go n.run()
	return n
}

// Changed says that a run, the switch, the permission or the application in front may be another. It does not block.
func (n *Notices) Changed() {
	select {
	case n.changed <- struct{}{}:
	default:
	}
}

// Close takes the questions back, which nobody can answer any more, and leaves the rest.
func (n *Notices) Close() {
	n.once.Do(func() { close(n.ending) })
	select {
	case <-n.ended:
	case <-time.After(closing):
	}
}

func (n *Notices) run() {
	defer close(n.ended)
	again := time.After(0)
	for {
		select {
		case <-n.ending:
			n.host.Runs.HoldNotices(time.Time{})
			for id, runs := range n.told {
				if id != manyID && !isEnd(runs) {
					n.system.Remove(id)
				}
			}
			return
		case <-n.changed:
		case <-again:
		}
		again = nil
		if wait := n.look(time.Now()); wait > 0 {
			again = time.After(wait)
		}
	}
}

// look makes what is told what there is to tell now. It answers when to look again, or 0.
func (n *Notices) look(now time.Time) time.Duration {
	on := n.host.On() && n.system.Allowed()
	quiet := !on || n.host.Front()
	if quiet {
		n.since = time.Time{}
	} else if n.since.IsZero() {
		n.since = now
	}
	n.host.Runs.HoldNotices(n.since)

	var runs map[string]activity.AwayRun
	if !quiet || on && len(n.told) > 0 {
		runs = n.open()
	}
	n.takeBack(runs)
	if quiet {
		clear(n.first)
		return 0
	}
	return n.tellNews(runs, now)
}

func (n *Notices) tellNews(runs map[string]activity.AwayRun, now time.Time) time.Duration {
	var questions, ends []activity.AwayRun
	var wait time.Duration
	for _, run := range runs {
		if !run.News || run.Question != "" && n.told[noticeID(run)][run.ID] == run.Question {
			continue
		}
		key := run.ID + " " + run.Question
		if _, ok := n.first[key]; !ok {
			n.first[key] = now
		}
		if left := n.first[key].Add(gather).Sub(now); left > 0 {
			wait = sooner(wait, left)
		} else if run.Question != "" {
			questions = append(questions, run)
		} else {
			ends = append(ends, run)
		}
	}
	// A window does not ask for long: what follows a refusal is not tried, and is the windows' too.
	answers := true
	for _, run := range questions {
		answers = answers && n.show(word(run, n.host.Place(run.Plugin, run.Connection)), map[string]string{run.ID: run.Question})
		if !answers {
			n.host.Runs.SettleAway(run.ID, false)
		}
	}
	n.tellEnds(ends, runs, now, answers)
	if n.stale {
		if left := n.many.Add(n.pause).Sub(now); left > 0 {
			return sooner(wait, left)
		}
		n.pause = min(n.pause+n.pause, longest)
		n.showMany(runs, now)
	}
	return wait
}

func sooner(a, b time.Duration) time.Duration {
	if a == 0 || b < a {
		return b
	}
	return a
}

func (n *Notices) open() map[string]activity.AwayRun {
	held := n.host.Runs.AwayRuns()
	runs := make(map[string]activity.AwayRun, len(held))
	for _, run := range held {
		runs[run.ID] = run
	}
	return runs
}

// takeBack removes what is not open any more. The notice of many goes with the first of them that a person dealt with: they are back, and
// the bell has the others.
func (n *Notices) takeBack(runs map[string]activity.AwayRun) {
	for id, told := range n.told {
		for run, question := range told {
			if now, ok := runs[run]; !ok || (question == "") != (now.Question == "") {
				n.system.Remove(id)
				delete(n.told, id)
				break
			}
		}
	}
	n.stale = n.stale && n.told[manyID] != nil
	maps.DeleteFunc(n.first, func(key string, _ time.Time) bool {
		run, question, _ := strings.Cut(key, " ")
		now, ok := runs[run]
		return !ok || now.Question != question
	})
}

func (n *Notices) tellEnds(ends []activity.AwayRun, runs map[string]activity.AwayRun, now time.Time, answers bool) {
	ends = slices.DeleteFunc(ends, func(run activity.AwayRun) bool { return !n.host.Runs.TakeAway(run.ID) })
	if len(ends) == 0 {
		return
	}
	slices.SortFunc(ends, func(a, b activity.AwayRun) int {
		return cmp.Or(a.EndedAt.Compare(b.EndedAt), cmp.Compare(a.ID, b.ID))
	})
	if many := n.told[manyID]; many != nil {
		// It counts them once it is put up again, which no window waits for: they are the windows' to tell.
		for _, run := range ends {
			many[run.ID] = ""
			n.host.Runs.SettleAway(run.ID, false)
		}
		n.stale = true
		return
	}
	up := 0
	for _, told := range n.told {
		if isEnd(told) {
			up++
		}
	}
	if answers && up+len(ends) > single {
		n.beginMany(ends, runs, now)
		return
	}
	for _, run := range ends {
		answers = answers && n.show(word(run, n.host.Place(run.Plugin, run.Connection)), map[string]string{run.ID: ""})
		n.host.Runs.SettleAway(run.ID, answers)
	}
}

// beginMany puts one notice up for these ends and for all that are up.
func (n *Notices) beginMany(ends []activity.AwayRun, runs map[string]activity.AwayRun, now time.Time) {
	var singles []string
	all := map[string]string{}
	for id, told := range n.told {
		if isEnd(told) {
			maps.Copy(all, told)
			singles = append(singles, id)
		}
	}
	for _, run := range ends {
		all[run.ID] = ""
	}
	n.told[manyID], n.pause = all, spacing
	isShown := n.showMany(runs, now)
	for _, run := range ends {
		n.host.Runs.SettleAway(run.ID, isShown)
	}
	if !isShown {
		delete(n.told, manyID)
		return
	}
	for _, id := range singles {
		n.system.Remove(id)
		delete(n.told, id)
	}
}

// showMany puts the notice of many up as it is now. Where the system refuses, the one before stands.
func (n *Notices) showMany(runs map[string]activity.AwayRun, now time.Time) bool {
	all := n.told[manyID]
	open := make([]activity.AwayRun, 0, len(all))
	for id := range all {
		open = append(open, runs[id])
	}
	n.many, n.stale = now, false
	return n.show(wordMany(open, n.host.Place), all)
}

func (n *Notices) show(notice Notice, runs map[string]string) bool {
	if err := n.system.Show(notice); err != nil {
		slog.Debug("A notification was not shown", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		return false
	}
	n.told[notice.ID] = runs
	return true
}

func isEnd(told map[string]string) bool {
	for _, question := range told {
		return question == ""
	}
	return false
}
