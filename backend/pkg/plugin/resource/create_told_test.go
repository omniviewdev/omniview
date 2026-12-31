package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

func TestTheLookByNameIsOfTheAccountOfTheRun(t *testing.T) {
	const elsewhere, unchecked = "The connection now reaches another account, so nobody can look here.", "Could not check the account."
	for name, c := range map[string]struct {
		then  func(*createPlug)
		later func(*createRig)
		says  string
	}{
		"the same account": {func(*createPlug) {}, func(*createRig) {}, ""},
		"another place":    {func(*createPlug) {}, func(r *createRig) { r.plug.set(func(p *createPlug) { p.place = "account-2" }) }, elsewhere},
		"another hint": {
			func(p *createPlug) { p.noReach, p.hint = true, "one" }, func(r *createRig) { r.plug.set(func(p *createPlug) { p.hint = "two" }) }, elsewhere,
		},
		"a hint that is not said any more": {
			func(p *createPlug) { p.noReach, p.hint = true, "one" }, func(r *createRig) { r.plug.set(func(p *createPlug) { p.hint = "" }) }, unchecked,
		},
		"a system that is not said any more": {
			func(p *createPlug) { p.noReach, p.target = true, "t" }, func(r *createRig) { r.plug.set(func(p *createPlug) { p.target = "" }) }, unchecked,
		},
		"a place that is not said any more": {func(*createPlug) {}, func(r *createRig) { r.plug.set(func(p *createPlug) { p.noReach = true }) }, unchecked},
		"a move that was answered": {func(p *createPlug) { p.noReach, p.target = true, "t" }, func(r *createRig) {
			r.ctrl.noteReplaced(createPlugin, createConn, resourcev2.NewError("RESET_REQUIRED", ""))
			move, _ := r.ctrl.move(createPlugin, createConn)
			require.NoError(r.t, r.ctrl.AcceptConnectionTarget(testInvocationContext(), createPlugin, createConn, move))
		}, elsewhere},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCreateRig(t, c.then)
			r.answers(func() error { return errors.New("lost") })
			run := r.made(r.call(pressOne, "db-1"))
			require.Equal(t, "unknown", run.Outcome)
			require.Contains(t, run.Can, "look")
			c.later(r)
			r.reboot()
			r.connect()
			if c.says == "" {
				require.Contains(t, r.do(run.ID, "look").Words, "No object of this name is there now")
				return
			}
			_, err := r.lane("run-do", map[string]any{"run": run.ID, "do": "look"})
			require.ErrorContains(t, err, c.says)
			view := r.run(run.ID)
			require.NotContains(t, view.Words, "of this name")
			if strings.HasPrefix(name, "another") {
				require.NotContains(t, view.Can, "look")
			}
		})
	}
}

func TestADamagedFileOfMovesProvesNothingOfWhatWasBefore(t *testing.T) {
	r := newCreateRig(t, func(p *createPlug) { p.noReach, p.target = true, "t" })
	before := r.made(r.call(pressOne, "db-1"))
	require.Contains(t, before.Can, "open")
	r.shut()
	store, err := r.state.PluginStore(createPlugin)
	require.NoError(t, err)
	require.NoError(t, store.WriteFile(connectionMovesStoreName, []byte("{"), 0o600))
	r.boot()
	r.connect()
	require.NotContains(t, r.run(before.ID).Can, "open", "the connection can have moved")
	after := r.made(r.call(pressTwo, "db-2"))
	require.Contains(t, after.Can, "open")
	r.reboot()
	r.connect()
	require.NotContains(t, r.run(before.ID).Can, "open")
	require.Contains(t, r.run(after.ID).Can, "open", "from then on it is known again")
}

// otherCatalog is a plugin whose catalog is another one after some reads.
type otherCatalog struct {
	*resourceplugin.Client
	reads  *atomic.Int32
	same   int32
	change func(*resourcev2.ResourceType)
}

func (o otherCatalog) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := o.Client.Catalog(ctx, request)
	if err == nil && o.reads.Add(1) > o.same {
		for i := range catalog.Types {
			o.change(&catalog.Types[i])
		}
	}
	return catalog, err
}

