package actions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type askedRig struct {
	service  *Service
	window   context.Context
	provider *pipelineGuardProvider
	request  resourcev2.ActionRequest
	apart    int
	last     access.Confirmation
	records  *hostactivity.Service
	hub      *Hub
	fixture  *registryFixture
}

// newAskedRig is a window's service over one action of the given effect, confirmation or not, with an approver apart that counts its questions and approves them.
func newAskedRig(t *testing.T, effect sdkaction.Effect, confirms bool) *askedRig {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, effect)
	if !confirms {
		fixture.list[0].Confirmation = nil
	}
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	rig := &askedRig{provider: provider, request: pipelineGuardRequest(fixture), records: usePipelineGuardRecorder(t, hub), hub: hub, fixture: fixture}
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, asked access.Confirmation) (bool, error) {
		rig.apart, rig.last = rig.apart+1, asked
		return true, nil
	})))
	first := &wailsDeleteWindow{id: 1}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) { add(first) }))
	controller := hubLanes{wailsLaneController: &wailsLaneController{Hub: hub, bulk: hub.RunBulk}}
	controller.hub = hub
	rig.service = NewService(&controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
	rig.window = invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, first), first.ID())
	return rig
}

func (r *askedRig) encoded(t *testing.T) string {
	t.Helper()
	encoded, err := json.Marshal(r.request)
	require.NoError(t, err)
	return string(encoded)
}

// The host refuses a run that needs the person's yes and has none: the window is answered with the question, and nothing runs.
func TestARunThatNeedsAYesAnswersTheQuestionAndRunsNothing(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	encoded := rig.encoded(t)

	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, encoded)
	require.NoError(t, err)
	require.NotNil(t, answer.Question)
	require.NotEmpty(t, answer.Question.ID)
	require.NotEmpty(t, answer.Question.Title)
	require.NotEmpty(t, answer.Question.Label)
	require.True(t, answer.Question.Destructive)
	require.Zero(t, rig.apart, "a window's own run asks no window apart")
	require.Zero(t, int(rig.provider.dispatches.Load()))

	ran, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, encoded, answer.Question.ID)
	require.NoError(t, err)
	require.Nil(t, ran.Question)
	require.Equal(t, 1, int(rig.provider.dispatches.Load()))

	// A question is good once.
	again, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, encoded, answer.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Question)
	require.Equal(t, 1, int(rig.provider.dispatches.Load()))
}

// A yes is for what was asked: the same question with another input is a new question.
func TestAYesIsBoundToWhatWasAsked(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	require.NotNil(t, answer.Question)

	// What is sent with the yes is not what was asked.
	other, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t)+" ", answer.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, other.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

// A form's button is the yes; a change that needs none runs on its press.
func TestAFormsButtonAndAChangeThatNeedsNoYesRunAtOnce(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	ran, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t), "")
	require.NoError(t, err)
	require.Nil(t, ran.Question)

	plain := newAskedRig(t, sdkaction.EffectWrite, false)
	ran, err = plain.service.RunAsking(plain.window, pipelineGuardPlugin, laneUnary, plain.encoded(t))
	require.NoError(t, err)
	require.Nil(t, ran.Question)
	require.Zero(t, rig.apart+plain.apart)
}

// A page fills an action's parameters itself: that is no form, hidden action or not, and its run from the page in front is asked in the window.
func TestAPagesOwnRunThatNeedsAYesIsAsked(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectWrite, true)
	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
	require.NoError(t, err)
	require.NotNil(t, answer.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

// The rails of a page's change that needs no yes: from the page in front it just runs; from a page the person is not at, and past a burst, it is asked in a window apart.
func TestAPagesChangeRunsUnaskedOnlyInFrontAndNotInABurst(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectWrite, false)
	_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRun, rig.encoded(t))
	require.NoError(t, err)
	require.Equal(t, 1, rig.apart, "a page the person is not at is asked for")

	rig = newAskedRig(t, sdkaction.EffectWrite, false)
	for range pageBurstLimit {
		_, err = rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
		require.NoError(t, err)
	}
	require.Zero(t, rig.apart)
	require.Equal(t, hostactivity.StartedFromPage, rig.records.Snapshot().Records[0].Presentation.Message, "the record says that nobody was asked in a window")
	_, err = rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
	require.NoError(t, err)
	require.Equal(t, 1, rig.apart, "the sixth change in two seconds is a script's")
}

// Script in the window can call any lane, so the rails are the window's and not a page's.
func TestABurstIsAskedApartOnEveryLane(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectWrite, false)
	for range pageBurstLimit {
		_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
		require.NoError(t, err)
	}
	require.Zero(t, rig.apart)
	_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	require.Equal(t, 1, rig.apart)
}

