package healthsource_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/healthsource"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	problemsdesktop "github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin     = "demo"
	connection = "c1"
	engineID   = "engine-c1"
	object     = "one"
)

// host is what the checks host answers of the one connection that it has.
type host struct {
	undecided int
	engine    *checks.Engine

	mu       sync.Mutex
	serving  bool
	coverage resource.CheckConnectionCoverage
	// presence is what the checks have seen of the object, where a test says.
	presence resource.CheckPresence
	// reads counts the readings of the coverage: one for each computation of an answer that asks for findings.
	reads       int
	subscribers []func(string, string)
}

func (h *host) Connected(string, string) bool { return true }

func (h *host) Serves(p, c string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.serving && p == plugin && c == connection
}

func (h *host) Coverage(string, string) resource.CheckConnectionCoverage {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	return h.coverage
}

func (h *host) read() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads
}

func (h *host) Findings(_, _ string, query checks.Query) checks.Snapshot {
	query.Connection = engineID
	return h.engine.Findings(query)
}

func (h *host) Undecided(string, string, string, string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.undecided
}

func (h *host) TypeNamed(string, string, string) string { return "" }

func (h *host) Suggestible(string, string, string, string) []string { return nil }

func (h *host) TypeNames(string, string, string) [3]string { return [3]string{"Widget"} }

// Subject is the object of the address as the checks have seen it: held, unless a test says otherwise.
func (h *host) Subject(string, string, string, string, string) (string, resource.CheckPresence) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.presence != resource.CheckObjectUnknown {
		return "", h.presence
	}
	return object, resource.CheckObjectHeld
}

func (h *host) OnChange(subscriber func(string, string)) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subscribers = append(h.subscribers, subscriber)
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.subscribers = nil
	}
}

// Follow and Behind make the host the list of a rig that has no publisher: one that takes up a change as it is said.
func (h *host) Follow(rebuilt func()) func() { return h.OnChange(func(string, string) { rebuilt() }) }

func (*host) Behind(string, string) bool { return false }

func (h *host) set(change func()) {
	h.mu.Lock()
	change()
	subscribers := h.subscribers
	h.mu.Unlock()
	for _, one := range subscribers {
		one(plugin, connection)
	}
}

// covered is the coverage of a connection on which both checks have judged the type.
func covered(change ...func(rows []checks.CoverageRow)) resource.CheckConnectionCoverage {
	var coverage resource.CheckConnectionCoverage
	for _, id := range []string{plugin + "/failed", plugin + "/sick"} {
		var target checks.Target
		target.Check.ID, target.Type = id, "widget"
		var row checks.CoverageRow
		row.Type, row.Check, row.Cleared = "widget", id, 1
		coverage.Reads = append(coverage.Reads, target)
		coverage.Engine.Rows = append(coverage.Engine.Rows, row)
	}
	for _, one := range change {
		one(coverage.Engine.Rows)
	}
	return coverage
}

// window is the one window that asks the list of problems, as the findings section of a page does.
type window struct{ scope *invocation.Scope }

func (w window) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, w.scope, nil
}

func (window) OnScopeRetire(func(invocation.WindowIdentity, *invocation.Scope)) {}

// held is the host of page context: one plugin with the connection, and one type whose values agents may read.
type held struct{}

func (held) PluginName(string) (string, bool)   { return "Demo", true }
func (held) Name(string, string) (string, bool) { return "Lab", true }
func (held) Owners(string) []string             { return []string{plugin} }
func (held) Facts(context.Context, agentcontext.SignalRequest) agentcontext.SignalFacts {
	return agentcontext.SignalFacts{}
}
func (held) Workspaces() []agentcontext.Workspace {
	return []agentcontext.Workspace{{Name: "main", Visible: true}}
}

func (held) HeldType(_, _, typ string) (resourcev2.ResourceType, bool) {
	var declared resourcev2.ResourceType
	declared.Type = typ
	return declared, true
}

// gate allows everything but the content of a plugin, where a test takes it away.
type gate struct{ noContent bool }

