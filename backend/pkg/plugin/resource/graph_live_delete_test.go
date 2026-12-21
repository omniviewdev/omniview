package resource

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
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

// reviewOf asks what the review of a deletion says of a holder that members name as their owner, while the sources of the connection list them as the test says. No plugin
// resolves relationships: the provider of the test registers no resolver. get is what the plugin answers each time the review reads the holder itself, by the number of the read,
// and a plugin that answers it with the record of the holder when none is given.
func reviewOf(
	t *testing.T, provider *refusingMemberProvider, get func(read int, request resourcev2.GetRequest) (resourcev2.Record, error), serve func(open scriptedSourceOpen),
) (actions.DeleteEvidence, error) {
	t.Helper()
	return reviewWith(t, provider, reviewShape{descriptor: nil, plain: false}, get, serve)
}

// reviewShape is how a test makes the type and the plugin that the review is of differ from the fixture.
type reviewShape struct {
	// descriptor changes the type of the resource.
	descriptor func(*resourcev2.ResourceType)
	// plain makes the plugin one that gives the record of a resource and offers no relationships.
	plain bool
}

// plainProvider is a plugin that gives the record of a resource and offers no relationships.
type plainProvider struct {
	ResourceProvider
	getter resourcev2.Getter
}

func (p plainProvider) Get(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
	return p.getter.Get(ctx, request)
}

func reviewWith(
	t *testing.T, provider *refusingMemberProvider, shape reviewShape, get func(read int, request resourcev2.GetRequest) (resourcev2.Record, error), serve func(open scriptedSourceOpen),
) (actions.DeleteEvidence, error) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	var reads atomic.Int32
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		if get == nil {
			return batchDeleteRecord(request), nil
		}
		return get(int(reads.Add(1)), request)
	}
	registerMockPlugin(ctrl, "p1", provider)
	NewGraphLive(ctrl, nil)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	holder := sourceTestRecord(peer.Target, "holder", "holder-incarnation")
	_, generation, ctx, release, err := ctrl.operationGeneration(testInvocationContext(), "p1", peer.Target.Route)
	require.NoError(t, err)
	defer release()
	catalog, err := provider.Catalog(ctx, resourcev2.CatalogRequest{Route: peer.Target.Route})
	require.NoError(t, err)
	at := slices.IndexFunc(catalog.Types, func(descriptor resourcev2.ResourceType) bool { return descriptor.Type == "native::Peer" })
	require.GreaterOrEqual(t, at, 0)
	descriptor := catalog.Types[at]
	if shape.descriptor != nil {
		shape.descriptor(&descriptor)
	}
	var plugin ResourceProvider = provider
	if shape.plain {
		plugin = plainProvider{ResourceProvider: provider, getter: provider}
	}
	source := actionCatalogSource{ctrl: ctrl, plugin: "p1", route: peer.Target.Route, provider: plugin, admission: captureCatalogAdmission(ctx, generation)}
	request := resourcev2.MutationRequest{
		Route: peer.Target.Route, Reference: holder.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"}, ExpectedRevision: new("revision-holder"),
	}
	observation, err := deleteRelationshipObservation(ctx, source, catalog, descriptor)
	require.NoError(t, err)
	var (
		evidence actions.DeleteEvidence
		readErr  error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		review := deleteReview{source: source, catalog: catalog, descriptor: descriptor, observation: observation}
		var results []*actions.DeleteEvidence
		results, readErr = review.read(ctx, []resourcev2.MutationRequest{request})
		if readErr == nil && results[0] != nil {
			evidence = *results[0]
		}
	}()
	if serve != nil {
		serve(sourceNextOpen(t, provider.sources()))
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the review of the deletion did not settle")
	}
	return evidence, readErr
}

func (p *refusingMemberProvider) sources() *scriptedSourceProvider {
	return p.scriptedSourceProvider
}

