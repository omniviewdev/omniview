package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The keys of a member are read through the walk that reads its edges, so they follow what the caller may read: a member of a type, or of a scope of it, that the request refuses is never listed, and a
// key of it is neither read, nor charged to the walk, nor hashed.

// reachKeyedProvider is the plugin of reachScopedProvider, whose pods also declare the security group they hold as a key.
func reachKeyedProvider() *demandOwnershipRelationshipProvider {
	provider := reachScopedProvider()
	scoped := provider.CatalogFunc
	provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := scoped(ctx, request)
		for i := range catalog.Types {
			if catalog.Types[i].Type == "native::Pod" {
				catalog.Types[i].Keys = []link.KeyField{{Kind: link.KindAWSVPCID, Path: "sg", Split: "", Relationship: "uses"}}
			}
		}
		return catalog, err
	}
	return provider
}

// reachKeyedPod is a pod of a namespace that uses the config map x of team-a and holds the security group given.
func reachKeyedPod(t *testing.T, target resourcev2.ReadTarget, namespace, id, group string) resourcev2.Record {
	t.Helper()
	record := reachScopedPod(t, target, namespace, id, "x", "team-a")
	var err error
	record.Body, err = resourcev2.JSONToValue([]byte(fmt.Sprintf(`{"cm":"x","sg":%q,"metadata":{"namespace":"team-a"}}`, group)))
	require.NoError(t, err)
	return record
}

func TestGraphLiveReadsNoKeyOfAMemberTheCallerMayNotRead(t *testing.T) {
	for name, readable := range map[string]map[string][]resourcev2.QueryScope{
		"a scope of a type that the caller may read in another": reachReadable(),
		"a type that the caller may not read at all":            {"native::ConfigMap": reachReadable()["native::ConfigMap"]},
	} {
		t.Run(name, func(t *testing.T) {
			provider := reachKeyedProvider()
			ctrl, _ := newTestControllerWithEmitter(t)
			registerMockPlugin(ctrl, "p1", provider)
			pods, configMaps := reachScopedTarget(t, ctrl, "native::Pod"), reachScopedTarget(t, ctrl, "native::ConfigMap")
			root := sourceTestRecord(configMaps.Target, "x", "").Reference
			root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
			records := []resourcev2.Record{reachKeyedPod(t, pods.Target, "team-a", "p1", groupA), reachKeyedPod(t, pods.Target, "team-b", "p2", groupB)}
			request := reachRequest(pods.Target.Route, &root, readable)
			type outcome struct {
				walk *liveWalk
				err  error
			}
			done := make(chan outcome, 1)

			go func() {
				ctx, cancel := context.WithTimeout(testInvocationContext(), 30*time.Second)
				defer cancel()
				walk, err := NewGraphLive(ctrl, ctrl.boundary).newWalk(ctx, request)
				if err == nil {
					_, err = walk.run(ctx)
				}
				done <- outcome{walk: walk, err: err}
			}()
			var result outcome
			for settled := false; !settled; {
				select {
				case open := <-provider.opens:
					reachInScope(open, records)
				case result = <-done:
					settled = true
				case <-time.After(30 * time.Second):
					require.FailNow(t, "the live walk did not settle")
				}
			}

			require.NoError(t, result.err)
			t.Cleanup(result.walk.close)
			held := make(map[string][]graphhistory.Key)
			for ref, keys := range result.walk.keys {
				held[ref.Scope+"/"+ref.Name] = keys
			}
			if _, mayRead := readable["native::Pod"]; mayRead {
				assert.Equal(t, map[string][]graphhistory.Key{"namespace=team-a/p1": {{Kind: link.KindAWSVPCID, Value: groupA, Relationship: "uses"}}}, held,
					"the key of the pod of the namespace the caller may read is read, and the pod of another namespace is never listed, so nothing of its key is")
			} else {
				assert.Empty(t, held, "no pod is listed, so no key of one is read")
			}
		})
	}
}
