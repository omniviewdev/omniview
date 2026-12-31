package resource

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The rule of a refusal, for one value: what stands before, what is answered, what stands after.
func TestARefusalStandsUntilItsOwnQuestionIsAnswered(t *testing.T) {
	early, late := time.Unix(1, 0), time.Unix(2, 0)
	old, again := errors.New("old"), forbidden()
	for _, row := range []struct {
		name          string
		held          error
		since, asked  time.Time
		failure, want error
	}{
		{name: "allowed, may be listed", asked: late},
		{name: "allowed, refused", asked: late, failure: again, want: again},
		{name: "allowed, no answer", asked: late, failure: context.DeadlineExceeded},
		{name: "refused, may be listed", held: old, since: early, asked: late},
		{name: "refused, refused again", held: old, since: early, asked: late, failure: again, want: again},
		{name: "refused, no answer", held: old, since: early, asked: late, failure: context.DeadlineExceeded, want: old},
		{name: "refused, busy", held: old, since: early, asked: late, failure: resourcev2.NewError("UNAVAILABLE", "busy"), want: old},
		{name: "refused, answer from before it", held: old, since: late, asked: early, want: old},
	} {
		t.Run(row.name, func(t *testing.T) {
			// The other value is answered the other way, and has no part in it.
			refusals := sourceRefusals{"other": {err: old, since: early}}
			if row.held != nil {
				refusals["it"] = sourceRefusal{err: row.held, since: row.since}
			}
			answer := sourceAnswer{asked: row.asked, dimension: "team", values: []string{"it", "other"}, failures: map[string]error{}}
			if row.failure != nil {
				answer.failures["it"] = row.failure
			}
			require.Equal(t, row.want, refusals.after(answer)["it"].err)
		})
	}
}

type refusalStep struct {
	// say is what the source answers from here on, by team.
	say map[string]error
	// lost says that the question cannot be put at all.
	lost bool
	// does is "refresh", "fails" for a refresh that did not finish, "opens" for a new window, or "reconnects".
	does string
	// reads are the teams that the source is opened for, and nil where it is not opened: what is open answers it.
	reads []string
	rows  []string
	// refused is what the page is told, and denied that it has no list.
	refused []string
	denied  bool
}

// settles answers what the step has the source opened for, checks what the page is told then, and returns the stream that is open.
func (r *audienceRig) settles(t *testing.T, view viewdata.Opened, open scriptedSourceOpen, step refusalStep) scriptedSourceOpen {
	t.Helper()
	opens := r.reads()
	if step.reads == nil {
		require.Empty(t, opens)
		require.Equal(t, step.denied, streamClosed(open), "what is read goes on")
	} else {
		require.Len(t, opens, 1)
		open = opens[0]
		require.Equal(t, teamScope(step.reads...), open.request.Target.Scope)
		answerTeams(open, step.reads...)
		synctest.Wait()
	}
	told, state := r.told(t, view), r.phase(t, view)
	require.Equal(t, step.denied, state == viewdata.PhaseDenied, state)
	require.ElementsMatch(t, step.rows, r.rows(t, view))
	if step.refused == nil {
		require.Nil(t, told.Refused)
	} else {
		require.NotNil(t, told.Refused)
		require.Equal(t, step.refused, told.Refused.Values)
	}
	return open
}

