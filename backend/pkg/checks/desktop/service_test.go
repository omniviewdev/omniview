package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin     = "demo"
	widgetType = "widget"
	topic      = "checks:findings"
)

type windows struct {
	refuse error
	// page says the caller is the page of a browser.
	page bool
}

func (w *windows) HostWindow(invocation.Principal) bool { return !w.page }

func (w *windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(invocation.KindWindow), w.refuse
}

// host watches the connections it is told to, each with an engine connection of its own.
type host struct {
	mu       sync.Mutex
	watched  []resource.CheckWatched
	coverage resource.CheckConnectionCoverage
	lenders  []string
	// params are what a person set for every check, and reads counts the reads of the settings.
	params map[string]json.RawMessage
	reads  int
}

func (h *host) Watched() []resource.CheckWatched {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.watched)
}

func (h *host) Lenders(string, string) []string                          { return h.lenders }
func (h *host) Coverage(string, string) resource.CheckConnectionCoverage { return h.coverage }

func (h *host) CheckSettings(_, _ string, infos []checks.CheckInfo) []checks.CheckSettings {
	h.mu.Lock()
	h.reads++
	h.mu.Unlock()
	chosen := make([]checks.CheckSettings, len(infos))
	for i, info := range infos {
		chosen[i] = checks.CheckSettings{Enabled: info.ID == plugin+"/widget.failed", Params: h.params, Severity: severity.Error}
	}
	return chosen
}

func connectionID(connection string) string {
	return resource.CheckConnectionID(plugin, connection, plugin)
}

type rig struct {
	// snoozed is the finding that a person has put away.
	snoozed string
	engine  *checks.Engine
	inputs  *memports.Inputs
	host    *host
	service *desktop.Service
	events  *desktop.Events
	kept    *kept
	fixes   *fixer
	windows *windows

	mu   sync.Mutex
	sent []string
}

func newRig(t *testing.T, refuse error) *rig {
	t.Helper()
	r := &rig{
		engine: nil, inputs: memports.NewInputs(), host: new(host), service: nil, events: nil,
		mu: sync.Mutex{}, sent: nil, snoozed: "", kept: new(kept), fixes: new(fixer), windows: &windows{refuse: refuse},
	}
	r.engine = checks.New(t.Context(), checks.Ports{
		Inputs: r.inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(),
	}, checks.Options{Workers: 1, Turn: 0, PluginFindings: 100_000, MinClockStep: 0})
	r.events = desktop.NewEvents(func(name, payload string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sent = append(r.sent, name+" "+payload)
	})
	service, err := desktop.New(desktop.Config{
		Engine: r.engine, Host: r.host, Windows: r.windows, Events: r.events, Settings: r.kept, Packs: r.kept,
		Fixes:   r.fixes,
		Press:   press,
		Snoozed: func(_, _, finding string) bool { return finding == r.snoozed },
	})
	require.NoError(t, err)
	r.service = service
	t.Cleanup(func() {
		require.NoError(t, r.service.ServiceShutdown())
		require.NoError(t, r.engine.Close())
	})
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{widgetCheck()}}}))
	return r
}

func widgetCheck() check.Check {
	return check.Check{
		ID: plugin + "/widget.failed", Version: "1.0.0", Title: "Widget has failed", Description: "It stopped.",
		Class: "", Category: check.CategoryReliability, Severity: severity.Warning, Maturity: check.MaturityStable,
		Target: check.Target{Provider: plugin, Type: widgetType},
		Params: nil, Needs: nil, Each: nil, Clock: "",
		When: `self.facts.status == "failed"`, Evidence: map[string]string{"status": "self.facts.status"},
		Message: "the widget has failed",
		Fixes:   []check.Fix{{ID: "restart", Action: &check.ActionRef{Plugin: plugin, ID: "restart"}}},
	}
}

func (r *rig) settle() {
	r.engine.Flush()
	synctest.Wait()
	r.engine.Flush()
}

