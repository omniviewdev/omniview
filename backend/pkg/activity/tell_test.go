package activity

import (
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// The host's own message is kept as an error of its own, which the app shows at once.
func TestTheHostTellsThePersonOfARefusal(t *testing.T) {
	service, err := NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })

	require.NoError(t, service.Tell(resourcev2.ActivityPresentation{Title: "Not quit: the question could not be shown."}))

	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "Not quit: the question could not be shown.", records[0].Presentation.Title)
	require.Equal(t, severityError, records[0].Severity)
}
