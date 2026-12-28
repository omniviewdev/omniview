package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fixer answers for the fixes, and remembers what it was asked.
type fixer struct {
	// runsRead counts the reads of runs, each of which can judge a finding.
	runsRead int
	aside    fix.Aside
	mu       sync.Mutex
	asked    []string
	offers   fix.Answer
	preview  fix.Previewed
	applied  fix.Applied
	runs     []fix.Run
	err      error
}

func (f *fixer) note(ctx context.Context, call ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	principal, _ := invocation.PrincipalOf(ctx)
	f.asked = append(f.asked, strings.Join(call, " ")+" "+string(principal.Kind()))
}

func (f *fixer) Offers(ctx context.Context, of fix.Finding) (fix.Answer, error) {
	f.note(ctx, "offers", of.Plugin, of.Connection, of.ID)
	return f.offers, f.err
}

func (f *fixer) PreviewFix(ctx context.Context, of fix.Finding, fixID string) (fix.Previewed, error) {
	f.note(ctx, "preview", of.ID, fixID)
	return f.preview, f.err
}

func (f *fixer) ApplyFixes(ctx context.Context, chosen []fix.Chosen, fixID string, aside fix.Aside) (fix.Several, error) {
	f.aside = aside
	ids := make([]string, len(chosen))
	for i, one := range chosen {
		ids[i] = one.Finding.ID
	}
	f.note(ctx, append([]string{"applyAll", fixID}, ids...)...)
	return fix.Several{Record: f.applied.Record, Message: ""}, f.err
}

func (f *fixer) ApplyFix(ctx context.Context, of fix.Finding, fixID, offerHash string) (fix.Applied, error) {
	f.note(ctx, "apply", of.ID, fixID, offerHash)
	return f.applied, f.err
}

func (f *fixer) Rollback(ctx context.Context, pluginID, connection, runID string) (fix.Applied, error) {
	f.note(ctx, "rollback", pluginID, connection, runID)
	return f.applied, f.err
}

func (f *fixer) Runs(_ context.Context, _ fix.Finding) ([]fix.Run, error) {
	f.runsRead++
	return f.runs, nil
}

func (f *fixer) UnderWay(_ context.Context, _ fix.Finding) (fix.State, error) {
	for _, run := range f.runs {
		if run.State == fix.StateAsking || run.State == fix.StateRunning || run.State == fix.StateVerifying {
			return run.State, nil
		}
	}
	return "", nil
}

const findingText = `"plugin":"` + plugin + `","connection":"one","id":"f1"`

// fixCalls are the five methods of the fixes, each with a request that is well formed.
func fixCalls(r *rig) map[string]func(string) (any, error) {
	ctx := context.Background()
	return map[string]func(string) (any, error){
		`{` + findingText + `}`: func(request string) (any, error) { return r.service.Offers(ctx, request) },
		`{` + findingText + `,"fix":"restart"}`: func(request string) (any, error) {
			return r.service.PreviewFix(ctx, request)
		},
		`{` + findingText + `,"fix":"restart","offer":"abc"}`: func(request string) (any, error) {
			return r.service.ApplyFix(ctx, request)
		},
		`{"plugin":"` + plugin + `","connection":"one","run":"r1"}`: func(request string) (any, error) {
			return r.service.Rollback(ctx, request)
		},
		`{` + findingText + ` }`: func(request string) (any, error) { return r.service.Fixes(ctx, request) },
	}
}

func requireCode(t *testing.T, err error, code string) *apperror.AppError {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, code, refused.Code, refused.Detail)
	return refused
}

func TestOnlyAWindowMayAskForFixes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, invocation.ErrWindowUnavailable)
		for request, call := range fixCalls(r) {
			_, err := call(request)
			_ = requireCode(t, err, "FORBIDDEN")
			// Refused before it is read.
			_, err = call(`{"nonsense`)
			_ = requireCode(t, err, "FORBIDDEN")
		}
		assert.Empty(t, r.fixes.asked)
	})
}

func TestAFixRequestIsReadStrictlyAndBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		long := strings.Repeat("a", 64<<10)
		for request, call := range fixCalls(r) {
			for name, bad := range map[string]string{
				"a member of no one":    strings.TrimSuffix(request, "}") + `,"params":{}}`,
				"a long id":             strings.Replace(request, `"connection":"one"`, `"connection":"`+long+`"`, 1),
				"nothing that it names": `{}`,
			} {
				_, err := call(bad)
				require.Error(t, err, "%s: %s", name, request)
			}
		}
		_, err := r.service.ApplyFix(context.Background(), `{`+findingText+`,"fix":"restart","offer":"`+long+`"}`)
		_ = requireCode(t, err, "RESOURCE_LIMIT")
		_, err = r.service.PreviewFix(context.Background(), `{`+findingText+`}`)
		_ = requireCode(t, err, "INVALID_REQUEST")
		assert.Empty(t, r.fixes.asked)
	})
}

func TestTheFixesAreAskedAsTheWindowAndAnsweredWithoutParams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		offer := fix.Offer{
			ID: "restart", Title: "Restart", Kind: fix.KindAction, Effect: sdkaction.EffectWrite, Rollback: fix.RollbackNone,
			RollbackReason: "A restart is not undone.", Hash: "abc",
		}
		withheld := fix.Offer{ID: "other", Title: "Other", Kind: fix.KindAction, Reason: fix.ReasonWithheld, Detail: "Why."}
		r.fixes.offers = fix.Answer{State: checks.JudgeFires, Offers: []fix.Offer{offer, withheld}}
		r.fixes.preview = fix.Previewed{Offer: offer, Preview: sdkaction.Preview{
			Changes: []sdkaction.Change{{Path: "/size", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}},
		}}
		r.fixes.applied = fix.Applied{Record: "record-1"}
		r.fixes.runs = []fix.Run{{FixID: "restart", Title: "Restart it", Record: "record-1", State: fix.State("verifying"), CanRollBack: true}}

		answers := map[string]string{}
		for request, call := range fixCalls(r) {
			answer, err := call(request)
			require.NoError(t, err, request)
			encoded, err := json.Marshal(answer)
			require.NoError(t, err)
			answers[request] = string(encoded)
		}

		assert.ElementsMatch(t, []string{
			"offers " + plugin + " one f1 window", "preview f1 restart window", "apply f1 restart abc window",
			"rollback " + plugin + " one r1 window",
		}, r.fixes.asked)
		assert.JSONEq(t, `{"state":"fires","fixes":[
			{"id":"restart","title":"Restart","kind":"action","effect":"write","rollback":"none","rollbackReason":"A restart is not undone.","offer":"abc"},
			{"id":"other","title":"Other","kind":"action","reason":"withheld","detail":"Why."}]}`,
			answers[`{`+findingText+`}`])
		assert.JSONEq(t, `{"fix":{"id":"restart","title":"Restart","kind":"action","effect":"write","rollback":"none",
			"rollbackReason":"A restart is not undone.","offer":"abc"},
			"changes":[{"path":"/size","op":"replace","before":"1","after":"2"}],"warnings":[],"opens":[],"blockers":[]}`,
			answers[`{`+findingText+`,"fix":"restart"}`])
		assert.JSONEq(t, `{"record":"record-1"}`, answers[`{`+findingText+`,"fix":"restart","offer":"abc"}`])
		assert.JSONEq(t, `{"runs":[{"fix":"restart","title":"Restart it","record":"record-1","state":"verifying","canRollBack":true}]}`,
			answers[`{`+findingText+` }`])
	})
}