// connect observes a connection with n failed widgets, and has the host watch it.
func (r *rig) connect(t *testing.T, connection string, n int) {
	t.Helper()
	observed := checks.Connection{ID: connectionID(connection), Provider: plugin}
	require.NoError(t, r.engine.Observe(observed))
	r.host.mu.Lock()
	r.host.watched = append(r.host.watched, resource.CheckWatched{PluginID: plugin, Connection: connection, Provider: plugin, ID: observed.ID})
	r.host.mu.Unlock()
	objects := make([]memports.Object, n)
	for i := range objects {
		objects[i] = failed(fmt.Sprintf("w%05d", i))
	}
	r.inputs.Put(observed, widgetType, objects...)
	r.settle()
}

func failed(key string) memports.Object {
	return memports.Object{
		Key: key, Durable: true, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		Body: nil, BodyRevision: "", Sensitive: false,
	}
}

func request(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

func (r *rig) list(t *testing.T, filter map[string]any) *desktop.ListAnswer {
	t.Helper()
	answer, err := r.service.List(t.Context(), request(t, filter))
	require.NoError(t, err)
	return answer
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	return refused.Code
}

func calls(s *desktop.Service) map[string]func(context.Context, string) error {
	return map[string]func(context.Context, string) error{
		"List":       func(ctx context.Context, in string) error { _, err := s.List(ctx, in); return err },
		"Get":        func(ctx context.Context, in string) error { _, err := s.Get(ctx, in); return err },
		"Explain":    func(ctx context.Context, in string) error { _, err := s.Explain(ctx, in); return err },
		"Coverage":   func(ctx context.Context, in string) error { _, err := s.Coverage(ctx, in); return err },
		"ListChecks": func(ctx context.Context, in string) error { _, err := s.ListChecks(ctx, in); return err },
	}
}

func TestACallerThatIsNoWindowIsRefusedBeforeAnythingIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, errors.New("canary-window"))
		for name, call := range calls(r.service) {
			err := call(t.Context(), "{not json")
			require.Error(t, err, name)
			assert.Equal(t, "FORBIDDEN", codeOf(t, err), name)
			assert.NotContains(t, err.Error(), "canary", name)
		}
	})
}

func TestAHostileRequestIsRefusedWithoutItsValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		for name, call := range calls(r.service) {
			for label, in := range map[string]string{
				"not json":       `{"canary`,
				"unknown member": `{"plugin":"demo","connection":"one","canary":1}`,
				"oversized":      `{"plugin":"` + strings.Repeat("canary", 20_000) + `"}`,
				"long text":      `{"plugin":"` + strings.Repeat("canary", 100) + `","connection":"one"}`,
			} {
				err := call(t.Context(), in)
				require.Error(t, err, "%s: %s", name, label)
				assert.Contains(t, []string{"INVALID_REQUEST", "RESOURCE_LIMIT"}, codeOf(t, err), "%s: %s", name, label)
				assert.NotContains(t, fmt.Sprintf("%+v", apperror.ForResource(err, "")), "canary", "%s: %s", name, label)
			}
		}
		for label, in := range map[string]string{
			"huge limit":                      `{"limit":501}`,
			"negative limit":                  `{"limit":-1}`,
			"bad cursor":                      `{"cursor":"canary!"}`,
			"a cursor of something else":      `{"cursor":"e30x"}`,
			"bad state":                       `{"state":"canary"}`,
			"bad severity":                    `{"minSeverity":"canary"}`,
			"a connection without its plugin": `{"connection":"one"}`,
		} {
			_, err := r.service.List(t.Context(), in)
			require.Error(t, err, label)
			assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), label)
			assert.NotContains(t, fmt.Sprintf("%+v", apperror.ForResource(err, "")), "canary", label)
		}
	})
}

