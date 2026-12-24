package hostactions_test

import (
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
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	markupTitle = "<b>Turn everything off</b>"
	paramCheck  = plugin + "/widget.limited"
)

// loadParameterized adds a check whose title is markup and whose parameters are bounded.
func (r *rig) loadParameterized(t *testing.T) {
	t.Helper()
	r.loadLimited(t, `5`)
}

// loadLimited is loadParameterized with another default of the limit.
func (r *rig) loadLimited(t *testing.T, limit string) {
	t.Helper()
	base := check.Check{
		ID: checkID, Version: "1.0.0", Title: "Widget has failed", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
		When: `self.facts.status == "failed"`, Message: "the widget has failed",
	}
	limited := base
	limited.ID, limited.Title = paramCheck, markupTitle
	limited.Params = map[string]check.Param{
		"limit": {Schema: action.SchemaProperty{Type: action.SchemaInteger, Minimum: action.Number("1"), Maximum: action.Number("10")}, Default: []byte(limit)},
		"word":  {Schema: action.SchemaProperty{Type: action.SchemaString}, Default: []byte(`"a"`)},
	}
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{base, limited}}}))
	r.settle()
}

func TestAPluginsTitleIsShownInTheArgumentsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.loadParameterized(t)
		for action, input := range map[string]string{
			"set_enabled": `{` + target + `,"enabled":false,"check":"` + paramCheck + `"}`,
			"set_params":  `{` + target + `,"check":"` + paramCheck + `","params":{"limit":2}}`,
			"suppress":    `{` + target + `,"check":"` + paramCheck + `","scope":"check"}`,
		} {
			call, err := r.prepare(t, action, input)
			require.NoError(t, err, action)
			require.NotContains(t, call.Title+call.Message+call.Subject+call.Kind, "everything", action)
			require.Contains(t, string(call.Arguments), "everything", action)
		}
		require.Zero(t, r.db.saved(), "a preparation writes nothing")
	})
}

func TestAParameterOutOfItsBoundsIsRefusedBeforeAnyQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.loadParameterized(t)
		change := func(params string) string {
			return `{` + target + `,"check":"` + paramCheck + `","params":` + params + `}`
		}
		for _, params := range []string{`{"limit":11}`, `{"limit":0}`, `{"limit":"2"}`} {
			_, err := r.prepare(t, "set_params", change(params))
			require.Error(t, err, params)
		}
		// Encoded again it is far more than a person can be shown.
		_, err := r.prepare(t, "set_params", change(`{"word":"`+strings.Repeat("<", 3500)+`"}`))
		require.ErrorContains(t, err, "too large")

		r.run(t, "set_params", change(`{"limit":10}`))

		require.JSONEq(t, `10`, string(r.store.For(plugin, connection).Checks[paramCheck].Params["limit"]))
	})
}

func TestWhatASuppressionCoversIsReadFromTheLiveFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
			Key: "scoped", Durable: true, Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		})
		r.settle()
		f := r.state(checks.StateOpen)[0]

		r.run(t, "suppress", `{`+target+`,"finding":"`+f.ID+`","scope":"subject"}`)

		held := r.store.For(plugin, connection).Suppressions
		require.Len(t, held, 1)
		require.Equal(t, f.Key, held[0].Subject)
		require.Empty(t, held[0].Finding)
		require.Equal(t, "person", held[0].Author)
		require.Len(t, r.state(checks.StateSuppressed), 1)
	})
}