// A plugin that runs code in the window and has no process of its own has no access of its own: while one is enabled, what needs a yes is asked apart.
func TestACodeOnlyPluginHasWhatNeedsAYesAskedApart(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	rig.hub.SetUnbackedUI(func() bool { return true })
	answer, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t), "")
	require.NoError(t, err)
	require.Nil(t, answer.Question)
	require.Equal(t, 1, rig.apart)
}

// A page served to a browser is no window of the host's: it has no dialog and its yes is not taken.
func TestABrowserPageIsAskedAsBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sweep = time.Millisecond
		page := &wailsTestPage{id: 1, client: "browser-document"}
		var socket atomic.Pointer[wailsTestPage]
		socket.Store(page)
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(client string) application.Window {
			if current := socket.Load(); current != nil && current.client == client {
				return current
			}
			return nil
		}, sweep))
		defer func() {
			socket.Store(nil)
			time.Sleep(3 * sweep)
			synctest.Wait()
		}()
		rig := newAskedRig(t, sdkaction.EffectDestructive, true)
		rig.service.windows = invocation.NewAuthenticatedWindows(realm)
		browser := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)
		answer, err := rig.service.RunApproved(browser, pipelineGuardPlugin, laneUnary, rig.encoded(t), "")
		require.NoError(t, err)
		require.Nil(t, answer.Question)
		require.Equal(t, 1, rig.apart, "a browser page is asked in the host's own window")
	})
}

// A yes to no question is a form's button: an action with nothing to enter has no form.
func TestAnEmptyYesNeedsAForm(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	rig.hub.SetUnbackedUI(nil)
	rig.fixture.list[0].ParamsSchema = nil
	answer, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t), "")
	require.NoError(t, err)
	require.NotNil(t, answer.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

func TestAQuestionExpires(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	now := time.Unix(100, 0)
	rig.service.asked.now = func() time.Time { return now }
	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	now = now.Add(questionLife)
	late, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t), answer.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, late.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

// A delete's yes is to what its question showed: what has come to depend on it since is asked again, and a form's button deletes nothing.
func TestADeletesYesIsHeldToWhatWasShown(t *testing.T) {
	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{DependentCounts: &access.DependentCounts{Total: &access.DependentNumber{N: 3}}}
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + wailsTestDeleteToken() + `"}`

	form, err := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, "")
	require.NoError(t, err)
	require.NotNil(t, form.Question, "a delete has no form")
	require.Equal(t, "3 resources depend on it.", form.Question.Dependents)

	f.now = &DeleteEvidence{Finalizers: []string{"example.org/wait"}}
	f.now.FinalizersDigest.Add("example.org/wait")
	_, err = f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, form.Question.ID)
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused, "the object holds what the question did not show")
	require.Equal(t, "Changed since you were asked: New finalizer: example.org/wait. It was not deleted.", refused.Detail)
	require.Zero(t, f.dispatched.Load())
}

// The shell that draws no question calls Run as it always did: it is asked in the host's own window, and never answered with a question it would drop.
func TestACallerOfRunIsAskedInTheHostsWindow(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	answer, err := rig.service.Run(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	require.Nil(t, answer.Question)
	require.Equal(t, 1, rig.apart)
	require.EqualValues(t, 1, rig.provider.dispatches.Load())

	f := newWailsDeleteFixture(t)
	done := f.start(wailsTestDeleteToken())
	receiveConsentTest(t, f.prompt)
	f.decision <- true
	requireWailsDeleteAccepted(t, done)
}

// A question lives two minutes, and so does the delete's own token while it is open; a withdrawal is remembered as long.
func TestALateYesToADeleteDeletesAndAWithdrawnOneDoesNot(t *testing.T) {
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	for _, withdrawn := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newWailsDeleteFixture(t)
			token := wailsTestDeleteToken()
			encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + token + `"}`
			asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
			require.NoError(t, err)
			require.NotNil(t, asked.Question)
			time.Sleep(60 * time.Second)
			if withdrawn {
				f.withdraw(t, token)
			}
			time.Sleep(30 * time.Second)
			_, err = f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, asked.Question.ID)
			if withdrawn {
				require.Error(t, err)
				require.Zero(t, f.dispatched.Load())
				return
			}
			require.NoError(t, err)
			require.EqualValues(t, 1, f.dispatched.Load())
		})
	}
}

// What a page filled in by itself is listed in the small dialog; what it cannot list whole is asked apart.
func TestTheSmallDialogListsWhatTheTitleDoesNotSay(t *testing.T) {
	confirmation := access.Confirmation{
		Title: "Set image?", Label: "Set", TitleParts: []access.TitlePart{{Text: "web", Value: true, Name: "container"}},
		Parameters: []access.Given{{Name: "container", Value: "web"}, {Name: "image", Value: "registry/web:2"}, {Name: "unused", Unset: true}},
	}
	rows, whole := showable(&confirmation)
	require.True(t, whole)
	require.Equal(t, []access.Given{{Name: "image", Value: "registry/web:2"}}, rows)
	require.Equal(t, rows, windowQuestion(&confirmation, nil).Given)

	confirmation.Parameters = []access.Given{{Name: "script", Value: "one\ntwo"}}
	_, whole = showable(&confirmation)
	require.False(t, whole)
}

