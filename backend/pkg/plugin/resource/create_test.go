package resource

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// bothLanes runs a test for a plugin that declares nothing of its create, and for one that does.
func bothLanes(t *testing.T, test func(t *testing.T, r *createRig)) {
	t.Helper()
	t.Run("mutate", func(t *testing.T) { test(t, newCreateRig(t)) })
	t.Run("write", func(t *testing.T) { test(t, newCreateRig(t, byWrites)) })
}

// answers has the plugin answer the begin of either lane.
func (r *createRig) answers(answer func() error) {
	r.plug.set(func(p *createPlug) {
		p.mutate = func(_ context.Context, in resourcev2.MutationRequest) (resourcev2.Record, error) {
			return createdRecord(in.Reference.Address), answer()
		}
		p.create = func(_ context.Context, in resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return resourcev2.Stored(createdRecord(resourcev2.ResourceAddress{ID: in.Name})), answer()
		}
	})
}

func TestCreateSavesBeforeItSends(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		var during map[string]string
		r.answers(func() error { during = r.saved(); return nil })
		run := r.made(r.call(pressOne, "db-1"))
		require.Len(t, during, 1, "the plugin finds the file while it works")
		for _, saved := range during {
			require.Contains(t, saved, `"open":true`)
			require.Contains(t, saved, run.ID)
		}
		require.Equal(t, "Created", run.Words)
		require.Equal(t, []string{"open", "dismiss"}, run.Can)
		require.Equal(t, 1, r.plug.sends())
	})
}

func TestCreateKilledBeforeAndAfterTheSend(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		working := holdPlugin(t)
		r.answers(func() error { working.wait(); return errors.New("the process is gone") })
		answered := make(chan actions.CreateAnswer, 1)
		call := r.call(pressOne, "db-1")
		go func() { answered <- r.create(call) }()
		<-working.reached
		r.clock.advance(5 * time.Second)
		run := (<-answered).Run
		require.NotNil(t, run)
		require.True(t, run.Open)
		// The file is what a kill leaves. Another host starts on a copy of it.
		killed := r.saved()
		require.Len(t, killed, 1)
		working.release()
		r.becomes(run.ID, func(f runs.File) bool { return !f.Open || f.Paused != "" })
		r.shut()
		for path, raw := range killed {
			require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
		}
		r.boot()
		r.connect()
		again := r.made(call)
		require.Equal(t, run.ID, again.ID)
		require.Equal(t, 1, r.plug.sends(), "nothing is sent twice")
		if r.file(run.ID).Lane == runs.LaneMutate {
			require.Equal(t, "Omniview was closed. It may have been created", again.Words)
		} else {
			require.True(t, again.Open)
			require.Eventually(t, func() bool { return r.run(run.ID).Words == "Checking if it was created" }, eventually, often)
		}
	})
}

func TestTheSamePressIsTheSameRun(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		call := r.call(pressOne, "db-1")
		asking := holdPlugin(t)
		r.person(func(context.Context, access.Confirmation) (bool, error) { asking.wait(); return true, nil })
		var both sync.WaitGroup
		var ids [2]string
		both.Go(func() { ids[0] = r.made(call).ID })
		<-asking.reached
		both.Go(func() { ids[1] = r.made(call).ID })
		asking.release()
		both.Wait()
		require.Equal(t, ids[0], ids[1])
		require.Len(t, r.questions(), 1)
		r.reboot()
		require.Equal(t, ids[0], r.made(call).ID, "also while the connection is down")
		require.Len(t, r.questions(), 1)
		require.Equal(t, 1, r.plug.sends())
	})
}

func TestCreateIsAlwaysAsked(t *testing.T) {
	r := newCreateRig(t)
	for i, press := range []string{"a", "b", "c", "d", "e", "f", "g"} { // Within the burst limit of a page, and beyond it.
		r.made(r.call(strings.Repeat(press, 26), press+"-one"))
		require.Len(t, r.questions(), i+1)
	}
	// The window's own yes to a call waives nothing.
	encoded, err := json.Marshal(r.call(pressOne, "approved"))
	require.NoError(t, err)
	_, err = r.service.RunApproved(r.window, createPlugin, "create", string(encoded), "")
	require.NoError(t, err)
	require.Len(t, r.questions(), 8)
	// Nor does a saved rule of an agent.
	facts := actions.AgentOperationFacts{Class: actions.AgentHostTool, RawMutation: true, MutationVerb: resourcev2.VerbCreate}
	tool := actions.AgentToolPolicy{Name: "create", Class: actions.AgentHostTool}
	require.True(t, tool.Confirm(facts.Policy(), new(false), new(false)))
}

func TestAWindowCannotCreateByMutate(t *testing.T) {
	r := newCreateRig(t)
	target := admittedReadTarget(t, r.ctrl, createPlugin, createConn, createType).Target
	request := resourcev2.MutationRequest{Route: target.Route, Operation: resourcev2.VerbCreate, Input: resourcev2.Value{Kind: "null"}}
	request.Reference.Address = resourcev2.ResourceAddress{
		Provider: target.Provider, Authority: target.Authority, Type: createType, ID: "db-1", Scope: []resourcev2.ScopeEntry{{Dimension: "area", Value: "north"}},
	}
	_, err := r.ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), createPlugin, request)
	require.ErrorContains(t, err, "Use the create of the page.")
	require.Zero(t, r.plug.sends())
}

func TestADeclinedOrGatedCreateLeavesNoRun(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		r.person(declined)
		require.Equal(t, "denied", r.create(r.call(pressOne, "db-1")).Status)
		paused := r.create(r.call(pressOne, "db-1"))
		require.Equal(t, "PAUSED", paused.Code)
		require.Positive(t, paused.RetryAfterSeconds)
		r.person(nil)
		r.ctrl.WriteGate().Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { return writegate.Refuse("It is protected.") }))
		gated := r.create(r.call(pressTwo, "db-2"))
		require.Equal(t, "refused", gated.Status)
		require.Contains(t, gated.Message, "It is protected.")
		require.Empty(t, r.saved())
		require.Empty(t, r.activity.Snapshot().Records)
		require.Zero(t, r.plug.sends())
		// The gate opens, and the same press is asked again.
		r.ctrl.WriteGate().Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { return nil }))
		require.Equal(t, "Created", r.made(r.call(pressTwo, "db-2")).Words)
	})
}