func TestAnApplyOfAnOfferThatChangedAnswersTheNewOffers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.applied = fix.Applied{Fresh: &fix.Answer{State: checks.JudgeClear}}
		r.fixes.err = resourcev2.NewError("CONFLICT", "The offer is not what it was.")

		answer, err := r.service.ApplyFix(context.Background(), `{`+findingText+`,"fix":"restart","offer":"abc"}`)

		require.NoError(t, err)
		encoded, err := json.Marshal(answer)
		require.NoError(t, err)
		assert.JSONEq(t, `{"fresh":{"state":"clear","fixes":[]}}`, string(encoded))
	})
}

func TestARefusedFixSaysNothingOfWhatWasRefused(t *testing.T) {
	const canary = "c4n4ry-sentence"
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		for code, cause := range map[string]error{
			"CONFLICT":    resourcev2.NewError("CONFLICT", canary),
			"UNSUPPORTED": resourcev2.NewError("UNSUPPORTED", canary),
			"NOT_FOUND":   resourcev2.NewError("NOT_FOUND", canary),
			"INTERNAL":    errors.New(canary),
			"FORBIDDEN":   resourcev2.NewError("PERMISSION_DENIED", canary),
		} {
			r.fixes.err = cause
			for request, call := range fixCalls(r) {
				if strings.HasSuffix(request, " }") {
					continue
				}
				_, err := call(request)
				refused := requireCode(t, err, code)
				encoded, encodeErr := json.Marshal(refused)
				require.NoError(t, encodeErr)
				assert.NotContains(t, string(encoded)+refused.Error(), canary)
			}
		}
	})
}

func TestAPageOfABrowserMayNotAskForFixes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.windows.page = true
		for request, call := range fixCalls(r) {
			_, err := call(request)
			_ = requireCode(t, err, "FORBIDDEN")
		}
		assert.Empty(t, r.fixes.asked)
	})
}

// A run that has ended says nothing of where an open finding stands.
func TestOnlyALiveRunIsNamedOnAFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		for state, named := range map[fix.State]string{
			fix.StateAsking: "asking", fix.StateRunning: "running", fix.StateVerifying: "verifying", fix.StateCleared: "",
			fix.StateRunFailed: "", fix.StateRolledBack: "", fix.StateUnproven: "", fix.StateNotCleared: "", fix.StateGone: "",
		} {
			r.fixes.runs = []fix.Run{{FixID: "restart", State: state}}

			assert.Equal(t, named, r.list(t, nil).Findings[0].FixState, state)
		}
	})
}

func TestTheAnswersTellWhatAWindowShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		ended := started.Add(time.Minute)
		offer := fix.Offer{ID: "restart", Kind: fix.KindAction, Verify: 90 * time.Second, Hash: "abc"}
		r.fixes.offers = fix.Answer{State: checks.JudgeUnproven, Unproven: checks.JudgeOff, Offers: []fix.Offer{offer}}
		r.fixes.preview = fix.Previewed{Offer: offer, Preview: sdkaction.Preview{Warnings: []string{"w"}, Blockers: []string{"b"}}, Projection: checks.Projection{Finding: checks.ProjectedFires, Opens: []string{"o"}}}
		r.fixes.runs = []fix.Run{
			{FixID: "restart", Record: "r2", State: fix.StateCleared, OfRun: "r1", Started: started, Ended: ended},
			{FixID: "restart", Record: "r3", State: fix.StateRunning, Started: started},
		}

		offers, err := r.service.Offers(context.Background(), `{`+findingText+`}`)
		require.NoError(t, err)
		assert.Equal(t, string(checks.JudgeOff), offers.Unproven)
		assert.Equal(t, 90, offers.Fixes[0].VerifySeconds)
		previewed, err := r.service.PreviewFix(context.Background(), `{`+findingText+`,"fix":"restart"}`)
		require.NoError(t, err)
		assert.Equal(t, []string{"w"}, previewed.Warnings)
		assert.Equal(t, []string{"b"}, previewed.Blockers)
		assert.Equal(t, "still-fires", previewed.Projected)
		assert.Equal(t, []string{"o"}, previewed.Opens)
		runs, err := r.service.Fixes(context.Background(), `{`+findingText+`}`)
		require.NoError(t, err)
		assert.Equal(t, "r1", runs.Runs[0].OfRun)
		assert.Equal(t, started, *runs.Runs[0].StartedAt)
		assert.Equal(t, ended, *runs.Runs[0].EndedAt)
		assert.Nil(t, runs.Runs[1].EndedAt)
	})
}