// A rail asks once, apart: no dialog first.
func TestARailAsksOnce(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	rig.hub.SetUnbackedUI(func() bool { return true })
	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	require.Nil(t, answer.Question)
	require.Equal(t, 1, rig.apart)
}

// Deleting a container takes what people put in it: its name is typed. The plugin says which types those are.
func TestDeletingAContainerTakesItsName(t *testing.T) {
	const reference = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`
	for holds, typed := range map[bool]string{false: "", true: "opaque"} {
		f := newWailsDeleteFixture(t)
		f.holds = holds
		encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + reference + `}],"token":"` + wailsTestDeleteToken() + `"}`
		asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
		require.NoError(t, err)
		require.NotNil(t, asked.Question)
		require.Equal(t, typed, asked.Question.TypedName)
	}
}

const deletedObject = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"},"incarnation":"uid"}`

// A question read for longer than it lives is asked again: the delete's old token does not end it as a timeout.
func TestAnExpiredDeleteQuestionIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + deletedObject + `}],"token":"` + wailsTestDeleteToken() + `"}`
		asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
		require.NoError(t, err)
		time.Sleep(3 * time.Minute)
		late, err := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, asked.Question.ID)
		require.NoError(t, err)
		require.NotNil(t, late.Question)
		require.Zero(t, f.dispatched.Load())
		done, err := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, late.Question.ID)
		require.NoError(t, err)
		require.Nil(t, done.Question)
		require.EqualValues(t, 1, f.dispatched.Load())
	})
}

// A server that refuses a delete answered it: the object is not deleted and the reason is the server's. One that did not answer leaves it unknown.
func TestAServersRefusalOfADeleteIsAnOutcome(t *testing.T) {
	// The host words a provider's error for the public on its way out, and keeps what it was.
	require.True(t, refused(apperror.ForResource(MarkRefused(resourcev2.NewError("FORBIDDEN", "no")), "r")))
	require.False(t, refused(resourcev2.NewError("FORBIDDEN", "the host's own")))
	for code, status := range map[string]string{
		"FORBIDDEN": deleteFailed, "RESOURCE_LIMIT": deleteUncertain, "PERMISSION_DENIED": deleteFailed, "CONFLICT": deleteFailed, "UNAVAILABLE": deleteUncertain,
		// The host's own reading of a reply says these too, of a delete that may have been made.
		"UNSUPPORTED": deleteUncertain, "INVALID_REQUEST": deleteUncertain,
	} {
		f := newWailsDeleteFixture(t)
		f.reply = MarkRefused(resourcev2.NewError(code, "namespace default may not be deleted"))
		done := f.start(wailsTestDeleteToken())
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		reply := receiveConsentTest(t, done)
		require.NoError(t, reply.err)
		require.Equal(t, status, reply.result.Delete.Outcomes[0].Status, code)
		if status == deleteFailed {
			said := "namespace default may not be deleted"
			// A denial's sentence is shown only as the plugin's own, never as the host's.
			if code == "FORBIDDEN" || code == "PERMISSION_DENIED" {
				said = wailsTestDeletePlugin + " says: " + said
			}
			require.Equal(t, said, reply.result.Delete.Outcomes[0].Error.Detail)
		}
	}
}

// A plugin that says that the outcome is not known is believed, whatever class its error names.
func TestAnUnknownOutcomeIsNoRefusalWhateverItsClass(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "PERMISSION_DENIED", "UNAUTHORIZED", "INVALID_INPUT", "CONFLICT", "NOT_FOUND"} {
		marked := MarkRefused(MarkOutcomeUnknown(resourcev2.NewError(code, "namespace default may not be deleted")))
		require.False(t, refused(apperror.ForResource(marked, "r")), code)
		require.Empty(t, refusalReason(marked), code)
		f := newWailsDeleteFixture(t)
		f.reply = marked
		done := f.start(wailsTestDeleteToken())
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		reply := receiveConsentTest(t, done)
		require.NoError(t, reply.err)
		require.Equal(t, deleteUncertain, reply.result.Delete.Outcomes[0].Status, code)
	}
}