func TestTheQuestionSaysTheFactsOfWhatIsSent(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.person(declined)
	call := r.call(pressOne, "db-1")
	facts, err := json.Marshal(resourcev2.CreateFacts{
		Naming: resourcev2.NamedByEither, Overwrites: resourcev2.Yes, AnswersOnce: resourcev2.No, Effects: resourcev2.NoEffects(),
	})
	require.NoError(t, err)
	r.wrap(func(client *resourceplugin.Client) ResourceProvider {
		return otherCatalog{Client: client, reads: new(atomic.Int32), same: 1, change: func(typ *resourcev2.ResourceType) { typ.Writes[0].Consent = facts }}
	})
	require.Equal(t, "denied", r.create(call).Status)
	require.Equal(t, "destructive", r.question().Effect)
	require.Equal(t, []string{"It can replace an object that exists."}, warningsOf(r.question()))
}

func TestASentenceStandsOnlyUnderItsOutcome(t *testing.T) {
	failed := runEnded(resourcev2.RunEnd{Outcome: resourcev2.Failed, Effect: resourcev2.EffectNone, Reason: &resourcev2.Reason{Code: "INTERNAL", Message: "The quota is used."}})
	t.Run("a later outcome", func(t *testing.T) {
		r := newCreateRig(t, byWrites)
		r.observes(reports(runEnded(resourcev2.RunEnd{
			Outcome: resourcev2.Unknown, Effect: resourcev2.EffectUnknown, Reason: &resourcev2.Reason{Code: "INTERNAL", Message: "We lost contact."},
		})))
		run := r.made(r.call(pressOne, "db-1"))
		require.Equal(t, "We lost contact.", r.do(run.ID, "check").Said)
		r.observes(reports(runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll})))
		after := r.do(run.ID, "check")
		require.Equal(t, "Created", after.Words)
		require.Empty(t, after.Said)
	})
	t.Run("an outcome that stays", func(t *testing.T) {
		r := newCreateRig(t, byWrites)
		run := r.made(r.call(pressOne, "db-1"))
		require.Equal(t, "succeeded", run.Outcome)
		r.replug()
		r.connect()
		r.plug.set(func(p *createPlug) {
			p.observe = func(resourcev2.RunRef) (resourcev2.RunReport, error) { return failed, nil }
		})
		after := r.do(run.ID, "check")
		require.Equal(t, 1, r.plug.seen())
		require.Equal(t, "succeeded", after.Outcome)
		require.Empty(t, after.Said)
	})
	t.Run("an answer that was dropped", func(t *testing.T) {
		r := newCreateRig(t, byWrites)
		looking := holdPlugin(t)
		r.observes(func() (resourcev2.RunReport, error) { looking.wait(); return failed, nil })
		run := r.made(r.call(pressOne, "db-1"))
		looking.firstLook(t)
		r.do(run.ID, "stopChecking")
		looking.release()
		r.still()
		require.Empty(t, r.run(run.ID).Said)
	})
}

func TestAnOverlookedAnswerDoesNotTakeTheHandle(t *testing.T) {
	r := newCreateRig(t, byWrites)
	slow := holdPlugin(t)
	var looks atomic.Int32
	r.observes(func() (resourcev2.RunReport, error) {
		if looks.Add(1) == 1 {
			slow.wait()
			return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("old")}, resourcev2.RunStatus{}), nil
		}
		return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("new")}, resourcev2.RunStatus{Waits: []string{"the disk"}, AgainMS: 3_600_000}), nil
	})
	run := r.made(r.call(pressOne, "db-1"))
	slow.firstLook(t)
	r.do(run.ID, "check")
	handle := func() string { return string(r.file(run.ID).Handle.Data) }
	require.Equal(t, "new", handle())
	slow.release()
	r.still()
	require.Equal(t, "new", handle())
}

func TestAPluginThatForbidsIsNoPersonWhoSaysNo(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "UNAUTHORIZED"} {
		r := newCreateRig(t, func(p *createPlug) {
			p.dryRun = func(resourcev2.MutationRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError(code, "This role cannot make a widget.")
			}
		})
		answer := r.create(r.call(pressOne, "db-1"))
		require.Equal(t, "refused", answer.Status)
		require.Equal(t, code, answer.Code)
		require.Equal(t, "This role cannot make a widget.", answer.Message)
		require.Empty(t, r.questions())
	}
}