func (gate) Principal() invocation.Principal        { return invocation.Principal{} }
func (gate) Sharing() agentcontext.Sharing          { return agentcontext.SharingPage }
func (gate) PluginOn(string) bool                   { return true }
func (g gate) PluginContent(string) bool            { return !g.noContent }
func (gate) Sees(string, string) bool               { return true }
func (gate) ReadsResources(string, string) bool     { return true }
func (gate) ReadsTelemetry(string, string) bool     { return false }
func (gate) Withholds(resourcev2.ResourceType) bool { return false }
func (gate) Budget() agentout.Budget {
	return agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes}
}

type rig struct {
	engine   *checks.Engine
	inputs   *memports.Inputs
	host     *host
	registry *problems.Registry
	section  *problemsdesktop.Service
	source   *healthsource.Source
	view     *agentcontext.View
}

func widgetCheck(id, title string, level severity.Severity, status string) check.Check {
	return check.Check{
		ID: id, Version: "1.0.0", Title: title, Category: check.CategoryReliability, Severity: level,
		Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
		When: `self.facts.status.startsWith("` + status + `")`, Message: "sentence-canary of " + id,
		Evidence: map[string]string{"status": "self.facts.status"},
	}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{inputs: memports.NewInputs()}
	r.engine = checks.New(context.Background(), checks.Ports{
		Inputs: r.inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: new(memports.Redactor), Bindings: nil,
	}, checks.Options{Workers: 1})
	t.Cleanup(func() { require.NoError(t, r.engine.Close()) })
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
		widgetCheck(plugin+"/failed", "Widget has failed", severity.Error, "failed"),
		widgetCheck(plugin+"/sick", "Widget is sick", severity.Warning, "failed"),
	}}}))
	require.NoError(t, r.engine.Observe(checks.Connection{ID: engineID, Provider: plugin}))
	r.host = &host{engine: r.engine, serving: true, coverage: covered()}
	r.registry = problems.New(nil)
	t.Cleanup(r.registry.Close)
	section, err := problemsdesktop.New(problemsdesktop.Config{
		Registry: r.registry, Windows: window{invocation.NewScope(invocation.KindWindow)}, Host: r.host,
		Checks:       func() ([]problemsdesktop.Read, bool) { return nil, false },
		FollowChecks: func(func()) func() { return func() {} },
		Behind:       r.host.Behind,
		Emit:         func(string, string) {},
	})
	require.NoError(t, err)
	r.section = section
	t.Cleanup(func() { require.NoError(t, section.ServiceShutdown()) })
	r.follow(t, r.host)
	return r
}

// follow makes the source and the view of the rig anew, over published.
func (r *rig) follow(t *testing.T, published healthsource.Published) {
	t.Helper()
	r.source = healthsource.New(healthsource.Config{Host: r.host, Registry: r.registry, Published: published, Checks: r.engine.Checks})
	store := agentcontext.NewStore()
	store.SetSharing(agentcontext.SharingPage)
	r.view = agentcontext.NewView(store, held{}, held{}, r.source, held{}, held{}, time.Now)
	t.Cleanup(r.view.Close)
	record := `{"v":1,"visit":1,"unsaved":false,"connection":"c1","page":{"plugin":"demo","contribution":"widgets","kind":"detail",` +
		`"title":"one","crumbs":[]},"subject":{"kind":"resource","route":{"connection":"c1"},"reference":{"address":` +
		`{"provider":"demo","authority":"authority-1","type":"widget","scope":[],"id":"one"}}}}`
	shown := agentcontext.Window{Name: "main", Scope: invocation.NewScope(invocation.KindWindow)}
	require.NoError(t, store.Publish(shown, record, func() bool { return true }))
}

// watch has told called when the answer of a view that follows publisher is another.
func (r *rig) watch(t *testing.T, publisher *problemsource.Source, told func()) {
	t.Helper()
	r.follow(t, publisher)
	cancel, err := r.view.Watch(gate{}, "", told)
	require.NoError(t, err)
	t.Cleanup(cancel)
}