// A rail holds a delete: the window that asks is told so, with nothing else asked yet, so that it takes its own early dialog away before the host's window asks.
func TestADeleteUnderARailIsSaidToTheWindowFirstAndThenAskedApart(t *testing.T) {
	f := newWailsDeleteFixture(t)
	rail := true
	f.hub.SetUnbackedUI(func() bool { return rail })
	encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + deletedObject + `}],"token":"` + wailsTestDeleteToken() + `"}`
	said, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
	require.NoError(t, err)
	require.NotNil(t, said.Question)
	require.True(t, said.Question.Apart)
	require.Empty(t, f.prompt, "nothing is asked apart while the window still draws its own dialog")

	// The rail has lapsed: nobody saw anything, so it is still asked apart.
	rail = false
	done := make(chan RunResult, 1)
	go func() {
		result, runErr := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, said.Question.ID)
		assert.NoError(t, runErr)
		done <- result
	}()
	receiveConsentTest(t, f.prompt)
	f.decision <- true
	require.Nil(t, receiveConsentTest(t, done).Question)
	require.EqualValues(t, 1, f.dispatched.Load())
}

// The host's own window asks for the word too, where a rail or a window with no dialog of its own has it ask.
func TestTheHostsWindowTakesTheNameOfAContainerAndTheCountOfMany(t *testing.T) {
	one := deletedObject
	many := make([]string, manyTargets+1)
	for i := range many {
		many[i] = strings.Replace(deletedObject, `"id":"opaque"`, `"id":"opaque-`+strconv.Itoa(i)+`"`, 1)
	}
	for _, asked := range []struct {
		targets []string
		holds   bool
		typed   string
	}{{[]string{one}, false, ""}, {[]string{one}, true, "opaque"}, {many, false, strconv.Itoa(manyTargets + 1)}} {
		f := newWailsDeleteFixture(t)
		f.holds = asked.holds
		references := make([]string, len(asked.targets))
		for i, target := range asked.targets {
			references[i] = `{"reference":` + target + `}`
		}
		encoded := `{"route":{"connection":"conn-1"},"targets":[` + strings.Join(references, ",") + `],"token":"` + wailsTestDeleteToken() + `"}`
		done := make(chan error, 1)
		go func() {
			_, runErr := f.service.Run(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
			done <- runErr
		}()
		receiveConsentTest(t, f.prompt)
		require.Equal(t, asked.typed, f.last.Load().TypedName)
		f.decision <- false
		require.NoError(t, ignoreDeclined(receiveConsentTest(t, done)))
	}
}

// newBulkAskedRig is the asked rig over one destructive action of an instance that a batch may run.
func newBulkAskedRig(t *testing.T) *askedRig {
	t.Helper()
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	rig.fixture.list[0].Scope, rig.fixture.list[0].ParamsSchema, rig.fixture.list[0].Bulk = sdkaction.ScopeInstance, nil, true
	rig.request = pipelineGuardRequest(rig.fixture)
	target := rig.request.TypeTarget
	rig.request.Reference = resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "deployment-1", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}}}
	rig.request.TypeTarget = nil
	rig.request.ExpectedDescriptor = &rig.fixture.list[0]
	return rig
}

// A plugin's destructive action on more than twenty takes the count, in the window's dialog and in the host's own window. testdata/bulk
// holds what the host's window is sent, which the test of the consent page draws. BULK_UPDATE_GOLDEN=1 writes it again.
func TestAPluginsDestructiveBatchOfManyTakesItsCount(t *testing.T) {
	for count, typed := range map[int]string{manyTargets: "", manyTargets + 1: "21"} {
		rig := newBulkAskedRig(t)
		requests := make([]resourcev2.ActionRequest, count)
		for i := range requests {
			requests[i] = rig.request
			requests[i].Reference.Address.ID = "deployment-" + strconv.Itoa(i+1)
		}
		body, err := json.Marshal(map[string]any{"requests": requests})
		require.NoError(t, err)
		answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneBulk, string(body))
		require.NoError(t, err)
		require.NotNil(t, answer.Question)
		require.Equal(t, typed, answer.Question.TypedName)

		// The caller that asks no question of its own, as the old shell does, has the host's window ask.
		_, err = rig.service.Run(rig.window, pipelineGuardPlugin, laneBulk, string(body))
		require.NoError(t, err)
		require.Equal(t, 1, rig.apart)
		require.Equal(t, typed, rig.last.TypedName)

		asked := rig.last
		asked.ID, asked.SessionID, asked.InvocationID, asked.RequestedAt = "question", "window", "call", time.Time{}
		sent, err := json.MarshalIndent(asked, "", "  ")
		require.NoError(t, err)
		file := "testdata/bulk/consent-" + strconv.Itoa(count) + ".json"
		if os.Getenv("BULK_UPDATE_GOLDEN") != "" {
			require.NoError(t, os.MkdirAll("testdata/bulk", 0o755))
			require.NoError(t, os.WriteFile(file, append(sent, '\n'), 0o600))
		}
		held, err := os.ReadFile(file)
		require.NoError(t, err)
		require.JSONEq(t, string(held), string(sent))
	}
}