func TestPagesAreCompleteAndDoNotRepeatWhileFindingsResolve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const total = 10_000
		r := newRig(t, nil)
		r.connect(t, "one", total/2)
		r.connect(t, "two", total/2)

		seen := map[string]int{}
		resolved := map[string]bool{}
		filter := map[string]any{"limit": 500}
		for page := 0; ; page++ {
			answer := r.list(t, filter)
			require.LessOrEqual(t, len(answer.Findings), 500)
			for _, f := range answer.Findings {
				seen[f.Connection+"|"+f.SubjectKey]++
			}
			if answer.Next == "" {
				break
			}
			require.Less(t, page, 40, "the pages do not end")
			// One that was just shown and one that is still to come go away.
			last := answer.Findings[len(answer.Findings)-1]
			r.remove(resolved, last.SubjectKey, fmt.Sprintf("w%05d", total/2-1-page))
			filter["cursor"] = answer.Next
		}
		requireEachListedOnce(t, total/2, seen, resolved)
	})
}

// remove takes objects from both connections and notes which.
func (r *rig) remove(removed map[string]bool, keys ...string) {
	for _, connection := range []string{"one", "two"} {
		r.inputs.Remove(checks.Connection{ID: connectionID(connection), Provider: plugin}, widgetType, keys...)
		for _, key := range keys {
			removed[connection+"|"+key] = true
		}
	}
	r.settle()
}

// requireEachListedOnce says none was listed twice, and each that stayed was listed.
func requireEachListedOnce(t *testing.T, each int, seen map[string]int, removed map[string]bool) {
	t.Helper()
	for _, connection := range []string{"one", "two"} {
		for i := range each {
			id := fmt.Sprintf("%s|w%05d", connection, i)
			require.LessOrEqual(t, seen[id], 1, "%s was repeated", id)
			if !removed[id] {
				require.Equal(t, 1, seen[id], "%s was not listed", id)
			}
		}
	}
}

func TestTwoConnectionsWithOneFingerprintStayApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		r.connect(t, "two", 1)

		all := r.list(t, map[string]any{}).Findings
		require.Len(t, all, 2)
		require.Equal(t, all[0].ID, all[1].ID)

		for _, connection := range []string{"one", "two"} {
			only := r.list(t, map[string]any{"plugin": plugin, "connection": connection}).Findings
			require.Len(t, only, 1)
			assert.Equal(t, connection, only[0].Connection)
			detail, err := r.service.Get(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": connection, "id": all[0].ID}))
			require.NoError(t, err)
			assert.Equal(t, connection, detail.Finding.Connection)
			assert.Equal(t, connection, detail.Subject.Route.Connection)
			assert.Equal(t, "w00000", detail.Subject.Reference.Address.ID)
			require.Len(t, detail.Evidence, 1)
			assert.JSONEq(t, `"failed"`, string(detail.Evidence[0].Value))
			require.NotEmpty(t, detail.Transitions)
		}
		assert.Empty(t, r.list(t, map[string]any{"plugin": "other"}).Findings)
		assert.Empty(t, r.list(t, map[string]any{"subjectKey": "absent"}).Findings)
		assert.Empty(t, r.list(t, map[string]any{"check": "demo/absent"}).Findings)
		assert.Empty(t, r.list(t, map[string]any{"state": "resolved"}).Findings)
		assert.Empty(t, r.list(t, map[string]any{"minSeverity": "error"}).Findings)
		assert.Len(t, r.list(t, map[string]any{"minSeverity": "warning", "state": "open"}).Findings, 2)
	})
}

