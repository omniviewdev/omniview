//go:build !darwin || ios || !cgo || server

package resource

import (
	"context"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestResourceEditorRejectsNativeLookingRequestWithoutNativeSurface(t *testing.T) {
	ctx := context.WithValue(context.Background(), application.WindowKey, &application.WebviewWindow{})
	service := &ServiceWrapper{}
	var problem *apperror.AppError
	err := service.ResourceEditor(ctx, `{"open":{"sessionId":"123e4567-e89b-42d3-a456-426614174000","root":{}}}`)
	require.ErrorAs(t, err, &problem)
	require.Equal(t, "UNSUPPORTED", problem.Code)
}