func TestAPluginDoesNotWriteTheTitle(t *testing.T) {
	r := newCreateRig(t)
	r.person(declined)
	call := r.call(pressOne, "db-1")
	r.wrap(func(client *resourceplugin.Client) ResourceProvider {
		return otherCatalog{Client: client, reads: new(atomic.Int32), change: func(typ *resourcev2.ResourceType) {
			typ.DisplayName = "Thing\u202e {name} {params.x}" + strings.Repeat(" and more", 100)
		}}
	})
	require.Equal(t, "denied", r.create(call).Status)
	question := r.question()
	require.True(t, strings.HasPrefix(question.Title, "Create Thing {name} {params.x} and more"), question.Title)
	require.True(t, strings.HasSuffix(question.Title, `"db-1"?`), question.Title)
	require.Equal(t, 1, strings.Count(question.Title, "db-1"))
	require.NotContains(t, question.Title, "\u202e")
	require.Less(t, len(question.Title), 200)
	require.NotEmpty(t, question.TitleParts)
	for _, part := range question.TitleParts {
		require.Equal(t, part.Text == "db-1", part.Value, "only the name is drawn as code: %q", part.Text)
	}
}

func TestTheRowOfARunSpellsItsName(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	run := r.made(r.call(pressOne, "db\u202e-1\nDone"))
	row, ok := r.row(run.ID)
	require.True(t, ok)
	for _, text := range []string{row.Presentation.Title, row.Presentation.Message, run.Words} {
		require.NotContains(t, text, "\u202e")
		require.NotContains(t, text, "\n")
	}
}

func TestAnUnreadableFileIsListedAndDismissed(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.made(r.call(pressOne, "db-1"))
	r.shut()
	for path := range r.saved() {
		require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	}
	r.boot()
	r.connect()
	list := func() []string {
		result, err := r.lane("runs", map[string]any{"route": map[string]any{"connection": createConn}, "type": createType})
		require.NoError(t, err)
		var ids []string
		for _, one := range result.Runs {
			require.Equal(t, []string{"dismiss"}, one.Run.Can)
			ids = append(ids, one.Run.ID)
		}
		return ids
	}
	ids := list()
	require.Len(t, ids, 1)
	require.Equal(t, []string{"dismiss"}, r.run(ids[0]).Can)
	dismiss := func(id string) error {
		result, err := r.lane("run-do", map[string]any{"run": id, "do": "dismiss"})
		require.Empty(t, result.Runs)
		return err
	}
	require.NoError(t, dismiss(ids[0]))
	r.mu.Lock()
	require.Contains(t, r.events, actions.RunsChanged{Plugin: createPlugin, Run: ids[0]})
	r.mu.Unlock()
	require.Empty(t, list())
	require.Equal(t, "NOT_FOUND", requireAppError(t, dismiss(strings.Repeat("0", len(ids[0])))).Code)
	r.made(r.call(pressTwo, "db-2"))
	require.Empty(t, warningsOf(r.question()))
}

func TestTheInputOfAnOpenRunIsKept(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.plug.set(func(p *createPlug) {
		p.create = func(_ context.Context, in resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			if in.Name == "db-1" {
				return goesOn(resourcev2.RunStatus{AgainMS: 3_600_000}), nil
			}
			return resourcev2.Stored(createdRecord(resourcev2.ResourceAddress{ID: in.Name})), nil
		}
		p.observe = func(resourcev2.RunRef) (resourcev2.RunReport, error) {
			return goesOn(resourcev2.RunStatus{RunFacts: resourcev2.RunFacts{Warnings: []string{"The password " + createSecret + " is weak."}}}), nil
		}
	})
	open := r.made(r.call(pressOne, "db-1"))
	for i := range 64 {
		r.made(r.call(fmt.Sprintf("press-%026d", i), fmt.Sprintf("more-%d", i)))
	}
	r.do(open.ID, "check")
	require.Positive(t, r.plug.seen())
	require.Empty(t, r.file(open.ID).Warnings)
}

func TestAClearedHistoryStaysCleared(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) {
		p.facts.Effects = []resourcev2.SideEffect{{ID: "snap", Does: "creates", Label: "Snapshot", Costs: resourcev2.Yes}}
	})
	end := runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll})
	r.observes(reports(end))
	done := r.made(r.call(pressOne, "db-1"))
	require.Equal(t, "succeeded", r.do(done.ID, "check").Outcome)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	open := r.made(r.call(pressTwo, "db-2"))
	require.NoError(t, r.activity.ClearHistory())
	gone := func() {
		t.Helper()
		_, ok := r.row(done.ID)
		require.False(t, ok)
		_, ok = r.row(open.ID)
		require.True(t, ok)
	}
	r.observes(reports(end))
	r.do(done.ID, "check") // It says what it said.
	gone()
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	r.reboot()
	gone()
	r.connect()
	r.observes(reports(runEnded(resourcev2.RunEnd{Outcome: resourcev2.Succeeded, Effect: resourcev2.EffectAll, RunFacts: resourcev2.RunFacts{Complete: true, Warnings: []string{"It is small."}}})))
	r.clock.advance(time.Minute)
	require.Equal(t, "succeeded", r.do(open.ID, "check").Outcome)
	// A look of the host that ended at the same time can be the one that tells of both.
	require.Eventually(t, func() bool { row, ok := r.row(open.ID); return ok && row.Task.State == "succeeded" }, eventually, often, "news comes")
}