func TestAnAnswerHoldsNoEngineID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 2)
		r.host.coverage = resource.CheckConnectionCoverage{
			Off: false, Unread: "", Skipped: nil, Sources: nil,
			Types:      []resource.CheckTypeCoverage{{Type: "gadget", Reason: resource.CheckCoverageDenied}},
			Engine:     r.engine.Coverage(connectionID("one")),
			Absent:     []string{"gizmo"},
			Dimensions: []resource.CheckTypeDimensions{{Type: "gadget", Names: []string{"zone"}}},
		}
		page := r.list(t, map[string]any{"limit": 1})
		require.NotEmpty(t, page.Next)
		of := map[string]any{"plugin": plugin, "connection": "one", "id": page.Findings[0].ID}
		detail, err := r.service.Get(t.Context(), request(t, of))
		require.NoError(t, err)
		explained, err := r.service.Explain(t.Context(), request(t, of))
		require.NoError(t, err)
		delete(of, "id")
		coverage, err := r.service.Coverage(t.Context(), request(t, of))
		require.NoError(t, err)
		require.NotEmpty(t, coverage.Rows)
		require.Equal(t, []string{"gizmo"}, coverage.Absent)
		require.Equal(t, []desktop.TypeDimensions{{Type: "gadget", Names: []string{"zone"}}}, coverage.Dimensions)
		loaded, err := r.service.ListChecks(t.Context(), request(t, of))
		require.NoError(t, err)

		// The in-memory source gives no whole address, so a subject's reference is read field by field.
		answers := request(t, []any{
			page, detail.Finding, detail.Transitions, detail.Evidence, detail.Subject.Route,
			fmt.Sprintf("%+v", detail.Subject.Reference), explained.Check, coverage, loaded,
		})
		assert.NotContains(t, answers, connectionID("one"))
		cursor, err := desktop.CursorText(page.Next)
		require.NoError(t, err)
		assert.NotContains(t, cursor, connectionID("one"))
	})
}

func TestExplainSaysWhatTheCheckIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		id := r.list(t, map[string]any{}).Findings[0].ID

		explained, err := r.service.Explain(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "one", "id": id}))

		require.NoError(t, err)
		require.NotNil(t, explained.Check)
		assert.Equal(t, "Widget has failed", explained.Check.Title)
		assert.Equal(t, "It stopped.", explained.Check.Description)
		assert.Equal(t, "error", explained.Check.Severity)
		assert.Equal(t, "warning", explained.Check.DeclaredSeverity)
		assert.Equal(t, "stable", explained.Check.Maturity)
		assert.True(t, explained.Check.Enabled)
		assert.Equal(t, "w00000", explained.Detail.Finding.SubjectKey)

		loaded, err := r.service.ListChecks(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "one"}))
		require.NoError(t, err)
		require.Len(t, loaded.Checks, 1)
		assert.Equal(t, *explained.Check, loaded.Checks[0])
	})
}

// What the host no longer watches is not served, though the engine still holds it.
func TestARetiredConnectionIsNotServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		id := r.list(t, map[string]any{}).Findings[0].ID
		r.host.mu.Lock()
		r.host.watched = nil
		r.host.mu.Unlock()

		assert.Empty(t, r.list(t, map[string]any{}).Findings)
		assert.Empty(t, r.list(t, map[string]any{"plugin": plugin, "connection": "one"}).Findings)
		_, err := r.service.Get(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "one", "id": id}))
		require.Error(t, err)
		assert.Equal(t, "NOT_FOUND", codeOf(t, err))
	})
}

func TestChangesAreToldAtMostOnceInAHundredMillisecondsAndTheLastAlways(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		sent := func() []string {
			synctest.Wait()
			r.mu.Lock()
			defer r.mu.Unlock()
			return slices.Clone(r.sent)
		}

		for range 1000 {
			r.events.Changed()
		}
		require.Empty(t, sent(), "a change is told a hundred milliseconds after it")
		time.Sleep(100 * time.Millisecond)
		require.Equal(t, []string{topic + ` {"revision":1000}`}, sent())
		time.Sleep(time.Hour)
		require.Len(t, sent(), 1, "nothing changed, so nothing is told")

		r.events.Changed()
		time.Sleep(50 * time.Millisecond)
		r.events.Changed()
		time.Sleep(50 * time.Millisecond)
		require.Equal(t, []string{topic + ` {"revision":1000}`, topic + ` {"revision":1002}`}, sent())

		r.events.Changed()
		require.NoError(t, r.service.ServiceShutdown())
		time.Sleep(time.Second)
		r.events.Changed()
		time.Sleep(time.Second)
		require.Len(t, sent(), 2, "nothing is told after a shutdown")
	})
}

