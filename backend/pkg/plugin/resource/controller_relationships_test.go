package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ============================================================================
// GetRelationships
// ============================================================================

func TestGetRelationships_Success(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	mock := &mockProvider{
		CatalogFunc: lifecycleTestCatalog("k8s:/pods", "k8s:apps/replicasets", "k8s:/configmaps"),
		GetRelationshipsFunc: func(_ context.Context, route resource.AccessRoute, key string) ([]resource.RelationshipDescriptor, error) {
			assert.Equal(t, "conn-1", route.Connection)
			assert.Equal(t, "k8s:/pods", key)
			return []resource.RelationshipDescriptor{
				{
					Type:       resource.RelOwns,
					TargetType: "k8s:apps/replicasets",
					Label:      "owned by",
				},
				{
					Type:       resource.RelUses,
					TargetType: "k8s:/configmaps",
					Label:      "uses",
				},
			}, nil
		},
	}
	registerMockPlugin(ctrl, "p1", mock)

	rels, err := ctrl.GetRelationships(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "k8s:/pods")
	require.NoError(t, err)
	require.Len(t, rels, 2)
	assert.Equal(t, resource.RelOwns, rels[0].Type)
	assert.Equal(t, "k8s:apps/replicasets", rels[0].TargetType)
	assert.Equal(t, "owned by", rels[0].Label)
	assert.Equal(t, resource.RelUses, rels[1].Type)
	assert.Equal(t, "k8s:/configmaps", rels[1].TargetType)
}

func TestGetRelationships_ProviderError(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	mock := &mockProvider{
		CatalogFunc: lifecycleTestCatalog("k8s:/pods"),
		GetRelationshipsFunc: func(_ context.Context, _ resource.AccessRoute, _ string) ([]resource.RelationshipDescriptor, error) {
			return nil, errors.New("relationships unavailable")
		},
	}
	registerMockPlugin(ctrl, "p1", mock)

	_, err := ctrl.GetRelationships(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "k8s:/pods")
	require.Error(t, err)
	assert.Equal(t, "PROVIDER_ERROR", requireAppError(t, err).Code)
}

func TestGetRelationships_PluginNotFound(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.GetRelationships(testInvocationContext(), "nonexistent", resource.AccessRoute{Connection: "conn-1"}, "pods")
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperror.TypePluginNotFound, appErr.Type)
}

func TestRelationshipAncillaryPreservesTypedUnsupportedAndCancellation(t *testing.T) {
	for _, failure := range []struct {
		name string
		err  error
		code string
	}{
		{"unsupported", resource.NewError("UNSUPPORTED", "Relationships are unavailable."), "UNSUPPORTED"},
		{"canceled", context.Canceled, "CANCELLED"},
	} {
		t.Run(failure.name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			mock := &mockProvider{
				GetRelationshipsFunc: func(context.Context, resource.AccessRoute, string) ([]resource.RelationshipDescriptor, error) {
					return nil, failure.err
				},
			}
			request := ancillaryPodRequest(t, ctrl, mock)
			descriptors, err := ctrl.GetRelationships(testInvocationContext(), "p1", request.Route, request.Reference.Address.Type)
			assert.Nil(t, descriptors)
			assert.Equal(t, failure.code, requireAppError(t, err).Code)
		})
	}
}
