package actions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A quit that would cut off something beside operations and drafts asks, also where nothing else does.
func TestAQuitAsksAboutWhatElseItEndsWithNothingRunning(t *testing.T) {
	for _, answer := range []bool{false, true} {
		f := newTrackedStopFixture(t, "", true)
		window := newEndWindow()
		endings := NewEndings(f.hub, window)
		endings.AlsoEnds = func(plugin, connection string) AlsoEnds {
			assert.Empty(t, plugin+connection, "a quit is the end of everything")
			return AlsoEnds{{Noun: "terminal", Count: 2}, {Noun: "port forward", Count: 0}}
		}
		assert.False(t, endings.EndIdle(), "there is something to ask about")

		done := prepareEnd(t, endings, quitting(), nil)

		question := receiveConsentTest(t, window.shown)
		assert.Equal(t, "Quit?", question.Title)
		assert.Equal(t, "2 terminals", question.AlsoEnds)
		window.answer <- answer
		result := receiveConsentTest(t, done)
		if answer {
			require.NoError(t, result.err)
		} else {
			require.Error(t, result.err)
		}
	}
}

// With no window to ask in, a quit goes on, as it does over running operations.
func TestAQuitWithNoWindowToAskInGoesOnOverWhatElseEnds(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	endings := NewEndings(f.hub, nil)
	endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }

	_, err := endings.Prepare(t.Context(), quitting(), nil)

	require.NoError(t, err)
}
