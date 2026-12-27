package hostactions_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/hostactions"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin     = "demo"
	connection = "c1"
	engineID   = "engine-c1"
	checkID    = plugin + "/widget.failed"
)

type database struct {
	mu     sync.Mutex
	values map[string]any
	writes int
}

func (d *database) LoadCategory(string) (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.values, nil
}

func (d *database) SaveCategory(_ string, values map[string]any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.values, d.writes = values, d.writes+1
	return nil
}

func (d *database) saved() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writes
}

// adapter gives the engine the settings of the one connection, as the check host does.
type adapter struct{ store *settings.Store }

func (a adapter) Check(_ context.Context, _ string, info checks.CheckInfo) (checks.CheckSettings, error) {
	return a.store.For(plugin, connection).Check(info, false), nil
}

func (a adapter) Suppressions(context.Context, string) ([]checks.Suppression, error) {
	var out []checks.Suppression
	for _, one := range a.store.For(plugin, connection).Suppressions {
		out = append(out, one.Suppression)
	}
	return out, nil
}

func (a adapter) Watch(_ context.Context, changed func(string)) (func(), error) {
	return a.store.Watch(func(string, string) { changed(engineID) }), nil
}

type host struct {
	engine *checks.Engine
	mu     sync.Mutex
	gone   bool
}

func (h *host) remove() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gone = true
}

func (h *host) Lenders(string, string) []string { return nil }

func (h *host) Connected(p, c string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.gone && p == plugin && c == connection
}

func (h *host) Watched() []resource.CheckWatched {
	if !h.Connected(plugin, connection) {
		return nil
	}
	return []resource.CheckWatched{{PluginID: plugin, Connection: connection, Provider: plugin, ID: engineID}}
}

func (h *host) Findings(p, c string, query checks.Query) checks.Snapshot {
	if !h.Connected(p, c) {
		return checks.Snapshot{}
	}
	query.Connection = engineID
	return h.engine.Findings(query)
}

type rig struct {
	store   *settings.Store
	db      *database
	engine  *checks.Engine
	inputs  *memports.Inputs
	host    *host
	entries map[string]actions.HubRun
}

func newRig(t *testing.T, db *database) *rig {
	t.Helper()
	return newRigOver(t, db, db)
}

// newRigOver is a rig whose settings are written through writes, which saves into db.
func newRigOver(t *testing.T, writes settings.Database, db *database) *rig {
	t.Helper()
	r := &rig{store: nil, db: db, engine: nil, inputs: memports.NewInputs(), host: nil, entries: map[string]actions.HubRun{}}
	r.store = settings.Open(writes)
	r.engine = checks.New(t.Context(), checks.Ports{
		Inputs: r.inputs, Settings: adapter{store: r.store}, Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(), Bindings: nil,
	}, checks.Options{Workers: 1, Turn: 0, PluginFindings: 0, MinClockStep: 0})
	t.Cleanup(func() { require.NoError(t, r.engine.Close()) })
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
		ID: checkID, Version: "1.0.0", Title: "Widget has failed", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
		When: `self.facts.status == "failed"`, Message: "the widget has failed",
	}}}}))
	observed := checks.Connection{ID: engineID, Provider: plugin}
	require.NoError(t, r.engine.Observe(observed))
	r.inputs.Replace(observed, "widget",
		memports.Object{Key: "first", Durable: true, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")}},
		memports.Object{Key: "second", Durable: true, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")}},
	)
	r.host = &host{engine: r.engine, mu: sync.Mutex{}, gone: false}
	entries, err := hostactions.Entries(hostactions.Config{Store: r.store, Host: r.host, Engine: r.engine, Clock: checks.SystemClock()})
	require.NoError(t, err)
	catalog := actions.NewHostCatalog()
	t.Cleanup(catalog.Close)
	for _, entry := range entries {
		require.NoError(t, catalog.RegisterHub(entry), entry.Descriptor.ID)
		r.entries[strings.TrimSuffix(strings.TrimPrefix(entry.Descriptor.ID, "omniview/checks."), ".v1")] = entry.Run
	}
	r.settle()
	return r
}

func (r *rig) settle() {
	r.engine.Flush()
	synctest.Wait()
	r.engine.Flush()
}

func (r *rig) state(state checks.State) []*checks.Finding {
	var out []*checks.Finding
	for f := range r.engine.Findings(checks.Query{State: state}).All() {
		out = append(out, f)
	}
	return out
}

func (r *rig) prepare(t *testing.T, action, input string) (actions.HubCall, error) {
	t.Helper()
	run, found := r.entries[action]
	require.True(t, found, action)
	return run.Prepare(t.Context(), []byte(input))
}

// run prepares the action and says yes.
func (r *rig) run(t *testing.T, action, input string) actions.HubCall {
	t.Helper()
	call, err := r.prepare(t, action, input)
	require.NoError(t, err)
	require.NoError(t, call.Commit(t.Context()))
	r.settle()
	return call
}

const target = `"plugin":"demo","connection":"c1"`

func (r *rig) findingID(t *testing.T) string {
	t.Helper()
	open := r.state(checks.StateOpen)
	require.NotEmpty(t, open)
	return open[0].ID
}

func TestSuppressingHidesWhatTheLiveFindingSaysAndUnsuppressingReopensIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		id := r.findingID(t)

		call := r.run(t, "suppress", `{`+target+`,"finding":"`+id+`","scope":"finding","reason":"accepted-risk","note":"known"}`)

		require.Contains(t, call.Message, "1 open finding matches now.")
		require.Contains(t, string(call.Arguments), "Widget has failed")
		require.Len(t, r.state(checks.StateSuppressed), 1)
		held := r.store.For(plugin, connection).Suppressions
		require.Len(t, held, 1)
		require.Equal(t, "known", held[0].Note)

		r.run(t, "unsuppress", `{`+target+`,"suppression":"`+held[0].ID+`"}`)

		require.Len(t, r.state(checks.StateOpen), 2)
		require.Empty(t, r.store.For(plugin, connection).Suppressions)
	})
}

func TestASuppressionOfACheckEndsAtItsExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

		call := r.run(t, "suppress", `{`+target+`,"check":"`+checkID+`","scope":"check","expires":"`+expires+`"}`)

		require.Contains(t, call.Message, "2 open findings")
		require.Len(t, r.state(checks.StateSuppressed), 2)
		time.Sleep(2 * time.Hour)
		r.settle()
		require.Len(t, r.state(checks.StateOpen), 2)
	})
}

func TestAForgedOrHostileInputIsRefusedBeforeAnyQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		id := r.findingID(t)
		past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		for name, one := range map[string][2]string{
			"an author":              {"suppress", `{` + target + `,"finding":"` + id + `","scope":"finding","author":"me"}`},
			"a subject key":          {"suppress", `{` + target + `,"finding":"` + id + `","scope":"subject","subject":"first"}`},
			"a scope value":          {"suppress", `{` + target + `,"finding":"` + id + `","scope":"check-in","dimension":"area","value":"x"}`},
			"a finding not there":    {"suppress", `{` + target + `,"finding":"nope","scope":"finding"}`},
			"no such scope":          {"suppress", `{` + target + `,"finding":"` + id + `","scope":"everything"}`},
			"a control in a note":    {"suppress", `{` + target + `,"finding":"` + id + `","scope":"finding","note":"a\u0007"}`},
			"an expiry in the past":  {"suppress", `{` + target + `,"finding":"` + id + `","scope":"finding","expires":"` + past + `"}`},
			"a connection not there": {"set_enabled", `{"plugin":"demo","connection":"other","enabled":false}`},
			"no choice":              {"set_enabled", `{` + target + `}`},
			"an unknown check":       {"set_enabled", `{` + target + `,"enabled":false,"check":"demo/none"}`},
			"a param not declared":   {"set_params", `{` + target + `,"check":"` + checkID + `","params":{"none":1}}`},
			"no such severity":       {"set_params", `{` + target + `,"check":"` + checkID + `","severity":"loud"}`},
			"not quarantined":        {"reenable", `{` + target + `,"check":"` + checkID + `"}`},
			"settings that read":     {"reset_settings", `{` + target + `}`},
			"an unknown suppression": {"unsuppress", `{` + target + `,"suppression":"nope"}`},
			"too long a name":        {"reenable", `{` + target + `,"check":"` + strings.Repeat("c", 200) + `"}`},
		} {
			_, err := r.prepare(t, one[0], one[1])
			require.Error(t, err, name)
			require.NotContains(t, err.Error(), id, name)
		}
		require.Zero(t, r.db.saved())
	})
}

func TestTurningACheckAndAConnectionOffWithdrawsWhatTheyFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))

		r.run(t, "set_enabled", `{`+target+`,"check":"`+checkID+`","enabled":false}`)
		require.Empty(t, r.state(""))
		r.run(t, "set_enabled", `{`+target+`,"check":"`+checkID+`","enabled":true}`)
		require.Len(t, r.state(""), 2)

		r.run(t, "set_params", `{`+target+`,"check":"`+checkID+`","severity":"error"}`)
		require.Equal(t, severity.Error, r.state("")[0].Severity)
		require.True(t, *r.store.For(plugin, connection).Checks[checkID].Enabled, "what was set stays")

		r.run(t, "set_enabled", `{`+target+`,"enabled":false}`)
		require.True(t, r.store.Off(plugin, connection))
	})
}

func TestNothingIsWrittenOnceTheConnectionOrTheFindingIsGone(t *testing.T) {
	for name, meanwhile := range map[string]func(t *testing.T, r *rig){
		"removed": func(_ *testing.T, r *rig) { r.host.remove() },
		"removed and made again": func(t *testing.T, r *rig) {
			require.NoError(t, r.store.EraseLater(plugin, connection)())
		},
		"the finding is gone": func(_ *testing.T, r *rig) {
			r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget")
			r.settle()
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, new(database))
				call, err := r.prepare(t, "suppress", `{`+target+`,"finding":"`+r.findingID(t)+`","scope":"finding"}`)
				require.NoError(t, err)

				meanwhile(t, r)

				require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
				require.Empty(t, r.store.For(plugin, connection).Suppressions)
			})
		})
	}
}

func TestResetTurnsAnUnreadableConnectionBackToDefaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{mu: sync.Mutex{}, values: map[string]any{"4:democ1": "not a document"}, writes: 0}
		r := newRig(t, db)
		require.True(t, r.store.Off(plugin, connection))

		r.run(t, "reset_settings", `{`+target+`}`)

		require.False(t, r.store.Off(plugin, connection))
		require.Len(t, r.state(""), 2)
	})
}
