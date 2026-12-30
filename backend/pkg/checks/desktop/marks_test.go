package desktop_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/healthsource"
)

type rowsHealth []healthsource.RowFindings

func (h rowsHealth) Rows(string, string, string, []healthsource.Row) (string, []healthsource.RowFindings) {
	return "", h
}

func TestMarksSaysWhatWasPutAwayAndWhatIsBecauseOfWhat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nil)
		until := time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)
		service, err := desktop.New(desktop.Config{
			Engine: r.engine, Host: r.host, Windows: r.windows, Events: r.events, Settings: r.kept, Packs: r.kept, Fixes: r.fixes, Press: press,
			Health: rowsHealth{
				{Findings: agentcontext.Findings{Suppressed: 2}, SnoozedUntil: time.Time{}, Causes: nil},
				{Findings: agentcontext.Findings{Snoozed: 1}, SnoozedUntil: until, Causes: []healthsource.Cause{{Name: "node-1", Probable: true}}},
			},
		})
		require.NoError(t, err)

		answer, err := service.Marks(t.Context(), request(t, map[string]any{
			"plugin": plugin, "connection": "c1", "type": widgetType, "rows": []map[string]string{{"key": "a"}, {"key": "b"}},
		}))
		require.NoError(t, err)

		require.Len(t, answer.Rows, 2)
		assert.Equal(t, 2, answer.Rows[0].Suppressed)
		assert.Empty(t, answer.Rows[0].SnoozedUntil)
		assert.Equal(t, 1, answer.Rows[1].Snoozed)
		assert.Equal(t, "2030-01-02T03:04:00Z", answer.Rows[1].SnoozedUntil)
		assert.Equal(t, []healthsource.Cause{{Name: "node-1", Probable: true}}, answer.Rows[1].Causes)
	})
}
