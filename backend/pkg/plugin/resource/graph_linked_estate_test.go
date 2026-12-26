package resource

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The one link of the estate between a claim on storage and the volume behind it, asked of each end as the question of a deletion asks it (LinkedResources, what delete_evidence.go calls). The resources,
// their names, their bodies and the declarations of their keys are the estate's: the host's own ingest reads the keys, makes the rules and records both ends. The claim is listed by the rig's plugin, and the
// volume by a second plugin with a connection of its own.

const estateStorageRelationship = "backed_by"

type estateStorageEnd struct {
	plugin, connection string
	resource           graphhistorytest.IngressResource
}

// estateStorage is the two ends of the estate's storage link: the claim, then the volume.
func estateStorage(t *testing.T) (estateStorageEnd, estateStorageEnd) {
	t.Helper()
	estate, err := graphhistorytest.LoadEstate()
	require.NoError(t, err)
	var ends []estateStorageEnd
	for _, one := range estate.Links {
		if one.Relationship != estateStorageRelationship {
			continue
		}
		for i, id := range []string{one.From, one.To} {
			resource, held := estate.Resource(id)
			require.True(t, held, id)
			ends = append(ends, estateStorageEnd{plugin: []string{"p1", "p2"}[i], connection: []string{"busy", "cloud"}[i], resource: resource})
		}
	}
	require.Len(t, ends, 2, "the estate has one such link")
	return ends[0], ends[1]
}

// estateDescriptor is a descriptor of the rig's made the one of an end, with the keys the estate's own plugin declares of it. Both ends are keyed by kinds of the SDK's own, so no kind a plugin adds is
// declared.
func estateDescriptor(t *testing.T, base resourcev2.ResourceType, end estateStorageEnd) resourcev2.ResourceType {
	t.Helper()
	for _, descriptor := range estateCatalogs(t)[end.resource.Plugin].Types {
		if descriptor.Type == end.resource.Type {
			base.Type, base.DisplayName, base.Keys = descriptor.Type, descriptor.Type, descriptor.Keys
			return base
		}
	}
	require.FailNow(t, "the estate declares no such type", end.resource.Type)
	return base
}

// declaringEstateEnds makes the rig's plugin declare the claim's type as well, listed as its pods are, and registers a second plugin whose one type is the volume's, with one connection of its own. It
// returns that plugin.
func declaringEstateEnds(t *testing.T, ingest *GraphIngest, claim, volume estateStorageEnd) *ingestProvider {
	t.Helper()
	first, ok := ingest.ctrl.plugins["p1"].provider.(*ingestProvider)
	require.True(t, ok)
	declared := first.currentCatalog()
	pods, err := declared(t.Context(), resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: claim.connection}})
	require.NoError(t, err)
	claims := estateDescriptor(t, pods.Types[0], claim)

	first.mu.Lock()
	// A type is recorded for the relationships it declares, as the rig's pods are. Neither body holds the field, so no relationship of these is made.
	relationships := first.declarations["pods"]
	first.declarations[claim.resource.Type] = relationships
	first.mu.Unlock()
	first.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, catalogErr := declared(ctx, request)
		added := claims
		added.Environment = catalog.Types[0].Environment
		catalog.Types = append(catalog.Types, added)
		return catalog, catalogErr
	})

	volumes := estateDescriptor(t, pods.Types[0], volume)
	volumes.Environment = ingestTestEnvironment("uid-" + volume.connection)
	base := &mockProvider{}
	base.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog(volume.plugin, volumes.Type)
		catalog.Revision, catalog.Types = "r1", []resourcev2.ResourceType{volumes}
		return catalog, nil
	})
	base.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
		return []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelRunsOn, volumes.Type, resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))}, nil
	}
	second := &ingestProvider{
		scriptedSourceProvider: &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 4)}, mu: sync.Mutex{}, revision: "r1", declarations: nil,
		facts: make(map[string][]resourcev2.FactField), history: make(map[string]*resourcev2.HistoryPolicy),
	}
	registerMockPlugin(ingest.ctrl, volume.plugin, second)
	ingest.connectionReady(volume.plugin, volume.connection)
	return second
}

// listEstate has each connection answer its lists: the claim in its own, nothing of the claim's type in the other connection of that plugin, and the volume in the second plugin's one.
func listEstate(t *testing.T, rig *graphArmRig, second *ingestProvider, claim, volume estateStorageEnd) {
	t.Helper()
	list := func(open scriptedSourceOpen, end estateStorageEnd) {
		var native any
		require.NoError(t, json.Unmarshal(end.resource.Body, &native))
		body, err := resourcev2.ValueFromNative(native)
		require.NoError(t, err)
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, end.resource.Name, "uid-"+end.resource.Name, body.Map, nil))
	}
	list(rig.session(t, claim.connection, claim.resource.Type), claim)
	ingestSnapshot(rig.session(t, "quiet", claim.resource.Type), resourcev2.EnumerationExhausted)
	list(<-second.opens, volume)
}

func TestDeletingAVolumeOfTheEstateNamesItsClaimAndDeletingTheClaimNamesTheVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		claim, volume := estateStorage(t)
		index := links.New(links.DefaultLimits())
		t.Cleanup(index.Close)
		host := newHostWindowRealm()
		var second *ingestProvider
		rig := newGraphArmRigSetup(t, &host, func(ingest *GraphIngest) {
			ingest.SetLinks(index)
			second = declaringEstateEnds(t, ingest, claim, volume)
		})
		listEstate(t, rig, second, claim, volume)
		synctest.Wait()
		reader := rig.hostReader(host)
		asked := linkReader(rig, &host)

		for direction, pair := range map[string][2]estateStorageEnd{"from": {volume, claim}, "to": {claim, volume}} {
			deleted, named := pair[0], pair[1]
			reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: deleted.plugin, Authority: "a", Type: deleted.resource.Type, Scope: []resourcev2.ScopeEntry{}, ID: deleted.resource.Name,
			}}

			evidence, _ := asked.LinkedResources(reader.ctx, deleted.plugin, resourcev2.AccessRoute{Connection: deleted.connection}, reference)

			require.NotNil(t, evidence, "deleting %s", deleted.resource.Name)
			assert.Equal(t, []access.LinkedResource{{
				Direction: direction, Relationship: estateStorageRelationship, Plugin: named.plugin, Type: named.resource.Type, Connection: named.connection, Name: named.resource.Name, Hidden: false,
			}}, evidence.Items, "deleting %s: %+v", deleted.resource.Name, *evidence)
		}
	})
}