func TestAPageDoesNotReadARunOfAnAgentOfALaterVersion(t *testing.T) {
	for by, listed := range map[string]int{"person": 1, "agent": 0} {
		r := newCreateRig(t)
		run := r.made(r.call(pressOne, "db-1"))
		r.shut()
		for path, was := range r.saved() {
			later := strings.Replace(strings.Replace(was, `"format":1`, `"format":2`, 1), `"by":"person"`, `"by":"`+by+`"`, 1)
			require.NoError(t, os.WriteFile(path, []byte(later), 0o600))
		}
		r.boot()
		result, err := r.lane("runs", map[string]any{"run": run.ID})
		require.NoError(t, err)
		require.Len(t, result.Runs, listed, by)
	}
}

func TestARemovedConnectionIsNotLookedAtAgain(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(resourcev2.RunReport{Cannot: &resourcev2.CannotReport{Final: true}}))
	run := r.made(r.call(pressOne, "db-1"))
	require.Equal(t, "unknown", r.do(run.ID, "check").Outcome)
	require.Equal(t, runs.EndedByHost, r.file(run.ID).EndedBy)
	require.NoError(t, r.ctrl.RunsRemoved(createPlugin, createConn)())
	r.still() // One that the plugin was asked for before may still answer.
	require.Equal(t, runs.EndedByRemoved, r.file(run.ID).EndedBy)
	require.Equal(t, "Its connection was removed. It may have been created", r.run(run.ID).Words)
	_, looked := r.nextLook()
	require.False(t, looked)
}

// What a damaged file or a removed plugin took is no move that anybody answered.
func TestALookThatCannotTellDoesNotSayThatTheConnectionMoved(t *testing.T) {
	made := func(t *testing.T) (*createRig, string) {
		t.Helper()
		r := newCreateRig(t, func(p *createPlug) { p.noReach, p.target = true, "t" })
		r.answers(func() error { return errors.New("lost") })
		return r, r.made(r.call(pressOne, "db-1")).ID
	}
	refused := func(r *createRig, id string) {
		r.t.Helper()
		_, err := r.lane("run-do", map[string]any{"run": id, "do": "look"})
		require.ErrorContains(r.t, err, "Could not check the account.")
		require.NotContains(r.t, err.Error(), "another account")
	}
	t.Run("a damaged file of moves", func(t *testing.T) {
		r, id := made(t)
		r.shut()
		store, err := r.state.PluginStore(createPlugin)
		require.NoError(t, err)
		require.NoError(t, store.WriteFile(connectionMovesStoreName, []byte("{"), 0o600))
		r.boot()
		r.connect()
		refused(r, id)
	})
	t.Run("a removed plugin", func(t *testing.T) {
		r, id := made(t)
		require.NoError(t, r.ctrl.ForgetRuns(createPlugin))
		require.NotContains(t, r.run(id).Can, "look")
		refused(r, id)
	})
}

func TestAFileOfALaterVersionWarnsOnlyWhatItCanHaveMade(t *testing.T) {
	later := func(t *testing.T, change ...string) *createRig {
		t.Helper()
		r := newCreateRig(t)
		r.made(r.call(pressOne, "db-1"))
		r.shut()
		for path, was := range r.saved() {
			changed := strings.NewReplacer(append([]string{`"format":1`, `"format":2`}, change...)...).Replace(was)
			require.NoError(t, os.WriteFile(path, []byte(changed), 0o600))
		}
		r.boot()
		r.connect()
		return r
	}
	warned := func(r *createRig, press, name string) []string {
		r.person(declined)
		r.create(r.call(press, name))
		return warningsOf(r.question())
	}
	t.Run("another name", func(t *testing.T) { require.Empty(t, warned(later(t), pressTwo, "db-2")) })
	t.Run("its name", func(t *testing.T) {
		require.Equal(t, []string{"The first one can still exist: db-1."}, warned(later(t), pressTwo, "db-1"))
	})
	t.Run("no name", func(t *testing.T) {
		r := later(t, `"name":"db-1"`, `"title":"db-1"`, `"by":"person"`, `"by":"agent"`)
		require.Equal(t, []string{"An earlier write cannot be read. It can have made this object."}, warned(r, pressTwo, "db-2"))
		result, err := r.lane("runs", map[string]any{"route": map[string]any{"connection": createConn}, "type": createType})
		require.NoError(t, err)
		require.Len(t, result.Runs, 1)
		require.Equal(t, []string{"dismiss"}, result.Runs[0].Run.Can)
		_, err = r.lane("run-do", map[string]any{"run": result.Runs[0].Run.ID, "do": "dismiss"})
		require.NoError(t, err)
		require.Empty(t, warned(r, "press-cccccccccccccccccccccccc", "db-3"))
	})
}