func TestAPressWithOtherContentIsRefused(t *testing.T) {
	r := newCreateRig(t)
	r.answers(func() error { return errors.New("lost") })
	first := r.made(r.call(pressOne, "db-1"))
	other := func(call createCall) {
		call["object"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
	}
	for name, call := range map[string]createCall{
		"another object": r.call(pressOne, "db-1", other), "another name": r.call(pressOne, "db-2"),
	} {
		answer := r.create(call)
		require.Equal(t, "refused", answer.Status, name)
		require.Equal(t, actions.PressUsed, answer.Code, name)
		require.Equal(t, "Already used for db-1. Nothing more was sent.", answer.Message, name)
		require.Equal(t, first.ID, answer.Run.ID, name)
	}
	require.Len(t, r.questions(), 1)
	// The next question warns of the first one, by the run that the page names.
	r.answers(func() error { return nil })
	r.made(r.call(pressTwo, "db-2", func(call createCall) { call["after"] = first.ID }))
	require.Contains(t, warningsOf(r.question())[0], "The first one can still exist: db-1")
	// With another key, what the press was used for cannot be told: it counts as used.
	r.shut()
	require.NoError(t, r.state.RootDir().Remove("runs.key"))
	r.boot()
	r.connect()
	require.Equal(t, actions.PressUsed, r.create(r.call(pressOne, "db-1")).Code)
	require.Equal(t, 2, r.plug.sends())
}

func warningsOf(question access.Confirmation) []string {
	var out []string
	for _, fact := range question.Facts {
		if fact.Label == "Warning" {
			for _, value := range fact.Values {
				out = append(out, value.Text)
			}
		}
	}
	return out
}

func TestAPressOfAnUnreadableFileIsNotSentAgain(t *testing.T) {
	for name, words := range map[string]string{
		"broken JSON": "Omniview cannot read what became of this.", "a later format": "Already used, by a newer Omniview. Nothing more was sent.",
	} {
		t.Run(name, func(t *testing.T) {
			r := newCreateRig(t)
			call := r.call(pressOne, "db-1")
			r.made(call)
			r.shut()
			for path, was := range r.saved() {
				text := "{"
				if name == "a later format" {
					text = strings.Replace(was, `"format":1`, `"format":2`, 1)
				}
				require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
			}
			left := r.saved()
			r.boot()
			r.connect()
			answer := r.create(call)
			require.Equal(t, "refused", answer.Status)
			require.Equal(t, actions.PressUsed, answer.Code)
			require.Equal(t, words, answer.Message)
			require.Equal(t, left, r.saved(), "nobody touches it")
			require.Equal(t, 1, r.plug.sends())
			require.Len(t, r.questions(), 1)
		})
	}
	t.Run("a closed folder", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires unprivileged Unix directory permissions")
		}
		r := newCreateRig(t)
		call := r.call(pressOne, "db-1")
		r.made(call)
		r.shut()
		folder := filepath.Join(r.state.Root(), "runs")
		require.NoError(t, os.Chmod(folder, 0))
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		files, err := runs.Open(r.state.RootDir())
		require.Error(t, err)
		ctrl, _ := newTestControllerWithEmitter(t)
		t.Cleanup(ctrl.FollowRuns(files, nil, nil))
		answer, err := ctrl.RunCreate(applyWindow(t), createPlugin, actions.CreateRequest{Press: pressOne})
		require.NoError(t, err)
		require.Equal(t, "refused", answer.Status)
		require.Contains(t, answer.Message, "creates nothing")
	})
}

func TestAnUnreadableFileWarnsTheNextQuestion(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.made(r.call(pressOne, "db-1"))
	r.shut()
	for path := range r.saved() {
		require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	}
	r.boot()
	r.connect()
	require.Equal(t, actions.PressUsed, r.create(r.call(pressOne, "db-1")).Code)
	r.made(r.call(pressTwo, "")) // The backend names it.
	require.Equal(t, []string{"An earlier write cannot be read. It can have made this object."}, warningsOf(r.question()))
}

func TestARefusalStaysItsDay(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		r.answers(func() error {
			return resourcev2.Refuse("INVALID_INPUT", "The size is not known.", map[string]string{"/size": "Choose another."})
		})
		call := r.call(pressOne, "db-1")
		first := r.create(call)
		require.Equal(t, "refused", first.Status)
		require.Equal(t, "The size is not known.", first.Message)
		require.Equal(t, map[string]string{"/size": "Choose another."}, first.Fields)
		require.Equal(t, first, r.create(call))
		r.reboot()
		after := r.create(call)
		require.Equal(t, "refused", after.Status)
		require.Equal(t, first.Code, after.Code)
		require.NotEmpty(t, after.Message)
		require.NotContains(t, after.Message, "size", "the sentence of the plugin is in no file")
		require.Equal(t, 1, r.plug.sends())
	})
}

func TestAFailedSaveLeavesNoFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires unprivileged Unix directory permissions")
	}
	bothLanes(t, func(t *testing.T, r *createRig) {
		r.made(r.call(pressOne, "db-1")) // It makes the folder.
		var folder string
		for path := range r.saved() {
			folder = filepath.Dir(path)
		}
		require.NoError(t, os.Chmod(folder, 0o500))
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		answer := r.create(r.call(pressTwo, "db-2"))
		require.Equal(t, "refused", answer.Status)
		require.Equal(t, "Omniview could not write to its folder: no permission. Nothing was sent.", answer.Message)
		require.NoError(t, os.Chmod(folder, 0o700))
		require.Len(t, r.saved(), 1)
		require.Equal(t, 1, r.plug.sends())
		require.Equal(t, "Created", r.made(r.call(pressTwo, "db-2")).Words, "the same press is asked again")
	})
}

