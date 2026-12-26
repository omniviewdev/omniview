package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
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
	require.Equal(t, []string{"Not quit: the question could not be shown. Save or discard your changes first: web, api"}, said)
}