func TestOneQuestionForTheAccountServesAWholeList(t *testing.T) {
	r := newCreateRig(t)
	r.answers(func() error { return errors.New("lost") })
	for _, press := range []string{"a", "b", "c"} {
		require.Equal(t, "unknown", r.made(r.call(strings.Repeat(press, 26), press+"-one")).Outcome)
	}
	var asked atomic.Int32
	hanging := holdPlugin(t)
	r.plug.set(func(p *createPlug) {
		p.check = func() error { asked.Add(1); hanging.wait(); return errors.New("nobody answers") }
	})
	list := func() int {
		result, err := r.lane("runs", map[string]any{"route": map[string]any{"connection": createConn}, "type": createType})
		require.NoError(t, err)
		return len(result.Runs)
	}
	listed := make(chan int, 2)
	go func() { listed <- list() }()
	go func() { listed <- list() }()
	<-hanging.reached
	hanging.release()
	require.Equal(t, 3, <-listed)
	require.Equal(t, 3, <-listed)
	require.Equal(t, 3, list())
	require.EqualValues(t, 1, asked.Load(), "that nobody answered is remembered too")
}

func TestTheAnswerOfACreateDoesNotAskForTheAccountAgain(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		var asked atomic.Int32
		r.answers(func() error {
			r.plug.set(func(p *createPlug) { p.check = func() error { asked.Add(1); return errors.New("nobody answers") } })
			return nil
		})
		require.Equal(t, []string{"open", "dismiss"}, r.made(r.call(pressOne, "db-1")).Can)
		require.Zero(t, asked.Load())
	})
}

func TestARunWithALongNameHasARow(t *testing.T) {
	r := newCreateRig(t)
	run := r.made(r.call(pressOne, strings.Repeat("ü", 400)))
	row, ok := r.row(run.ID)
	require.True(t, ok)
	require.LessOrEqual(t, len(row.Presentation.Title), 512)
	require.True(t, strings.HasSuffix(row.Presentation.Title, "ü…"))
}

func TestLooksThatCannotTellSlowDown(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(resourcev2.CannotTell()))
	run := r.made(r.call(pressOne, "db-1"))
	// The first look begins by itself. One more than the five below would end the run.
	r.becomes(run.ID, func(f runs.File) bool { return f.Paused == runs.PausedLooking })
	r.nextLook() // By now windows were told of the first one.
	told := func() int {
		n := 0
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, event := range r.events {
			if event.Run == run.ID {
				n++
			}
		}
		return n
	}
	was := told()
	var waits []time.Duration
	for range 4 {
		waited, looked := r.nextLook()
		require.True(t, looked)
		waits = append(waits, waited)
	}
	for i := 1; i < len(waits); i++ {
		require.Greater(t, waits[i], waits[i-1], "%v", waits)
	}
	r.still()
	require.True(t, r.file(run.ID).Open)
	require.Equal(t, was, told(), "nobody is told of a look that says what the last one said")
}

func TestACreateThatOverwritesIsAskedWhereOneIsThere(t *testing.T) {
	for exists, says := range map[bool]string{
		false: "It can replace an object that exists.", true: "It can replace an object that exists. One of this name is there now.",
	} {
		r := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Overwrites, p.exists = resourcev2.Yes, exists })
		require.Equal(t, "Created", r.made(r.call(pressOne, "db-1")).Words)
		require.Equal(t, []string{says}, warningsOf(r.question()))
	}
}