func TestTheReferenceOpensAfterARestart(t *testing.T) {
	type side struct{ place, hint, target string }
	for _, test := range []struct {
		name        string
		then, now   side
		noReach     bool
		opens, move bool
	}{
		{name: "the place is known and the same", then: side{place: "one"}, now: side{place: "one"}, opens: true},
		{name: "another place with the same system", then: side{place: "one", target: "t"}, now: side{place: "two", target: "t"}},
		{name: "the hint is the same", then: side{hint: "h"}, now: side{hint: "h"}, noReach: true, opens: true},
		{name: "another hint", then: side{hint: "h"}, now: side{hint: "i"}, noReach: true},
		{name: "the hint was known then", then: side{hint: "h", target: "t"}, now: side{target: "t"}, noReach: true},
		{name: "the hint is known now", then: side{target: "t"}, now: side{hint: "h", target: "t"}, noReach: true},
		{name: "the system is the same", then: side{target: "t"}, now: side{target: "t"}, noReach: true, opens: true},
		{name: "a system whose move a person accepted", then: side{target: "t"}, now: side{target: "t"}, noReach: true, move: true},
		{name: "nothing was ever known", noReach: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			set := func(s side) func(*createPlug) {
				return func(p *createPlug) { p.place, p.hint, p.target = s.place, s.hint, s.target }
			}
			r := newCreateRig(t, func(p *createPlug) { p.noReach = test.noReach }, set(test.then))
			run := r.made(r.call(pressOne, "db-1"))
			require.Contains(t, run.Can, "open", "before the restart the authority is today's, or the account is proven")
			r.shut()
			r.plug.set(set(test.now))
			r.boot()
			if test.move {
				r.connect()
				r.ctrl.noteReplaced(createPlugin, createConn, resourcev2.NewError("RESET_REQUIRED", ""))
				move, waits := r.ctrl.move(createPlugin, createConn)
				require.True(t, waits)
				require.Equal(t, []string{"dismiss"}, r.run(run.ID).Can, "a move waits")
				require.NoError(t, r.ctrl.AcceptConnectionTarget(testInvocationContext(), createPlugin, createConn, move))
			}
			if move, waits := r.ctrl.move(createPlugin, createConn); waits {
				require.NoError(t, r.ctrl.AcceptConnectionTarget(testInvocationContext(), createPlugin, createConn, move))
			}
			require.Nil(t, r.run(run.ID).Reference, "the connection is down")
			r.connect()
			after := r.run(run.ID)
			require.Equal(t, "Created", after.Words, "the words stay")
			if !test.opens {
				require.Nil(t, after.Reference)
				require.NotContains(t, after.Can, "open")
				return
			}
			require.Contains(t, after.Can, "open")
			today := admittedReadTarget(t, r.ctrl, createPlugin, createConn, createType).Target.Authority
			require.Equal(t, today, after.Reference.Address.Authority)
		})
	}
}

func TestTheAccountMovesUnderTheQuestion(t *testing.T) {
	for name, move := range map[string]func(*createPlug){
		"place": func(p *createPlug) { p.place = "account-2" }, "hint": func(p *createPlug) { p.hint = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			bothLanes(t, func(t *testing.T, r *createRig) {
				r.person(func(context.Context, access.Confirmation) (bool, error) { r.plug.set(move); return true, nil })
				answer := r.create(r.call(pressOne, "db-1"))
				require.Equal(t, "refused", answer.Status)
				require.Equal(t, "The connection now reaches another account. Nothing was sent.", answer.Message)
				require.Zero(t, r.plug.sends())
				require.Empty(t, r.saved())
			})
		})
	}
	t.Run("system", func(t *testing.T) {
		r := newCreateRig(t, func(p *createPlug) { p.target = "one" })
		r.person(func(context.Context, access.Confirmation) (bool, error) {
			r.plug.set(func(p *createPlug) { p.target = "two" })
			_, _ = r.ctrl.LoadConnections(testInvocationContext(), createPlugin)
			return true, nil
		})
		require.NotEqual(t, "run", r.create(r.call(pressOne, "db-1")).Status)
		require.Zero(t, r.plug.sends())
	})
	t.Run("cannot be read now", func(t *testing.T) {
		r := newCreateRig(t)
		r.person(func(context.Context, access.Confirmation) (bool, error) {
			r.plug.set(func(p *createPlug) { p.placeErr = errors.New("gone") })
			return true, nil
		})
		require.Equal(t, "Could not check the account. Nothing was sent.", r.create(r.call(pressOne, "db-1")).Message)
	})
	t.Run("could not be read before", func(t *testing.T) {
		r := newCreateRig(t, func(p *createPlug) { p.placeErr = errors.New("gone") })
		require.Equal(t, "Could not check the account. Nothing was sent.", r.create(r.call(pressOne, "db-1")).Message)
		require.Empty(t, r.questions())
	})
	t.Run("the plugin died", func(t *testing.T) {
		r := newCreateRig(t)
		r.person(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			_ = r.ctrl.OnPluginShutdown(createPlugin, defaultMeta())
			<-ctx.Done()
			return false, ctx.Err()
		})
		answer := r.create(r.call(pressOne, "db-1"))
		require.Equal(t, "refused", answer.Status)
		require.Equal(t, "The plugin stopped. Nothing was sent.", answer.Message)
	})
}