// A batch whose values the small dialog cannot list whole is asked apart, as a single run is.
func TestABatchWithValuesTheDialogCannotListIsAskedApart(t *testing.T) {
	rig := newBulkAskedRig(t)
	rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"script": {Kind: "string", String: "one\ntwo"}}}
	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneBulk, `{"requests":[`+rig.encoded(t)+`]}`)
	require.NoError(t, err)
	require.Nil(t, answer.Question)
	require.Equal(t, 1, rig.apart)
}

// An object whose record was not read may be held by something nobody saw: the yes given before the question was read does not stand.
func TestADeleteQuestionWarnsWhereTheRecordWasNotRead(t *testing.T) {
	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{Unrecorded: true}
	encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + deletedObject + `}],"token":"` + wailsTestDeleteToken() + `"}`
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
	require.NoError(t, err)
	require.Equal(t, "Its record could not be read, so what may keep it is not known.", asked.Question.Warning)
}

// Finalizers are on every claim and every container of a kind: no warning, so that a quick yes is one yes.
func TestADeleteQuestionDoesNotWarnOfFinalizers(t *testing.T) {
	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{Finalizers: []string{"example.io/protect"}}
	encoded := deleteOfOne()
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
	require.NoError(t, err)
	require.Empty(t, asked.Question.Warning)
}

func deleteOfOne() string {
	return `{"route":{"connection":"conn-1"},"targets":[{"reference":` + deletedObject + `}],"token":"` + wailsTestDeleteToken() + `"}`
}

// The read after the yes is the one before the DELETE: the object is not read a third time, and leaving while it is read takes nothing back.
func TestAYesInTheWindowReadsOnceAndIsNotTakenBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		token := wailsTestDeleteToken()
		encoded := `{"route":{"connection":"conn-1"},"targets":[{"reference":` + deletedObject + `}],"token":"` + token + `"}`
		asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
		require.NoError(t, err)
		read := make(chan struct{})
		f.reading = func(context.Context) error {
			<-read
			return nil
		}
		done := make(chan RunResult, 1)
		go func() {
			result, runErr := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, asked.Question.ID)
			assert.NoError(t, runErr)
			done <- result
		}()
		synctest.Wait()
		f.withdraw(t, token)
		synctest.Wait()
		close(read)
		result := <-done
		require.NotNil(t, result.Delete, "the delete was dropped")
		require.Equal(t, deleteAccepted, result.Delete.Outcomes[0].Status)
		require.EqualValues(t, 1, f.rechecks.Load(), "the object is read once after the yes, before its DELETE")
	})
}

// Nothing is sent long after its yes, whichever window took it.
func TestNothingIsSentLongAfterItsYes(t *testing.T) {
	for _, apart := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newWailsDeleteFixture(t)
			late := func(context.Context) error {
				time.Sleep(3 * time.Minute)
				return nil
			}
			var err error
			if apart {
				f.recheck = late
				done := f.start(wailsTestDeleteToken())
				receiveConsentTest(t, f.prompt)
				f.decision <- true
				err = (<-done).err
			} else {
				encoded := deleteOfOne()
				asked, askErr := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
				require.NoError(t, askErr)
				f.reading = late
				_, err = f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, asked.Question.ID)
			}
			var refused *apperror.AppError
			require.ErrorAs(t, err, &refused)
			require.Equal(t, "No answer. Nothing was sent.", refused.Detail)
			require.True(t, refused.NotDispatched)
			require.Zero(t, f.dispatched.Load())
			// The read that did not answer ends by itself.
			time.Sleep(time.Hour)
		})
	}
}

// The two minutes pass by the wall clock too, which runs while a computer sleeps and the runtime's own clock does not: nothing is sent on a yes from before.
func TestAYesDoesNotOutliveASleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWailsDeleteFixture(t)
		var slept atomic.Bool
		f.hub.registry.now = func() time.Time {
			if slept.Load() {
				return time.Now().Add(3 * time.Minute)
			}
			return time.Now()
		}
		f.recheck = func(context.Context) error {
			slept.Store(true)
			return nil
		}
		done := f.start(wailsTestDeleteToken())
		receiveConsentTest(t, f.prompt)
		f.decision <- true
		var refused *apperror.AppError
		require.ErrorAs(t, (<-done).err, &refused)
		require.Equal(t, "No answer. Nothing was sent.", refused.Detail)
		require.Zero(t, f.dispatched.Load())
	})
}

// What the run's record says of a refused delete is the server's reason, not only that one was denied.
func TestARefusedDeleteSaysWhyInItsRecord(t *testing.T) {
	f := newWailsDeleteFixture(t)
	f.reply = MarkRefused(resourcev2.NewError("FORBIDDEN", "namespace default may not be deleted"))
	done := f.start(wailsTestDeleteToken())
	receiveConsentTest(t, f.prompt)
	f.decision <- true
	reply := receiveConsentTest(t, done)
	require.NoError(t, reply.err)
	require.Contains(t, reply.result.Delete.Record.Presentation.Message, wailsTestDeletePlugin+" says: namespace default may not be deleted")
}