func TestAnEmptyValueIsNotHidden(t *testing.T) {
	r := newCreateRig(t)
	r.person(declined)
	call := r.call(pressOne, "db-1", func(call createCall) {
		call["object"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"size": {Kind: "string", String: "large-size"}, "note": {Kind: "string"}, "tags": {Kind: "list", List: []resourcev2.Value{}},
			"a/b": {Kind: "map", Map: map[string]resourcev2.Value{"none": {Kind: "map", Map: map[string]resourcev2.Value{}}}},
		}}
	})
	r.wrap(func(client *resourceplugin.Client) ResourceProvider {
		return otherCatalog{Client: client, reads: new(atomic.Int32), change: func(typ *resourcev2.ResourceType) { typ.History = &resourcev2.HistoryPolicy{Sensitive: true} }}
	})
	require.Equal(t, "denied", r.create(call).Status)
	rows := map[string]string{}
	for _, change := range r.question().Context.Changes {
		rows[change.Path] = change.After
	}
	require.Equal(t, `""`, rows["/note"])
	require.Equal(t, "[]", rows["/tags"])
	require.Equal(t, "{}", rows["/a~1b/none"])
	require.Contains(t, rows, "/size")
	require.Empty(t, rows["/size"], "it is hidden")
}

func TestAnEndedRunIsDismissed(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	run := r.made(r.call(pressOne, "db-1"))
	dismiss := func() error {
		_, err := r.lane("run-do", map[string]any{"run": run.ID, "do": "dismiss"})
		return err
	}
	list := func() int {
		result, err := r.lane("runs", map[string]any{"route": map[string]any{"connection": createConn}, "type": createType})
		require.NoError(t, err)
		return len(result.Runs)
	}
	require.ErrorContains(t, dismiss(), "It still goes on.")
	require.Equal(t, 1, list())
	require.Contains(t, r.do(run.ID, "stopChecking").Can, "dismiss")
	require.NoError(t, dismiss())
	require.Zero(t, list())
	require.Equal(t, run.ID, r.run(run.ID).ID)
	r.made(r.call(pressTwo, "db-1"))
	require.Contains(t, warningsOf(r.question())[0], "The first one can still exist: db-1")
}

// waitedContext tells that somebody waits for it.
type waitedContext struct {
	context.Context
	waits chan struct{}
}

func (w waitedContext) Done() <-chan struct{} {
	w.waits <- struct{}{}
	return w.Context.Done()
}

func TestWhatMovedWhileTheAccountWasAskedCounts(t *testing.T) {
	r := newCreateRig(t)
	run := r.made(r.call(pressOne, "db-1"))
	f := r.file(run.ID)
	creates := &r.ctrl.creates
	of, _ := startOf(&r.ctrl.generations, createPlugin, createConn)
	asking := &heardNow{of: of, done: make(chan struct{}), at: time.Now(), known: true, place: "account-1"}
	creates.mu.Lock()
	creates.heard = map[heardPlace]*heardNow{{createPlugin, f.Head.Route}: asking}
	creates.mu.Unlock()
	answered := make(chan runs.Now, 1)
	waiting := waitedContext{Context: t.Context(), waits: make(chan struct{}, 8)}
	go func() { answered <- creates.RunNow(waiting, f, actions.AccountHeard) }()
	<-waiting.waits // It has read the moves once, and waits for the account.
	r.ctrl.targetsMu.Lock()
	r.ctrl.answeredLocked(createPlugin)[createConn] = "another"
	r.ctrl.targetsMu.Unlock()
	close(asking.done)
	now := <-answered
	require.Equal(t, "another", now.Moved)
	require.Equal(t, "account-1", now.Place)
}

func TestStopCheckingDoesNotWaitForTheConnection(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	run := r.made(r.call(pressOne, "db-1"))
	var asked atomic.Int32
	r.plug.set(func(p *createPlug) { p.check = func() error { asked.Add(1); return errors.New("nobody answers") } })
	require.Equal(t, "unknown", r.do(run.ID, "stopChecking").Outcome)
	require.Zero(t, asked.Load())
}

func TestAPluginThatEndsWakesItsRuns(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000})))
	run := r.made(r.call(pressOne, "db-1"))
	require.NotEmpty(t, r.do(run.ID, "check").Words)
	r.still()
	seen := r.plug.seen()
	r.ctrl.PluginGone(createPlugin, true)
	require.Eventually(t, func() bool { return r.plug.seen() > seen }, eventually, often, "its process died: the clock stood still, and the next look was due in an hour")
	r.still()
	require.NoError(t, r.ctrl.OnPluginStop(createPlugin, defaultMeta()))
	r.becomes(run.ID, func(f runs.File) bool { return f.Paused != "" })
	require.NotContains(t, r.run(run.ID).Words, "Creating")
	seen = r.plug.seen()
	r.start()
	r.connect()
	require.Eventually(t, func() bool { return r.plug.seen() > seen && r.file(run.ID).Paused == "" }, eventually, often)
}

