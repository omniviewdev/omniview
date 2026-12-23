package resource

import (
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
			Body:           resourcev2.Value{Kind: "map", Map: checkBody("fine")},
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
}

// A type whose schema marks nothing loses no field, whatever the schema can admit.
func TestABodyUnderASchemaThatMarksNothingIsLentAsItIs(t *testing.T) {
	record, marked := lentNode(t, `{"type":"object","x-kubernetes-preserve-unknown-fields":true}`, "complete")

	assert.False(t, marked)
	assert.Contains(t, bodyText(t, record), "canary-token")
}