// The small dialog says one line, what depends on it only where the host knows, and takes a typed word past twenty things.
func TestWindowQuestion(t *testing.T) {
	confirmation := access.Confirmation{Title: "Delete things?", Message: "This is final.\nMore.", Label: "Delete", Effect: string(sdkaction.EffectDestructive)}
	require.Empty(t, windowQuestion(&confirmation, nil).TypedName, "typing is for deletes, which say so themselves")
	require.Equal(t, "This is final.", windowQuestion(&confirmation, nil).Message)
	require.Empty(t, windowQuestion(&confirmation, nil).Dependents)

	none := access.NotCounted()
	require.Equal(t, "Dependents not known.", dependentsLine(&none, nil), "not known is not said as none")
	named := func(string) string { return "Entry" }
	three := &access.DependentCounts{Total: &access.DependentNumber{N: 3}, ByType: []access.DependentCount{{Type: "a::v1::Entry", DependentNumber: access.DependentNumber{N: 3}}}}
	require.Equal(t, "3 × Entry depend on it.", dependentsLine(three, named))
	require.Equal(t, "3 resources depend on it.", dependentsLine(three, nil))
	three.OmittedTypes = 1
	require.Equal(t, "3 resources depend on it.", dependentsLine(three, named))
}

func ignoreDeclined(err error) error {
	var declined *apperror.AppError
	if errors.As(err, &declined) && declined.Code == apperror.CodeDeclined {
		return nil
	}
	return err
}

// A batch's yes is to the connection its question was about, as a single run's is.
func TestABatchesYesDoesNotFollowAConnectionThatMoved(t *testing.T) {
	rig := newBulkAskedRig(t)
	encoded := `{"requests":[` + rig.encoded(t) + `]}`
	asked, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneBulk, encoded)
	require.NoError(t, err)
	require.NotNil(t, asked.Question)
	rig.fixture.catalog.Stamp.Binding = "another"
	again, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneBulk, encoded, asked.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Question, "asked again of the connection as it is now")
	require.Equal(t, askedAnew, again.Question.Warning)
	require.Empty(t, asked.Question.Warning)
}

// A connection that was only started anew asks again too, and nothing that the person saw has changed.
func TestABatchesYesAfterAReconnectSaysThatOnly(t *testing.T) {
	rig := newBulkAskedRig(t)
	encoded := `{"requests":[` + rig.encoded(t) + `]}`
	asked, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneBulk, encoded)
	require.NoError(t, err)
	rig.fixture.catalog.Stamp.Epoch++
	again, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneBulk, encoded, asked.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Question)
	require.Equal(t, askedReconnected, again.Question.Warning)
}

// A declaration that changed under the question may ask for more than the question showed: the yes is asked again.
func TestADeletesYesDoesNotFollowADeclarationThatChanged(t *testing.T) {
	f := newWailsDeleteFixture(t)
	encoded := deleteOfOne()
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, encoded)
	require.NoError(t, err)
	f.digest, f.holds = "changed", true
	again, err := f.service.RunApproved(f.caller, wailsTestDeletePlugin, laneDelete, encoded, asked.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Question)
	require.Equal(t, askedAnew, again.Question.Warning)
	require.Equal(t, "opaque", again.Question.TypedName)
	require.Zero(t, f.dispatched.Load())
}

// What the delete's evidence warns of is on the question, where a yes given before it was read does not stand.
func TestADeleteQuestionSaysTheEvidencesWarnings(t *testing.T) {
	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{Warnings: []string{"Cleanup can take time."}}
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, deleteOfOne())
	require.NoError(t, err)
	require.Equal(t, "Cleanup can take time.", asked.Question.Warning)
}

// A count that is a lower bound stays one, however it was summed.
func TestACountThatIsALowerBoundIsSaidAsOne(t *testing.T) {
	counts := &access.DependentCounts{Total: &access.DependentNumber{N: 3, AtLeast: true}}
	require.Equal(t, "At least 3 resources depend on it.", dependentsLine(totalDependents([]*access.DependentCounts{counts}), nil))
	require.Equal(t, "At least 3 resources depend on it.", dependentsLine(counts, nil))
}

// A question nobody can answer any more is not kept because its window asks nothing else.
func TestAnExpiredQuestionOfAnyWindowIsForgotten(t *testing.T) {
	now := time.Unix(0, 0)
	questions := askedQuestions{now: func() time.Time { return now }}
	questions.add(invocation.Principal{}, "p", laneUnary, "one", &questionSlot{})
	now = now.Add(questionLife)
	admitted, err := invocation.NewBoundary(nil).Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "resource.Mutate", invocation.Target{})
	require.NoError(t, err)
	request, ok := invocation.FromContext(admitted)
	require.True(t, ok)
	questions.add(request.Principal(), "p", laneUnary, "two", &questionSlot{})
	require.Len(t, questions.held, 1)
}