func TestASlowMutateEnds(t *testing.T) {
	r := newCreateRig(t)
	working := holdPlugin(t)
	r.answers(func() error { working.wait(); return nil })
	answered := make(chan runs.View, 1)
	call := r.call(pressOne, "db-1")
	go func() { answered <- r.made(call) }()
	<-working.reached
	r.clock.advance(5 * time.Second)
	run := <-answered
	require.Equal(t, "Creating db-1, 5 s", run.Words)
	r.clock.advance(10*time.Minute - 6*time.Second)
	require.True(t, r.file(run.ID).Open, "one second before the limit")
	r.clock.advance(time.Second)
	r.becomes(run.ID, func(f runs.File) bool { return f.Outcome == "unknown" })
	require.Equal(t, "Not known if it was created", r.run(run.ID).Words)
	require.Contains(t, r.run(run.ID).Can, "look")
	working.release()
	r.becomes(run.ID, func(f runs.File) bool { return f.Outcome == "succeeded" })
	require.Equal(t, "Created", r.run(run.ID).Words)
	require.Zero(t, r.plug.seen(), "the observer never sees such a run")
}

func TestAPageFindsItsRunsAfterARestart(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		one, two := r.made(r.call(pressOne, "db-1")), r.made(r.call(pressTwo, "db-2"))
		r.reboot()
		ask := map[string]any{"route": map[string]any{"connection": createConn}, "type": createType}
		result, err := r.lane("runs", ask)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{one.ID, two.ID}, []string{result.Runs[0].Run.ID, result.Runs[1].Run.ID})
		require.Equal(t, "Widgets", result.Runs[0].PluginName)
		require.Equal(t, createConn, result.Runs[0].Connection)
		// None of another plugin.
		encoded, _ := json.Marshal(ask)
		result, err = r.service.Run(r.window, "p2", "runs", string(encoded))
		require.NoError(t, err)
		require.Empty(t, result.Runs)
	})
}

func TestAButtonActsOnlyOnItsOwnRun(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("job")}, resourcev2.RunStatus{AgainMS: 3_600_000}), nil
		}
	})
	run := r.made(r.call(pressOne, "db-1"))
	encoded, err := json.Marshal(map[string]any{"run": run.ID, "do": "stopChecking"})
	require.NoError(t, err)
	_, err = r.service.Run(r.window, "p2", "run-do", string(encoded))
	require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)
	require.True(t, r.file(run.ID).Open)
	require.False(t, r.do(run.ID, "stopChecking").Open)
}

func TestActivitySaysWhatTheRunSays(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		working := holdPlugin(t)
		r.answers(func() error { working.wait(); return nil })
		answered := make(chan runs.View, 1)
		call := r.call(pressOne, "db-1")
		go func() { answered <- r.made(call) }()
		<-working.reached
		r.clock.advance(5 * time.Second)
		run := <-answered
		row, ok := r.row(run.ID)
		require.True(t, ok)
		require.Equal(t, "running", row.Task.State)
		require.Contains(t, row.Presentation.Message, "Creating db-1")
		working.release()
		r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
		says := func() {
			t.Helper()
			require.Eventually(t, func() bool {
				row, ok = r.row(run.ID)
				return ok && row.Task.State == "succeeded" && row.Presentation.Message == r.run(run.ID).Words
			}, eventually, often)
			require.Equal(t, "Create db-1", row.Presentation.Title)
		}
		says()
		r.reboot()
		says()
		// A row that was lost is the same one again.
		r.shut()
		require.NoError(t, r.state.RootDir().Remove("activity-history.json"))
		r.boot()
		says()
	})
}

// A row of a run that goes on is not ended by the end of the host.
func TestTheRowOfAnOpenRunOutlivesTheHost(t *testing.T) {
	r := newCreateRig(t, byWrites)
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) {
			return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("job")}, resourcev2.RunStatus{AgainMS: 3_600_000}), nil
		}
	})
	run := r.made(r.call(pressOne, "db-1"))
	r.reboot()
	row, ok := r.row(run.ID)
	require.True(t, ok)
	require.Equal(t, "running", row.Task.State)
	require.Empty(t, row.FinishedAt)
}

func TestAnUnmarkedErrorIsNotARefusal(t *testing.T) {
	r := newCreateRig(t, func(p *createPlug) {
		p.mutate = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("CONFLICT", "It is there.")
		}
	})
	run := r.made(r.call(pressOne, "db-1"))
	require.Equal(t, "Not known if it was created", run.Words)
	require.Equal(t, "unknown", run.Outcome)
}

func TestTheRecordHasNoInput(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) {
		p.facts.Effects = []resourcev2.SideEffect{{ID: "snap", Does: "creates", Label: "Snapshot", Costs: resourcev2.Yes}}
	})
	leak := "password \"" + createSecret + "\" is short"
	object := resourcev2.RunObject{Label: leak, Change: "created", Effect: "snap"}
	going := func() resourcev2.RunReport {
		return resourcev2.Going(resourcev2.Handle{Format: 1, Data: []byte("job")}, resourcev2.RunStatus{
			Waits: []string{leak}, AgainMS: 1000, RunFacts: resourcev2.RunFacts{Warnings: []string{leak}, Objects: []resourcev2.RunObject{object}},
		})
	}
	r.plug.set(func(p *createPlug) {
		p.create = func(context.Context, resourcev2.WriteRequest) (resourcev2.RunReport, error) { return going(), nil }
		p.observe = func(resourcev2.RunRef) (resourcev2.RunReport, error) {
			return resourcev2.Finished(resourcev2.RunEnd{
				Outcome: resourcev2.Failed, Effect: resourcev2.EffectSome, Reason: &resourcev2.Reason{Code: "INVALID_INPUT", Message: leak, Fields: map[string]string{"/password": leak}},
				RunFacts: resourcev2.RunFacts{Objects: []resourcev2.RunObject{object}, Warnings: []string{leak}, Complete: true},
			}), nil
		}
	})
	run := r.made(r.call(pressOne, "db-1"))
	require.Len(t, r.file(run.ID).Objects, 1)
	during := r.saved()
	r.clock.advance(time.Second)
	r.becomes(run.ID, func(f runs.File) bool { return !f.Open })
	after := r.run(run.ID)
	require.Contains(t, after.Said, "is short", "the page whose person gave the input reads the sentence")
	require.Len(t, r.file(run.ID).Objects, 1, "the touched object is still there")
	require.Contains(t, after.Words, "Created: Snapshot")
	require.NotContains(t, after.Words, createSecret)
	r.mu.Lock()
	events := slices.Clone(r.events)
	r.mu.Unlock()
	everything := []any{during, r.saved(), r.activity.Snapshot(), r.logs.Records(), r.questions(), events}
	for _, part := range everything {
		raw, err := json.Marshal(part)
		require.NoError(t, err)
		require.NotContains(t, string(raw), createSecret)
	}
	r.reboot()
	require.Empty(t, r.run(run.ID).Said)
}