func TestTheNameThatTheServerGaveIsInTheActivityAndStays(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Naming = resourcev2.NamedByBackend })
	run := r.made(r.call(pressOne, ""))
	r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
	require.Eventually(t, func() bool { row, ok := r.row(run.ID); return ok && row.Presentation.Title == "Create made" }, eventually, often)
	require.NoError(t, r.files.Forget(createPlugin))
	f := r.file(run.ID)
	require.Nil(t, f.Reference)
	require.Equal(t, "made", f.Called())
	require.Equal(t, "made", r.run(run.ID).Name)
}

// madeAs has the server call each object id.
func (r *createRig) madeAs(id string) {
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return resourcev2.Stored(createdRecord(resourcev2.ResourceAddress{ID: id})), nil
		}
	})
}

func TestANameWithAValueThatTheQuestionHidIsNotKept(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Naming = resourcev2.NamedByBackend })
	r.madeAs("db-" + createSecret)
	hid := r.made(r.call(pressOne, ""))
	r.madeAs("large-size-41") // The question showed "large-size".
	showed := r.made(r.call(pressTwo, ""))
	require.Eventually(t, func() bool {
		row, ok := r.row(showed.ID)
		return ok && row.Presentation.Title == "Create large-size-41"
	}, eventually, often)
	require.Equal(t, "large-size-41", r.run(showed.ID).Name)
	require.Empty(t, r.run(hid.ID).Name)
	require.NotNil(t, r.file(hid.ID).Reference, "it still opens")
	row, ok := r.row(hid.ID)
	require.True(t, ok)
	require.Equal(t, "Create "+createType, row.Presentation.Title)
	// The next look, or one after a restart, has the same reference and brings the name not back.
	for range 2 {
		r.do(hid.ID, "check")
		require.Empty(t, r.run(hid.ID).Name)
		r.shut()
		r.boot()
		r.connect()
	}
}

func TestANameOfTheServerIsSpelledOnce(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Naming = resourcev2.NamedByBackend })
	const id = "a\\b\u202ec"
	r.madeAs(id)
	run := r.made(r.call(pressOne, ""))
	spelled := apperror.SpelledDisplayText(id)
	require.NotEqual(t, spelled, apperror.SpelledDisplayText(spelled), "the name tells the two apart")
	require.Equal(t, spelled, r.run(run.ID).Name)
	require.Eventually(t, func() bool { row, ok := r.row(run.ID); return ok && row.Presentation.Title == "Create "+spelled }, eventually, often)
}

func TestTheWarningOfAnEarlierCreateSaysTheNameOfTheServer(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Naming = resourcev2.NamedByBackend })
	r.observes(func() (resourcev2.RunReport, error) {
		reference := createdRecord(resourcev2.ResourceAddress{ID: "slow-41"}).Reference
		return goesOn(resourcev2.RunStatus{AgainMS: 3_600_000, RunFacts: resourcev2.RunFacts{Reference: &reference}}), nil
	})
	run := r.made(r.call(pressOne, ""))
	r.do(run.ID, "check")
	r.becomes(run.ID, func(f runs.File) bool { return f.Called() == "slow-41" })
	r.person(declined)
	r.create(r.call(pressTwo, ""))
	require.Contains(t, warningsOf(r.question())[0], "The first one can still exist: slow-41")
}

// What a connection said of its account a moment ago is good enough for a button, but not for what is told of an object.
func TestALookForTheNameAsksForTheAccountAnew(t *testing.T) {
	r := newCreateRig(t)
	r.answers(func() error { return errors.New("lost") })
	run := r.made(r.call(pressOne, "db-1"))
	require.Contains(t, r.run(run.ID).Can, "look") // It has asked for the account.
	r.plug.set(func(p *createPlug) { p.place = "account-2" })
	_, err := r.lane("run-do", map[string]any{"run": run.ID, "do": "look"})
	require.ErrorContains(t, err, "another account")
	require.NotContains(t, r.run(run.ID).Words, "of this name")
}