// The states of a list of two teams, from one refresh to the next. No time passes between them: how soon a person asks again makes no difference.
func TestWhatARefreshLeavesOfAList(t *testing.T) {
	both, blue := []string{"blue", "green"}, []string{"blue"}
	green := []string{"green"}
	no, silent, unsupported := forbidden(), context.DeadlineExceeded, resourcev2.NewError("UNSUPPORTED", "no such read")
	greenGone := refusalStep{say: map[string]error{"green": no}, does: "refresh", reads: blue, rows: blue, refused: green}
	allGone := refusalStep{say: map[string]error{"blue": no, "green": no}, does: "refresh", denied: true}
	for name, steps := range map[string][]refusalStep{
		"one refused, then the right is back":     {greenGone, {does: "refresh", reads: both, rows: both}},
		"one refused, then again":                 {greenGone, {say: greenGone.say, does: "refresh", rows: blue, refused: green}},
		"one refused, then no answer for it":      {greenGone, {say: map[string]error{"green": silent}, does: "fails", rows: blue, refused: green}},
		"one refused, then no answer for either":  {greenGone, {say: map[string]error{"blue": silent, "green": silent}, does: "fails", rows: blue, refused: green}},
		"one refused, then it cannot be asked":    {greenGone, {lost: true, does: "fails", rows: blue, refused: green}, {does: "refresh", reads: both, rows: both}},
		"one refused, then the other alone":       {greenGone, {say: map[string]error{"blue": no}, does: "refresh", reads: green, rows: green, refused: blue}},
		"one refused, then all":                   {greenGone, allGone},
		"one refused, then the other, no answer":  {greenGone, {say: map[string]error{"blue": no, "green": silent}, does: "fails", denied: true}},
		"one refused, then another account":       {greenGone, {does: "reconnects", reads: both, rows: both}},
		"one refused, then a new window":          {greenGone, {does: "opens", reads: both, rows: both}},
		"one refused, then a window, no answer":   {greenGone, {say: map[string]error{"green": silent}, does: "opens", rows: blue, refused: green}},
		"one refused, then all in a new window":   {greenGone, {say: allGone.say, does: "opens", denied: true}},
		"all refused, then a new window":          {allGone, {does: "opens", reads: both, rows: both}},
		"all refused, then the right is back":     {allGone, {does: "refresh", reads: both, rows: both}},
		"all refused, then one right is back":     {allGone, greenGone},
		"all refused, then no answer":             {allGone, {say: map[string]error{"blue": silent, "green": silent}, does: "fails", denied: true}},
		"all refused, then it cannot be asked":    {allGone, {lost: true, does: "fails", denied: true}, {does: "refresh", reads: both, rows: both}},
		"all refused, then one right, no answer":  {allGone, {say: map[string]error{"green": silent}, does: "fails", reads: blue, rows: blue, refused: green}},
		"all refused, then another account":       {allGone, {does: "reconnects", reads: both, rows: both}},
		"all refused, then no such question":      {allGone, {say: map[string]error{"blue": unsupported, "green": unsupported}, does: "refresh", reads: both, rows: both}},
		"all refused, then a silent window":       {allGone, {say: map[string]error{"blue": silent, "green": silent}, does: "opens", denied: true}},
		"all refused, then a window, no question": {allGone, {say: map[string]error{"blue": unsupported, "green": unsupported}, does: "opens", reads: both, rows: both}},
		"none refused, then no answer for one":    {{say: map[string]error{"green": silent}, does: "fails", rows: both}},
		"none refused, then one and one silent":   {{say: map[string]error{"blue": silent, "green": no}, does: "fails", reads: blue, rows: blue, refused: green}},
		"none refused, then it cannot be asked":   {{lost: true, does: "fails", rows: both}},
		"none refused, then the plugin cannot do": {{say: map[string]error{"blue": resourcev2.NewError("UNSUPPORTED", ""), "green": resourcev2.NewError("UNSUPPORTED", "")}, does: "fails", rows: both}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog := newBumpableCatalog(t)
				teams, err := teamsCatalog(t.Context(), resourcev2.CatalogRequest{})
				require.NoError(t, err)
				catalog.catalog.Types = teams.Types
				var lost atomic.Bool
				rig, source := newAskedRigOf(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					if lost.Load() {
						return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "no plugin")
					}
					return catalog.get(ctx, request)
				})
				engine := derived.NewEngine(derived.Options{})
				engine.Start()
				rig.ctrl.SetDerived(engine)
				t.Cleanup(func() {
					rig.ctrl.visualDemand.stop()
					engine.Stop()
				})
				_, ctx := rig.window(t)
				view := rig.openTeams(ctx, t, teamScope(both...))
				open := rig.reads()[0]
				answerTeams(open, both...)
				synctest.Wait()
				for i, step := range steps {
					source.say(step.say)
					lost.Store(step.lost)
					switch step.does {
					case "refresh":
						require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID), i)
					case "fails":
						require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID), i)
					case "opens":
						_, window := rig.window(t)
						rig.openTeams(window, t, teamScope(both...))
					default:
						catalog.rebind(t, rig)
					}
					open = rig.settles(t, view, open, step)
					for _, team := range both {
						key, keyErr := resourcev2.AddressKey(inTeam(open.request.Target, team, team).Record.Reference.Address)
						require.NoError(t, keyErr)
						_, held := engine.Held(key)
						require.Equal(t, slices.Contains(step.rows, team), held, "step %d: the derived store holds %s", i, team)
					}
				}
			})
		})
	}
}

