package actions

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pinnedRig is a fix rig that keeps the revision each dry run and each write was sent with, "" for none.
type pinnedRig struct {
	*runFixRig
	previews, writes []string
	// preview answers the nth dry run, from 1.
	preview func(n int) sdkaction.Preview
}

func sentRevision(request resourcev2.ActionRequest) string {
	if request.ExpectedRevision == nil {
		return ""
	}
	return *request.ExpectedRevision
}

func revisionPreview(revision string, warnings ...string) sdkaction.Preview {
	return sdkaction.Preview{
		Changes:  []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}},
		Warnings: warnings, Revision: revision,
	}
}

func newPinnedRig(t *testing.T, declare ...func(*fixRig)) *pinnedRig {
	t.Helper()
	r := &pinnedRig{runFixRig: newRunFixRig(t, declare...), previews: nil, writes: nil, preview: func(int) sdkaction.Preview { return revisionPreview("r1") }}
	r.plugin.preview = func(_ context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		r.previews = append(r.previews, sentRevision(request))
		return r.preview(len(r.previews)), nil
	}
	r.plugin.run = func(_ context.Context, request resourcev2.ActionRequest) {
		r.writes = append(r.writes, sentRevision(request))
	}
	return r
}

func (r *pinnedRig) runFix() (string, error) {
	id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)
	synctest.Wait()
	return id, err
}

func TestFixRunHoldsItsSecondDryRunAndItsWriteToThePreviewedRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)

		_, err := r.runFix()

		require.NoError(t, err)
		require.Equal(t, []string{"", "r1"}, r.previews)
		require.Equal(t, []string{"r1"}, r.writes)
		require.Nil(t, r.request.ExpectedRevision, "the caller's request is not changed")
	})
}

func TestFixRunAsksNothingWhereThePreviewStatesNoRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		r.preview = func(int) sdkaction.Preview { return revisionPreview("") }

		id, err := r.runFix()

		require.ErrorContains(t, err, "This action cannot hold a fix to the previewed object.")
		require.Empty(t, id)
		require.Empty(t, r.asked)
		require.Empty(t, r.writes)
	})
}

func TestFixRunIsRefusedWhereTheSecondDryRunIsNotTheOneThePersonSaw(t *testing.T) {
	for name, second := range map[string]sdkaction.Preview{
		"the same changes of another revision": revisionPreview("r2", "Restarts."),
		"no revision":                          revisionPreview("", "Restarts."),
		"a warning the person did not see":     revisionPreview("r1", "Restarts.", "Deletes the data."),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPinnedRig(t)
				r.preview = func(n int) sdkaction.Preview {
					if n == 1 {
						return revisionPreview("r1", "Restarts.")
					}
					return second
				}

				_, err := r.runFix()

				require.ErrorContains(t, classifyRunError(err, false), "It changed while you were asked.")
				require.Empty(t, r.writes)
				records := r.service.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		r.preview = func(n int) sdkaction.Preview {
			if n == 1 {
				return revisionPreview("r1", "Restarts.")
			}
			return revisionPreview("r1")
		}
		_, err := r.runFix()
		require.NoError(t, err, "a warning that is gone takes nothing from what was approved")
		require.Len(t, r.writes, 1)
	})
}

// A plugin that writes nothing because the object moved answers CONFLICT: the run failed, it is not unknown.
func TestFixRunAConflictAtTheWriteIsARefusalThatWroteNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		r.plugin.fail = resourcev2.NewError("CONFLICT", "The object moved.")

		_, err := r.runFix()

		require.NoError(t, err, "the run started; its record says how it ended")
		require.Equal(t, []string{"r1"}, r.writes)
		require.Equal(t, string(sdkaction.OutcomeFailed), r.service.Snapshot().Records[0].Task.State)
	})
}

// A catalog that expired while the person was asked is read again: the run is still held to the revision that was seen.
func TestFixRunKeepsItsPinOverARegistryRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		var loads int64
		r.hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
			loads = r.loads.Load()
			r.hub.registry.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
			return true, nil
		})))

		_, err := r.runFix()

		require.NoError(t, err)
		require.Greater(t, r.loads.Load(), loads, "the catalog was read again")
		require.Equal(t, []string{"", "r1"}, r.previews)
		require.Equal(t, []string{"r1"}, r.writes)
	})
}

func TestRunWithoutAnOriginIsHeldToNoRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)

		preview, _, err := r.hub.Preview(r.window, pipelineGuardPlugin, r.request)
		require.NoError(t, err)
		require.Equal(t, "r1", preview.Revision, "the host reads the revision")
		_, err = r.hub.Action(r.window, pipelineGuardPlugin, r.request)
		require.NoError(t, err)

		require.Equal(t, []string{""}, r.writes)
	})
}