func TestEveryActionNeedsItsConnectionAndItsInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		long := strings.Repeat("x", 2000)
		id := r.findingID(t)
		for name, one := range map[string][2]string{
			"a long plugin":          {"reset_settings", `{"plugin":"` + long + `","connection":"c1"}`},
			"no connection named":    {"reset_settings", `{"plugin":"demo","connection":""}`},
			"a long finding":         {"suppress", `{` + target + `,"finding":"` + long + `","scope":"finding"}`},
			"a long note":            {"suppress", `{` + target + `,"finding":"` + id + `","scope":"finding","note":"` + long + `"}`},
			"no such reason":         {"suppress", `{` + target + `,"finding":"` + id + `","scope":"finding","reason":"because"}`},
			"a finding and a check":  {"suppress", `{` + target + `,"finding":"` + id + `","check":"` + checkID + `","scope":"check"}`},
			"a check for a finding":  {"suppress", `{` + target + `,"check":"` + checkID + `","scope":"finding"}`},
			"a name for everything":  {"suppress", `{` + target + `,"finding":"` + id + `","scope":"connection"}`},
			"no dimension":           {"suppress", `{` + target + `,"finding":"` + id + `","scope":"check-in"}`},
			"a suppressed unknown":   {"suppress", `{` + target + `,"check":"demo/none","scope":"check"}`},
			"no suppression named":   {"unsuppress", `{` + target + `,"suppression":""}`},
			"an unknown check's one": {"set_params", `{` + target + `,"check":"demo/none"}`},
		} {
			_, err := r.prepare(t, one[0], one[1])
			require.Error(t, err, name)
		}
		// What the input says wrong is said of the input, before anything is looked for.
		for name, one := range map[string][2]string{
			"a long finding": {`"finding":"` + long + `","scope":"finding"`, "not valid"},
			"a long note":    {`"finding":"` + id + `","scope":"finding","note":"` + long + `"`, "not valid"},
			"a bell":         {`"finding":"` + id + `","scope":"finding","note":"a\u0007"`, "holds text only"},
			"no such reason": {`"finding":"` + id + `","scope":"finding","reason":"because"`, "not valid"},
		} {
			_, refused := r.prepare(t, "suppress", `{`+target+`,`+one[0]+`}`)
			require.ErrorContains(t, refused, one[1], name)
		}
		// A name past its bound is refused as a request, not looked for.
		_, err := r.prepare(t, "reset_settings", `{"plugin":"`+long+`","connection":"c1"}`)
		require.ErrorContains(t, err, "not valid")
		unstarted, err := r.prepare(t, "set_enabled", `{`+target+`,"enabled":false}`)
		require.NoError(t, err)
		r.host.remove()
		require.ErrorIs(t, unstarted.Commit(t.Context()), actions.ErrNothingWritten, "a connection that is gone")
		for action, input := range map[string]string{
			"suppress":       `{` + target + `,"scope":"connection"}`,
			"unsuppress":     `{` + target + `,"suppression":"a"}`,
			"set_enabled":    `{` + target + `,"enabled":false}`,
			"set_params":     `{` + target + `,"check":"` + checkID + `"}`,
			"reenable":       `{` + target + `,"check":"` + checkID + `"}`,
			"reset_settings": `{` + target + `}`,
		} {
			_, err = r.prepare(t, action, input)
			require.ErrorContains(t, err, "not connected", action)
		}
		require.Zero(t, r.db.saved())
	})
}

func TestAResetWritesNothingOnceTheSettingsCanBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{mu: sync.Mutex{}, values: map[string]any{"4:democ1": "not a document"}, writes: 0}
		r := newRig(t, db)
		first, err := r.prepare(t, "reset_settings", `{`+target+`}`)
		require.NoError(t, err)
		require.NoError(t, r.store.Erase(plugin, connection))
		require.NoError(t, r.store.SetCheck(plugin, connection, checkID, r.store.For(plugin, connection).Checks[checkID]))
		require.NoError(t, r.store.SetOff(plugin, connection, true))

		require.ErrorIs(t, first.Commit(t.Context()), actions.ErrNothingWritten)

		require.True(t, r.store.Off(plugin, connection), "what was set since stays")
	})
}

// stopped is an engine that says a check is stopped on the connection, since since, and counts what is asked to run
// again. A zero since says it runs.
type stopped struct {
	*checks.Engine
	since time.Time
	ran   []string
}

func (s *stopped) Coverage(connection string) checks.Coverage {
	coverage := s.Engine.Coverage(connection)
	if !s.since.IsZero() {
		coverage.Quarantines = []checks.Quarantine{{Connection: connection, Check: checkID, At: s.since}}
	}
	return coverage
}

func (s *stopped) Reenable(checkID, connection string) { s.ran = append(s.ran, connection+" "+checkID) }

func TestAStoppedCheckRunsAgainOnItsConnectionWhileItIsServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		engine := &stopped{Engine: r.engine, since: time.Now(), ran: nil}
		entries, err := hostactions.Entries(hostactions.Config{Store: r.store, Host: r.host, Engine: engine, Clock: checks.SystemClock()})
		require.NoError(t, err)
		var reenable actions.HubRun
		for _, entry := range entries {
			if entry.Descriptor.ID == "omniview/checks.reenable.v1" {
				reenable = entry.Run
			}
		}
		call, err := reenable.Prepare(t.Context(), []byte(`{`+target+`,"check":"`+checkID+`"}`))
		require.NoError(t, err)
		require.Empty(t, engine.ran)
		require.NoError(t, call.Commit(t.Context()))
		require.Equal(t, []string{engineID + " " + checkID}, engine.ran)

		// What was asked about is one stop: it ran again, or was stopped once more.
		for _, since := range []time.Time{{}, engine.since.Add(time.Minute)} {
			held := engine.since
			engine.since = since
			require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
			engine.since = held
		}
		require.Len(t, engine.ran, 1)

		r.host.remove()

		require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
		require.Len(t, engine.ran, 1)
	})
}
