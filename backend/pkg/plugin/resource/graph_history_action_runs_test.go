package resource

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	historyActionRunID      = "11111111-1111-4111-8111-111111111111"
	historyOtherActionRunID = "22222222-2222-4222-8222-222222222222"
)

func newActionHistoryFixture(t *testing.T, options fixtureOptions) (historyFixture, context.Context) {
	t.Helper()
	fixture := newHistoryFixture(t, options)
	windows, open := newActionTestWindows(t.Context(), t, nil)
	fixture.service.realm = windows.WindowRealm
	WithAuthenticatedActionHistory(windows)(fixture.service)
	return fixture, open(1)
}

func historyActionTarget(uid string) GraphHistoryTarget {
	target := historyTarget("web-0")
	target.Reference.Incarnation = &uid
	return target
}

func historyActionRun(uid string) graphhistory.ActionRun {
	return graphhistory.ActionRun{
		Environment: historyEnvironment, RunID: historyActionRunID, PluginID: "kubernetes", ActionID: "restart",
		DescriptorDigest: strings.Repeat("a", 64), ParamsHash: strings.Repeat("b", 64),
		ActorKind: "person", Started: "1700000000000001", Finished: "1700000000000003", Outcome: "succeeded",
		Links: []graphhistory.ActionLink{{Node: historyRef("web-0"), Incarnation: uid, Role: graphhistory.ActionRoleTarget}},
	}
}

func TestGraphHistoryActionRunsProjectsOnlyTheRequestedIncarnation(t *testing.T) {
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
	target := historyActionTarget("retired-uid")
	request := GraphHistoryRequest{Target: target, From: "1700000000000003", To: "1700000000000006", Limit: 2, Cursor: "previous-page"}
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		assert.Equal(t, graphhistory.ActionRunsQuery{
			Node: historyRef("web-0"), Incarnation: "retired-uid", From: request.From, To: request.To,
			Limit: 2, Cursor: "previous-page", Allow: []graphhistory.Population{
				{Environment: historyEnvironment, Type: "pods"}, {Environment: historyEnvironment, Type: "replicasets"},
			},
		}, query)
		receipt := historyActionRun("retired-uid")
		receipt.RunID, receipt.Finished, receipt.Outcome = historyOtherActionRunID, "1700000000000005", "unknown"
		receipt.ActorKind, receipt.SessionLabel, receipt.Incomplete = "agent", "a1b2c3d4", true
		receipt.RetryOf = historyActionRunID
		receipt.Links = append(receipt.Links, graphhistory.ActionLink{
			Node: query.Node, Incarnation: query.Incarnation, Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionUncertain,
		})
		denied := historyActionRun("retired-uid")
		denied.Outcome = "denied"
		denied.ParentID = "33333333-3333-4333-8333-333333333333"
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{receipt, denied}, Next: "next-page"}, nil
	}

	page, err := fixture.service.ActionRuns(ctx, request)

	require.NoError(t, err)
	data, err := json.Marshal(page)
	require.NoError(t, err)
	assert.JSONEq(t, `{"runs":[
		{"runID":"22222222-2222-4222-8222-222222222222","actionID":"restart","actorKind":"agent","sessionLabel":"a1b2c3d4","started":"1700000000000001","finished":"1700000000000005","outcome":"unknown","role":"affected","disposition":"uncertain","incomplete":true},
		{"runID":"11111111-1111-4111-8111-111111111111","actionID":"restart","actorKind":"person","sessionLabel":"","started":"1700000000000001","finished":"1700000000000003","outcome":"denied","role":"target","disposition":"","incomplete":false}
	],"next":"next-page"}`, string(data))
}

func TestGraphHistoryActionRunsPreservesActionIDBeyondGraphNameLimit(t *testing.T) {
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
	run := historyActionRun("uid-web-0")
	run.ActionID = strings.Repeat("a", graphhistory.MaxNameBytes+1)
	fixture.backend.actionRuns = func(graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{run}}, nil
	}

	page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0")})

	require.NoError(t, err)
	require.Len(t, page.Runs, 1)
	assert.Equal(t, run.ActionID, page.Runs[0].ActionID)
}

func TestGraphHistoryActionRunsDoesNotMixReusedNames(t *testing.T) {
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
	previous := historyActionRun("previous-uid")
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		if query.Node == previous.Links[0].Node && query.Incarnation == previous.Links[0].Incarnation {
			return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{previous}}, nil
		}
		return graphhistory.ActionRunsResult{}, nil
	}

	page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("current-uid")})
	require.NoError(t, err)
	data, err := json.Marshal(page)
	require.NoError(t, err)
	assert.JSONEq(t, `{"runs":[],"next":""}`, string(data))

	page, err = fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("previous-uid")})
	require.NoError(t, err)
	require.Len(t, page.Runs, 1)
	assert.Equal(t, previous.RunID, page.Runs[0].RunID)

	fixture.backend.actionRuns = func(graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{previous}}, nil
	}
	page, err = fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("current-uid")})
	assert.Equal(t, "INTERNAL", codeOf(t, err))
	assert.Empty(t, page.Runs)
}

