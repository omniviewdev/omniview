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
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// scoped replaces the failed widgets with one that has a scope, whose value a plugin could say anything in.
func (r *rig) scoped(t *testing.T, value string) *checks.Finding {
	t.Helper()
	r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
		Key: "scoped", Durable: true, Scope: []resourcev2.ScopeEntry{{Dimension: "area", Value: value}},
		Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
	})
	r.settle()
	open := r.state(checks.StateOpen)
	require.Len(t, open, 1)
	return open[0]
}

func TestTheQuestionOfASuppressionSaysHowMuchItHidesAndForHowLong(t *testing.T) {
	expires := time.Date(2126, 3, 4, 5, 6, 7, 0, time.UTC).Format(time.RFC3339)
	for name, one := range map[string]struct {
		input, reach, subject, kind string
	}{
		"finding":    {`"finding":"ID","scope":"finding"`, "this finding", "widget scoped (area north)", "finding on an object"},
		"subject":    {`"finding":"ID","scope":"subject"`, "every finding on this object", "widget scoped (area north)", "object"},
		"check":      {`"check":"demo/widget.failed","scope":"check"`, "every finding of this check", checkID, "check"},
		"check-in":   {`"finding":"ID","scope":"check-in","dimension":"area"`, "this check within", checkID + " within area north", "check"},
		"connection": {`"scope":"connection"`, "every finding on this connection", connection, "connection"},
	} {
		for end, ending := range map[string][2]string{
			"with no end": {"", "until you remove it"},
			"with an end": {`,"expires":"` + expires + `"`, "until " + expires},
		} {
			t.Run(name+" "+end, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newRig(t, new(database))
					f := r.scoped(t, "north")
					input := strings.Replace(one.input, "ID", f.ID, 1)

					call := r.run(t, "suppress", `{`+target+`,`+input+ending[0]+`}`)

					require.Contains(t, call.Title, one.reach)
					require.Contains(t, call.Message, ending[1])
					require.Equal(t, one.subject, call.Subject)
					require.Equal(t, one.kind, call.Kind)
					arguments := string(call.Arguments)
					if name == "subject" {
						require.Contains(t, arguments, "widget scoped")
						require.NotContains(t, arguments, checkID, "it hides more than this check")
						require.NotContains(t, arguments, "the widget has failed")
					}
					if name == "check" || name == "connection" || name == "check-in" {
						require.NotContains(t, arguments, "the widget has failed", "it hides more than this finding")
					}

					held := r.store.For(plugin, connection).Suppressions
					require.Len(t, held, 1)
					if name == "check-in" {
						require.Equal(t, "north", held[0].Value, "what is written is the finding's own")
						require.Equal(t, checkID, held[0].Check)
					}
					removal := r.run(t, "unsuppress", `{`+target+`,"suppression":"`+held[0].ID+`"}`)

					require.Contains(t, removal.Title, one.reach)
					require.Contains(t, removal.Message, ending[1])
					require.Equal(t, one.subject, removal.Subject)
					require.Equal(t, one.kind, removal.Kind)
				})
			})
		}
	}
}

func TestAScopeValueTheStoreCannotHoldIsRefusedBeforeAnybodyIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		f := r.scoped(t, "no\u202erth")

		_, err := r.prepare(t, "suppress", `{`+target+`,"finding":"`+f.ID+`","scope":"check-in","dimension":"area"}`)

		require.ErrorContains(t, err, "cannot be named")
	})
}

func TestAnObjectsNameIsShownCleanAndBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.inputs.Replace(checks.Connection{ID: engineID, Provider: plugin}, "widget", memports.Object{
			Key: "no\u202erth" + strings.Repeat("h", 600), Durable: true,
			Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")},
		})
		r.settle()

		call, err := r.prepare(t, "suppress", `{`+target+`,"finding":"`+r.findingID(t)+`","scope":"finding"}`)
		require.NoError(t, err)

		require.NotContains(t, call.Subject+string(call.Arguments), "\u202e")
		require.LessOrEqual(t, len(call.Subject), 512)
	})
}

