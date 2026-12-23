package resource

import (
	"context"
	"encoding/json"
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
// their names, their bodies and the declarations of their keys are the estate's: the host's own ingest reads the keys, makes the rules and records both ends. The rig has one plugin, so both ends are that
// plugin's, the claim listed in one connection and the volume in another.

const estateStorageRelationship = "backed_by"

type estateStorageEnd struct {
	connection string
	resource   graphhistorytest.IngressResource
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
			ends = append(ends, estateStorageEnd{connection: []string{"busy", "quiet"}[i], resource: resource})
		}
	}
	require.Len(t, ends, 2, "the estate has one such link")
	return ends[0], ends[1]
}

// declaringEstateTypes makes the rig's plugin declare the types of the two ends as well, each listed as its pods are, with the keys the estate's own plugin declares of it.
func declaringEstateTypes(t *testing.T, ingest *GraphIngest, ends ...estateStorageEnd) {
	t.Helper()
	catalogs := estateCatalogs(t)
	provider, ok := ingest.ctrl.plugins["p1"].provider.(*ingestProvider)
	require.True(t, ok)
	declared := provider.currentCatalog()
	provider.mu.Lock()
	for _, end := range ends {
		// A type is recorded for the relationships it declares, as the rig's pods are. Neither body holds the field, so no relationship of this one is made.
		provider.declarations[end.resource.Type] = provider.declarations["pods"]
	}
	provider.mu.Unlock()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := declared(ctx, request)
		for _, end := range ends {
			// Both ends are keyed by kinds of the SDK's own, so no kind a plugin adds is declared.
			for _, descriptor := range catalogs[end.resource.Plugin].Types {
				if descriptor.Type == end.resource.Type {
					added := catalog.Types[0]
					added.Type, added.DisplayName, added.Keys = descriptor.Type, descriptor.Type, descriptor.Keys
					catalog.Types = append(catalog.Types, added)
				}
			}
		}
		return catalog, err
	})
}

// listEstate has each connection answer its lists of the two types: the end that is its own, and nothing of the other's type.
func listEstate(t *testing.T, rig *graphArmRig, ends ...estateStorageEnd) {
	t.Helper()
	for _, end := range ends {
		var native any
		require.NoError(t, json.Unmarshal(end.resource.Body, &native))
		body, err := resourcev2.ValueFromNative(native)
		require.NoError(t, err)
		for _, other := range ends {
			open := rig.session(t, other.connection, end.resource.Type)
			if other.connection != end.connection {
				ingestSnapshot(open, resourcev2.EnumerationExhausted)
				continue
			}
			ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, end.resource.Name, "uid-"+end.resource.Name, body.Map, nil))
		}
	}
}

func TestDeletingAVolumeOfTheEstateNamesItsClaimAndDeletingTheClaimNamesTheVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		claim, volume := estateStorage(t)
		index := links.New(links.DefaultLimits())
		t.Cleanup(index.Close)
		host := newHostWindowRealm()
		rig := newGraphArmRigSetup(t, &host, func(ingest *GraphIngest) {
			ingest.SetLinks(index)
			declaringEstateTypes(t, ingest, claim, volume)
		})
		listEstate(t, rig, claim, volume)
		synctest.Wait()
		reader := rig.hostReader(host)
		asked := linkReader(rig, &host)

		for direction, pair := range map[string][2]estateStorageEnd{"from": {volume, claim}, "to": {claim, volume}} {
			deleted, named := pair[0], pair[1]
			reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: "p1", Authority: "a", Type: deleted.resource.Type, Scope: []resourcev2.ScopeEntry{}, ID: deleted.resource.Name,
			}}

			evidence := asked.LinkedResources(reader.ctx, "p1", resourcev2.AccessRoute{Connection: deleted.connection}, reference)

			require.NotNil(t, evidence, "deleting %s", deleted.resource.Name)
			assert.Equal(t, []access.LinkedResource{{
				Direction: direction, Relationship: estateStorageRelationship, Plugin: "p1", Type: named.resource.Type, Connection: named.connection, Name: named.resource.Name, Hidden: false,
			}}, evidence.Items, "deleting %s: %+v", deleted.resource.Name, *evidence)
		}
	})
}