func TestGraphHistoryActionRunsRejectsInvalidRequests(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*GraphHistoryRequest)
	}{
		{"resource missing", func(request *GraphHistoryRequest) { request.Target.Reference = nil }},
		{"incarnation missing", func(request *GraphHistoryRequest) { request.Target.Reference.Incarnation = nil }},
		{"incarnation empty", func(request *GraphHistoryRequest) { *request.Target.Reference.Incarnation = "" }},
		{"incarnation over bound", func(request *GraphHistoryRequest) {
			*request.Target.Reference.Incarnation = strings.Repeat("u", graphhistory.MaxNameBytes+1)
		}},
		{"invalid incarnation text", func(request *GraphHistoryRequest) { *request.Target.Reference.Incarnation = "bad\x00uid" }},
		{"page limit exceeded", func(request *GraphHistoryRequest) { request.Limit = graphhistory.MaxActionRuns + 1 }},
		{"cursor over bound", func(request *GraphHistoryRequest) {
			request.Cursor = strings.Repeat("x", graphhistory.MaxCursorBytes+1)
		}},
		{"invalid window", func(request *GraphHistoryRequest) { request.From, request.To = "20", "10" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
			request := GraphHistoryRequest{Target: historyActionTarget("uid-web-0")}
			test.change(&request)

			_, err := fixture.service.ActionRuns(ctx, request)

			assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
			assert.Zero(t, fixture.backend.infoCount())
			assert.Zero(t, fixture.backend.readCount())
		})
	}
}

func TestGraphHistoryActionRunsRequiresWindowAuthorityAndReach(t *testing.T) {
	for _, test := range []struct {
		name    string
		code    string
		arrange func(historyFixture)
	}{
		{"no authenticated realm", "FORBIDDEN", func(fixture historyFixture) {
			fixture.service.actionWindows = invocation.AuthenticatedWindows{WindowRealm: nil}
		}},
		{"stale authority", "RESET_REQUIRED", func(fixture historyFixture) {
			fixture.service.validateReference = func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error {
				return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
			}
		}},
		{"not observed", "NOT_FOUND", func(fixture historyFixture) {
			setActionHistoryReach(fixture, historyEnvironment, "namespace=other")
		}},
		{"history off", "UNAVAILABLE", func(fixture historyFixture) { fixture.settings.inactive = true }},
		{"connection off", "UNAVAILABLE", func(fixture historyFixture) { fixture.settings.enabled = false }},
		{"no provider", "UNAVAILABLE", func(fixture historyFixture) {
			fixture.backend.info = func() (graphhistory.Info, error) { return graphhistory.Info{Reason: graphhistory.ReasonFile}, nil }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
			test.arrange(fixture)

			_, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0")})

			assert.Equal(t, test.code, codeOf(t, err))
			assert.Zero(t, fixture.backend.readCount())
		})
	}
}

func TestGraphHistoryActionRunsReadmitsTheExactReference(t *testing.T) {
	denied := false
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{deny: func(target invocation.Target) bool {
		return denied && target.Object == "web-0"
	}})
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		denied = true
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}, Next: "next-page"}, nil
	}

	page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0"), Limit: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Empty(t, page.Runs)
	assert.Empty(t, page.Next)
}

func TestGraphHistoryActionRunsRejectsFallbackWithoutBreakingVersionHistory(t *testing.T) {
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
	fallback := context.WithValue(t.Context(), application.WindowKey, ctx.Value(application.WindowKey))
	request := GraphHistoryRequest{Target: historyActionTarget("uid-web-0")}
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: []graphhistory.Version{{From: "1700000000000001"}}}, nil
	}
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
	}

	page, err := fixture.service.ActionRuns(fallback, request)
	assert.Equal(t, "FORBIDDEN", codeOf(t, err))
	assert.Empty(t, page.Runs)
	assert.Zero(t, fixture.backend.infoCount())
	assert.Zero(t, fixture.backend.readCount())

	versions, err := fixture.service.History(fallback, request)
	require.NoError(t, err)
	require.Len(t, versions.Versions, 1)

	page, err = fixture.service.ActionRuns(ctx, request)
	require.NoError(t, err)
	require.Len(t, page.Runs, 1)
}

func setActionHistoryReach(fixture historyFixture, environment graphhistory.Environment, scope string) {
	fixture.service.reach = func(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
		return graphHistoryReach{
			Environment: environment,
			Allow:       []graphhistory.Population{{Environment: environment, Type: "pods", Scope: scope}},
			Locate:      nil,
		}, nil
	}
}

func TestGraphHistoryActionRunsDiscardsPageWhenReachChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		revoke func(historyFixture)
	}{
		{"population revoked", "NOT_FOUND", func(fixture historyFixture) {
			setActionHistoryReach(fixture, historyEnvironment, "namespace=other")
		}},
		{"environment changed", "RESET_REQUIRED", func(fixture historyFixture) {
			setActionHistoryReach(fixture, "other-environment", "namespace=default")
		}},
		{"global recording off", "UNAVAILABLE", func(fixture historyFixture) { fixture.settings.inactive = true }},
		{"connection excluded", "UNAVAILABLE", func(fixture historyFixture) { fixture.settings.enabled = false }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
			fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				test.revoke(fixture)
				return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}, Next: "next-page"}, nil
			}

			page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0"), Limit: 1})

			assert.Equal(t, test.code, codeOf(t, err))
			assert.Empty(t, page.Runs)
			assert.Empty(t, page.Next)
		})
	}
}