// A refusal of a run that has a record names it, and says in words what stopped it.
func TestARefusedRunNamesItsRecordAndSaysWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.applied = fix.Applied{Record: "record-9"}
		r.fixes.err = apperror.ForResource(resourcev2.NewError(apperror.CodeDeclined, "x"), "")

		_, err := r.service.ApplyFix(context.Background(), `{`+findingText+`,"fix":"restart","offer":"abc"}`)

		refused := requireCode(t, err, "DECLINED")
		assert.Equal(t, "record-9", refused.Instance)
		assert.Equal(t, "The request was not approved.", refused.Detail)
	})
}

func TestAServiceWithoutFixesIsNotMade(t *testing.T) {
	_, err := desktop.New(desktop.Config{
		Engine: newRig(t, nil).engine, Host: new(host), Windows: &windows{}, Events: desktop.NewEvents(func(string, string) {}),
		Settings: new(kept), Packs: new(kept),
	})

	require.Error(t, err)
}

func TestAListedFindingNamesItsFixesAndWhereTheyStand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.runs = []fix.Run{{FixID: "restart", State: fix.State("run-failed")}, {FixID: "restart", State: fix.State("verifying")}}
		r.connect(t, "one", 1)

		listed := r.list(t, nil)

		require.Len(t, listed.Findings, 1)
		assert.Equal(t, []string{"restart"}, listed.Findings[0].Fixes)
		assert.Equal(t, "verifying", listed.Findings[0].FixState)
		detail, err := r.service.Get(context.Background(),
			`{"plugin":"`+plugin+`","connection":"one","id":"`+listed.Findings[0].ID+`"}`)
		require.NoError(t, err)
		assert.Equal(t, []string{"restart"}, detail.Finding.Fixes)
		assert.Equal(t, "verifying", detail.Finding.FixState)
	})
}

// Why a suggested change is refused is said, and not only that something conflicts.
func TestAChangeThatMayNoMoreBeSuggestedSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.err = fix.ErrNotLent

		_, err := r.service.ApplyFix(context.Background(), `{`+findingText+`,"fix":"restart","offer":"abc"}`)

		refused := requireCode(t, err, "CONFLICT")
		assert.Contains(t, refused.Detail, "may not suggest this change")
	})
}

// A plugin that answers a dry run as it answers a run may have written: the words do not say that nothing was done.
func TestARunWhoseOutcomeWasLostSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.applied = fix.Applied{Record: "record-9"}
		r.fixes.err = &apperror.AppError{Code: "ACTIVITY_OBSERVATION_LOST", Detail: "x"}

		_, err := r.service.ApplyFix(context.Background(), `{`+findingText+`,"fix":"restart","offer":"abc"}`)

		refused := requireCode(t, err, "ACTIVITY_OBSERVATION_LOST")
		assert.Equal(t, "It is not known whether this was done.", refused.Detail)
	})
}

// The runs of a finding are judged to say whether one can be rolled back. A list only names where one under way stands,
// which the ledger knows.
func TestAListOfFindingsJudgesNoneToNameItsRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.runs = []fix.Run{{FixID: "restart", State: fix.State("cleared"), CanRollBack: true}}
		r.connect(t, "one", 1)

		listed := r.list(t, nil)

		require.NotEmpty(t, listed.Findings)
		assert.NotEmpty(t, listed.Findings[0].Fixes)
		assert.Zero(t, r.fixes.runsRead)
	})
}

