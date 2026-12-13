package actions

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestDeleteBatchRequiresOneBoundedExactSet(t *testing.T) {
	input := DeleteBatchRequest{Route: resourcev2.AccessRoute{Connection: "route"}, Targets: make([]DeleteBatchTarget, 51), Token: ""}
	for i := range input.Targets {
		input.Targets[i] = DeleteBatchTarget{Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: "provider", Authority: "authority", Type: "pods", ID: fmt.Sprintf("pod-%d", i),
				Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shared"}, {Dimension: "zone", Value: "central"}},
			},
			Incarnation: new(fmt.Sprintf("uid-%d", i)),
		}, ExpectedRevision: new("revision")}
	}
	for _, size := range []int{0, 1, 3, 50, 51} {
		batch := DeleteBatchRequest{Route: input.Route, Targets: input.Targets[:size], Token: ""}
		_, err := ownDeleteBatch(batch)
		if size == 0 || size > 50 {
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		} else {
			require.NoError(t, err)
		}
	}

	duplicate := input.Targets[0]
	duplicate.Reference.Incarnation = new("different-incarnation")
	duplicate.Reference.Address.Scope = slices.Clone(duplicate.Reference.Address.Scope)
	slices.Reverse(duplicate.Reference.Address.Scope)
	batch := DeleteBatchRequest{Route: input.Route, Targets: []DeleteBatchTarget{input.Targets[0], duplicate}, Token: ""}
	_, err := ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "different scope order and incarnation do not make new addresses")

	batch.Targets[1] = input.Targets[1]
	batch.Targets[1].Reference.Address.Authority = "another-authority"
	_, err = ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))

	batch.Targets = batch.Targets[:1]
	batch.Targets[0].ExpectedRevision = nil
	_, err = ownDeleteBatch(batch)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestDeleteTargetRejectsAliasesAndInjectedEvidence(t *testing.T) {
	const reference = `"reference":{"address":{"provider":"p","authority":"a","type":"t","scope":[],"id":"i"},"incarnation":"uid"}`
	for _, extra := range []string{
		`"ExpectedRevision":"revision"`,
		`"expectedRevision":null`,
		`"expectedRevision":"first","expectedRevision":"second"`,
		`"expectedRevision":"revision","evidence":{"warnings":["fake warning"]}`,
	} {
		var target DeleteBatchTarget
		require.Error(t, json.Unmarshal([]byte(`{`+reference+`,`+extra+`}`), &target))
	}
}

func TestProviderCannotClaimHostActionNamespace(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].ID = DeleteActionID
	fixture.list[0].Presentation.Agent = new(true)
	ctx := t.Context()
	source := fixture.source(ctx)
	request := fixture.request()
	registry := NewRegistry()
	_, err := registry.List(ctx, source, registryTestPlugin, request.Route, request.TypeTarget.Type)
	require.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err))
	_, err = registry.Resolve(ctx, source, registryTestPlugin, request, nil)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	require.False(t, MCPResourceActionEligible(&fixture.list[0]))
}
