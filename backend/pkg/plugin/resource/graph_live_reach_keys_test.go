package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Keys follow the population admission of the live walk. A refused
// population cannot contribute either keys or edges.

// reachKeyedProvider is the plugin of reachScopedProvider, whose pods also declare the security group they hold as a key.
func reachKeyedProvider() *demandOwnershipRelationshipProvider {
	provider := reachScopedProvider()
	scoped := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := scoped(ctx, request)
		for i := range catalog.Types {
			if catalog.Types[i].Type == "native::Pod" {
				catalog.Types[i].Keys = []link.KeyField{{Kind: link.KindAWSVPCID, Path: "sg", Split: "", Relationship: "uses"}}
			}
		}
		return catalog, err
	})
	return provider
}

// reachKeyedPod is a pod of a namespace that uses the config map x of team-a and holds the security group given.
func reachKeyedPod(t *testing.T, target resourcev2.ReadTarget, namespace, id, group string) resourcev2.Record {
	t.Helper()
	record := sourceTestRecord(target, id, "incarnation/"+id)
	record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
	var err error
	record.Body, err = resourcev2.JSONToValue([]byte(fmt.Sprintf(`{"cm":"x","sg":%q,"metadata":{"namespace":"team-a"}}`, group)))
	require.NoError(t, err)
	return record
}

func TestGraphLiveReadsNoKeyOfAMemberTheCallerMayNotRead(t *testing.T) {
	for name, allowed := range map[string]bool{"permitted population": true, "refused population": false} {
		t.Run(name, func(t *testing.T) {
			provider := reachKeyedProvider()
			ctrl, _ := newTestControllerWithEmitter(t)
			registerMockPlugin(ctrl, "p1", provider)
			pods, configMaps := reachScopedTarget(t, ctrl, "native::Pod"), reachScopedTarget(t, ctrl, "native::ConfigMap")
			root := sourceTestRecord(configMaps.Target, "x", "").Reference
			root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
			record := reachKeyedPod(t, pods.Target, "team-a", "p1", groupA)
			request := reachRequest(pods.Target.Route, &root)
			boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
				if !allowed && target.ResourceType == "native::Pod" && len(target.Scope) != 0 {
					return resourcev2.NewError("FORBIDDEN", "No pod listing.")
				}
				return nil
			}))
			type outcome struct {
				walk *liveWalk
				err  error
			}
			done := make(chan outcome, 1)

			go func() {
				ctx, cancel := context.WithTimeout(testInvocationContext(), 30*time.Second)
				defer cancel()
				walk, err := NewGraphLive(ctrl, boundary).newWalk(ctx, request)
				if err == nil {
					_, err = walk.run(ctx)
				}
				done <- outcome{walk: walk, err: err}
			}()
			var result outcome
			for settled := false; !settled; {
				select {
				case open := <-provider.opens:
					assert.True(t, allowed, "a refused population must never open")
					demandSnapshot(open, record)
				case result = <-done:
					settled = true
				case <-time.After(30 * time.Second):
					require.FailNow(t, "the live walk did not settle")
				}
			}

			require.NotNil(t, result.walk)
			t.Cleanup(result.walk.close)
			if !allowed {
				require.Error(t, result.err)
				assert.Empty(t, result.walk.keys)
				return
			}
			require.NoError(t, result.err)
			held := make(map[string][]graphhistory.Key)
			for ref, keys := range result.walk.keys {
				held[ref.Scope+"/"+ref.Name] = keys
			}
			assert.Equal(t, map[string][]graphhistory.Key{"namespace=team-a/p1": {{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}}, held)
		})
	}
}