func TestTheQuestionOfAChangeOfACheckSaysWhatChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.loadParameterized(t)
		change := `{` + target + `,"check":"` + paramCheck + `","severity":"error","params":{"limit":2}}`

		call, err := r.prepare(t, "set_params", change)
		require.NoError(t, err)

		require.Contains(t, call.Message, "from warning to error")
		require.Contains(t, call.Message, "1 value changes")
		require.JSONEq(t, `{"check":"`+paramCheck+`","title":"<b>Turn everything off</b>","severity":{"old":"warning","new":"error"},
			"params":{"old":{"limit":5},"new":{"limit":2}}}`, string(call.Arguments))
		require.NoError(t, call.Commit(t.Context()))

		graded, err := r.prepare(t, "set_params", `{`+target+`,"check":"`+paramCheck+`","severity":"info","params":{"limit":2}}`)
		require.NoError(t, err)
		require.Contains(t, graded.Message, "No value changes")

		_, err = r.prepare(t, "set_params", change)
		require.ErrorContains(t, err, "Nothing changes", "nobody is asked about no change")
	})
}

func TestAQuestionAboutValuesWritesNothingOnceTheyAreOthers(t *testing.T) {
	to := func(severity, params string) string {
		return `{` + target + `,"check":"` + paramCheck + `","severity":"` + severity + `","params":` + params + `}`
	}
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.loadParameterized(t)
		first, err := r.prepare(t, "set_params", to("error", `{"limit":2}`))
		require.NoError(t, err)
		// Asked while nothing was set: it says that the values stay.
		second, err := r.prepare(t, "set_params", to("info", `{}`))
		require.NoError(t, err)
		require.Contains(t, second.Message, "No value changes")

		require.NoError(t, first.Commit(t.Context()))
		require.ErrorIs(t, second.Commit(t.Context()), actions.ErrNothingWritten)

		choice := r.store.For(plugin, connection).Checks[paramCheck]
		require.Equal(t, severity.Error, choice.Severity)
		require.JSONEq(t, `2`, string(choice.Params["limit"]))
	})
}

func TestAQuestionAboutValuesWritesNothingWhileTheOneBeforeItIsBeingWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := slow{database: new(database), held: make(chan struct{})}
		r := newRigOver(t, db, db.database)
		first, err := r.prepare(t, "set_params", `{`+target+`,"check":"`+checkID+`","severity":"error"}`)
		require.NoError(t, err)
		second, err := r.prepare(t, "set_params", `{`+target+`,"check":"`+checkID+`","severity":"info"}`)
		require.NoError(t, err)

		done := make(chan error, 2)
		go func() { done <- first.Commit(t.Context()) }()
		synctest.Wait()
		go func() { done <- second.Commit(t.Context()) }()
		synctest.Wait()

		require.ErrorIs(t, <-done, actions.ErrNothingWritten, "refused before the first has landed")
		close(db.held)
		require.NoError(t, <-done)
		require.Equal(t, severity.Error, r.store.For(plugin, connection).Checks[checkID].Severity)
	})
}

func TestAQuestionAboutValuesWritesNothingOnceTheCheckIsAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.loadParameterized(t)
		call, err := r.prepare(t, "set_params", `{`+target+`,"check":"`+paramCheck+`","params":{"limit":2}}`)
		require.NoError(t, err)

		// The plugin is loaded again with another default.
		r.loadLimited(t, `7`)

		require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
		require.Empty(t, r.store.For(plugin, connection).Checks)
	})
}

func TestASuppressionThatIsGoneIsNotRemovedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		r.run(t, "suppress", `{`+target+`,"scope":"connection"}`)
		removal := `{` + target + `,"suppression":"` + r.store.For(plugin, connection).Suppressions[0].ID + `"}`
		first, err := r.prepare(t, "unsuppress", removal)
		require.NoError(t, err)
		second, err := r.prepare(t, "unsuppress", removal)
		require.NoError(t, err)

		require.NoError(t, first.Commit(t.Context()))

		require.ErrorIs(t, second.Commit(t.Context()), actions.ErrNothingWritten)
	})
}

