package activity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The host's own message is an error of its own, signed by the app and no plugin or page, and each time it is told it is unread again: a person who asks to quit
// twice is answered twice.
func TestTheHostTellsThePersonOfARefusal(t *testing.T) {
	service, err := NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	said := resourcev2.ActivityPresentation{Title: "Not quit"}

	require.NoError(t, service.Tell(said))

	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "Not quit", records[0].Presentation.Title)
	require.Equal(t, severityError, records[0].Severity)
	require.Equal(t, ViaHost, records[0].Via)
	require.Empty(t, records[0].Source.PluginID)
	require.Empty(t, records[0].Page)

	require.NoError(t, service.markRead([]string{records[0].ID}))
	dismissed := true
	_, err = service.SetPresentation(sdk.SetPresentationRequest{ID: records[0].ID, ToastDismissed: &dismissed})
	require.NoError(t, err)

	require.NoError(t, service.Tell(said))

	records = service.Snapshot().Records
	require.Len(t, records, 1)
	require.False(t, records[0].Visibility.Read)
	require.False(t, records[0].Visibility.ToastDismissed)
	require.Equal(t, 2, records[0].Count)
}

// One window tells the person of the host's own message, and again when it is told again. A plugin's message is nobody's to take.
func TestOneWindowTellsAHostMessage(t *testing.T) {
	service, err := NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	said := resourcev2.ActivityPresentation{Title: "Not quit"}
	require.NoError(t, service.Tell(said))
	id := service.Snapshot().Records[0].ID

	require.Equal(t, mine(id), service.takeNotices([]string{id}, false, focused(), aWindow()))
	require.Equal(t, NoticeTurns{Mine: []string{}, Later: []string{}}, service.takeNotices([]string{id}, false, focused(), aWindow()))

	require.NoError(t, service.Tell(said))
	require.Equal(t, mine(id), service.takeNotices([]string{id}, false, focused(), aWindow()))

	theirs, err := service.publishMessage("native:alpha", sdk.Spec{Presentation: said, Source: nil, Severity: severityError, ParentID: ""})
	require.NoError(t, err)
	require.Equal(t, NoticeTurns{Mine: []string{}, Later: []string{}}, service.takeNotices([]string{theirs.ID}, false, focused(), aWindow()))
}