// A reader of a part of a list, and a count of it, hear only of their own part.
func TestAPartHearsOnlyOfItsOwnRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view := rig.openTeams(ctx, t, teamScope("blue", "green"))
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()
		part := rig.openTeams(ctx, t, teamScope("blue"))
		require.Empty(t, rig.reads(), "it reads the list that is open")
		time.Sleep(sourceRunRefreshInterval)
		source.say(map[string]error{"green": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		answerTeams(rig.reads()[0], "blue")
		synctest.Wait()

		require.Equal(t, viewdata.CoveragePartial, lastBindingEvent(t, rig, view).State.Coverage)
		require.Nil(t, rig.told(t, part).Refused)
		require.Equal(t, viewdata.CoverageComplete, lastBindingEvent(t, rig, part).State.Coverage)

		count := func(teams ...string) viewdata.TypeCount {
			q := countsQuestion{target: rig.target.Target}
			q.target.Scope = teamScope(teams...)
			row, _ := rig.sessionOf(view).count(q)
			return row
		}
		require.Equal(t, viewdata.CountNoAccess, count("green").Reason)
		require.Nil(t, count("green").Count)
		require.False(t, count("blue").Approximate)
		require.EqualValues(t, 1, *count("blue").Count)
		require.True(t, count("blue", "green").Approximate)

		// One does not answer: that is no failure for who did not ask for it.
		source.say(map[string]error{"green": context.DeadlineExceeded})
		source.take()
		time.Sleep(time.Second)
		pressed := time.Now()
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, part.ViewID))
		require.Equal(t, []string{"blue"}, source.take(), "it asks for its own part")
		require.Empty(t, rig.reads(), "and waits for no other")
		require.Equal(t, []string{"blue"}, rig.rows(t, part))
		require.True(t, pressed.Equal(lastBindingEvent(t, rig, part).State.AsOf))
		require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		for _, open := range rig.reads() {
			answerTeams(open, "blue")
		}
		synctest.Wait()

		// The right is back, and the rows are on their way: nothing is counted as all there is.
		source.say(nil)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		require.Len(t, rig.reads(), 1)
		require.True(t, count("green").Approximate)
		require.True(t, count("blue", "green").Approximate)
	})
}

// A source that keeps one question waiting does not keep the others of a long list, and many slow answers are all taken.
func TestAListOfManyValuesIsAskedInBoundedTime(t *testing.T) {
	teams := make([]string, 200)
	for i := range teams {
		teams[i] = "team-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	for name, row := range map[string]struct {
		each time.Duration
		ok   bool
		most time.Duration
	}{
		"slow":   {each: 250 * time.Millisecond, ok: true, most: 7 * time.Second},
		"silent": {each: time.Hour, ok: false, most: sourceAskLimit + time.Second},
		"drags":  {each: 9 * time.Second, ok: false, most: sourceAskWhole + time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, teamsCatalog)
				var now, most atomic.Int64
				rig.provider.EnumerateFunc = func(ctx context.Context, _ resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
					most.Store(max(most.Load(), now.Add(1)))
					defer now.Add(-1)
					select {
					case <-time.After(row.each):
						return emptySourcePage(), nil
					case <-ctx.Done():
						return resourcev2.SourcePage{}, ctx.Err()
					}
				}
				_, ctx := rig.window(t)
				view := rig.openTeams(ctx, t, teamScope(teams...))
				answerTeams(rig.reads()[0], teams[0])
				synctest.Wait()
				began := time.Now()
				err := rig.ctrl.ViewArm().Refresh(ctx, view.ViewID)
				require.Equal(t, row.ok, err == nil, err)
				require.LessOrEqual(t, time.Since(began), row.most)
				require.LessOrEqual(t, most.Load(), int64(sourceAskParallel))
				if row.ok {
					answerTeams(rig.reads()[0], teams[0]) // It is read again.
					synctest.Wait()
				}
				require.Equal(t, teams[:1], rig.rows(t, view))
			})
		})
	}
}

// An answer to the binding before says nothing of the one after, also where the plugin did not hear that it was canceled.
func TestALateRefusalOfTheAccountBeforeIsNotTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		release := make(chan struct{})
		rig.provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			<-release
			return resourcev2.SourcePage{}, forbidden()
		}
		_, ctx := rig.window(t)
		view, _ := rig.heldList(ctx, t, coverageObservation(rig.target.Target, "a", "first", "1"))
		done := make(chan error, 1)
		go func() { done <- rig.ctrl.ViewArm().Refresh(ctx, view.ViewID) }()
		synctest.Wait()
		catalog.rebind(t, rig)
		opens := rig.reads()
		require.Len(t, opens, 1)
		sourceSend(opens[0].stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "UNAVAILABLE", Message: "down"}})
		synctest.Wait()
		close(release)
		require.NoError(t, <-done)
		synctest.Wait()
		require.Empty(t, rig.sessionOf(view).readFailureCode, "it is read again")
		require.Len(t, rig.reads(), 1)
		require.Empty(t, rig.sessionOf(view).refusals)
	})
}