// A page's apply and its withdrawal are built from the request: what the window brings beside them is refused before it is routed, not dropped.
func TestEveryWindowEntryRefusesAnExpectedRevisionBeforeRoutingIt(t *testing.T) {
	applyRequest := `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON +
		`,"action":"` + ApplyActionID + `","input":{"kind":"null"},"expectedRevision":"r1"}`
	runRequest := `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON +
		`,"action":"restart","input":{"kind":"null"},"expectedRevision":"r1"}`
	// The controller has no method: a call that reached one would panic.
	service, ctx, _ := newWailsLaneFixture(t, pageLaneController{})
	for name, call := range map[string]func() error{
		"a page's apply":      func() error { _, err := service.Run(ctx, "p1", laneRun, applyRequest); return err },
		"a page's withdrawal": func() error { _, err := service.Run(ctx, "p1", laneRunWithdraw, applyRequest); return err },
		"a page's read":       func() error { _, err := service.Run(ctx, "p1", laneRead, runRequest); return err },
		"a unary run":         func() error { _, err := service.Run(ctx, "p1", laneUnary, runRequest); return err },
		"a preview":           func() error { _, err := service.Preview(ctx, "p1", runRequest); return err },
		"an apply's preview":  func() error { _, err := service.Preview(ctx, "p1", applyRequest); return err },
	} {
		var err error
		require.NotPanics(t, func() { err = call() }, name)
		var app *apperror.AppError
		require.ErrorAs(t, err, &app, name)
		require.Equal(t, "INVALID_REQUEST", app.Code, name)
		require.Equal(t, "Action revisions are reserved for the host.", app.Detail, name)
	}
}

// The dry run and the write are handed their own copy of the revision: what a provider does to it changes nothing that the host holds.
func TestFixRunAProviderThatRewritesTheRevisionItIsHandedWritesNothingElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		var sent []string
		r.plugin.preview = func(_ context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
			sent = append(sent, sentRevision(request))
			if request.ExpectedRevision == nil {
				return revisionPreview("r1"), nil
			}
			*request.ExpectedRevision = "r2"
			return revisionPreview("r2"), nil
		}

		_, err := r.runFix()

		require.ErrorContains(t, classifyRunError(err, false), "It changed while you were asked.")
		require.Equal(t, []string{"", "r1"}, sent)
		require.Empty(t, r.writes)
	})
}

// The host notice of a sensitive type takes a warning's place: what is compared is what the plugin said, all of it.
func TestFixRunComparesTheWarningsItDoesNotShow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t, func(fix *fixRig) { fix.catalog.Resource.Types[0].History.Sensitive = true })
		warnings := []string{"one", "two", "three", "four", "five", "six", "seven", "eight"}
		r.preview = func(n int) sdkaction.Preview {
			said := slices.Clone(warnings)
			if n > 1 {
				said[7] = "Deletes the data."
			}
			return revisionPreview("r1", said...)
		}

		_, err := r.runFix()

		require.ErrorContains(t, classifyRunError(err, false), "It changed while you were asked.")
		require.Empty(t, r.writes)
	})
}

// An origin run of an action that has no dry run could not be held to anything.
func TestRunWithAnOriginOfAnActionWithoutADryRunIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t, func(fix *fixRig) { fix.list[0].Preview = "" })

		_, err := r.hub.Action(WithOrigin(r.window, fixtureOrigin()), pipelineGuardPlugin, r.request)

		require.ErrorContains(t, classifyRunError(err, false), "This action cannot hold a fix to the previewed object.")
		require.Empty(t, r.asked)
		require.Empty(t, r.writes)
	})
}

// An agent is not held to a revision that a person saw: it runs no fix yet.
func TestRunWithAnOriginOfAnAgentIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPinnedRig(t)
		agent := r.agent(t)

		_, err := r.hub.Action(agent, pipelineGuardPlugin, r.request)

		requirePipelineCode(t, classifyRunError(err, false), "FORBIDDEN")
		require.Empty(t, r.previews)
		require.Empty(t, r.writes)
	})
}

// The revision of a run is the hub's to set, from the dry run that it shows: no caller brings one.
func TestACallersExpectedRevisionIsRefusedBeforeAnyPluginCall(t *testing.T) {
	r := newPinnedRig(t)
	request := r.request
	request.ExpectedRevision = new("r1")

	err := r.hub.CheckProviderAccess(r.window, pipelineGuardPlugin, request)
	requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
	_, err = r.hub.Action(r.window, pipelineGuardPlugin, request)
	requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
	_, _, err = r.hub.Preview(r.window, pipelineGuardPlugin, request)
	requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
	_, err = r.hub.RunFix(r.window, pipelineGuardPlugin, request, r.fix(), nil)
	requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")

	require.Empty(t, r.previews)
	require.Empty(t, r.writes)
}