func TestTheQuestionSaysWhatThePluginDoesNotSay(t *testing.T) {
	r := newCreateRig(t, func(p *createPlug) { p.noReach = true })
	r.made(r.call(pressOne, "db-1"))
	question := r.question()
	require.Equal(t, `Create Widget "db-1"?`, question.Title)
	require.Equal(t, createPlugin, question.PageOf)
	require.Equal(t, "write", question.Effect)
	require.Empty(t, warningsOf(question), "nobody said anything to warn of")
	require.Len(t, question.Facts, 1)
	require.Equal(t, "Not told by Widgets: account, side effects, preview", question.Facts[0].Values[0].Text)
	require.Empty(t, question.Facts[0].Values[0].Warn, "the quiet row does not look like a warning")
	rows := map[string]string{}
	for _, change := range question.Context.Changes {
		rows[change.Path] = change.After
	}
	require.Equal(t, `"large-size"`, rows["/size"])
	require.Contains(t, rows, "/password")
	require.Empty(t, rows["/password"])

	told := newCreateRig(t, byWrites, func(p *createPlug) {
		p.facts.Overwrites = resourcev2.Yes
		p.facts.Effects = []resourcev2.SideEffect{{ID: "snap", Does: "creates", Label: "Final snapshot", Costs: resourcev2.Yes}}
		p.dryRun = func(in resourcev2.MutationRequest) (resourcev2.Record, error) {
			record := createdRecord(in.Reference.Address)
			record.Body = in.Input
			record.Body.Map["added"] = resourcev2.Value{Kind: "string", String: "by the server"}
			return record, nil
		}
	})
	told.made(told.call(pressOne, "db-1"))
	question = told.question()
	require.Equal(t, "destructive", question.Effect)
	require.Equal(t, []string{"It can replace an object that exists.", "Creates: Final snapshot, costs money."}, warningsOf(question))
	require.Len(t, question.Facts, 1, "nothing was left out")
	require.False(t, question.Context.Unchecked)
	require.Len(t, question.Context.ServerChanges, 1)
	require.Equal(t, "/added", question.Context.ServerChanges[0].Path)
}

func TestADryRunThatIsRefusedIsNotAsked(t *testing.T) {
	r := newCreateRig(t, func(p *createPlug) {
		p.dryRun = func(resourcev2.MutationRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.Refuse("INVALID_INPUT", "No such size.", map[string]string{"/size": "Choose another."})
		}
	})
	answer := r.create(r.call(pressOne, "db-1"))
	require.Equal(t, "refused", answer.Status)
	require.Equal(t, "No such size.", answer.Message)
	require.Equal(t, map[string]string{"/size": "Choose another."}, answer.Fields)
	require.Empty(t, r.questions())
	require.Zero(t, r.plug.sends())
}

func TestWhatCannotBeCreatedSaysWhy(t *testing.T) {
	north := func(values ...string) func(createCall) {
		return func(call createCall) {
			target, ok := call["target"].(resourcev2.TypeActionTarget)
			require.True(t, ok)
			target.Scope = resourcev2.QueryScope{{Dimension: "area", Match: resourcev2.ScopeOneOf, Values: &values}}
			call["target"] = target
		}
	}
	r := newCreateRig(t)
	require.Equal(t, "Choose one area.", r.create(r.call(pressOne, "db-1", north("a", "b"))).Message)
	require.Equal(t, "Give it a name.", r.create(r.call(pressOne, "")).Message)
	r.plug.set(func(p *createPlug) { p.exists = true })
	require.Equal(t, "A Widget named db-1 is there already.", r.create(r.call(pressOne, "db-1")).Message)
	once := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.AnswersOnce = resourcev2.Yes })
	require.Contains(t, once.create(once.call(pressOne, "db-1")).Message, "shows a value once")
	named := newCreateRig(t, byWrites, func(p *createPlug) { p.facts.Naming = resourcev2.NamedByBackend })
	require.Equal(t, "This object cannot be given a name.", named.create(named.call(pressOne, "db-1")).Message)
	for _, one := range []*createRig{r, once, named} {
		require.Empty(t, one.questions())
		require.Zero(t, one.plug.sends())
	}
	// On a connection that another plugin lists, and this one does not.
	call := r.call(pressOne, "db-1")
	r.ctrl.connsMu.Lock()
	r.ctrl.connections["p2"] = []types.Connection{{ID: "theirs"}}
	r.ctrl.connsMu.Unlock()
	call["route"] = map[string]any{"connection": "theirs"}
	require.Equal(t, "Open Widgets to create this.", r.create(call).Message)
}

func TestABuildWithNoWindowCreatesNothing(t *testing.T) {
	r := newCreateRig(t)
	r.ctrl.SetBroker(actions.NewBroker(nil))
	answer := r.create(r.call(pressOne, "db-1"))
	require.Equal(t, "refused", answer.Status)
	require.Contains(t, answer.Message, "This build of Omniview")
	require.Empty(t, r.saved())
}