func addressKey(t *testing.T, id string) string {
	t.Helper()
	key, err := resourcev2.AddressKey(resourcev2.ResourceAddress{Provider: plugin, Authority: "authority-1", Type: "widget", ID: id})
	require.NoError(t, err)
	return key
}

type finding struct {
	Check    string `json:"check"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
}

type health struct {
	Checked       bool      `json:"checked"`
	Why           string    `json:"why"`
	Open          *int      `json:"open"`
	Severity      string    `json:"severity"`
	Findings      []finding `json:"findings"`
	Suppressed    int       `json:"suppressed"`
	Snoozed       int       `json:"snoozed"`
	Resolving     int       `json:"resolving"`
	Stale         int       `json:"stale"`
	Checks        int       `json:"checks"`
	CouldNotJudge int       `json:"couldNotJudge"`
}

func (r *rig) health(t *testing.T, g gate) (health, string) {
	t.Helper()
	body, err := r.view.Read(t.Context(), g, "", func([]byte) bool { return true })
	require.NoError(t, err)
	var answer struct {
		Subject struct {
			Health health `json:"health"`
		} `json:"subject"`
	}
	require.NoError(t, json.Unmarshal(body, &answer), string(body))
	return answer.Subject.Health, string(body)
}

// shown is what the findings section of the object's page is answered: the rows of the checks' findings, of every state.
func (r *rig) shown(t *testing.T) []problemsdesktop.Row {
	t.Helper()
	request, err := json.Marshal(map[string]string{"plugin": plugin, "connection": connection, "addressKey": addressKey(t, object)})
	require.NoError(t, err)
	answer, err := r.section.ForSubject(t.Context(), string(request))
	require.NoError(t, err)
	var rows []problemsdesktop.Row
	for _, row := range answer.Rows {
		if row.Source == problemsource.Name && strings.HasPrefix(row.Key, problemsource.FindingKey) {
			rows = append(rows, row)
		}
	}
	return rows
}

// same holds that what an agent is told of the object is what the section shows of it: the open rows that are confirmed
// by check, name and severity, and a count of each other kind.
func (r *rig) same(t *testing.T) health {
	t.Helper()
	got, body := r.health(t, gate{})
	want := health{}
	for _, row := range r.shown(t) {
		switch {
		case row.State == "suppressed":
			want.Suppressed++
		case row.State == "snoozed":
			want.Snoozed++
		case row.State == "resolving":
			want.Resolving++
		case row.Stale || row.Unknown:
			want.Stale++
		default:
			want.Findings = append(want.Findings, finding{Check: row.Labels["check"], Title: row.Label, Severity: row.Severity})
		}
	}
	assert.Equal(t, want.Findings, got.Findings)
	assert.Equal(t, want.Suppressed, got.Suppressed)
	assert.Equal(t, want.Snoozed, got.Snoozed)
	assert.Equal(t, want.Resolving, got.Resolving)
	assert.Equal(t, want.Stale, got.Stale)
	if assert.NotNil(t, got.Open, body) {
		assert.Equal(t, len(want.Findings), *got.Open)
	}
	assert.NotContains(t, body, "canary", "no sentence of a finding")

	// Without the content of the plugin the same is counted and nothing is named.
	without, body := r.health(t, gate{noContent: true})
	assert.Empty(t, without.Findings)
	assert.Equal(t, got.Open, without.Open)
	assert.Equal(t, got.Severity, without.Severity)
	assert.NotContains(t, body, "Widget")
	return got
}

// titleOf is the name of a loaded check, which a row's label says.
func titleOf(checkID string) string {
	return map[string]string{plugin + "/failed": "Widget has failed", plugin + "/sick": "Widget is sick"}[checkID]
}

// record is a row of the list of the checks' findings of one object, as problemsource makes one.
func record(t *testing.T, key, checkID, id string, level severity.Severity) problems.Record {
	t.Helper()
	return problems.Record{
		Key: key, Severity: level, Label: titleOf(checkID), Title: "sentence-canary", State: problems.StateOpen,
		Labels:  map[string]string{"check": checkID, "type": "widget"},
		Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: plugin, Connection: connection, AddressKey: addressKey(t, id)},
	}
}

func checksOf(p, c string) problems.Source {
	return problems.Source{Name: problemsource.Name, Plugin: p, Connection: c}
}

func TestTheAgentIsToldWhatTheFindingsSectionShows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		failed := func(key string) problems.Record { return record(t, key, plugin+"/failed", object, severity.Error) }
		suppressed, stale := failed("f:suppressed"), failed("f:stale")
		suppressed.State, stale.Stale = problems.StateSuppressed, true
		unread := record(t, "unread", plugin+"/failed", object, severity.Info)
		unread.Unknown = true
		all := []problems.Record{
			failed("f:open"), suppressed, stale, failed("f:snoozed"), failed("f:resolving"), unread,
			record(t, "f:other-object", plugin+"/failed", "two", severity.Fatal),
		}
		r.registry.Publish(checksOf(plugin, connection), all, nil)
		// What the list no longer hears of cools.
		r.registry.Publish(checksOf(plugin, connection), append(all[:4:4], all[5:]...), nil)
		require.NoError(t, r.registry.Snooze(checksOf(plugin, connection), "f:snoozed", time.Now().Add(time.Hour)))
		// Of another connection, of another plugin's connection with the same id, and of another source.
		for _, elsewhere := range []problems.Source{checksOf(plugin, "c2"), checksOf("other", connection), {Name: "alerts", Plugin: plugin, Connection: connection}} {
			one := record(t, "f:elsewhere", plugin+"/failed", object, severity.Fatal)
			one.Subject.Plugin, one.Subject.Connection = elsewhere.Plugin, elsewhere.Connection
			if elsewhere.Name == "alerts" {
				one.Subject.Connection = connection
			}
			r.registry.Publish(elsewhere, []problems.Record{one}, nil)
		}

		got := r.same(t)
		require.Len(t, got.Findings, 1)
		assert.Equal(t, finding{Check: plugin + "/failed", Title: "Widget has failed", Severity: "error"}, got.Findings[0])
		assert.Equal(t, "error", got.Severity)
		assert.Equal(t, []int{1, 1, 1, 1}, []int{got.Suppressed, got.Snoozed, got.Resolving, got.Stale})
	})
}

func TestWhatTheChecksFoundIsSaidByItsCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		publisher := problemsource.New(problemsource.Config{
			Host: r.host, Registry: r.registry, Checks: r.engine.Checks,
			Damaged: func(string, string) bool { return false }, Background: func() bool { return true },
		})
		t.Cleanup(publisher.Close)
		r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
			Key: object, Durable: true, Authority: "authority-1",
			Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		})
		synctest.Wait()
		r.engine.Flush()
		publisher.Changed(plugin, connection)
		time.Sleep(time.Second)
		synctest.Wait()

		got := r.same(t)

		assert.Equal(t, []finding{
			{Check: plugin + "/failed", Title: "Widget has failed", Severity: "error"},
			{Check: plugin + "/sick", Title: "Widget is sick", Severity: "warning"},
		}, got.Findings)
		assert.Equal(t, "error", got.Severity)
	})
}

func TestAConnectionThatIsNotServedSaysNoFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)

		// The connection is retired and the list is not told yet: the records are still held.
		r.host.set(func() { r.host.serving = false })
		require.Empty(t, r.shown(t))

		for name, coverage := range map[string]resource.CheckConnectionCoverage{
			"off":         {Off: true},
			"unavailable": {Unread: resource.CheckCoverageUnavailable},
			"denied":      {Types: []resource.CheckTypeCoverage{{Type: "widget", Reason: resource.CheckCoverageDenied}}},
			"unsupported": {Types: []resource.CheckTypeCoverage{{Type: "widget", Reason: resource.CheckCoverageUnsupported}}},
			// Nothing says why, and it is not served all the same.
			"waiting": covered(),
		} {
			r.host.set(func() { r.host.coverage = coverage })
			got, body := r.health(t, gate{})
			assert.Equal(t, health{Why: name}, got, body)
		}
	})
}

func TestAServedTypeThatIsNotCoveredSaysWhyAndWhatWasFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		coverage := covered(func(rows []checks.CoverageRow) { rows[1].Quarantined = true })
		r.host.set(func() { r.host.coverage = coverage })

		got := r.same(t)
		assert.True(t, got.Checked)
		assert.Equal(t, 1, got.CouldNotJudge)

		// A check with a finding on the object judged it, also one that is stopped since.
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/sick", object, severity.Warning)}, nil)
		assert.Zero(t, r.same(t).CouldNotJudge)

		coverage.TurnedOff = []string{"widget"}
		r.host.set(func() { r.host.coverage = coverage })
		got = r.same(t)
		assert.False(t, got.Checked)
		assert.Equal(t, "turned-off", got.Why)
		assert.Zero(t, got.CouldNotJudge)
	})
}

func TestAChangeOfTheListOrOfTheCoverageTellsTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		told := 0
		cancel, err := r.view.Watch(gate{}, "", func() { told++ })
		require.NoError(t, err)
		t.Cleanup(cancel)
		synctest.Wait()

		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, 1, told)

		r.host.set(func() { r.host.coverage = resource.CheckConnectionCoverage{Off: true} })
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, 2, told)

		r.view.Close()
		assert.Empty(t, r.host.subscribers)
	})
}

// publisher is the list of problems as problemsource builds it from the changes of the host.
func (r *rig) publisher(t *testing.T) *problemsource.Source {
	t.Helper()
	publisher := problemsource.New(problemsource.Config{
		Host: r.host, Registry: r.registry, Checks: r.engine.Checks,
		Damaged: func(string, string) bool { return false }, Background: func() bool { return true },
	})
	t.Cleanup(publisher.Close)
	return publisher
}

func TestABurstOfChangesIsReadAFewTimes(t *testing.T) {
	for name, item := range map[string]struct {
		published bool
		change    func(t *testing.T, r *rig, n int)
		reads     int
	}{
		"of the list": {change: func(t *testing.T, r *rig, n int) {
			row := record(t, "f:open", plugin+"/failed", "two", severity.Error)
			row.Label = strconv.Itoa(n)
			r.registry.Publish(checksOf(plugin, connection), []problems.Record{row}, nil)
		}, reads: 11},
		// The rebuild of the list reads the coverage too.
		"of the checks": {published: true, change: func(_ *testing.T, r *rig, _ int) { r.host.set(func() {}) }, reads: 22},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				told := 0
				if item.published {
					publisher := r.publisher(t)
					r.watch(t, publisher, func() { told++ })
					r.host.OnChange(publisher.Changed)
				} else {
					cancel, err := r.view.Watch(gate{}, "", func() { told++ })
					require.NoError(t, err)
					t.Cleanup(cancel)
				}
				synctest.Wait()
				before := r.host.read()

				// A second of changes, one each millisecond, the last of which shows in the answer.
				for n := range 999 {
					item.change(t, r, n)
					time.Sleep(time.Millisecond)
					synctest.Wait()
				}
				r.host.set(func() { r.host.coverage = resource.CheckConnectionCoverage{Off: true} })
				if !item.published {
					r.registry.Publish(checksOf(plugin, connection), nil, []string{"f:open"})
				}
				time.Sleep(time.Second)
				synctest.Wait()

				assert.LessOrEqual(t, r.host.read()-before, item.reads, "at most one reading in each 100 ms")
				assert.Equal(t, 1, told, "and the last change is told")
			})
		})
	}
}

func TestNothingIsSaidOnceTheFollowingEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		told := 0
		stop := r.source.Follow(func() { told++ })

		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)
		synctest.Wait()
		stop()
		r.host.set(func() {})
		time.Sleep(time.Second)
		synctest.Wait()

		assert.Zero(t, told, "also of a change that was waiting")
	})
}

func TestAnObjectThatIsGoneSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		// The list still holds its finding for a moment.
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)
		r.host.set(func() { r.host.presence = resource.CheckObjectGone })

		got, body := r.health(t, gate{})

		assert.Equal(t, health{Why: "gone"}, got, body)
	})
}

func TestATypeThatNoCheckTargetsIsNotChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.host.set(func() { r.host.coverage = resource.CheckConnectionCoverage{} })

		got, body := r.health(t, gate{})

		assert.Equal(t, health{Why: "no-check"}, got, body)
	})
}

func TestACheckWhoseFirstPassHasNotEndedIsNotYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		unstarted := covered()
		unstarted.Engine.Rows = unstarted.Engine.Rows[:1]
		for name, coverage := range map[string]resource.CheckConnectionCoverage{
			"in its first pass": covered(func(rows []checks.CoverageRow) { rows[1].First, rows[1].Cleared = true, 0 }),
			"not started":       unstarted,
		} {
			r.host.set(func() { r.host.coverage = coverage })
			got, body := r.health(t, gate{})
			assert.Equal(t, health{Why: "not-yet", Checks: 2}, got, "%s: %s", name, body)
		}
	})
}

func TestAFindingThatIsNotListedYetIsNotReadAsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		publisher := problemsource.New(problemsource.Config{
			Host: r.host, Registry: r.registry, Checks: r.engine.Checks,
			Damaged: func(string, string) bool { return false }, Background: func() bool { return true },
		})
		t.Cleanup(publisher.Close)
		r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
			Key: object, Durable: true, Authority: "authority-1",
			Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		})
		synctest.Wait()
		r.engine.Flush()

		// The engine has the findings and the list, which is rebuilt once in a while, does not.
		got, body := r.health(t, gate{})
		assert.Equal(t, health{Why: "not-yet", Checks: 2}, got, body)

		publisher.Changed(plugin, connection)
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Len(t, r.same(t).Findings, 2)
	})
}

func TestWhenNoCheckCouldJudgeTheObjectIsNotChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		unknown := func(row *checks.CoverageRow) {
			row.Cleared, row.Unknown = 0, map[check.Reason]uint64{check.ReasonMissing: 1} //nolint:exhaustive // The one reason there was.
		}
		r.host.set(func() { r.host.coverage = covered(func(rows []checks.CoverageRow) { unknown(&rows[0]) }) })
		got, body := r.health(t, gate{})
		assert.True(t, got.Checked, body)
		assert.Equal(t, []int{2, 1}, []int{got.Checks, got.CouldNotJudge})

		r.host.set(func() {
			r.host.coverage = covered(func(rows []checks.CoverageRow) { unknown(&rows[0]); unknown(&rows[1]) })
		})
		got, body = r.health(t, gate{})
		assert.Equal(t, health{Why: "could-not-judge", Checks: 2, CouldNotJudge: 2}, got, body)
	})
}

func TestAnObjectThatHasNotReachedTheChecksIsNotYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.host.set(func() { r.host.presence = resource.CheckObjectUnseen })

		got, body := r.health(t, gate{})

		assert.Equal(t, health{Why: "not-yet", Checks: 2}, got, body)
	})
}

// The list of problems is rebuilt a moment after the engine has a finding. A watch is told of a new finding once, when
// the list has it, and nothing of the moment in between.
func TestANewFindingIsToldOnce(t *testing.T) {
	for name, item := range map[string]struct {
		// late is how long after the watch hears of the change the list does, and other that the list changes elsewhere a
		// moment before, so that the watch looks while the rebuild is waited for.
		late  time.Duration
		other bool
	}{
		"the rebuild ends after the gathering":   {late: time.Millisecond},
		"another change of the list comes first": {other: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				publisher := r.publisher(t)
				told := 0
				r.watch(t, publisher, func() { told++ })
				r.host.OnChange(func(plugin, connection string) {
					if item.late == 0 {
						publisher.Changed(plugin, connection)
						return
					}
					time.AfterFunc(item.late, func() { publisher.Changed(plugin, connection) })
				})
				synctest.Wait()
				if item.other {
					other := problems.Source{Name: "other", Plugin: plugin, Connection: connection}
					row := record(t, "o:1", plugin+"/failed", "two", severity.Error)
					r.registry.Publish(other, []problems.Record{row}, nil)
					time.Sleep(50 * time.Millisecond)
					synctest.Wait()
					require.Zero(t, told)
				}
				r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
					Key: object, Durable: true, Authority: "authority-1",
					Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
				})
				synctest.Wait()
				r.engine.Flush()

				r.host.set(func() {})
				time.Sleep(time.Second)
				synctest.Wait()

				assert.Equal(t, 1, told)
				got, body := r.health(t, gate{})
				assert.Len(t, got.Findings, 2, body)
			})
		})
	}
}

// An object that was made again under its name has none of the findings of the one before it, which the list and the
// checks still hold for a moment. A page that does not say which of them it shows is told of what is there.
func TestTheFindingsOfAnotherObjectUnderTheNameAreNotSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		publisher := r.publisher(t)
		r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
			Key: object, Durable: true, Authority: "authority-1", Incarnation: "uid-old",
			Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		})
		synctest.Wait()
		r.engine.Flush()
		publisher.Changed(plugin, connection)
		time.Sleep(time.Second)
		synctest.Wait()
		// A row that says no incarnation is of whatever object is there.
		// Under a name of its own, so that it takes the place of none of the publisher's.
		r.registry.Publish(checksOf(plugin, "elsewhere"), []problems.Record{record(t, "f:unsaid", plugin+"/failed", object, severity.Error)}, nil)
		found := func(incarnation string) agentcontext.Findings {
			return r.source.Findings(plugin, connection, "widget", addressKey(t, object), incarnation, func(string) bool { return true })
		}

		for incarnation, open := range map[string]int{"uid-old": 3, "": 3, "uid-new": 1} {
			got := found(incarnation)
			assert.Equal(t, open, got.Open, "open for %q", incarnation)
			assert.Len(t, got.Listed, open, "listed for %q", incarnation)
			assert.Empty(t, got.Uncovered, "for %q: what the checks hold of another object waits for no list", incarnation)
		}
	})
}

func TestTheRowsOfAListSayWhatWasFoundAndKeepNotKnownFromNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)
		rows := []healthsource.Row{{Key: addressKey(t, object), Incarnation: ""}, {Key: addressKey(t, "other"), Incarnation: ""}}

		why, got := r.source.Rows(plugin, connection, "widget", rows)
		require.Empty(t, why)
		require.Len(t, got, 2)
		assert.Equal(t, severity.Error, got[0].Worst)
		assert.Equal(t, "Widget has failed", got[0].Listed[0].Title)
		assert.Zero(t, got[1].Open)

		until := time.Now().Add(time.Hour)
		require.NoError(t, r.registry.Snooze(checksOf(plugin, connection), "f:open", until))
		_, got = r.source.Rows(plugin, connection, "widget", rows)
		assert.Zero(t, got[0].Open)
		assert.Equal(t, 1, got[0].Snoozed, "a snoozed finding is not an empty place")
		assert.True(t, got[0].SnoozedUntil.Equal(until))

		_, got = r.source.Rows(plugin, "another", "widget", rows)
		assert.Zero(t, got[0].Open, "a finding of another connection marks no row")

		r.host.set(func() {
			r.host.coverage = covered(func(rows []checks.CoverageRow) { rows[0].First, rows[1].First = true, true })
		})
		_, got = r.source.Rows(plugin, connection, "widget", rows)
		assert.Equal(t, "not-yet", got[1].Uncovered, "checks that have not run are not an empty place")

		r.host.set(func() { r.host.coverage, r.host.undecided = covered(), 1 })
		_, got = r.source.Rows(plugin, connection, "widget", rows)
		assert.Equal(t, 1, got[1].CouldNotJudge, "an object that one check could not judge is not an empty place")

		why, _ = r.source.Rows(plugin, connection, "gadget", nil)
		assert.Equal(t, "no-check", why)
	})
}

func TestAResolvingFindingOfARowStandsUntilItIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:open", plugin+"/failed", object, severity.Error)}, nil)
		// It is no longer said, and cools down.
		r.registry.Publish(checksOf(plugin, connection), nil, nil)

		_, got := r.source.Rows(plugin, connection, "widget", []healthsource.Row{{Key: addressKey(t, object), Incarnation: ""}})
		assert.Equal(t, 1, got[0].Open)
		assert.Equal(t, severity.Error, got[0].Worst)
		require.Len(t, got[0].Listed, 1)
		assert.Equal(t, "Widget has failed (resolving)", got[0].Listed[0].Title)
	})
}

func TestARowIsNotEmptyWhereACheckSkippedObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.host.set(func() {
			r.host.coverage = covered(func(rows []checks.CoverageRow) { rows[0].Skipped = 3 })
		})

		why, got := r.source.Rows(plugin, connection, "widget", []healthsource.Row{{Key: addressKey(t, object), Incarnation: ""}})
		require.Empty(t, why)
		assert.Equal(t, 1, got[0].CouldNotJudge)
	})
}

func TestARowNamesItsCauseAndNotItsOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		named := func(key, id, name string) problems.Record {
			out := record(t, key, plugin+"/failed", id, severity.Error)
			out.TargetName = name
			return out
		}
		source := checksOf(plugin, connection)
		r.registry.Publish(source, []problems.Record{
			named("f:caused", "one-caused", "a"), named("f:owned", "one-owned", "b"),
			named("f:cause", "node", "node-1"), named("f:owner", "set", "web"),
		}, nil)
		ref := func(key string) problems.Ref { return problems.Ref{Source: source, Key: key} }
		r.registry.Link(source, []problems.Link{
			{To: ref("f:caused"), From: ref("f:cause"), Thing: nil, Kind: problems.LinkCauses, Weak: false, Reason: ""},
			{To: ref("f:owned"), From: ref("f:owner"), Thing: nil, Kind: problems.LinkPartOf, Weak: false, Reason: ""},
		}, nil)
		view := healthsource.New(healthsource.Config{
			Host: r.host, Registry: r.registry, Published: r.host, Checks: r.engine.Checks,
			Causes: healthsource.CausesOf(func() func(*problems.Record) bool { return func(*problems.Record) bool { return true } }),
		})

		_, got := view.Rows(plugin, connection, "widget", []healthsource.Row{
			{Key: addressKey(t, "one-caused"), Incarnation: ""}, {Key: addressKey(t, "one-owned"), Incarnation: ""},
		})
		assert.Equal(t, []healthsource.Cause{{Name: "node-1", Probable: false}}, got[0].Causes)
		assert.Empty(t, got[1].Causes, "an owner is no cause")
	})
}

func TestTwoConnectionsOfOnePluginAreNotMixedUpInTheRowsOfAList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksOf(plugin, connection), []problems.Record{record(t, "f:here", plugin+"/failed", object, severity.Warning)}, nil)
		// The same object, by its address, on another connection of the plugin.
		elsewhere := record(t, "f:elsewhere", plugin+"/sick", object, severity.Fatal)
		elsewhere.Subject.Connection = "another"
		r.registry.Publish(checksOf(plugin, "another"), []problems.Record{elsewhere}, nil)

		_, got := r.source.Rows(plugin, connection, "widget", []healthsource.Row{{Key: addressKey(t, object), Incarnation: ""}})

		assert.Equal(t, 1, got[0].Open)
		assert.Equal(t, severity.Warning, got[0].Worst)
	})
}