// The connection was on another account a moment ago. The door has read the account since, so no line is drawn from what was heard before.
func TestALineIsNotDrawnFromAnAccountHeardBeforeTheCreate(t *testing.T) {
	r := newCreateRig(t)
	r.answers(func() error { return errors.New("lost") })
	first := r.made(r.call(pressOne, "db-1"))
	r.plug.set(func(p *createPlug) { p.place = "account-2" })
	r.ctrl.creates.mu.Lock()
	r.ctrl.creates.heard = nil
	r.ctrl.creates.mu.Unlock()
	require.NotContains(t, r.run(first.ID).Can, "look")
	r.plug.set(func(p *createPlug) { p.place = "account-1" })
	second := r.made(r.call(pressTwo, "db-2"))
	require.Contains(t, r.run(second.ID).Can, "look")
}

// secretsOfACreate are the values of withSecrets that only the host's own rule of names and shapes finds.
func secretsOfACreate() map[string]string {
	return map[string]string{"token by its shape": "ghp_0123456789abcdefghijklmnopqrstuvwxyz", "nested by its name": "correct-horse-battery"}
}

func withSecrets(call createCall) {
	object := call["object"].(resourcev2.Value) //nolint:errcheck // The rig puts it there.
	object.Map["region"], object.Map["note"] = text("eu-north-1"), text(secretsOfACreate()["token by its shape"])
	object.Map["login"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"user": text("admin-user"), "password": text(secretsOfACreate()["nested by its name"])}}
}

func questionRows(r *createRig) map[string]string {
	rows := map[string]string{}
	for _, change := range r.question().Context.Changes {
		rows[change.Path] = change.After
	}
	return rows
}

// Most plugins resolve no schema. Nothing is marked then, and the host's own rule says what may be secret.
func TestTheQuestionOfAPluginWithoutSchemasShowsWhatIsNoSecret(t *testing.T) {
	bothLanes := map[string][]func(*createPlug){"mutate": nil, "write": {byWrites}}
	for lane, with := range bothLanes {
		t.Run(lane, func(t *testing.T) {
			r := newCreateRig(t, append(with, func(p *createPlug) { p.schemas = schemasNotResolved })...)
			r.made(r.call(pressOne, "db-1", withSecrets))
			rows := questionRows(r)
			require.Equal(t, `"large-size"`, rows["/size"])
			require.Equal(t, `"eu-north-1"`, rows["/region"])
			require.Equal(t, `"admin-user"`, rows["/login/user"])
			for _, path := range []string{"/password", "/note", "/login/password"} {
				require.Contains(t, rows, path)
				require.Empty(t, rows[path], path)
			}
			shown, err := json.Marshal(r.question())
			require.NoError(t, err)
			for name, secret := range secretsOfACreate() {
				require.NotContains(t, string(shown), secret, name)
			}
			require.NotContains(t, string(shown), createSecret)
		})
	}
}

func TestTheQuestionOfAPluginWhoseSchemaCannotBeReadHidesAll(t *testing.T) {
	r := newCreateRig(t, func(p *createPlug) { p.schemas = schemasFail })
	r.made(r.call(pressOne, "db-1", withSecrets))
	rows := questionRows(r)
	require.Contains(t, rows, "/size")
	for path, shown := range rows {
		require.Empty(t, shown, path)
	}
}

// What the question hid is in no file of the run, and in no name that the server gave.
func TestNothingThatTheQuestionHidIsKeptWithoutASchema(t *testing.T) {
	for name, secret := range secretsOfACreate() {
		t.Run(name, func(t *testing.T) {
			r := newCreateRig(t, byWrites, func(p *createPlug) { p.schemas, p.facts.Naming = schemasNotResolved, resourcev2.NamedByBackend })
			facts := resourcev2.RunFacts{Warnings: []string{"It got " + secret + "."}, Objects: []resourcev2.RunObject{{Label: "Login " + secret, Change: "created"}}}
			r.observes(reports(goesOn(resourcev2.RunStatus{AgainMS: 3_600_000, Waits: []string{"for " + secret}, RunFacts: facts})))
			run := r.made(r.call(pressOne, "", withSecrets))
			r.do(run.ID, "check")
			f := r.file(run.ID)
			require.Len(t, f.Objects, 1, "the object is kept, without its text")
			for _, raw := range r.saved() {
				require.NotContains(t, raw, secret)
			}
			r.madeAs("made-of-" + secret)
			named := r.made(r.call(pressTwo, "", withSecrets))
			require.Empty(t, r.file(named.ID).Named)
			r.madeAs("large-size-41")
			shown := r.made(r.call("press-cccccccccccccccccccccccc", "", withSecrets))
			require.Equal(t, "large-size-41", r.file(shown.ID).Named, "the question showed what it is made of")
		})
	}
}
