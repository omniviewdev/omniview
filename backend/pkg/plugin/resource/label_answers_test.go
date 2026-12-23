package resource

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window is told whether the resource it shows has a label, and never what the label says. What a host may not record
// is "no", as to a check, and what it does not hold is not known.
func TestLabelsAreAnsweredAndNeverGiven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "nodes")
		record := sourceTestRecord(open.request.Target, "one", "uid-1")
		key, err := resourcev2.AddressKey(record.Reference.Address)
		require.NoError(t, err)

		window := &hintWindow{id: 7}
		wrapper := &ServiceWrapper{Ctrl: rig.ctrl, Realm: invocation.NewWindowRealm(rig.ctrl.RetireSourceOwner)}
		ctx := context.WithValue(t.Context(), application.WindowKey, window)
		text := func(s string) *string { return &s }
		tests := []LabelTest{
			{Label: "app"},
			{Label: "app", Equals: text("web")},
			{Label: "app", Equals: text("db")},
			{Label: "absent"},
			{Label: "api-token"},
		}
		ask := func() []LabelAnswer {
			t.Helper()
			answers, askErr := wrapper.LabelAnswers(ctx, "p1", checkRigConnection, key, tests)
			require.NoError(t, askErr)
			return answers
		}
		unknown := []LabelAnswer{LabelUnknown, LabelUnknown, LabelUnknown, LabelUnknown, LabelUnknown}
		assert.Equal(t, unknown, ask(), "nothing is held of the resource yet")

		ingestSnapshot(open, resourcev2.EnumerationExhausted,
			ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web", "api-token": "x"}))
		rig.judge()

		told, err := json.Marshal(LabelsChange{PluginID: "p1", ConnectionID: checkRigConnection, Key: key})
		require.NoError(t, err)
		assert.Equal(t, []string{string(told)}, window.heard(&window.labels), "the window that asked is told that an answer changed")
		assert.Equal(t, []LabelAnswer{LabelYes, LabelYes, LabelNo, LabelNo, LabelNo}, ask(), "a key that names a credential is never yes")

		assert.Equal(t, []LabelAnswer{LabelNo, LabelNo, LabelNo, LabelNo, LabelNo},
			rig.ctrl.labelAnswers(key, "nodes", &resourcev2.HistoryPolicy{Sensitive: true}, tests), "nothing of a sensitive type is yes")

		// A label that comes while the window holds the answers is told, and one that does not change them is not.
		holder := rig.ctrl.visuals.NewHolder()
		relabel := func(labels map[string]string) {
			tx := holder.Begin()
			tx.Upsert(derived.Observed{Key: key, Reference: &record.Reference, Name: "one", Labels: labels, HasLabels: true, Facts: nil})
			tx.Commit()
			synctest.Wait()
		}
		relabel(map[string]string{"app": "web", "api-token": "x", "other": "y"})
		assert.Len(t, window.heard(&window.labels), 1, "the answers are the ones it has")
		relabel(map[string]string{"app": "web", "absent": "now"})
		assert.Len(t, window.heard(&window.labels), 2)
		assert.Equal(t, []LabelAnswer{LabelYes, LabelYes, LabelNo, LabelYes, LabelNo}, ask())

		require.NoError(t, wrapper.LabelRelease(ctx, key))
		relabel(map[string]string{"app": "db"})
		assert.Len(t, window.heard(&window.labels), 2, "a released resource is told of no more")
		_, err = wrapper.LabelAnswers(ctx, "p1", checkRigConnection, key, make([]LabelTest, 65))
		require.Error(t, err)
	})
}