// A withdrawal holds however old the token is: a question answered late sends the call with that token.
func TestAWithdrawalOfAnOldTokenStillHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		flights := deleteFlights{}
		token, err := parseDeleteToken(wailsTestDeleteToken())
		require.NoError(t, err)
		key := deleteFlightKey{plugin: "p", token: token}
		time.Sleep(deleteMarkerLife + time.Second)
		require.NoError(t, flights.withdraw(key))
		require.Error(t, flights.begin(t.Context(), key, func() {}, true))
	})
}

// The host's note that not all was listed is about its own limit or a graph not yet read: nothing a person decides differently on.
func TestTheHostsOwnLimitIsNoWarning(t *testing.T) {
	const limit = "Some provider deletion evidence could not be shown."
	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{Warnings: []string{limit}, Limited: true}
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, deleteOfOne())
	require.NoError(t, err)
	require.Empty(t, asked.Question.Warning)
	require.Empty(t, deleteChanges([]*DeleteEvidence{{}}, DeleteRecheck{Evidence: []*DeleteEvidence{{Warnings: []string{limit}, Limited: true}}}))
}

// A delete that has its yes holds no second question back: it may take long, and the other is about other objects.
func TestADeleteWithItsYesDoesNotRefuseTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		flights := deleteFlights{entries: map[deleteFlightKey]deleteFlight{}}
		first, err := parseDeleteToken(wailsTestDeleteToken())
		require.NoError(t, err)
		second, err := parseDeleteToken(wailsTestDeleteToken())
		require.NoError(t, err)
		require.NoError(t, flights.begin(t.Context(), deleteFlightKey{plugin: "p", token: first}, func() {}, false))
		require.NoError(t, flights.approve(deleteFlightKey{plugin: "p", token: first}))
		require.NoError(t, flights.begin(t.Context(), deleteFlightKey{plugin: "p", token: second}, func() {}, false))
	})
}

// One that is a lower bound is still said as one.
func TestOneThatIsALowerBoundIsSaidAsAtLeastOne(t *testing.T) {
	counts := &access.DependentCounts{Total: &access.DependentNumber{N: 1, AtLeast: true}}
	require.Equal(t, "At least 1 resource depends on it.", dependentsLine(counts, nil))
	require.Equal(t, "At least 1 resource depends on it.", dependentsLine(totalDependents([]*access.DependentCounts{counts}), nil))
}

// What the provider warns of never costs the line that a record was not read: neither its length nor words that cannot be shown.
func TestAnUnreadRecordIsSaidBesideAnyWarning(t *testing.T) {
	const unread = "1 of 2 records could not be read, so what may keep them is not known."
	for _, warning := range []string{strings.Repeat("a long warning ", 40), "token=abcdefghijklmnopqrstuvwxyz0123456789ABCD"} {
		said := deleteWarning([]*DeleteEvidence{{Warnings: []string{warning}}, {Unrecorded: true}})
		require.Contains(t, said, unread)
		require.LessOrEqual(t, len([]rune(said)), warningRunes)
	}
}

// A warning that cannot be shown is said to be there, whatever else the targets warn of.
func TestAWarningThatCannotBeShownIsSaidToBeThere(t *testing.T) {
	const hidden = "The provider warned about this deletion, in words that cannot be shown."
	require.Equal(t, hidden, deleteWarning([]*DeleteEvidence{{WarningsCut: true}}))
	said := deleteWarning([]*DeleteEvidence{{Warnings: []string{strings.Repeat("a long warning ", 40)}}, {WarningsCut: true}})
	require.Contains(t, said, "a long warning")
	require.Contains(t, said, hidden)
	require.LessOrEqual(t, len([]rune(said)), warningRunes)
}

// The count of what depends on a target is a courtesy of a question: it waits a moment in the window's dialog, and a yes waits for none.
func TestAnActionsCountNeverHoldsItsYes(t *testing.T) {
	for _, lane := range []string{laneUnary, laneBulk} {
		t.Run(lane, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newBulkAskedRig(t)
				rig.request.Input = resourcev2.Value{Kind: "null"}
				var counts atomic.Int32
				rig.hub.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) access.DependentCounts {
					counts.Add(1)
					<-ctx.Done()
					return access.NotCounted()
				}))
				encoded := rig.encoded(t)
				if lane == laneBulk {
					encoded = `{"requests":[` + encoded + `]}`
				}
				began := time.Now()
				asked, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, lane, encoded)
				require.NoError(t, err)
				require.NotNil(t, asked.Question)
				require.Equal(t, CountWait, time.Since(began))
				require.EqualValues(t, 1, counts.Load())
				began = time.Now()
				ran, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, lane, encoded, asked.Question.ID)
				require.NoError(t, err)
				require.Nil(t, ran.Question)
				require.Zero(t, time.Since(began))
				require.EqualValues(t, 1, counts.Load(), "nothing is counted for a yes")
				synctest.Wait()
				rig.hub.Runs().StopAll()
			})
		})
	}
}

