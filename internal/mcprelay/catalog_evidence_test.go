package mcprelay

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// typedListingProvider counts the listings of the actions of a resource type, and none of a connection's or the plugin's.
type typedListingProvider struct {
	*lazyCatalogProvider
	typed atomic.Int32
}

func (p *typedListingProvider) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	if typ != "" {
		p.typed.Add(1)
	}
	return p.lazyCatalogProvider.GetActions(ctx, route, typ)
}

// The plugin changes an action's declaration while a person is asked about it. The agent's next catalog call says what the
// plugin says now, at the first attempt, and the run that was asked about is not the one that would be made: it is refused.
func TestTheFirstCatalogCallAfterAPluginChangeAnswersAndEndsTheApproval(t *testing.T) {
	source := &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}
	h, provider, _ := newNativeRelayHarness(t, source, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, groupChangeCall())
	exact := h.presenter.next(t)

	changed := groupChangeDescriptor()
	changed.Label = "Scrub"
	provider.catalogMu.Lock()
	provider.actionDescriptors = []sdkaction.Descriptor{changed}
	provider.catalogMu.Unlock()
	catalog, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "alpha_resource_discover", Arguments: groupCall("catalog", "opaque/items", map[string]any{}),
	})
	require.NoError(t, err)
	answer, err := json.Marshal(catalog)
	require.NoError(t, err)
	require.False(t, catalog.IsError, "%s", answer)
	require.Contains(t, string(answer), "Scrub")

	exact.decide <- true
	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.True(t, reply.result.IsError)
	require.Zero(t, provider.completedActions())
	// The agent can tell that it should read the catalog and ask again.
	require.Len(t, reply.result.Content, 1)
	refusal, ok := reply.result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, "The action or its target changed. If the call changes something, check the result. Then list the tools or read the catalog again before you retry.", refusal.Text)
}

// The registry holds evidence of 512 types. A person is asked about an action of the first type of a larger catalog, and the
// agent reads the catalog before they answer: the run they approve is still the one that was observed.
func TestACatalogCallEvictsNoPendingActionEvidence(t *testing.T) {
	const actionTypes = 513
	for _, tc := range []struct {
		name, resourceType string
		typesListed        int
	}{
		{name: "one type named", resourceType: "opaque/items", typesListed: 1},
		{name: "no type named", resourceType: "", typesListed: actionTypes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &generatedNativeSource{actions: true, typeCount: actionTypes, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}
			var listing *typedListingProvider
			h, provider, _ := newNativeRelayHarnessWith(t, source, nil, func(p *lazyCatalogProvider) any {
				listing = &typedListingProvider{lazyCatalogProvider: p}
				return listing
			})
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			session := h.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, groupChangeCall())
			// As the catalog is large, neither wait has a clock of its own: each ends at what the call does next.
			var exact shownConsent
			select {
			case exact = <-h.presenter.shown:
			case early := <-done:
				t.Fatalf("the call ended without asking for consent: %v %v", early.result, early.err)
			}

			before := listing.typed.Load()
			catalog, err := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "alpha_resource_discover", Arguments: groupCall("catalog", tc.resourceType, map[string]any{}),
			})
			require.NoError(t, err)
			require.False(t, catalog.IsError, "%v", catalog.Content)
			listed := int(listing.typed.Load() - before)

			exact.decide <- true
			reply := <-done
			require.NoError(t, reply.err)
			require.Len(t, reply.result.Content, 1)
			text, ok := reply.result.Content[0].(*mcp.TextContent)
			require.True(t, ok)
			require.False(t, reply.result.IsError, "%s", text.Text)
			require.Equal(t, 1, provider.completedActions())
			require.Equal(t, tc.typesListed, listed, "a catalog that names a type asks for that type's actions only")
		})
	}
}
