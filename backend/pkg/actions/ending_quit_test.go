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

// "Restart to update" has asked about the terminals before the host ends anything: its yes is carried, and covers no more than it named.
func TestAnEndAsksNothingThatWasAlreadySaidYesTo(t *testing.T) {
	for now, asked := range map[int]bool{2: false, 3: true} {
		f := newTrackedStopFixture(t, "", true)
		window := newEndWindow()
		endings := NewEndings(f.hub, window)
		endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: now}} }
		done := make(chan error, 1)

		go func() {
			_, err := endings.PrepareNamed(t.Context(), quitting(), AlsoEnds{{Noun: "terminal", Count: 2}})
			done <- err
		}()

		if asked {
			require.Equal(t, "3 terminals", receiveConsentTest(t, window.shown).AlsoEnds)
			window.answer <- true
		}
		require.NoError(t, receiveConsentTest(t, done))
		require.Empty(t, window.shown, "%d terminals", now)
	}
}

// The end of a plugin's process ends its terminals on every connection. A reload that would asks, also with no operation running, and the
// question names the plugin.
func TestAReloadAsksAboutTheTerminalsItEnds(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.PluginName = func(string) string { return "Kube" }
	endings.AlsoEnds = func(plugin, connection string) AlsoEnds {
		assert.Equal(t, []string{pipelineGuardPlugin, ""}, []string{plugin, connection})
		return ends.now(plugin, connection)
	}
	reload := func() <-chan endResult {
		done := make(chan endResult, 1)
		go func() {
			release, err := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Reload plugin", "reload")
			done <- endResult{release, err}
		}()
		return done
	}
	receiveConsentTest(t, reload()).release() // Nothing ends, so nobody is asked.

	ends.terminals.Store(1)
	done := reload()
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, []string{"Reload plugin “Kube”?", "End and reload", "1 terminal"}, []string{question.Title, question.Label, question.AlsoEnds})
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)

	done = reload()
	receiveConsentTest(t, window.shown)
	ends.terminals.Store(2) // Opened while the question was up: the yes was not to it.
	window.answer <- true
	require.Equal(t, "2 terminals", receiveConsentTest(t, window.shown).AlsoEnds)
	window.answer <- true
	result := receiveConsentTest(t, done)
	require.NoError(t, result.err)
	result.release()
}

// The dialog of an uninstall has named the terminals, so with no operation running nothing is asked twice.
func TestAnUninstallAsksNothingThatItsDialogNamed(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }

	release, err := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Uninstall plugin", "uninstall")

	require.NoError(t, err)
	release()
	require.Empty(t, window.shown)
}

// A build that has no window to ask in, as the server is, reloads a plugin over its terminals as it does over its operations, and says so.
func TestAReloadWithNoWindowToAskInGoesOnOverTheTerminals(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	endings := NewEndings(f.hub, nil)
	endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }
	var said []string
	endings.Warn = func(message string) { said = append(said, message) }

	release, err := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Reload plugin", "reload")

	require.NoError(t, err)
	release()
	require.Equal(t, []string{"no window could ask about what ends with a plugin: 1 terminal"}, said)
}
