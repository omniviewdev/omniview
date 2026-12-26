package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// noEndWindow is a window that cannot show the question of an end.
type noEndWindow struct{}

func (noEndWindow) ApproveEnd(context.Context, access.Confirmation, <-chan access.EndChange) (bool, error) {
	return false, errors.New("no window")
}

// A quit that is refused because nobody could be asked about what is unsaved says so to the person: they asked to quit, and the app stays.
func TestAQuitThatNobodyCouldBeAskedAboutSaysSo(t *testing.T) {
	endings := actions.NewEndings(actions.New(nil, nil), noEndWindow{})
	endings.Unsaved = func() []actions.Draft { return []actions.Draft{{Key: "1", Title: "web"}, {Key: "2", Title: "api"}} }
	q := newQuitGate(nil)
	var said []string
	q.tell = func(message resourcev2.ActivityPresentation) error {
		said = append(said, message.Title+" "+message.Message)
		return nil
	}
	q.guard(endings)

	require.False(t, q.prepare(t.Context(), nil))
	require.Equal(t, []string{"Not quit The question could not be shown. Save or discard your changes first: web, api"}, said)
}

// A quit that goes ahead says nothing: nothing runs and nothing is unsaved, and the hooks of a refusal are not looked at.
func TestAQuitThatGoesAheadSaysNothing(t *testing.T) {
	endings := actions.NewEndings(actions.New(nil, nil), noEndWindow{})
	endings.Unsaved = func() []actions.Draft { return nil }
	q := newQuitGate(nil)
	q.tell = func(resourcev2.ActivityPresentation) error {
		t.Error("a quit that goes ahead is not refused")
		return nil
	}
	q.guard(endings)

	require.True(t, q.prepare(t.Context(), nil))
}

// A tab without a title is named as one, not left out of the sentence as an empty place.
func TestARefusedQuitNamesATabWithoutATitle(t *testing.T) {
	said := notQuit([]actions.Draft{{Key: "1", Title: "web"}, {Key: "2", Title: ""}, {Key: "3", Title: "api"}})

	require.Equal(t, "The question could not be shown. Save or discard your changes first: web, A tab with no title, api", said.Message)
}