// What a person presses is asked, however soon after the last answer. Those who press while a question is under way have the next one in common.
func TestARefreshIsNeverAnsweredFromAQuestionBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		_, other := rig.window(t)
		both := []string{"blue", "green"}
		view, second := rig.openTeams(ctx, t, teamScope(both...)), rig.openTeams(other, t, teamScope(both...))
		answerTeams(rig.reads()[0], both...)
		synctest.Wait()

		source.say(map[string]error{"green": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		answerTeams(rig.reads()[0], "blue")
		synctest.Wait()
		for _, page := range []viewdata.Opened{view, second} {
			require.Equal(t, []string{"green"}, rig.told(t, page).Refused.Values)
			require.Equal(t, []string{"blue"}, rig.rows(t, page))
		}

		// The right is back at once.
		source.say(nil)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		require.Equal(t, both, source.take())
		answerTeams(rig.reads()[0], both...)
		synctest.Wait()
		for _, page := range []viewdata.Opened{view, second} {
			require.Nil(t, rig.told(t, page).Refused)
			require.Equal(t, both, rig.rows(t, page))
		}

		source.say(map[string]error{"blue": context.DeadlineExceeded})
		require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		require.Equal(t, both, source.take())

		// Three press while one is asked for.
		hold := make(chan struct{})
		source.hold = hold
		source.say(map[string]error{"blue": forbidden(), "green": forbidden()})
		ends := make(chan error, 4)
		press := func(ctx context.Context, view viewdata.Opened) {
			go func() { ends <- rig.ctrl.ViewArm().Refresh(ctx, view.ViewID) }()
			synctest.Wait()
		}
		press(ctx, view)
		press(ctx, view)
		press(other, second)
		press(other, second)
		close(hold)
		for range 4 {
			require.NoError(t, <-ends)
		}
		synctest.Wait()
		require.Equal(t, []string{"blue", "blue", "green", "green"}, source.take())
		require.EqualValues(t, 4, rig.told(t, view).Answers)
		require.EqualValues(t, 2, rig.told(t, second).Answers)
		require.Equal(t, viewdata.PhaseDenied, rig.phase(t, second))
	})
}

// A window that opens a list of which a part is refused has the other part at once, and the refused part is asked for again.
func TestANewWindowAsksForWhatWasRefusedBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view := rig.openTeams(ctx, t, teamScope("blue", "green"))
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()
		source.say(map[string]error{"green": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		answerTeams(rig.reads()[0], "blue")
		synctest.Wait()

		source.say(map[string]error{"green": context.DeadlineExceeded})
		_, silent := rig.window(t)
		page := rig.openTeams(silent, t, teamScope("blue", "green"))
		synctest.Wait()
		require.Equal(t, []string{"blue", "green"}, source.take())
		require.Empty(t, rig.reads())
		require.Equal(t, []string{"blue"}, rig.rows(t, page))
		require.Equal(t, []string{"green"}, rig.told(t, page).Refused.Values)

		source.say(nil)
		_, later := rig.window(t)
		page = rig.openTeams(later, t, teamScope("blue", "green"))
		synctest.Wait()
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()
		require.Equal(t, []string{"blue", "green"}, rig.rows(t, page))
		require.Nil(t, rig.told(t, page).Refused)
		require.Nil(t, rig.told(t, view).Refused)
	})
}