func TestAFixOfEveryFindingOfACheckTakesTheFiringOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.offers = fix.Answer{State: checks.JudgeFires, Offers: []fix.Offer{{ID: "restart", Kind: fix.KindAction, Hash: "abc", Bulk: true}}}
		r.fixes.applied = fix.Applied{Record: "batch-1"}
		r.connect(t, "one", 3)
		listed := r.list(t, nil)
		require.Len(t, listed.Findings, 3)
		id := listed.Findings[1].ID
		of := `{"plugin":"` + plugin + `","connection":"one","id":"` + id + `"`

		offers, err := r.service.Offers(context.Background(), of+`}`)

		require.NoError(t, err)
		require.Len(t, offers.Fixes, 1)
		assert.Equal(t, 3, offers.Fixes[0].Several)
		assert.Equal(t, 3, offers.Fixes[0].Firing)

		answer, err := r.service.ApplyFixAll(context.Background(), of+`,"fix":"restart","token":"press-1"}`)

		require.NoError(t, err)
		assert.Equal(t, "batch-1", answer.Record)
		last := strings.Fields(r.fixes.asked[len(r.fixes.asked)-1])
		require.Len(t, last, 6, "the method, the fix, three findings and who asks")
		assert.Equal(t, []string{"applyAll", "restart", id}, last[:3], "the finding that was looked at comes first")
	})
}

// A snoozed finding was put away: the button does not count it, and a fix of several is told of it apart.
func TestASnoozedFindingIsNotFixedWithTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.offers = fix.Answer{State: checks.JudgeFires, Offers: []fix.Offer{{ID: "restart", Kind: fix.KindAction, Hash: "abc", Bulk: true}}}
		r.connect(t, "one", 3)
		listed := r.list(t, nil)
		require.Len(t, listed.Findings, 3)
		r.snoozed = listed.Findings[0].ID
		of := `{"plugin":"` + plugin + `","connection":"one","id":"` + listed.Findings[1].ID + `"`

		offers, err := r.service.Offers(context.Background(), of+`}`)
		require.NoError(t, err)
		assert.Equal(t, 2, offers.Fixes[0].Several)

		_, err = r.service.ApplyFixAll(context.Background(), of+`,"fix":"restart","token":"press-1"}`)
		require.NoError(t, err)
		assert.NotContains(t, r.fixes.asked[len(r.fixes.asked)-1], r.snoozed)
		require.Len(t, r.fixes.aside.Snoozed, 1)
		assert.Equal(t, r.snoozed, r.fixes.aside.Snoozed[0].Finding.ID)
	})
}

// press follows nothing: no window of a test is told how far a press is.
func press(ctx context.Context, _, _ string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

// A no to the question of several is a no: the sheet says nothing of it, as of a no to one fix.
func TestANoToAFixOfSeveralIsNotToldAsAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.applied = fix.Applied{Record: "batch-1"}
		r.fixes.err = resourcev2.NewError(apperror.CodeDeclined, "The request was not approved.")
		r.connect(t, "one", 2)
		listed := r.list(t, nil)

		_, err := r.service.ApplyFixAll(context.Background(),
			`{"plugin":"`+plugin+`","connection":"one","id":"`+listed.Findings[0].ID+`","fix":"restart","token":"press-1"}`)

		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, apperror.CodeDeclined, refused.Code)
		assert.Equal(t, activity.QuestionDeclined, refused.Detail)
		assert.Equal(t, "batch-1", refused.Instance)
	})
}

// Whatever refuses a fix of several does so before its first write.
func TestAFixOfSeveralThatRanOutOfTimeSaysThatNothingWasWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.fixes.err = context.DeadlineExceeded
		r.connect(t, "one", 2)

		_, err := r.service.ApplyFixAll(context.Background(),
			`{"plugin":"`+plugin+`","connection":"one","id":"`+r.list(t, nil).Findings[0].ID+`","fix":"restart","token":"press-1"}`)

		assert.Equal(t, "The provider did not answer in time. Nothing was written.", requireCode(t, err, "TIMEOUT").Detail)
	})
}
