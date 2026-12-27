package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type columnRig struct {
	*labelRig
	ctx context.Context //nolint:containedctx // the window's context of one test
}

// newColumnRig is a rig that holds one node with the labels, under the history rule of its type.
func newColumnRig(t *testing.T, history *resourcev2.HistoryPolicy, labels map[string]string) *columnRig {
	t.Helper()
	rig := newCheckRig(t)
	rig.provider.declare("nodes", []resourcev2.FactField{}, history)
	loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
	rig.start(t, "p1", checkRigConnection)
	open := rig.open(t, "nodes")
	record := sourceTestRecord(open.request.Target, "one", "uid-1")
	key, err := resourcev2.AddressKey(record.Reference.Address)
	require.NoError(t, err)
	window := &hintWindow{id: 7}
	labelled := &labelRig{
		checkRig: rig, open: open, window: window, ref: record.Reference, key: key,
		wrapper: &ServiceWrapper{Ctrl: rig.ctrl, Realm: invocation.NewWindowRealm(rig.ctrl.RetireSourceOwner)},
	}
	labelled.node(labels)
	return &columnRig{labelRig: labelled, ctx: context.WithValue(t.Context(), application.WindowKey, window)}
}

func (r *columnRig) columns(t *testing.T, typ string, labels []string, keys ...string) []*ColumnLabelRow {
	t.Helper()
	rows, err := r.wrapper.ColumnLabels(r.ctx, "p1", checkRigConnection, typ, labels, keys)
	require.NoError(t, err)
	return rows
}

// answerBytes is the answer as it crosses to the window.
func answerBytes(t *testing.T, rows []*ColumnLabelRow) string {
	t.Helper()
	sent, err := json.Marshal(rows)
	require.NoError(t, err)
	return string(sent)
}

func TestAColumnIsToldTheValuesThatMayBeTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newColumnRig(t, &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"own*"}}, map[string]string{
			"pool": "general", "empty": "", "owner": "kept-back", "api-token": "never-sent", "long": strings.Repeat("x", resourcev2.MaxHistoryLabelValueBytes+1),
		})

		rows := rig.columns(t, "nodes", []string{"pool", "empty", "absent", "owner", "api-token", "long"}, rig.key, "not-held")
		require.Len(t, rows, 2)
		require.NotNil(t, rows[0])
		assert.NotEmpty(t, rows[0].Incarnation)
		assert.Equal(t, []ColumnLabel{
			{State: ColumnLabelValue, Value: "general"},
			{State: ColumnLabelValue, Value: ""},
			{State: ColumnLabelNone, Value: ""},
			{State: ColumnLabelRefused, Value: ""},
			{State: ColumnLabelRefused, Value: ""},
			{State: ColumnLabelRefused, Value: ""},
		}, rows[0].Labels)
		assert.Nil(t, rows[1], "nothing is held at that key")
		sent := answerBytes(t, rows)
		assert.NotContains(t, sent, "kept-back")
		assert.NotContains(t, sent, "never-sent")

		other := rig.columns(t, "pods", []string{"pool"}, rig.key)
		assert.Equal(t, []*ColumnLabelRow{nil}, other, "a row of another type is not answered")
	})
}

func TestAColumnOfASensitiveTypeIsToldNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newColumnRig(t, &resourcev2.HistoryPolicy{Sensitive: true}, map[string]string{"pool": "secret-value"})

		rows := rig.columns(t, "nodes", []string{"pool", "absent"}, rig.key)
		require.NotNil(t, rows[0])
		assert.Equal(t, []ColumnLabel{{State: ColumnLabelRefused, Value: ""}, {State: ColumnLabelRefused, Value: ""}}, rows[0].Labels)
		assert.NotContains(t, answerBytes(t, rows), "secret-value")
	})
}

func TestARowReadUnderAnotherConnectionsAuthorityIsNotAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newColumnRig(t, nil, map[string]string{"pool": "general"})
		rig.start(t, "p1", "other")

		rows, err := rig.wrapper.ColumnLabels(rig.ctx, "p1", "other", "nodes", []string{"pool"}, []string{rig.key})
		require.NoError(t, err)
		assert.Equal(t, []*ColumnLabelRow{nil}, rows)
	})
}

func TestAColumnAsksNoPluginAndIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newColumnRig(t, nil, map[string]string{"pool": "general"})
		inner := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			t.Error("the plugin was asked")
			return inner(ctx, request)
		})
		keys := make([]string, maxColumnRows)
		for at := range keys {
			keys[at] = fmt.Sprintf("key-%d", at)
		}
		keys[0] = rig.key

		rows := rig.columns(t, "nodes", []string{"pool"}, keys...)
		require.Len(t, rows, maxColumnRows)
		require.NotNil(t, rows[0])
		assert.Equal(t, "general", rows[0].Labels[0].Value)

		_, err := rig.wrapper.ColumnLabels(rig.ctx, "p1", checkRigConnection, "nodes", []string{"pool"}, append(slices.Clone(keys), "one-more"))
		require.Error(t, err)
		_, err = rig.wrapper.ColumnLabels(rig.ctx, "p1", checkRigConnection, "nodes", make([]string, maxColumnLabels+1), keys)
		require.Error(t, err)
		_, err = rig.wrapper.ColumnLabels(t.Context(), "p1", checkRigConnection, "nodes", []string{"pool"}, keys)
		require.Error(t, err, "only a window is answered")
	})
}

func TestAKeyTooLongLeavesItsRowAloneUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newColumnRig(t, nil, map[string]string{"pool": "general"})

		rows := rig.columns(t, "nodes", []string{"pool"}, strings.Repeat("k", maxShownKeyBytes+1), rig.key, "")
		require.Len(t, rows, 3)
		assert.Nil(t, rows[0])
		require.NotNil(t, rows[1])
		assert.Equal(t, "general", rows[1].Labels[0].Value)
		assert.Nil(t, rows[2])
	})
}
