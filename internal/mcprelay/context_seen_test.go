package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// savedOn is a document of a relay that was switched on by a version that did not show the person what sharing shows,
// with the members of the context that it has.
func savedOn(context string) string {
	return `{"enabled":true,"port":9590,"token":"saved-token","global":{"preset":"read-only","toolOverrides":{}},` +
		`"pluginEnabled":{},"userPresets":{},"connections":{}` + context + `}`
}

// gateSharing is the level that a read admitted now is told.
func gateSharing(relay *Relay) ContextSharing {
	cfg := relaySettingsConfig(relay)
	return BoundRead{config: &cfg}.Sharing()
}

func TestARelayThatWasOnSharesNothingUntilThePersonHasSeenIt(t *testing.T) {
	for name, saved := range map[string]string{
		"a document from before the keys": savedOn(""),
		"a saved level of page":           savedOn(`,"context":{"sharing":"page","searchText":false}`),
		"a saved level of selection":      savedOn(`,"context":{"sharing":"selection","searchText":false}`),
	} {
		t.Run(name, func(t *testing.T) {
			relay, service, ctx := keysRelayOver(t, saved, nil)

			require.Equal(t, SharingOff, gateSharing(relay))
			view := service.configView()
			require.Equal(t, SharingOff, view.ContextSharing)
			require.True(t, view.ContextSharingUnanswered)

			// A change of another setting is no answer.
			apply(ctx, t, service, searchTextSwitch(false))
			require.NoError(t, service.SetResponseBytes(ctx, 8<<10))
			require.Equal(t, SharingOff, gateSharing(relay))
			require.True(t, service.configView().ContextSharingUnanswered)
		})
	}
}

func TestTheAnswerToWhatSharingShowsIsKept(t *testing.T) {
	const saved = `,"context":{"sharing":"page","searchText":false}`
	t.Run("keep off", func(t *testing.T) {
		store := &memoryStore{data: []byte(savedOn(saved))}
		relay, service, ctx := keysRelayWith(t, store, nil)
		person := &askedBroker{answer: true}
		relay.broker = person.broker()

		apply(ctx, t, service, sharingLevel(SharingOff))

		require.Empty(t, person.questions(), "keeping it off asks nothing")
		require.False(t, service.configView().ContextSharingUnanswered)
		again, restarted, _ := keysRelayWith(t, store, nil)
		require.Equal(t, SharingOff, gateSharing(again))
		require.False(t, restarted.configView().ContextSharingUnanswered, "it is asked once")
	})
	t.Run("share the page", func(t *testing.T) {
		store := &memoryStore{data: []byte(savedOn(saved))}
		relay, service, ctx := keysRelayWith(t, store, nil)
		person := &askedBroker{answer: true}
		relay.broker = person.broker()

		apply(ctx, t, service, sharingLevel(SharingPage))

		require.Len(t, person.questions(), 1, "more is shown: the person is asked")
		// Any window can raise this question: it says what is shown, as the switch-on does.
		require.Contains(t, person.questions()[0].Message, "they may be shown the page you have open")
		require.Equal(t, SharingPage, gateSharing(relay))
		again, restarted, _ := keysRelayWith(t, store, nil)
		require.Equal(t, SharingPage, gateSharing(again))
		require.False(t, restarted.configView().ContextSharingUnanswered)
	})
	t.Run("share refused", func(t *testing.T) {
		relay, service, ctx := keysRelayOver(t, savedOn(saved), nil)
		relay.broker = (&askedBroker{answer: false}).broker()

		require.Error(t, service.SetContextSharing(ctx, SharingPage))

		require.Equal(t, SharingOff, gateSharing(relay))
		require.True(t, service.configView().ContextSharingUnanswered)
	})
}

func TestASwitchOnAsksWithWhatItShares(t *testing.T) {
	for name, saved := range map[string]string{
		"a new install": "",
		"a relay that was off": `{"enabled":false,"port":9590,"token":"saved-token","global":{"preset":"read-only","toolOverrides":{}},` +
			`"pluginEnabled":{},"userPresets":{},"connections":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			relay, service, ctx := keysRelayOver(t, saved, nil)
			person := &askedBroker{answer: true}
			relay.broker = person.broker()

			apply(ctx, t, service, enableRelay)

			require.Contains(t, person.questions()[0].Message, "they may be shown the page you have open")
			require.Equal(t, SharingPage, gateSharing(relay))
			require.False(t, service.configView().ContextSharingUnanswered)
		})
	}
	// A relay that the person switches off before they answered, and on again, is a new switch-on.
	t.Run("off and on again before an answer", func(t *testing.T) {
		relay, service, ctx := keysRelayOver(t, savedOn(""), nil)
		relay.broker = (&askedBroker{answer: true}).broker()

		require.NoError(t, service.SetEnabled(ctx, false))
		apply(ctx, t, service, enableRelay)

		require.Equal(t, SharingPage, gateSharing(relay))
		require.False(t, service.configView().ContextSharingUnanswered)
	})
}

func TestASavedLevelOfOffIsNothingToAsk(t *testing.T) {
	_, service, _ := keysRelayOver(t, savedOn(`,"context":{"sharing":"off","searchText":false}`), nil)

	require.False(t, service.configView().ContextSharingUnanswered)
}
