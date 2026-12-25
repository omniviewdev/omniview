package resource

import (
	"context"
	"fmt"
	"slices"
	"strconv"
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
	// counter counts what depends on the resource, as the graph hub does for the window that deletes it. None means the host has no graph.
	counter actions.DependentCounter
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
	if shape.counter != nil {
		ctrl.SetDependents(shape.counter)
	}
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
		var result actions.DeleteRecheck
		result, readErr = review.read(ctx, []resourcev2.MutationRequest{request})
		if readErr == nil {
			evidence, readErr = *result.Evidence[0], result.Lost[0]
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
// revision, is evidence that is missing, and a review of a type whose dependents the graph lists does not read as a resource that takes nothing with it. A type of a plugin that offers no
// relationships has no rule that names dependents, and has nothing that is missing.
func TestDeleteReviewSaysWhatItCouldNotShowWhenTheRecordOfTheResourceCannotBeUsed(t *testing.T) {
	unrevised := func(_ int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(request)
		record.SourceRevision = nil
		return record, nil
	}
	noRepresentation := func(descriptor *resourcev2.ResourceType) {
		descriptor.DefaultRepresentation, descriptor.Representations = "", nil
	}
	for _, test := range []struct {
		name   string
		shape  reviewShape
		get    func(int, resourcev2.GetRequest) (resourcev2.Record, error)
		marked bool
	}{
		{"a record bound to no revision, of a type whose dependents the graph lists", reviewShape{descriptor: nil, plain: false}, unrevised, true},
		{"a record bound to no revision, of a type that has no rule that names dependents", reviewShape{descriptor: nil, plain: true}, unrevised, false},
		{"no way to read the record, of a type whose dependents the graph lists", reviewShape{descriptor: noRepresentation, plain: false}, nil, true},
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

// The evidence that a plugin gives with its record is the plugin's to give for the types that declare it: one fact that the type does not declare makes all of it invalid. The review says
// that it is missing, and does not read as a resource that takes nothing with it.
func TestDeleteReviewSaysItCouldNotShowTheEvidenceThePluginGaveWhenItIsNotValidForTheType(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	invalid := func(_ int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(request)
		record.Derived = &resourcev2.DerivedFacts{
			Facts: map[string]resourcev2.FactValue{"undeclared.fact": resourcev2.StringFact("a fact that the type does not declare")},
			Parts: nil,
			Links: nil,
		}
		return record, nil
	}

	evidence, err := reviewWith(t, provider, reviewShape{descriptor: nil, plain: true}, invalid, nil)

	require.NoError(t, err)
	assert.Empty(t, evidence.Propagation, "none of the evidence that is not valid is shown")
	assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings, "and that is said, not left as a review of a resource with nothing to show")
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

// The review lists sixteen dependents. A dependent past them that was not there before must still make the next review differ.
func TestDeleteReviewKnowsWhatItDoesNotList(t *testing.T) {
	members := func(last string) actions.DeleteEvidence {
		provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
		provider.GetRelationshipsFunc = ownedByName
		evidence, err := reviewOf(t, provider, nil, func(open scriptedSourceOpen) {
			names := append(numbered("member-", deleteEvidenceItems+3), last)
			observations := make([]resourcev2.SourceObservation, len(names))
			for i, name := range names {
				observations[i] = resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(demandRecord(t, open.request.Target, name, "holder"))}
			}
			polledSnapshot(open, resourcev2.EnumerationExhausted, observations...)
		})
		require.NoError(t, err)
		require.Len(t, evidence.Dependents, deleteEvidenceItems)
		return evidence
	}

	before, after := members("zz-first"), members("zz-second")

	before.Dependents, after.Dependents = nil, nil
	require.NotEqual(t, before, after)
}

// The root is read again once the dependents are listed. What that read says of the object replaces what the first one said.
func TestDeleteReviewTakesTheObjectFromItsLastRead(t *testing.T) {
	facts := func(present bool) *resourcev2.DerivedFacts {
		if !present {
			return nil
		}
		return &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{
			"delete.propagation": resourcev2.StringFact("Foreground"),
			"delete.finalizers":  resourcev2.StringsFact([]string{"example.org/wait"}),
			"delete.warnings":    resourcev2.StringsFact([]string{"Cleanup can take time."}),
		}, Parts: nil, Links: nil}
	}
	declared := reviewShape{descriptor: func(descriptor *resourcev2.ResourceType) {
		descriptor.Facts = []resourcev2.FactField{
			{Name: "delete.propagation", Kind: resourcev2.FactKindString},
			{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings},
			{Name: "delete.warnings", Kind: resourcev2.FactKindStrings},
		}
	}, plain: false, counter: nil}
	for _, added := range []bool{true, false} {
		t.Run(strconv.FormatBool(added), func(t *testing.T) {
			provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
			provider.GetRelationshipsFunc = ownedByName

			evidence, err := reviewWith(t, provider, declared, func(read int, request resourcev2.GetRequest) (resourcev2.Record, error) {
				record := batchDeleteRecord(request)
				record.Derived = facts((read > 1) == added)
				return record, nil
			}, threeOwned(t))

			require.NoError(t, err)
			require.Len(t, evidence.Dependents, 3, "what the walk found stays")
			if added {
				require.Equal(t, []string{"example.org/wait"}, evidence.Finalizers)
				require.Equal(t, "Foreground", evidence.Propagation)
				require.Contains(t, evidence.Warnings, "Cleanup can take time.")
			} else {
				require.Empty(t, evidence.Finalizers)
				require.Empty(t, evidence.Propagation)
				require.NotContains(t, evidence.Warnings, "Cleanup can take time.")
			}
		})
	}
}

// The root is read again before its dependents are listed. A review whose second read failed says so, for the next one not to be taken as unchanged.
func TestDeleteReviewSaysThatItsSecondReadFailed(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName

	evidence, err := reviewOf(t, provider, func(read int, request resourcev2.GetRequest) (resourcev2.Record, error) {
		if read > 1 {
			return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "no")
		}
		return batchDeleteRecord(request), nil
	}, threeOwned(t))

	require.NoError(t, err)
	require.True(t, evidence.RecheckFailed)
	require.True(t, evidence.DependentsUnread)
	require.False(t, evidence.Unrecorded, "the first read gave the record")
}