// threeOwned lists three members that name the holder as their owner, and one that names another.
func threeOwned(t *testing.T) func(open scriptedSourceOpen) {
	return func(open scriptedSourceOpen) {
		require.Equal(t, "native::Pod", open.request.Target.Type, "the members that can name a holder are listed, and nothing else")
		observations := make([]resourcev2.SourceObservation, 0, 4)
		for i := range 3 {
			observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, fmt.Sprintf("member-%d", i), "holder"))})
		}
		observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, "stranger", "someone-else"))})
		polledSnapshot(open, resourcev2.EnumerationExhausted, observations...)
	}
}

func TestDeleteReviewListsWhatTheGraphOfTheHostSaysAHolderOwns(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName

	evidence, err := reviewOf(t, provider, nil, threeOwned(t))

	require.NoError(t, err)
	require.Len(t, evidence.Dependents, 3)
	for i, dependent := range evidence.Dependents {
		assert.Equal(t, fmt.Sprintf("member-%d", i), dependent.Address.ID)
		require.NotNil(t, dependent.Incarnation)
	}
	assert.Empty(t, evidence.Warnings, "the graph vouches for the list: every type that can hold an owner reference to the holder was read")
}

func TestDeleteReviewUnlistableStoredTypeKeepsOtherDependentsAndWarns(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	catalog, err := provider.currentCatalog()(t.Context(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	unlistable := catalog.Types[0]
	unlistable.Type, unlistable.Links = "native::Other", []string{resourcev2.LinkRelationOwns}
	unlistable.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}}
	catalog.Types = append(catalog.Types, unlistable)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })

	evidence, err := reviewOf(t, provider, nil, threeOwned(t))

	require.NoError(t, err)
	assert.Len(t, evidence.Dependents, 3)
	assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings)
}

func TestDeleteReviewSaysItCouldNotListWhenAMemberTypeCannotBeRead(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"}
	provider.GetRelationshipsFunc = ownedByName

	evidence, err := reviewOf(t, provider, nil, nil)

	require.NoError(t, err)
	assert.Empty(t, evidence.Dependents, "nothing could be listed")
	assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings, "and that is said with the mark of a list that could not be shown, not left as an empty list")
}

// An empty review reads as a resource that takes nothing with it. Whatever stopped the host from listing what the resource owns, the plugin refusing the declarations the listing
// is made from or not offering them, it is said: the list is not shown empty.
func TestDeleteReviewSaysItCouldNotListWhateverStoppedTheListing(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "UNSUPPORTED", "UNAVAILABLE"} {
		t.Run(code, func(t *testing.T) {
			provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
			provider.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
				return nil, resourcev2.NewError(code, "The plugin cannot say.")
			}

			evidence, err := reviewOf(t, provider, nil, nil)

			require.NoError(t, err, "relationship discovery is optional and fails nothing")
			assert.Empty(t, evidence.Dependents)
			assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings)
		})
	}
}

// The review of a resource whose own record the plugin will not give is not a review of a resource with nothing to show: what the record would have said, and the listing that is
// made for it, are missing, and the review says so.
func TestDeleteReviewSaysItCouldNotReadWhenThePluginRefusesTheRecordOfTheResource(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "UNSUPPORTED"} {
		t.Run(code, func(t *testing.T) {
			provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
			provider.GetRelationshipsFunc = ownedByName
			refuse := func(int, resourcev2.GetRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError(code, "The plugin refuses this.")
			}

			evidence, err := reviewOf(t, provider, refuse, nil)

			require.NoError(t, err)
			assert.Empty(t, evidence.Dependents)
			assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings)
		})
	}
}