// A count that was tried and did not come is said not to be known; where none was tried, or none depends, nothing is said.
func TestACountThatDidNotComeIsSaidNotToBeKnown(t *testing.T) {
	none := access.NotCounted()
	require.Equal(t, "Dependents not known.", dependentsLine(totalDependents([]*access.DependentCounts{&none, &none}), nil))
	require.Empty(t, dependentsLine(totalDependents([]*access.DependentCounts{nil}), nil))
	require.Empty(t, dependentsLine(&access.DependentCounts{Total: &access.DependentNumber{N: 0}}, nil))
	require.Equal(t, "Dependents not known.", dependentsLine(&access.DependentCounts{Total: &access.DependentNumber{N: 0}, Partial: true}, nil))

	f := newWailsDeleteFixture(t)
	f.shows = &DeleteEvidence{DependentCounts: &none}
	asked, err := f.service.RunAsking(f.caller, wailsTestDeletePlugin, laneDelete, deleteOfOne())
	require.NoError(t, err)
	require.Equal(t, "Dependents not known.", asked.Question.Dependents)
	require.Empty(t, asked.Question.Warning, "it is no warning")
}

// A read's yes hands something out, and no form and no sheet stands for it: a call that says "yes" with no question behind it is asked, on every lane.
func TestAReadThatNeedsAYesIsAskedThoughTheCallSaysYes(t *testing.T) {
	for _, lane := range []string{laneUnary, laneRead, laneRun, laneFront} {
		t.Run(lane, func(t *testing.T) {
			rig := newAskedRig(t, sdkaction.EffectRead, true)

			_, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, lane, rig.encoded(t), "")

			require.NoError(t, err)
			require.Equal(t, 1, rig.apart)
		})
	}
}

// An action of the access group hands out a credential or widens who holds one, as the token request does: a write with no form, which a page's "yes" with no
// question behind it ran unasked.
func TestAnAccessActionThatNeedsAYesIsAskedThoughTheCallSaysYes(t *testing.T) {
	for _, lane := range []string{laneUnary, laneRun, laneFront} {
		t.Run(lane, func(t *testing.T) {
			rig := newAskedRig(t, sdkaction.EffectWrite, true)
			rig.fixture.list[0].Group, rig.fixture.list[0].ParamsSchema = "access", nil
			rig.request.Input = resourcev2.Value{Kind: "null"}

			_, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, lane, rig.encoded(t), "")

			require.NoError(t, err)
			require.Equal(t, 1, rig.apart)
		})
	}
}

// Where the action takes parameters, as Run Command does, its form's button is the one question: what script gains by it, a shell in the Pod gives already.
func TestAnAccessActionWithAFormIsAskedOnce(t *testing.T) {
	for _, lane := range []string{laneUnary, laneRun, laneFront} {
		t.Run(lane, func(t *testing.T) {
			rig := newAskedRig(t, sdkaction.EffectDestructive, true)
			rig.fixture.list[0].Group, rig.fixture.list[0].Presentation = "access", nil

			_, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, lane, rig.encoded(t), "")

			require.NoError(t, err)
			require.Zero(t, rig.apart, "the form's button was the yes")
		})
	}
}

// A batch is held to the same rule: no yes of the window's stands for a batch of an access action with no form.
func TestABatchOfAnAccessActionIsAskedApart(t *testing.T) {
	rig := newBulkAskedRig(t)
	rig.fixture.list[0].Group, rig.fixture.list[0].ParamsSchema = "access", nil
	rig.request.Input = resourcev2.Value{Kind: "null"}
	body := `{"requests":[` + rig.encoded(t) + `]}`

	answer, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneBulk, body)
	require.NoError(t, err)
	require.Nil(t, answer.Question, "no dialog of the window asks it")
	require.Equal(t, 1, rig.apart)

	_, err = rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneBulk, body, "")
	require.NoError(t, err)
	require.Equal(t, 2, rig.apart)
}

// An access action closed to agents is asked apart though it takes parameters: a schema a later plugin gives the token request does not take its question away.
func TestAnAccessActionClosedToAgentsIsAskedThoughItHasAForm(t *testing.T) {
	for _, lane := range []string{laneUnary, laneRun, laneFront} {
		t.Run(lane, func(t *testing.T) {
			rig := newAskedRig(t, sdkaction.EffectWrite, true)
			rig.fixture.list[0].Group, rig.fixture.list[0].Presentation = "access", &sdkaction.Presentation{Agent: new(false)}

			_, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, lane, rig.encoded(t), "")

			require.NoError(t, err)
			require.Equal(t, 1, rig.apart)
		})
	}
}
