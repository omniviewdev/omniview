package resource

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// lentNode is what the host lends of a node whose body is checkBody("fine"), under a schema.
func lentNode(t *testing.T, schema string, coverage string) (resourcev2.Record, bool) {
	t.Helper()
	return lentBody(t, schema, coverage, checkBody("fine"))
}

func lentBody(t *testing.T, schema, coverage string, body map[string]resourcev2.Value) (resourcev2.Record, bool) {
	t.Helper()
	var out resourcev2.Record
	var marked bool
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, schema)
		rig.start(t, "p1", checkRigConnection)
		route := resourcev2.AccessRoute{Connection: checkRigConnection}
		ctx := invocation.HostContext(t.Context())
		catalog, err := rig.ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
		require.NoError(t, err)
		at := typeIndex(&catalog, "nodes")
		require.GreaterOrEqual(t, at, 0)
		record := resourcev2.Record{
			Representation: catalog.Types[at].Representations[0],
			Body:           resourcev2.Value{Kind: "map", Map: body},
			Coverage:       resourcev2.Coverage{Kind: coverage},
		}

		lent, places, err := rig.ctrl.Withheld(ctx, "p1", route, "nodes", record.Representation.ID, []resourcev2.Record{record})

		require.NoError(t, err)
		out, marked = lent[0], places
	})
	return out, marked
}

func bodyText(t *testing.T, record resourcev2.Record) string {
	t.Helper()
	return fmt.Sprint(record.Body)
}

func TestALentBodyHoldsNoWriteOnlyValue(t *testing.T) {
	record, marked := lentNode(t, checkBodySchema, "complete")

	assert.True(t, marked)
	text := bodyText(t, record)
	assert.Contains(t, text, "fine", "what is not marked is lent")
	assert.NotContains(t, text, "canary-token")
	assert.NotContains(t, text, "4242")
}

func TestABodyThatIsNotWholeIsNotLentWhereASchemaMarksAPlace(t *testing.T) {
	record, marked := lentNode(t, checkBodySchema, "partial")

	assert.True(t, marked)
	assert.Empty(t, record.Body.Map)
	assert.Equal(t, "partial", record.Coverage.Kind, "an emptied body does not pass for an empty object")
	assert.NotEmpty(t, record.Coverage.Reason)
}

// An object can hold a copy of itself as JSON text, and with it what was taken out.
func TestACopyOfALentBodyAsTextIsWithheld(t *testing.T) {
	const schema = `{"type":"object","properties":{
		"spec":{"type":"object","properties":{"token":{"type":"string","writeOnly":true}}},
		"notes":{"type":"object","additionalProperties":{"type":"string"}},
		"list":{"type":"array","items":{"type":"string"}}}}`
	written := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
	body := map[string]resourcev2.Value{
		"spec": {Kind: "map", Map: map[string]resourcev2.Value{"token": written("canary-token")}},
		"notes": {Kind: "map", Map: map[string]resourcev2.Value{
			"applied": written(`{"spec":{"token":"canary-token"}}`),
			"spaced":  written("  [{\"token\":\"canary-token\"}]\n"),
			"looks":   written("{not json"),
			"plain":   written("kept"),
		}},
		"list": {Kind: "list", List: []resourcev2.Value{written(`["canary-token"]`)}},
	}

	record, marked := lentBody(t, schema, "complete", body)

	assert.True(t, marked)
	lent := bodyText(t, record)
	assert.NotContains(t, lent, "canary-token")
	assert.Contains(t, lent, "{not json")
	assert.Contains(t, lent, "kept")
}

func TestASchemaThatNeverReadsDoesNotAskToTryAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return resourcev2.SchemaBinding{}, resourcev2.NewError("INVALID_REQUEST", "Not a schema.")
		}
		rig.start(t, "p1", checkRigConnection)
		ctx := invocation.HostContext(t.Context())
		route := resourcev2.AccessRoute{Connection: checkRigConnection}
		catalog, err := rig.ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
		require.NoError(t, err)
		representation := catalog.Types[typeIndex(&catalog, "nodes")].Representations[0].ID
		// The fixture's provider says nothing of its schemas: this one resolves them.
		rig.ctrl.pluginsMu.Lock()
		state := rig.ctrl.plugins["p1"]
		state.features.Traits = append(state.features.Traits, resourcev2.FeatureSchemaResolver)
		state.featuresReady = true
		rig.ctrl.pluginsMu.Unlock()

		_, _, err = rig.ctrl.Withheld(ctx, "p1", route, "nodes", representation, nil)

		require.Error(t, err)
		assert.NotContains(t, err.Error(), "Try again")
	})
}

// A type whose schema marks nothing loses no field, whatever the schema can admit.
func TestABodyUnderASchemaThatMarksNothingIsLentAsItIs(t *testing.T) {
	record, marked := lentNode(t, `{"type":"object","x-kubernetes-preserve-unknown-fields":true}`, "complete")

	assert.False(t, marked)
	assert.Contains(t, bodyText(t, record), "canary-token")
}