func TestGraphHistoryActionRunsDiscardsPageForRetiredWindow(t *testing.T) {
	fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
	window, ok := ctx.Value(application.WindowKey).(*estatePerfWindow)
	require.True(t, ok)
	fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
		window.closing(nil)
		return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}, Next: "next-page"}, nil
	}

	page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0"), Limit: 1})

	assert.Equal(t, "CANCELLED", codeOf(t, err))
	assert.Empty(t, page.Runs)
	assert.Empty(t, page.Next)
}

func TestGraphHistoryActionRunsRejectsMalformedPages(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*graphhistory.ActionRunsResult)
	}{
		{"other plugin", func(page *graphhistory.ActionRunsResult) { page.Runs[0].PluginID = "other" }},
		{"other environment", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links[0].Node.Environment = "other" }},
		{"other scope", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links[0].Node.Scope = "namespace=other" }},
		{"extra link", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].Links = append(page.Runs[0].Links, graphhistory.ActionLink{
				Node: historyRef("another-pod"), Incarnation: "uid-another-pod", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted,
			})
		}},
		{"missing link", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Links = nil }},
		{"target with receipt", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].Links[0].Disposition = graphhistory.ActionDispositionAccepted
		}},
		{"full session ID", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].ActorKind, page.Runs[0].SessionLabel = "agent", historyActionRunID
		}},
		{"oversized action record", func(page *graphhistory.ActionRunsResult) {
			page.Runs[0].ActionID = strings.Repeat("a", graphhistory.MaxActionRunBytes)
		}},
		{"unrecognized outcome", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Outcome = "maybe" }},
		{"noncanonical instant", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Finished = "01700000000000003" }},
		{"finish precedes start", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Started = "1700000000000006" }},
		{"exclusive end", func(page *graphhistory.ActionRunsResult) { page.Runs[0].Finished = "1700000000000009" }},
		{"oversized cursor", func(page *graphhistory.ActionRunsResult) {
			page.Next = strings.Repeat("x", graphhistory.MaxCursorBytes+1)
		}},
		{"repeated cursor", func(page *graphhistory.ActionRunsResult) { page.Next = "previous-page" }},
		{"more than requested", func(page *graphhistory.ActionRunsResult) {
			third := historyActionRun("uid-web-0")
			third.RunID, third.Finished = "33333333-3333-4333-8333-333333333333", "1700000000000002"
			page.Runs = append(page.Runs, third)
		}},
		{"ascending order", func(page *graphhistory.ActionRunsResult) { page.Runs[0], page.Runs[1] = page.Runs[1], page.Runs[0] }},
		{"duplicate run ID", func(page *graphhistory.ActionRunsResult) { page.Runs[1].RunID = page.Runs[0].RunID }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
			fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				newest, oldest := historyActionRun(query.Incarnation), historyActionRun(query.Incarnation)
				newest.RunID, newest.Finished = historyOtherActionRunID, "1700000000000005"
				page := graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{newest, oldest}, Next: "next-page"}
				test.change(&page)
				return page, nil
			}

			page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{
				Target: historyActionTarget("uid-web-0"), To: "1700000000000009", Limit: 2, Cursor: "previous-page",
			})

			assert.Equal(t, "INTERNAL", codeOf(t, err))
			assert.Empty(t, page.Runs)
			assert.Empty(t, page.Next)
		})
	}
}

func TestGraphHistoryActionRunsHonorsClearFence(t *testing.T) {
	for _, timing := range []string{"already clearing", "cleared during the read"} {
		t.Run(timing, func(t *testing.T) {
			fixture, ctx := newActionHistoryFixture(t, fixtureOptions{})
			details, _ := newDetails(t)
			recordsInto(details, "kubernetes", "c1", historyEnvironment, GraphHistoryDetailsRecorded, "pods")
			fixture.service.ingest = &GraphIngest{details: details}
			if timing == "already clearing" {
				require.NoError(t, details.claimClear("kubernetes", "c1", nil, detailsAt(0)))
			}
			fixture.backend.actionRuns = func(query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
				require.NoError(t, details.claimClear("kubernetes", "c1", nil, detailsAt(0)))
				pass, pending := details.nextClear(nil)
				require.True(t, pending)
				require.True(t, stepClear(details, pass, 1, true, detailsAt(1)))
				return graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{historyActionRun(query.Incarnation)}}, nil
			}

			page, err := fixture.service.ActionRuns(ctx, GraphHistoryRequest{Target: historyActionTarget("uid-web-0")})

			assert.Equal(t, "UNAVAILABLE", codeOf(t, err))
			assert.Empty(t, page.Runs)
			if timing == "already clearing" {
				assert.Zero(t, fixture.backend.readCount())
			}
		})
	}
}