func TestTwoObjectsOfOneNameAreToldApartByTheirScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, new(database))
		f := r.scoped(t, "north")

		call, err := r.prepare(t, "suppress", `{`+target+`,"finding":"`+f.ID+`","scope":"subject"}`)
		require.NoError(t, err)

		require.Equal(t, "widget scoped (area north)", call.Subject)
	})
}

// slow holds every write until the test lets it land.
type slow struct {
	*database
	held chan struct{}
}

func (d slow) SaveCategory(category string, values map[string]any) error {
	<-d.held
	return d.database.SaveCategory(category, values)
}

func TestTwoApprovalsForOneCheckKeepBothChoices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := slow{database: new(database), held: make(chan struct{})}
		r := newRigOver(t, db, db.database)
		params, err := r.prepare(t, "set_params", `{`+target+`,"check":"`+checkID+`","severity":"error"}`)
		require.NoError(t, err)
		off, err := r.prepare(t, "set_enabled", `{`+target+`,"check":"`+checkID+`","enabled":false}`)
		require.NoError(t, err)

		var done sync.WaitGroup
		errs := make(chan error, 2)
		for _, call := range []actions.HubCall{params, off} {
			done.Go(func() { errs <- call.Commit(t.Context()) })
			synctest.Wait()
		}
		close(db.held)
		done.Wait()
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)

		choice := r.store.For(plugin, connection).Checks[checkID]
		require.Equal(t, severity.Error, choice.Severity)
		require.NotNil(t, choice.Enabled)
		require.False(t, *choice.Enabled)
	})
}

func TestNothingIsAskedOfSettingsThatCannotBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{mu: sync.Mutex{}, values: map[string]any{"4:democ1": "not a document"}, writes: 0}
		r := newRig(t, db)
		for action, input := range map[string]string{
			"suppress":    `{` + target + `,"scope":"connection"}`,
			"unsuppress":  `{` + target + `,"suppression":"a"}`,
			"set_enabled": `{` + target + `,"enabled":false}`,
			"set_params":  `{` + target + `,"check":"` + checkID + `"}`,
			"reenable":    `{` + target + `,"check":"` + checkID + `"}`,
		} {
			_, err := r.prepare(t, action, input)
			require.ErrorContains(t, err, "Reset them", action)
		}
	})
}

func TestEveryWriteIsOfTheSettingsAsTheyWereAsked(t *testing.T) {
	for name, one := range map[string][2]string{
		"suppress":         {"suppress", `{` + target + `,"scope":"connection"}`},
		"unsuppress":       {"unsuppress", `{` + target + `,"suppression":"held"}`},
		"the connection":   {"set_enabled", `{` + target + `,"enabled":false}`},
		"a check":          {"set_enabled", `{` + target + `,"enabled":false,"check":"` + checkID + `"}`},
		"the values":       {"set_params", `{` + target + `,"check":"` + checkID + `","severity":"error"}`},
		"of a gone plugin": {"set_enabled", `{` + target + `,"enabled":false}`},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, new(database))
				r.run(t, "suppress", `{`+target+`,"check":"`+checkID+`","scope":"check"}`)
				held := r.store.For(plugin, connection).Suppressions[0]
				held.ID = "held"
				require.NoError(t, r.store.PutSuppression(plugin, connection, held))
				call, err := r.prepare(t, one[0], one[1])
				require.NoError(t, err)

				// The connection is removed and made again under its id, or its plugin is.
				if name == "of a gone plugin" {
					require.NoError(t, r.store.ErasePlugin(plugin))
				} else {
					require.NoError(t, r.store.EraseLater(plugin, connection)())
				}

				require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
				require.False(t, r.store.Off(plugin, connection))
				require.Empty(t, r.store.For(plugin, connection).Checks)
				require.Empty(t, r.store.For(plugin, connection).Suppressions)
			})
		})
	}
}