// The window that asked closes before the answer comes: the answer is for those who wait for it too.
func TestAnAnswerIsKeptWhenItsWindowCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		pages := make([]viewdata.Opened, 3)
		ctxs := make([]context.Context, 3)
		for i := range pages {
			_, ctxs[i] = rig.window(t)
			pages[i] = rig.openTeams(ctxs[i], t, teamScope("blue", "green"))
		}
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()

		var asks atomic.Int64
		first, second := make(chan struct{}), make(chan struct{})
		answer := rig.provider.EnumerateFunc
		rig.provider.EnumerateFunc = func(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if asks.Add(1) <= 2 {
				<-first
				return emptySourcePage(), nil
			}
			<-second
			return answer(ctx, request)
		}
		source.say(map[string]error{"blue": forbidden(), "green": forbidden()})
		ends := make([]chan error, 3)
		for i := range pages {
			ends[i] = make(chan error, 1)
			go func() { ends[i] <- rig.ctrl.ViewArm().Refresh(ctxs[i], pages[i].ViewID) }()
			synctest.Wait()
		}
		close(first)
		synctest.Wait()
		require.NoError(t, rig.ctrl.ViewArm().Close(ctxs[1], pages[1].ViewID))
		synctest.Wait()
		close(second)
		require.NoError(t, <-ends[0])
		require.Error(t, <-ends[1], "its view is gone")
		require.NoError(t, <-ends[2])
		synctest.Wait()
		require.EqualValues(t, 4, asks.Load(), "the second question serves the last two")
		require.Equal(t, viewdata.PhaseDenied, rig.phase(t, pages[2]))
		require.Empty(t, rig.rows(t, pages[2]))
	})
}

// Windows that show the same part and ask while one question is under way have the date of its answer, each of them.
func TestEachReaderOfAPartIsDatedByTheAnswerItShares(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		rig.openTeams(ctx, t, teamScope("blue", "green"))
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()
		type page struct {
			ctx  context.Context
			view viewdata.Opened
		}
		pages := make([]page, 3)
		for i := range pages {
			_, pages[i].ctx = rig.window(t)
			pages[i].view = rig.openTeams(pages[i].ctx, t, teamScope("blue"))
		}
		time.Sleep(time.Hour)
		pressed := time.Now()
		source.hold = make(chan struct{})
		ends := make(chan error, len(pages))
		for _, page := range pages {
			go func() { ends <- rig.ctrl.ViewArm().Refresh(page.ctx, page.view.ViewID) }()
			synctest.Wait()
		}
		close(source.hold)
		for range pages {
			require.NoError(t, <-ends)
		}
		synctest.Wait()
		require.Len(t, source.take(), 2)
		for i, page := range pages {
			require.True(t, pressed.Equal(lastBindingEvent(t, rig, page.view).State.AsOf), i)
		}
	})
}

// A refresh has the source read again. A person who presses while that read is under way is not answered from it: the plugin may serve it from a watch that knows nothing of the right.
func TestAPressIsAskedWhileTheRowsAreReadAgain(t *testing.T) {
	for name, refused := range map[string]bool{"with rows": false, "with none, after a refusal": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, source := newAskedRig(t)
				_, ctx := rig.window(t)
				_, other := rig.window(t)
				view, second := rig.openTeams(ctx, t, teamScope("blue")), rig.openTeams(other, t, teamScope("blue"))
				answerTeams(rig.reads()[0], "blue")
				synctest.Wait()
				if refused {
					source.say(map[string]error{"blue": forbidden()})
					require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
					require.Empty(t, rig.reads())
					source.say(nil)
				}
				require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
				reading := rig.reads()
				require.Len(t, reading, 1)
				source.take()

				source.say(map[string]error{"blue": forbidden()})
				require.NoError(t, rig.ctrl.ViewArm().Refresh(other, second.ViewID))
				require.Equal(t, []string{"blue"}, source.take())
				answerTeams(reading[0], "blue")
				synctest.Wait()
				for _, page := range []viewdata.Opened{view, second} {
					require.Equal(t, viewdata.PhaseDenied, rig.phase(t, page))
					require.Empty(t, rig.rows(t, page))
				}
			})
		})
	}
}

// What the source says of its coverage reaches the reader of a part also where the whole list was in part before and after.
func TestAPartHearsThatItsSourceLostSight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view := rig.openTeams(ctx, t, teamScope("blue", "green"))
		answerTeams(rig.reads()[0], "blue", "green")
		synctest.Wait()
		part := rig.openTeams(ctx, t, teamScope("blue"))
		source.say(map[string]error{"green": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		open := rig.reads()[0]
		answerTeams(open, "blue")
		synctest.Wait()
		for _, claimed := range []string{resourcev2.EnumerationPartial, resourcev2.EnumerationExhausted} {
			coverage := *lastBindingEvent(t, rig, view).Status.Coverage
			coverage.Enumeration = claimed
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &coverage}})
			synctest.Wait()
			require.Equal(t, viewdata.CoveragePartial, lastBindingEvent(t, rig, view).State.Coverage)
			require.Equal(t, claimed, rig.told(t, part).Coverage.Enumeration)
		}
	})
}