// The review of a resource says what it could not show. A record that cannot be used to review the resource, because the plugin gives none for it or gives one that is bound to no
// revision, is evidence that is missing, and a review of a type that names dependents (the plugin names them with its record, or the graph lists them) does not read as a resource
// that takes nothing with it. A type that has no rule that names dependents has nothing that is missing.
func TestDeleteReviewSaysWhatItCouldNotShowWhenTheRecordOfTheResourceCannotBeUsed(t *testing.T) {
	unrevised := func(_ int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(request)
		record.SourceRevision = nil
		return record, nil
	}
	noRepresentation := func(descriptor *resourcev2.ResourceType) {
		descriptor.DefaultRepresentation, descriptor.Representations = "", nil
	}
	declares := func(descriptor *resourcev2.ResourceType) { descriptor.Links = []string{deleteDependentLink} }
	both := func(descriptor *resourcev2.ResourceType) { noRepresentation(descriptor); declares(descriptor) }
	for _, test := range []struct {
		name   string
		shape  reviewShape
		get    func(int, resourcev2.GetRequest) (resourcev2.Record, error)
		marked bool
	}{
		{"a record bound to no revision, of a type whose dependents the graph lists", reviewShape{descriptor: nil, plain: false}, unrevised, true},
		{"a record bound to no revision, of a type whose plugin names the dependents with its record", reviewShape{descriptor: declares, plain: true}, unrevised, true},
		{"a record bound to no revision, of a type that has no rule that names dependents", reviewShape{descriptor: nil, plain: true}, unrevised, false},
		{"no way to read the record, of a type whose dependents the graph lists", reviewShape{descriptor: noRepresentation, plain: false}, nil, true},
		{"no way to read the record, of a type whose plugin names the dependents with its record", reviewShape{descriptor: both, plain: true}, nil, true},
		{"no way to read the record, of a type that has no rule that names dependents", reviewShape{descriptor: noRepresentation, plain: true}, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
			provider.GetRelationshipsFunc = ownedByName

			evidence, err := reviewWith(t, provider, test.shape, test.get, nil)

			require.NoError(t, err)
			assert.Empty(t, evidence.Dependents)
			if test.marked {
				assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings, "what the record would have shown is missing, and the review says so")
			} else {
				assert.Empty(t, evidence.Warnings, "nothing that the review could name is missing")
			}
		})
	}
}

// The evidence that a plugin gives with its record is the plugin's to give for the types that declare it: one fact that the type does not declare makes all of it invalid, and the
// dependents that it names go with it. The review says that they are missing, and does not read as a resource that takes nothing with it.
func TestDeleteReviewSaysItCouldNotShowTheEvidenceThePluginGaveWhenItIsNotValidForTheType(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	invalid := func(_ int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(request)
		dependent := record.Reference
		dependent.Address.ID, dependent.Incarnation = "dependent", new("child-uid")
		record.Derived = &resourcev2.DerivedFacts{
			Facts: map[string]resourcev2.FactValue{"undeclared.fact": resourcev2.StringFact("a fact that the type does not declare")},
			Parts: nil,
			Links: []resourcev2.DerivedLink{{Relation: deleteDependentLink, Target: dependent, UID: "child-uid", Facts: nil}},
		}
		return record, nil
	}
	declares := func(descriptor *resourcev2.ResourceType) { descriptor.Links = []string{deleteDependentLink} }

	evidence, err := reviewWith(t, provider, reviewShape{descriptor: declares, plain: false}, invalid, nil)

	require.NoError(t, err)
	assert.Empty(t, evidence.Dependents, "none of the evidence that is not valid is shown")
	assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings, "and that is said, not left as a review of a resource with no dependents")
}

// A resource that is replaced while the graph is read has the members of its replacement listed under its name. The review reads the resource again after the listing, and a
// resource that is not the one selected fails the review, as it fails when the first read finds it so.
func TestDeleteReviewListsNothingOfAHolderThatWasReplacedWhileTheGraphWasRead(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	replaced := func(read int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(request)
		if read > 1 {
			record.Reference.Incarnation = new("replacement-incarnation")
		}
		return record, nil
	}

	evidence, err := reviewOf(t, provider, replaced, threeOwned(t))

	require.Error(t, err)
	assert.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	assert.Empty(t, evidence.Dependents, "the members of the replacement are not listed as the dependents of the resource that was selected")
}
