package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// refusingMemberProvider is a plugin that refuses to list one type for the credential of the connection.
type refusingMemberProvider struct {
	*demandOwnershipRelationshipProvider
	refused string
}

func (p *refusingMemberProvider) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	if request.Target.Type == p.refused {
		return nil, resourcev2.NewError("FORBIDDEN", "The credential of the connection cannot read this.")
	}
	return p.demandOwnershipRelationshipProvider.OpenSourceStream(ctx, request)
}

// ownedByName declares that a member of the type of members holds the ownership of the holder it names: the holder owns the members that name it.
func ownedByName(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
	if typ != "native::Pod" {
		return nil, nil
	}
	return []resourcev2.RelationshipDescriptor{{
		Type: resourcev2.RelOwns, TargetType: "native::Peer", Direction: resourcev2.EdgeIncoming, Label: "owned by", TargetScope: []resourcev2.ScopeEntry{},
		Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: "name"},
	}}, nil
}

// deleteReviewOf asks what the review of a deletion lists of a holder that three members name as their owner, while the sources of the connection list them as the test says.
// No plugin resolves relationships: the provider of the test registers no resolver.
func deleteReviewOf(t *testing.T, provider interface {
	ResourceProvider
	sources() *scriptedSourceProvider
}, serve func(open scriptedSourceOpen)) deletePreview {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	NewGraphLive(ctrl, nil)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	holder := sourceTestRecord(peer.Target, "holder", "holder-incarnation")
	catalog, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: peer.Target.Route})
	require.NoError(t, err)
	source := actionCatalogSource{ctrl: ctrl, plugin: "p1", route: peer.Target.Route, provider: provider, admission: catalogAdmission{}}
	record := resourcev2.Record{Reference: holder.Reference}
	var preview deletePreview
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctrl.readDeleteRelationships(testInvocationContext(), source, catalog, record, &preview)
	}()
	if serve != nil {
		serve(sourceNextOpen(t, provider.sources()))
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the review of the deletion did not settle")
	}
	return preview
}

func (p *refusingMemberProvider) sources() *scriptedSourceProvider {
	return p.scriptedSourceProvider
}

func TestDeleteReviewListsWhatTheGraphOfTheHostSaysAHolderOwnsWithNoResolverRegistered(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	require.Nil(t, provider.ResolveRelationshipsFunc, "no plugin resolves what a resource owns: the host reads it from the members that name it")

	preview := deleteReviewOf(t, provider, func(open scriptedSourceOpen) {
		require.Equal(t, "native::Pod", open.request.Target.Type, "the members that can name a holder are listed, and nothing else")
		observations := make([]resourcev2.SourceObservation, 0, 4)
		for i := range 3 {
			observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, fmt.Sprintf("member-%d", i), "holder"))})
		}
		observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, "stranger", "someone-else"))})
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	})

	require.Len(t, preview.Dependents, 3)
	for i, dependent := range preview.Dependents {
		assert.Equal(t, fmt.Sprintf("member-%d", i), dependent.Address.ID)
		require.NotNil(t, dependent.Incarnation)
	}
	assert.False(t, preview.limited, "the graph vouches for the list: every type that can hold an owner reference to the holder was read")
}

func TestDeleteReviewSaysItCouldNotListWhenAMemberTypeCannotBeRead(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"}
	provider.GetRelationshipsFunc = ownedByName

	preview := deleteReviewOf(t, provider, nil)

	assert.Empty(t, preview.Dependents, "nothing could be listed")
	assert.True(t, preview.limited, "and that is said with the mark of a list that could not be shown, not left as an empty list")
}
