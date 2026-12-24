package resource

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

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

// Rancher and k3s keep a copy of the object as the base64 of its gzip, and others as the base64 of its JSON.
func TestAPackedCopyOfALentBodyIsWithheld(t *testing.T) {
	const schema = `{"type":"object","properties":{
		"spec":{"type":"object","properties":{"token":{"type":"string","writeOnly":true}}},
		"notes":{"type":"object","additionalProperties":{"type":"string"}}}}`
	written := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
	object := []byte(`{"spec":{"token":"canary-token"}}`)
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, err := writer.Write(object)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	copies := map[string]string{
		"gzip":   base64.StdEncoding.EncodeToString(packed.Bytes()),
		"rawed":  base64.RawStdEncoding.EncodeToString(packed.Bytes()),
		"json":   base64.StdEncoding.EncodeToString(object),
		"urled":  base64.RawURLEncoding.EncodeToString(object),
		"spaced": base64.StdEncoding.EncodeToString(append([]byte(" \n"), object...)),
		"array":  base64.StdEncoding.EncodeToString([]byte(`["canary-token"]`)),
		// Layers of base64, as a Secret holds what a ConfigMap of the same tool holds in one.
		"twice":  base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString(packed.Bytes()))),
		"thrice": base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString(packed.Bytes()))))),
		"layers": base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString(object))),
		// The object as a quoted string of JSON, plain and packed.
		"quoted":             `"{\"spec\":{\"token\":\"canary-token\"}}"`,
		"quotedtwice":        `"\"{\\\"spec\\\":1}\""`,
		"quotedpacked":       base64.StdEncoding.EncodeToString([]byte(`"{\"spec\":{\"token\":\"canary-token\"}}"`)),
		"quotedpackedtwice":  base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(`"{\"spec\":{\"token\":\"canary-token\"}}"`)))),
		"quotedpackedthrice": base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(`"{\"spec\":{\"token\":\"canary-token\"}}"`)))))),
	}
	// Words that only look like the start of a packed copy are kept.
	kept := map[string]string{"word": "editor", "path": "Widgets/main", "text": base64.StdEncoding.EncodeToString([]byte("{not json"))}
	notes := map[string]resourcev2.Value{}
	for name, text := range copies {
		notes[name] = written(text)
	}
	for name, text := range kept {
		notes[name] = written(text)
	}

	record, marked := lentBody(t, schema, "complete", map[string]resourcev2.Value{
		"spec":  {Kind: "map", Map: map[string]resourcev2.Value{"token": written("canary-token")}},
		"notes": {Kind: "map", Map: notes},
	})

	assert.True(t, marked)
	lent := bodyText(t, record)
	for name, text := range copies {
		assert.NotContains(t, lent, text, name)
	}
	for name, text := range kept {
		assert.Contains(t, lent, text, name)
	}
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

// A schema that does not come is not one that marks nothing, a type the owner does not list is not known, and what was
// derived from a body goes with what is taken out of it.
func TestNothingIsLentThatIsNotKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		fail := true
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			if fail {
				return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "Busy.")
			}
			return inlineSchemaBinding(checkBodySchema), nil
		}
		rig.start(t, "p1", checkRigConnection)
		rig.ctrl.pluginsMu.Lock()
		state := rig.ctrl.plugins["p1"]
		state.features.Traits = append(state.features.Traits, resourcev2.FeatureSchemaResolver)
		state.featuresReady = true
		rig.ctrl.pluginsMu.Unlock()
		ctx := invocation.HostContext(t.Context())
		route := resourcev2.AccessRoute{Connection: checkRigConnection}
		catalog, err := rig.ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
		require.NoError(t, err)
		representation := catalog.Types[typeIndex(&catalog, "nodes")].Representations[0]
		records := func() []resourcev2.Record {
			return []resourcev2.Record{{
				Representation: representation, Body: resourcev2.Value{Kind: "map", Map: checkBody("fine")},
				Coverage: resourcev2.Coverage{Kind: "complete"}, Derived: new(resourcev2.DerivedFacts),
			}}
		}

		lent, _, err := rig.ctrl.Withheld(ctx, "p1", route, "nodes", representation.ID, records())
		require.Error(t, err)
		assert.Empty(t, lent)

		_, _, err = rig.ctrl.Withheld(ctx, "p1", route, "unlisted", representation.ID, records())
		require.Error(t, err)

		fail = false
		time.Sleep(time.Minute)
		lent, _, err = rig.ctrl.Withheld(ctx, "p1", route, "nodes", representation.ID, records())
		require.NoError(t, err)
		assert.Nil(t, lent[0].Derived)
	})
}

// A type whose schema marks nothing loses no field, whatever the schema can admit.
func TestABodyUnderASchemaThatMarksNothingIsLentAsItIs(t *testing.T) {
	record, marked := lentNode(t, `{"type":"object","x-kubernetes-preserve-unknown-fields":true}`, "complete")

	assert.False(t, marked)
	assert.Contains(t, bodyText(t, record), "canary-token")
}
