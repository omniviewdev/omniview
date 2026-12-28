package actions

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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

// The dialog of an uninstall names the terminals, and its yes covers those once: more by then, or an uninstall that no dialog named them for, such
// as another try, is asked about.
func TestAnUninstallAsksWhatItsDialogDidNotName(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = ends.now
	uninstall := func() <-chan endResult {
		done := make(chan endResult, 1)
		go func() {
			release, err := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Uninstall plugin", "uninstall")
			done <- endResult{release, err}
		}()
		return done
	}
	asks := func(also string) {
		t.Helper()
		done := uninstall()
		require.Equal(t, also, receiveConsentTest(t, window.shown).AlsoEnds)
		window.answer <- false
		require.Error(t, receiveConsentTest(t, done).err)
	}
	ends.terminals.Store(1)

	require.Equal(t, "1 terminal", endings.NameForUninstall(pipelineGuardPlugin).String())
	result := receiveConsentTest(t, uninstall())
	require.NoError(t, result.err)
	result.release()
	require.Empty(t, window.shown)

	asks("1 terminal")

	endings.NameForUninstall(pipelineGuardPlugin)
	ends.terminals.Store(2)
	asks("2 terminals")
}

// A build that has no window to ask in, as the server is, reloads a plugin over its terminals as it does over its operations, and says so.
func TestAReloadWithNoWindowToAskInGoesOnOverTheTerminals(t *testing.T) {
	f := newTrackedStopFixture(t, "", true)
	endings := NewEndings(f.hub, nil)
	endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }
	var said []string
	endings.Warn = func(message string) { said = append(said, message) }

	release, err := endings.PreparePlugin(invocation.ByPerson(t.Context()), pipelineGuardPlugin, "Reload plugin", "reload")

	require.NoError(t, err)
	release()
	require.Equal(t, []string{"no window could ask about what else ends: 1 terminal"}, said)
}

// Nor does it wait again and again for an operation that does not stop, with a terminal beside it that nobody could be asked about.
func TestAnEndThatNobodyIsAskedAboutWaitsOnceForWhatDoesNotStop(t *testing.T) {
	for name, tt := range map[string]struct {
		window EndWindow
		ending Ending
	}{
		"a plugin, in a build with no window": {nil, Ending{Scope: EndScope{PluginID: pipelineGuardPlugin}, Verb: "Reload plugin", Do: "reload"}},
		"a quit, with a window that fails":    {&endWindow{broken: context.DeadlineExceeded}, quitting()},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := startEndRun(t, sdkaction.CancellationStop) // It takes no notice of its stop.
				endings := NewEndings(f.hub, tt.window)
				endings.AlsoEnds = func(string, string) AlsoEnds {
					return AlsoEnds{{Noun: "terminal", Count: 1}}
				}
				var said []string
				endings.Warn = func(message string) { said = append(said, message) }

				done := prepareEnd(t, endings, tt.ending, nil)

				result := receiveConsentTest(t, done)
				require.NoError(t, result.err)
				result.release()
				require.Equal(t, []string{"no window could ask about what else ends: 1 terminal"}, said)
				close(f.finish)
				synctest.Wait()
			})
		})
	}
}

// A reload is what a person does about a plugin that hangs, so it is not refused because its question cannot be shown. A disable is no cure.
func TestAReloadWhoseQuestionCannotBeShownGoesOnOverTheTerminals(t *testing.T) {
	for do, goes := range map[string]bool{"reload": true, "restart": true, "disable": false, "update": false} {
		f := newTrackedStopFixture(t, "", true)
		endings := NewEndings(f.hub, &endWindow{broken: context.DeadlineExceeded})
		endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }
		var said []string
		endings.Warn = func(message string) { said = append(said, message) }

		release, err := endings.PreparePlugin(invocation.ByPerson(t.Context()), pipelineGuardPlugin, "Plugin", do)

		if !goes {
			require.Error(t, err, do)
			continue
		}
		require.NoError(t, err, do)
		release()
		require.Equal(t, []string{"no window could ask about what else ends: 1 terminal"}, said, do)
	}
}

// An agent, an automation or a developer tool ends nobody's terminals where nobody can be asked: it is told what would have ended. Where nothing
// but the plugin ends, it needs no question.
func TestWhatNoPersonAskedForEndsNoTerminalUnasked(t *testing.T) {
	for name, window := range map[string]EndWindow{"no window": nil, "a window that fails": &endWindow{broken: context.DeadlineExceeded}} {
		for _, do := range []string{"reload", "restart", "rebuild", "stop"} {
			for _, running := range []bool{false, true} {
				var hub *Hub
				if running {
					hub = startEndRun(t, sdkaction.CancellationStop).hub
				} else {
					hub = newTrackedStopFixture(t, "", true).hub
				}
				endings, ends := NewEndings(hub, window), &countedEnds{}
				endings.AlsoEnds = ends.now
				ends.terminals.Store(1)

				_, err := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Plugin", do)

				require.Equal(t, apperror.CodeConfirmationUnavailable, endCode(t, err), "%s, %s, an operation runs: %v", name, do, running)
				if window == nil || !running {
					require.ErrorContains(t, err, "1 terminal", "%s, %s", name, do)
				}
				require.Empty(t, hub.runs.ending, "nothing is held after a refusal")

				if !running {
					ends.terminals.Store(0)
					release, idleErr := endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Plugin", do)
					require.NoError(t, idleErr)
					release()
				}
			}
		}
	}
}

// The answer of an uninstall's dialog is for the press that follows. One that was cancelled a while ago is no yes to another try.
func TestTheAnswerOfAnUninstallsDialogDoesNotLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		endings := NewEndings(newTrackedStopFixture(t, "", true).hub, &endWindow{broken: context.DeadlineExceeded})
		endings.AlsoEnds = func(string, string) AlsoEnds { return AlsoEnds{{Noun: "terminal", Count: 1}} }
		uninstall := func() error {
			release, err := endings.PreparePlugin(invocation.ByPerson(t.Context()), pipelineGuardPlugin, "Uninstall plugin", "uninstall")
			if err == nil {
				release()
			}
			return err
		}

		endings.NameForUninstall(pipelineGuardPlugin)
		time.Sleep(uninstallAnswerLife)
		require.NoError(t, uninstall())

		endings.NameForUninstall(pipelineGuardPlugin)
		time.Sleep(uninstallAnswerLife + time.Second)
		require.Error(t, uninstall())
	})
}
