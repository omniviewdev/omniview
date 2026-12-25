package desktop_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	plugins "github.com/omniviewdev/omniview/backend/pkg/plugin"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// kept are the settings and the pack reports of the rig.
type kept struct {
	document settings.Document
	damaged  bool
	report   plugins.CheckPackReport
}

func (k *kept) For(string, string) settings.Document { return k.document }
func (k *kept) Damaged(string, string) bool          { return k.damaged }
func (k *kept) CheckPackReport(string) plugins.CheckPackReport {
	return k.report
}

const oneConnection = `"plugin":"demo","connection":"one"`

func suppressions(n int, note string) []settings.Suppression {
	out := make([]settings.Suppression, n)
	for i := range out {
		out[i] = settings.Suppression{
			Suppression: checks.Suppression{ID: fmt.Sprintf("s%04d", i), Scope: checks.SuppressByCheck, Check: "demo/widget.failed"},
			Author:      "person", Note: note, Created: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		}
	}
	return out
}

func TestSuppressionsArePaged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.document.Suppressions = suppressions(450, "known")

		var ids []string
		cursor, pages := "", 0
		for {
			page, err := r.service.Suppressions(t.Context(), `{`+oneConnection+`,"cursor":"`+cursor+`"}`)
			require.NoError(t, err)
			pages++
			for _, one := range page.Suppressions {
				ids = append(ids, one.ID)
			}
			if cursor = page.Next; cursor == "" {
				break
			}
		}

		require.Equal(t, 3, pages)
		require.Len(t, ids, 450)
		require.Equal(t, "s0449", ids[449])
	})
}

func TestAnExportReadsBackAsWhatWasWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.document.Suppressions = suppressions(1, ": - &x")

		exported, err := r.service.ExportSuppressions(t.Context(), `{`+oneConnection+`}`)
		require.NoError(t, err)

		var read struct {
			Suppressions []struct {
				ID    string `yaml:"id"`
				Scope string `yaml:"scope"`
				Check string `yaml:"check"`
				Note  string `yaml:"note"`
			} `yaml:"suppressions"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(exported.YAML), &read))
		require.Len(t, read.Suppressions, 1)
		require.Equal(t, ": - &x", read.Suppressions[0].Note)
		require.Equal(t, "s0000", read.Suppressions[0].ID)
		require.Equal(t, "check", read.Suppressions[0].Scope)
	})
}

func TestSuppressionsAreReadByAWindowAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, errors.New("not a window"))
		r.kept.document.Suppressions = suppressions(1, "secret")

		page, err := r.service.Suppressions(t.Context(), `{`+oneConnection+`}`)
		require.Error(t, err)
		require.Nil(t, page)
		exported, err := r.service.ExportSuppressions(t.Context(), `{`+oneConnection+`}`)
		require.Error(t, err)
		require.Nil(t, exported)
	})
}

func TestABrowserPageReadsNoSuppression(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.document.Suppressions = suppressions(1, "secret")
		page := context.WithValue(t.Context(), application.WindowKey, application.Window(browserPage{}))

		listed, err := r.service.Suppressions(page, `{`+oneConnection+`}`)
		require.Error(t, err)
		require.Nil(t, listed)
		exported, err := r.service.ExportSuppressions(page, `{`+oneConnection+`}`)
		require.Error(t, err)
		require.Nil(t, exported)
	})
}

func TestASuppressionSaysWhenItEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.document.Suppressions = suppressions(2, "known")
		ends := time.Date(2126, 1, 2, 3, 4, 5, 0, time.UTC)
		r.kept.document.Suppressions[1].Expires = ends

		page, err := r.service.Suppressions(t.Context(), `{`+oneConnection+`}`)
		require.NoError(t, err)

		require.Nil(t, page.Suppressions[0].Expires)
		require.Equal(t, ends, *page.Suppressions[1].Expires)
	})
}

func TestASuppressionsRequestIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		for _, request := range []string{
			`{"plugin":"demo"}`,
			`{` + oneConnection + `,"cursor":"` + strings.Repeat("c", 5000) + `"}`,
			`{` + oneConnection + `,"limit":1}`,
		} {
			_, err := r.service.Suppressions(t.Context(), request)
			require.Error(t, err, request)
		}
	})
}

func TestExplainSaysTheDocumentOfTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.report.Docs = map[string]string{"demo/widget.failed": "# Why"}
		r.connect(t, "one", 1)
		r.settle()
		listed, err := r.service.List(t.Context(), `{}`)
		require.NoError(t, err)

		explained, err := r.service.Explain(t.Context(), `{`+oneConnection+`,"id":"`+listed.Findings[0].ID+`"}`)
		require.NoError(t, err)

		require.Equal(t, "# Why", explained.Check.Docs)
	})
}

func TestListChecksSaysWhatWasNotLoadedAndTheDocuments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.kept.damaged = true
		r.kept.report = plugins.CheckPackReport{
			Refusals: []plugins.CheckRefusal{{Check: "demo/body", Field: "needs", Message: "refused"}},
			Docs:     map[string]string{"demo/widget.failed": "# Why"},
		}

		listed, err := r.service.ListChecks(t.Context(), `{`+oneConnection+`}`)
		require.NoError(t, err)

		require.True(t, listed.Unreadable)
		require.Equal(t, "# Why", listed.Checks[0].Docs)
		require.Len(t, listed.NotLoaded, 1)
		require.Equal(t, "demo/body", listed.NotLoaded[0].Check)

		// A reader that shows no document asks for none: they are up to 1 MiB for a plugin.
		bare, err := r.service.ListChecks(t.Context(), `{`+oneConnection+`,"withoutDocs":true}`)
		require.NoError(t, err)
		require.Len(t, bare.Checks, len(listed.Checks))
		require.Empty(t, bare.Checks[0].Docs)
	})
}

// The settings page says what each check reads and draws a form of its parameters.
func TestListChecksSaysWhatACheckReadsAndHowItsParametersAreTyped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		aged := widgetCheck()
		aged.Needs, aged.Clock = []check.Need{check.NeedBody}, "1m"
		aged.Params = map[string]check.Param{"limit": {
			Schema:  sdkaction.SchemaProperty{Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("1")},
			Default: json.RawMessage("3"),
		}}
		aged.When = `self.facts.status == "failed" && self.body.count > params.limit && now > timestamp("2000-01-01T00:00:00Z")`
		require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{aged}}}))

		listed, err := r.service.ListChecks(t.Context(), `{`+oneConnection+`}`)

		require.NoError(t, err)
		require.Len(t, listed.Checks, 1)
		one := listed.Checks[0]
		assert.Equal(t, widgetType, one.Type)
		assert.Equal(t, []string{"body"}, one.Needs)
		assert.Equal(t, "1m", one.Clock)
		assert.JSONEq(t, `{"type":"object","properties":{"limit":{"type":"integer","minimum":1}},"additionalProperties":false}`, string(one.ParamsSchema))
		assert.Equal(t, map[string]json.RawMessage{"limit": json.RawMessage("3")}, one.Defaults)
	})
}

// A suppression of an object, or of one finding, says which object from a finding the host holds, and one that ended
// hides nothing and is not listed.
func TestSuppressionsNameTheirObjectAndLeaveOutWhatEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		id := r.list(t, map[string]any{}).Findings[0].ID
		of := func(name string, scope checks.SuppressionScope, change func(*checks.Suppression)) settings.Suppression {
			one := checks.Suppression{ID: name, Scope: scope}
			change(&one)
			return settings.Suppression{Suppression: one, Author: "person", Created: time.Now()}
		}
		r.kept.document.Suppressions = []settings.Suppression{
			of("a", checks.SuppressByFinding, func(s *checks.Suppression) { s.Finding = id }),
			of("b", checks.SuppressBySubject, func(s *checks.Suppression) { s.Subject = "w00000" }),
			of("c", checks.SuppressBySubject, func(s *checks.Suppression) { s.Subject = "gone" }),
			of("d", checks.SuppressByConnection, func(s *checks.Suppression) { s.Expires = time.Now() }),
			of("e", checks.SuppressByConnection, func(s *checks.Suppression) { s.Expires = time.Now().Add(time.Hour) }),
		}

		answer, err := r.service.Suppressions(t.Context(), `{`+oneConnection+`}`)

		require.NoError(t, err)
		require.Len(t, answer.Suppressions, 4)
		byID := map[string]desktop.Suppression{}
		for _, one := range answer.Suppressions {
			byID[one.ID] = one
		}
		for _, name := range []string{"a", "b"} {
			require.NotNil(t, byID[name].Object, name)
			assert.Equal(t, "w00000", byID[name].Object.ID)
			assert.Equal(t, widgetType, byID[name].Object.Type)
		}
		assert.Equal(t, "demo/widget.failed", byID["a"].Check)
		assert.Nil(t, byID["c"].Object)
		assert.Contains(t, byID, "e")
	})
}