func TestAWithdrawnCreateIsCancelled(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		withdraw := func(call string) bool {
			result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": call})
			require.NoError(t, err)
			return result.Value.Bool
		}
		r.person(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			require.False(t, withdraw("another"))
			require.True(t, withdraw("one"))
			<-ctx.Done()
			return true, nil
		})
		named := func(name string) createCall {
			return r.call(pressOne, "db-1", func(call createCall) { call["call"] = name })
		}
		require.Equal(t, "cancelled", r.create(named("one")).Status)
		require.Len(t, r.questions(), 1)
		// It can come before its create.
		require.True(t, withdraw("two"))
		require.Equal(t, "cancelled", r.create(named("two")).Status)
		require.Len(t, r.questions(), 1)
		require.Empty(t, r.saved())
		r.person(nil)
		require.Equal(t, "Created", r.made(named("three")).Words)
		require.False(t, withdraw("three") && r.plug.sends() == 0, "after the send there is nothing to take back")
	})
}

// A press that was sent is never told as taken back, whatever comes first.
func TestAWithdrawalOfASentPressTakesNothingBack(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		r.answers(func() error { return errors.New("lost") })
		withdraw := func(call string) bool {
			result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": call})
			require.NoError(t, err)
			return result.Value.Bool
		}
		named := func(name string) createCall {
			return r.call(pressOne, "db-1", func(call createCall) { call["call"] = name })
		}
		sent := r.made(named("one"))
		require.False(t, withdraw("two"))
		require.Equal(t, sent.ID, r.made(named("two")).ID)
		r.reboot()
		r.connect()
		require.False(t, withdraw("three"))
		require.Equal(t, sent.ID, r.made(named("three")).ID)
		require.Equal(t, 1, r.plug.sends())
		require.Len(t, r.questions(), 1)
	})
}

// The page called again, and took that call back before it came: the question that stands goes when it comes.
func TestAWithdrawalWaitsForItsCall(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		asked := make(chan struct{})
		r.person(func(ctx context.Context, _ access.Confirmation) (bool, error) {
			close(asked)
			<-ctx.Done()
			return true, nil
		})
		named := func(name string) createCall {
			return r.call(pressOne, "db-1", func(call createCall) { call["call"] = name })
		}
		one, two := named("one"), named("two")
		first := make(chan string, 1)
		go func() { first <- r.create(one).Status }()
		<-asked
		result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": "two"})
		require.NoError(t, err)
		require.False(t, result.Value.Bool, "the question of the other call stands")
		second := make(chan string, 1)
		go func() { second <- r.create(two).Status }()
		for _, answered := range []chan string{second, first} {
			select {
			case status := <-answered:
				require.Equal(t, "cancelled", status)
			case <-time.After(eventually):
				t.Fatal("the question stands")
			}
		}
		require.Empty(t, r.saved())
	})
}

// An error of a create comes before the file of its press was read, or after the send, so it never says that nothing was sent.
func TestAnErrorOfACreateDoesNotSayThatNothingWasSent(t *testing.T) {
	r := newCreateRig(t)
	sent := r.call(pressOne, "db-1")
	r.made(sent)
	encode := func(call createCall) string {
		encoded, err := json.Marshal(call)
		require.NoError(t, err)
		return string(encoded)
	}
	// Each binding that a window can call the lane by.
	fails := func(window context.Context, encoded, why string) {
		t.Helper()
		for binding, run := range map[string]func() (actions.RunResult, error){
			"Run":       func() (actions.RunResult, error) { return r.service.Run(window, createPlugin, "create", encoded) },
			"RunAsking": func() (actions.RunResult, error) { return r.service.RunAsking(window, createPlugin, "create", encoded) },
			"RunApproved": func() (actions.RunResult, error) {
				return r.service.RunApproved(window, createPlugin, "create", encoded, "")
			},
		} {
			_, err := run()
			var app *apperror.AppError
			require.ErrorAs(t, err, &app, "%s, %s", why, binding)
			require.False(t, app.NotDispatched, "%s, %s: %v", why, binding, app)
		}
	}
	gone, leave := context.WithCancel(r.window)
	leave()
	fails(t.Context(), encode(sent), "no window")
	fails(gone, encode(sent), "a call that was given up")
	fails(r.window, encode(r.call(pressOne, "db-1", func(call createCall) { call["more"] = 1 })), "a call that cannot be read")
	fails(r.window, "{", "no JSON")
	fails(r.window, encode(r.call("short", "db-1")), "no press")

	r.person(func(ctx context.Context, _ access.Confirmation) (bool, error) { <-ctx.Done(); return false, ctx.Err() })
	window, end := context.WithCancel(r.window)
	var asking sync.WaitGroup
	for i := range 8 { // Each keeps a place of the page.
		encoded := encode(r.call(strings.Repeat("b", 25)+strconv.Itoa(i), "db-2"))
		asking.Go(func() { _, _ = r.service.Run(window, createPlugin, "create", encoded) })
	}
	other := r.call(strings.Repeat("c", 26), "db-3")
	full := func() bool { return r.create(other).Code == "RESOURCE_LIMIT" }
	r.person(func(ctx context.Context, asked access.Confirmation) (bool, error) {
		if strings.Contains(asked.Title, "db-3") {
			return false, nil // There was a place still.
		}
		<-ctx.Done()
		return false, ctx.Err()
	})
	if assert.Eventually(t, full, eventually, often, "the page has no place left") {
		answer := r.create(other)
		require.Equal(t, "refused", answer.Status)
		require.Equal(t, "Too many creates at once. Nothing was sent.", answer.Message)
		require.NotNil(t, r.create(sent).Run, "a press that was sent is told all the same")
		fails(t.Context(), encode(sent), "no window, and too many calls")
	}
	end()
	asking.Wait()

	r.shut()
	require.NoError(t, r.state.RootDir().Remove("runs.key"))
	require.NoError(t, r.state.RootDir().MkdirAll("runs.key", 0o700))
	r.broken = true
	r.boot()
	r.connect()
	fails(t.Context(), encode(sent), "no window, and a damaged key")
	require.NotNil(t, r.create(sent).Run, "a damaged key alone is no error")
}

