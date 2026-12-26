package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The restart's own question names the active work: the yes to it is handed to what asks before anything ends.
func TestRestartHandsItsAnswerOn(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		s, _, _ := newCachedTestService(t)
		var carried []bool
		s.restartApp = func(context.Context) error { return nil }
		s.prepareEnd = func(_ context.Context, said bool) (func(), error) {
			carried = append(carried, said)
			return func() {}, nil
		}

		require.NoError(t, s.Restart(confirmed))

		require.Equal(t, []bool{confirmed, confirmed}, carried, "before the unpacking and before the swap")
	}
}

// It named no open question, so that one is still asked.
func TestARestartsYesCoversNoOpenQuestion(t *testing.T) {
	said := restartNamed(actions.AlsoEnds{{Noun: "terminal", Count: 2}, {Noun: "port forward", Count: 1}, {Noun: "open question", Count: 1}})

	require.Equal(t, "2 terminals, 1 port forward", said.String())
}