// What keeps a source of signals from the checks is told in closed words and ids, and a count of objects to the
// application's own window alone.
func TestCoverageSaysWhatKeepsTheSourcesOfSignals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		since := time.Date(2001, time.February, 3, 4, 5, 6, 0, time.UTC)
		r.host.coverage.Sources = []resource.CheckSourceCoverage{
			{Kind: check.KindMetric, Reason: resource.CheckCoverageNotConnected, Since: since, Plugin: "other", Connection: "metrics"},
			{Check: "demo/high", Binding: "cpu", Kind: check.KindMetric, Reason: resource.CheckCoverageDenied, Subjects: 7, Since: since},
		}
		const of = `{"plugin":"demo","connection":"one"}`
		page := context.WithValue(t.Context(), application.WindowKey, application.Window(browserPage{}))

		local, err := r.service.Coverage(t.Context(), of)
		require.NoError(t, err)
		covered, err := r.service.Coverage(page, of)
		require.NoError(t, err)

		assert.JSONEq(t, `[
			{"kind":"metric","reason":"not-connected","since":"2001-02-03T04:05:06Z","plugin":"other","connection":"metrics"},
			{"check":"demo/high","binding":"cpu","kind":"metric","reason":"denied","subjects":7,"since":"2001-02-03T04:05:06Z"}
		]`, request(t, local.Sources))
		assert.NotContains(t, request(t, covered.Sources), `"subjects"`)
		// A page may not list the saved sources of a connection, so it is not told which one a source is.
		assert.NotContains(t, request(t, covered.Sources), "metrics\"")
		assert.NotContains(t, request(t, covered.Sources), `"plugin"`)
		assert.Contains(t, request(t, covered.Sources), `"not-connected"`)
		require.Len(t, covered.Sources, 2)
	})
}

// A row whose first pass has not ended says so: with no finding it does not yet say that nothing is wrong.
func TestCoverageSaysARowIsInItsFirstPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		r.host.coverage.Engine.Rows = []checks.CoverageRow{{Type: "widgets", Check: "demo/high", First: true}}

		covered, err := r.service.Coverage(t.Context(), `{"plugin":"demo","connection":"one"}`)

		require.NoError(t, err)
		assert.Contains(t, request(t, covered.Rows), `"first":true`)
	})
}

// A check of another plugin that runs on a connection is said to be that plugin's, and one that did not run is said.
func TestACheckOfAnotherPluginIsSaidToBeThatPlugins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		other := widgetCheck()
		other.ID = "acme/widget.failed"
		require.Empty(t, r.engine.LoadPacks("acme", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{other}}}))
		r.connect(t, "c1", 1)
		r.host.lenders = []string{"acme"}
		r.host.coverage.NotRun = []resource.CheckNotRun{{Check: "acme/widget.other", Plugin: "acme", Type: widgetType, Reason: "not-asked"}}

		by := map[string]string{}
		for _, one := range r.list(t, map[string]any{}).Findings {
			by[one.Check] = one.By
			// A finding of a lent check names the fixes of its check as one of the connection's own does.
			require.Equal(t, []string{"restart"}, one.Fixes, one.Check)
		}
		require.Equal(t, map[string]string{plugin + "/widget.failed": "", "acme/widget.failed": "acme"}, by)
		listed, err := r.service.ListChecks(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "c1"}))
		require.NoError(t, err)
		require.Len(t, listed.Checks, 2)
		for _, one := range listed.Checks {
			require.Equal(t, by[one.ID], one.By, one.ID)
		}
		coverage, err := r.service.Coverage(t.Context(), request(t, map[string]any{"plugin": plugin, "connection": "c1"}))
		require.NoError(t, err)
		require.Equal(t, []desktop.NotRun{{Type: widgetType, Check: "acme/widget.other", Plugin: "acme", Reason: "not-asked"}}, coverage.NotRun)
	})
}