// The key of the presses cannot be read, but the file of this one can.
func TestAKnownPressIsToldAlsoWhereNothingCanBeCreated(t *testing.T) {
	r := newCreateRig(t)
	sent := r.made(r.call(pressOne, "db-1"))
	r.shut()
	require.NoError(t, r.state.RootDir().Remove("runs.key"))
	require.NoError(t, r.state.RootDir().MkdirAll("runs.key", 0o700))
	r.broken = true
	r.boot()
	r.connect()
	answer := r.create(r.call(pressOne, "db-1"))
	require.NotNil(t, answer.Run, answer.Message)
	require.Equal(t, sent.ID, answer.Run.ID)
	require.Equal(t, "UNAVAILABLE", r.create(r.call(pressTwo, "db-2")).Code)
	require.NoError(t, r.ctrl.OnPluginUninstalled("another-plugin"))
	require.NoError(t, r.ctrl.OnPluginUninstalled(createPlugin))
	require.True(t, r.file(sent.ID).Forgotten())
}

func TestASignalAfterTheSendStopsNothing(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		working := holdPlugin(t)
		r.answers(func() error { working.wait(); return nil })
		window, leave := context.WithCancel(r.window)
		r.window = window
		answered := make(chan runs.View, 1)
		call := r.call(pressOne, "db-1", func(call createCall) { call["call"] = "one" })
		go func() { answered <- r.made(call) }()
		<-working.reached
		result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": "one"})
		require.NoError(t, err)
		require.False(t, result.Value.Bool)
		leave()
		working.release()
		require.Equal(t, "Created", (<-answered).Words)
	})
}

// Between the check of the account and the send lie the catalog, the gate and the save, and a mutate compares nothing by itself.
func TestTheAccountMovesRightBeforeTheSend(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		stop := r.files.Subscribe(func(runs.File) { r.plug.set(func(p *createPlug) { p.place = "account-2" }) }) // The save tells it.
		answer := r.create(r.call(pressOne, "db-1"))
		stop()
		require.Zero(t, r.plug.sends())
		require.Equal(t, "refused", answer.Status)
		require.Contains(t, answer.Message, "another account")
		require.Contains(t, answer.Message, "Nothing was sent.")
		f := r.files.Runs(createPlugin)[0]
		require.Equal(t, []string{"refused", "none"}, []string{f.Outcome, f.Effect})
		if f.Lane == runs.LaneMutate { // In the other one the SDK of the plugin says it.
			require.Empty(t, r.run(f.RunID).Said, "it is no sentence of the plugin")
		}
	})
}

// A declared create of a plugin that names no account: the SDK has nothing to compare.
func TestADeclaredCreateWithoutAnAccountIsCheckedToo(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.noReach, p.hint = true, "one" })
	stop := r.files.Subscribe(func(runs.File) { r.plug.set(func(p *createPlug) { p.hint = "two" }) })
	defer stop()
	answer := r.create(r.call(pressOne, "db-1"))
	require.Zero(t, r.plug.sends())
	require.Equal(t, "refused", answer.Status)
	require.Contains(t, answer.Message, "another account")
}

// heldCheck is a create whose last check of the account hangs, after the save. It answers once the check has begun.
func (r *createRig) heldCheck(call createCall) (*heldPlugin, runs.File, <-chan actions.CreateAnswer) {
	r.t.Helper()
	check := holdPlugin(r.t)
	var once sync.Once
	r.t.Cleanup(r.files.Subscribe(func(runs.File) {
		once.Do(func() { r.plug.set(func(p *createPlug) { p.check = func() error { check.wait(); return nil } }) })
	}))
	answer := make(chan actions.CreateAnswer, 1)
	go func() { answer <- r.create(call) }()
	<-check.reached
	return check, r.files.Runs(createPlugin)[0], answer
}

func TestTheLastCheckOfTheAccountHasALimit(t *testing.T) {
	r := newCreateRig(t)
	_, run, answer := r.heldCheck(r.call(pressOne, "db-1"))
	r.clock.advance(15 * time.Second)
	f := r.becomes(run.RunID, func(f runs.File) bool { return !f.Open })
	require.Equal(t, []string{"refused", "none"}, []string{f.Outcome, f.Effect})
	require.Zero(t, r.plug.sends())
	<-answer
	again := r.create(r.call(pressOne, "db-1"))
	require.Equal(t, "refused", again.Status)
	require.Equal(t, "The plugin did not answer in time. Nothing was sent.", again.Message)
}

// Once a run has ended, whatever ended it, nothing is sent for it.
func TestNothingIsSentForARunThatEnded(t *testing.T) {
	r := newCreateRig(t, byWrites, func(p *createPlug) { p.noReach = true })
	check, run, answer := r.heldCheck(r.call(pressOne, "db-1"))
	require.Equal(t, "unknown", r.do(run.RunID, "stopChecking").Outcome)
	check.release()
	f := r.becomes(run.RunID, func(f runs.File) bool { return f.Outcome == "refused" })
	require.Equal(t, "none", f.Effect, "it is known now that nothing was made")
	require.Zero(t, r.plug.sends())
	require.Equal(t, "refused", (<-answer).Status)
}

func TestTheCheckAfterTheYesHasALimit(t *testing.T) {
	r := newCreateRig(t)
	check := holdPlugin(t)
	r.person(func(context.Context, access.Confirmation) (bool, error) {
		r.plug.set(func(p *createPlug) { p.check = func() error { check.wait(); return nil } })
		return true, nil
	})
	call, answer := r.call(pressOne, "db-1"), make(chan actions.CreateAnswer, 1)
	go func() { answer <- r.create(call) }()
	<-check.reached
	r.clock.advance(15 * time.Second)
	require.Equal(t, "The plugin did not answer in time. Nothing was sent.", (<-answer).Message)
	require.Empty(t, r.saved())
}

