package resource

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// v058BudgetTypes is the most types of v058BudgetCatalog that SDK v0.58.0 admitted: its admission walk had 262144*16 nodes
// and charged 10 for the catalog and 105 for each type.
const v058BudgetTypes = (262144*16 - 10) / 105

// v058BudgetCatalog is a catalog of types that each declare one native query of six string properties, written only with
// members SDK v0.58.0 has.
func v058BudgetCatalog(types int) resourcev2.Catalog {
	properties := map[string]sdkaction.SchemaProperty{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		properties[name] = sdkaction.SchemaProperty{Type: "string"}
	}
	catalog := resourcev2.Catalog{
		Provider: "test", Revision: "catalog-1",
		Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
		Types:    make([]resourcev2.ResourceType, types),
	}
	for i := range catalog.Types {
		catalog.Types[i] = resourcev2.ResourceType{
			Type:               "widgets" + strconv.Itoa(i),
			IdentityDimensions: []resourcev2.Dimension{},
			QueryDimensions:    []resourcev2.Dimension{},
			Representations:    []resourcev2.Representation{{ID: "document", Revision: "r1"}},
			Capabilities:       []resourcev2.Capability{{Operation: resourcev2.OperationNativeQuery, Scope: resourcev2.QueryScope{}}},
			NativeQueries: []resourcev2.NativeQueryDescriptor{{
				Language: "query", InputSchema: sdkaction.Schema{Properties: properties},
			}},
		}
	}
	return catalog
}

// A plugin whose catalog was at the admission budget of SDK v0.58.0 still loads: members that a later SDK adds and the
// catalog leaves unset are not charged. One type more is over the budget, as it was.
func TestACatalogAtTheV058NodeBudgetIsAdmitted(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := v058BudgetCatalog(v058BudgetTypes)
	registerMockPlugin(ctrl, "p1", &catalogOnlyProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	}})
	request := resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "conn"}}

	admitted, err := ctrl.Catalog(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.Len(t, admitted.Types, v058BudgetTypes)

	catalog = v058BudgetCatalog(v058BudgetTypes + 1)
	_, err = ctrl.Catalog(testInvocationContext(), "p1", request)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
}
