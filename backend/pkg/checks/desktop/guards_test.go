package desktop_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

func TestAStaleFindingSaysWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)

		r.inputs.Reset(checks.Connection{ID: connectionID("one"), Provider: plugin}, widgetType)
		r.settle()

		found := r.list(t, map[string]any{}).Findings
		require.Len(t, found, 1)
		assert.Equal(t, string(checks.CauseRelist), found[0].StaleCause)
		assert.NotNil(t, found[0].StaleAt)
	})
}

func TestCoverageSaysWhatIsUnread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.host.coverage = resource.CheckConnectionCoverage{
			Off: false, Unread: resource.CheckCoverageDenied, Types: nil, Skipped: nil, Engine: checks.Coverage{},
		}

		answer, err := r.service.Coverage(t.Context(), `{"plugin":"demo","connection":"one"}`)

		require.NoError(t, err)
		assert.Equal(t, "denied", answer.Unread)
	})
}

func TestOnlyTheChecksOfThePluginAreListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		other := widgetCheck()
		other.ID = "other/widget.failed"
		require.Empty(t, r.engine.LoadPacks("other", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{other}}}))

		answer, err := r.service.ListChecks(t.Context(), `{"plugin":"demo","connection":"one"}`)

		require.NoError(t, err)
		require.Len(t, answer.Checks, 1)
		assert.Equal(t, "demo/widget.failed", answer.Checks[0].ID)
	})
}

// An id names one object of a type: the same id of another type is another object.
func TestAnAddressOfAnotherTypeNamesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		r.connect(t, "one", 1)
		list := func(typ string) int {
			return len(r.list(t, map[string]any{
				"plugin": plugin, "connection": "one", "address": map[string]any{"type": typ, "id": "w00000"},
			}).Findings)
		}

		assert.Equal(t, 1, list(widgetType))
		assert.Zero(t, list("gadget"))
	})
}