func TestACallWithOtherContentIsNoPartOfTheFirst(t *testing.T) {
	r := newCreateRig(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	r.person(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		close(asked)
		select {
		case <-answer:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	one := r.call(pressOne, "db-1", func(call createCall) { call["call"] = "one" })
	two := r.call(pressOne, "db-2", func(call createCall) { call["call"] = "two" })
	first := make(chan actions.CreateAnswer, 1)
	go func() { first <- r.create(one) }()
	<-asked
	require.Equal(t, actions.PressUsed, r.create(two).Code)
	result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": "two"})
	require.NoError(t, err)
	require.False(t, result.Value.Bool)
	close(answer)
	require.Equal(t, "run", (<-first).Status)
}

// A page that was loaded anew does not know which presses were sent.
func TestAPageAsksWhatIsKnownOfAPress(t *testing.T) {
	bothLanes(t, func(t *testing.T, r *createRig) {
		known := func(name string) createCall {
			return r.call(pressOne, name, func(call createCall) { call["known"], call["call"] = true, "looks" })
		}
		look, other := known("db-1"), known("db-2")
		require.Equal(t, "unknown-press", r.create(look).Status)
		require.Empty(t, r.questions())
		require.Empty(t, r.saved())

		asked, answer := make(chan struct{}), make(chan struct{})
		r.person(func(context.Context, access.Confirmation) (bool, error) { close(asked); <-answer; return true, nil })
		call := r.call(pressOne, "db-1")
		go r.create(call)
		<-asked
		waits := make(chan actions.CreateAnswer, 1)
		go func() { waits <- r.create(look) }()
		require.Equal(t, actions.PressUsed, r.create(other).Code)
		result, err := r.lane("create-withdraw", map[string]any{"press": pressOne, "call": "looks"})
		require.NoError(t, err)
		require.False(t, result.Value.Bool, "it takes nobody's question back")
		close(answer)
		sent := (<-waits).Run
		require.NotNil(t, sent)

		r.reboot() // The plugin is not there, and neither is its connection.
		require.Equal(t, sent.ID, r.create(look).Run.ID)
		require.Equal(t, actions.PressUsed, r.create(other).Code)
		require.Equal(t, 1, r.plug.sends())
		require.Len(t, r.questions(), 1)
	})
}

func TestAYesToAQuestionThatIsOutOfDateIsAskedAgain(t *testing.T) {
	r := newCreateRig(t)
	r.answers(func() error { return errors.New("lost") })
	checked, held := make(chan struct{}, 64), holdPlugin(t)
	r.plug.set(func(p *createPlug) { p.check = func() error { checked <- struct{}{}; return nil } })
	asked, answer := make(chan struct{}, 3), make(chan bool)
	r.person(func(context.Context, access.Confirmation) (bool, error) { asked <- struct{}{}; return <-answer, nil })
	one, two := r.call(pressOne, "db-1"), r.call(pressTwo, "db-1")
	first, second := make(chan actions.CreateAnswer, 1), make(chan actions.CreateAnswer, 1)
	go func() { first <- r.create(one) }()
	<-checked
	<-asked
	go func() { second <- r.create(two) }()
	<-checked // The last thing that the second one asks the plugin before its question. From here on the plugin holds, so the first one stops after its yes.
	r.plug.set(func(p *createPlug) { p.check = func() error { held.wait(); return nil } })
	answer <- true
	<-held.reached
	<-asked
	require.Empty(t, warningsOf(r.question()), "nothing is sent yet")
	held.release()
	sent := (<-first).Run
	require.Equal(t, "unknown", sent.Outcome)
	answer <- true // The person did not read that the first one can exist.
	<-asked
	began := time.UnixMilli(r.file(sent.ID).Began).Format("2 Jan 15:04")
	require.Equal(t, []string{"The first one can still exist: db-1, begun " + began + "."}, warningsOf(r.question()))
	answer <- false
	require.Equal(t, "denied", (<-second).Status)
	require.Equal(t, 1, r.plug.sends())
}

// The last check asks the plugin twice, for its account and for its catalog, which has the hint. What proves the account can change while the other one waits.
func TestWhatProvesTheAccountIsReadLastBeforeTheSend(t *testing.T) {
	for name, c := range map[string]struct {
		plugin func(*createPlug)
		moves  func(p *createPlug, set func(func(*createPlug)))
	}{
		"the account, while the catalog waits": {func(*createPlug) {}, func(p *createPlug, set func(func(*createPlug))) {
			p.reads = func() { set(func(p *createPlug) { p.place = "account-2" }) }
		}},
		"the hint, while the check runs": {func(p *createPlug) { p.noReach, p.hint = true, "one" }, func(p *createPlug, set func(func(*createPlug))) {
			p.check = func() error { set(func(p *createPlug) { p.hint = "two" }); return nil }
		}},
	} {
		for lane, writes := range map[string]bool{"mutate": false, "write": true} {
			t.Run(name+", "+lane, func(t *testing.T) {
				r := newCreateRig(t, c.plugin, func(p *createPlug) {
					if writes {
						byWrites(p)
					}
				})
				stop := r.files.Subscribe(func(runs.File) { r.plug.set(func(p *createPlug) { c.moves(p, r.plug.set) }) }) // The save tells it.
				defer stop()
				answer := r.create(r.call(pressOne, "db-1"))
				require.Zero(t, r.plug.sends())
				require.Equal(t, "refused", answer.Status)
				require.Contains(t, answer.Message, "another account")
			})
		}
	}
}

func TestTheQuestionDoesNotSayThatTheNameIsAny(t *testing.T) {
	r := newCreateRig(t)
	r.made(r.call(pressOne, "db-1", func(call createCall) {
		r.plug.set(func(p *createPlug) { p.byName = true })
		target := call["target"].(resourcev2.TypeActionTarget) //nolint:errcheck // The rig puts it there.
		target.Scope = append(target.Scope, resourcev2.ScopeConstraint{Dimension: "name", Match: resourcev2.ScopeAny})
		call["target"] = target
	}))
	require.NotNil(t, r.question().TypeTarget)
	require.Equal(t, "name", r.question().TypeTarget.IDDimension, "the window leaves this one out")
}
