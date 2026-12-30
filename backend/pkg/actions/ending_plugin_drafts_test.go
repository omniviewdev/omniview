package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// pluginDrafts is one tab of the plugin "kube" and one of "helm" with unsaved changes.
func pluginDrafts(e *Endings) *windows {
	w := &windows{drafts: []Draft{{Key: "main/1", Title: "web", Plugin: "kube"}, {Key: "main/2", Title: "chart", Plugin: "helm"}}}
	e.Unsaved = w.unsaved
	return w
}

// The pages of a plugin are dropped with their drafts when its process ends, however it is ended.
func TestEveryEndOfAPluginAsksAboutItsUnsavedChanges(t *testing.T) {
	for verb, do := range map[string]string{
		"Update plugin": "update", "Disable plugin": "disable", "Uninstall plugin": "uninstall", "Reload plugin": "reload", "Unlink plugin": "unlink",
	} {
		t.Run(do, func(t *testing.T) {
			f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
			window := newEndWindow()
			endings := NewEndings(f.hub, window)
			pluginDrafts(endings)
			done := make(chan error, 1)
			go func() {
				release, err := endings.PreparePlugin(t.Context(), "kube", verb, do)
				if release != nil {
					release()
				}
				done <- err
			}()

			select {
			case question := <-window.shown:
				require.Equal(t, verb+" “kube” and discard the changes in “web”?", question.Title)
				require.Equal(t, "Discard and "+do, question.Label)
				require.True(t, question.Unsaved)
			case err := <-done:
				t.Fatalf("the plugin ended with a draft that no question named: %v", err)
			}
			window.answer <- false
			require.Error(t, receiveConsentTest(t, done))
		})
	}
}

// An end of one connection drops no page, and the end of a plugin without drafts asks about no one else's.
func TestOnlyTheDraftsThatAnEndDropsAreAskedAbout(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	pluginDrafts(endings)

	release, _, err := endings.PrepareConnection(t.Context(), "kube", "north", "Disconnect", "disconnect")
	require.NoError(t, err)
	release()
	release, err = endings.PreparePlugin(t.Context(), "argo", "Reload plugin", "reload")
	require.NoError(t, err)
	release()
	require.Empty(t, window.shown)
}

func TestAnAutomaticUpdateWaitsForUnsavedChanges(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	endings := NewEndings(f.hub, newEndWindow())
	held := pluginDrafts(endings)

	release, operations, tabs, _, changed := endings.EndPluginIdle("kube")
	require.Nil(t, release, "an update that nobody asked for dropped a draft")
	require.Equal(t, [2]int{0, 1}, [2]int{operations, tabs}, "what it waits for is said for what it is")

	held.hold()
	endings.LossesChanged()
	receiveConsentTest(t, changed)
	release, operations, tabs, _, _ = endings.EndPluginIdle("kube")
	require.NotNil(t, release)
	require.Zero(t, operations+tabs)
	release()
}

// Nor does it end a terminal or a port forward of the plugin: it waits, says for what, and is told when that ended.
func TestAnAutomaticUpdateWaitsForTerminalsAndPortForwards(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	endings, ends := NewEndings(f.hub, newEndWindow()), &countedEnds{}
	endings.AlsoEnds = func(plugin, connection string) AlsoEnds {
		require.Equal(t, [2]string{"kube", ""}, [2]string{plugin, connection})
		return ends.now(plugin, connection)
	}
	ends.terminals.Store(1)
	ends.forwards.Store(2)

	release, operations, tabs, also, changed := endings.EndPluginIdle("kube")
	require.Nil(t, release, "an update that nobody asked for ended a terminal")
	require.Zero(t, operations+tabs)
	require.Equal(t, "1 terminal, 2 port forwards", also)
	require.Empty(t, f.hub.runs.ending, "nothing is held while it waits")

	ends.terminals.Store(0)
	ends.forwards.Store(0)
	endings.LossesChanged()
	receiveConsentTest(t, changed)
	release, _, _, also, _ = endings.EndPluginIdle("kube")
	require.NotNil(t, release)
	require.Empty(t, also)
	release()
}

// A terminal that opens just as the plugin is taken for idle is counted once nothing more can open: the update waits for it.
func TestATerminalThatOpensAsAnUpdateBeginsIsNotEnded(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	endings := NewEndings(f.hub, newEndWindow())
	opened := false
	endings.AlsoEnds = func(string, string) AlsoEnds {
		if endings.Refuses("kube", "north") == nil {
			opened = true // It was let through before the hold, and is there after it.
			return nil
		}
		return AlsoEnds{{Noun: "terminal", Count: map[bool]int{false: 0, true: 1}[opened]}}
	}

	release, _, _, also, _ := endings.EndPluginIdle("kube")

	require.Nil(t, release)
	require.Equal(t, "1 terminal", also)
	require.NoError(t, endings.Refuses("kube", "north"), "the hold is gone while it waits")
}

func TestThePluginsOperationsAndDraftsAreOneQuestion(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	plugin := endings.Running(EndScope{PluginID: "", ConnectionID: ""})[0].run.plugin
	endings.Unsaved = func() []Draft { return []Draft{{Key: "main/1", Title: "web", Plugin: plugin}} }
	done := prepareEnd(t, endings, Ending{Scope: EndScope{PluginID: plugin, ConnectionID: ""}, Verb: "Update plugin", Do: "update", Certain: false}, nil)

	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Update plugin “"+plugin+"”, stop 1 running activity and discard the changes in “web”?", question.Title)
	require.Equal(t, "Stop, discard and update", question.Label)
	require.Len(t, question.Operations, 1)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
	require.Empty(t, window.shown)
}

func TestAYesIsToldOfTheDraftsThatItWasAskedAboutAndANoOfNone(t *testing.T) {
	for _, yes := range []bool{true, false} {
		f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
		window := newEndWindow()
		endings := NewEndings(f.hub, window)
		pluginDrafts(endings)
		var agreed []Draft
		endings.Agreed = func(drafts []Draft) { agreed = append(agreed, drafts...) }
		done := make(chan error, 1)
		go func() {
			release, err := endings.PreparePlugin(t.Context(), "kube", "Reload plugin", "reload")
			if release != nil {
				release()
			}
			done <- err
		}()

		receiveConsentTest(t, window.shown)
		require.Empty(t, agreed)
		window.answer <- yes
		err := receiveConsentTest(t, done)
		if !yes {
			require.Error(t, err)
			require.Empty(t, agreed)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, []Draft{{Key: "main/1", Title: "web", Plugin: "kube", Owner: ""}}, agreed)
	}
}

// A form of one plugin on a page of another goes with either of them.
func TestAFormOnAnotherPluginsPageIsAskedAboutWhenEitherEnds(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	endings := NewEndings(f.hub, newEndWindow())
	endings.Unsaved = func() []Draft {
		return []Draft{{Key: "main/held:1", Title: "New label", Plugin: "peer", Owner: "kube"}}
	}

	for _, plugin := range []string{"peer", "kube"} {
		release, operations, tabs, _, _ := endings.EndPluginIdle(plugin)
		require.Nil(t, release, plugin)
		require.Equal(t, [2]int{0, 1}, [2]int{operations, tabs}, plugin)
	}
	release, _, _, _, _ := endings.EndPluginIdle("another")
	require.NotNil(t, release)
	release()
}

// Text that a window keeps for a plugin is there again when the plugin runs again: only an end after which it does not asks about it.
func TestKeptTextIsAskedAboutOnlyWhenItsPluginDoesNotRunAgain(t *testing.T) {
	for do, asks := range map[string]bool{"update": false, "reload": false, "link": false, "disable": true, "uninstall": true, "unlink": true} {
		t.Run(do, func(t *testing.T) {
			e := NewEndings(newTrackedStopFixture(t, sdkaction.CancellationStop, true).hub, newEndWindow())
			e.Unsaved = func() []Draft { return []Draft{{Key: "main/held:1", Title: "New label", Plugin: "kube", Kept: true}} }
			release, _, tabs, _, _ := e.EndPluginIdle("kube")
			require.NotNil(t, release, "an automatic update waits for no kept text")
			require.Zero(t, tabs)
			release()

			scope := EndScope{PluginID: "kube", Removes: do == "disable" || do == "uninstall" || do == "unlink"}
			require.Equal(t, asks, len(e.drafts(scope)) == 1)
		})
	}
}

// Another plugin's page that loads again leaves what a plugin's load holds for it: only an end that takes the page's plugin away drops it.
func TestAPageThatLoadsAgainAsksNothingAboutWhatAnotherPluginHoldsOnIt(t *testing.T) {
	for do, asks := range map[string]bool{"reload": false, "update": false, "disable": true, "uninstall": true} {
		t.Run(do, func(t *testing.T) {
			e := NewEndings(newTrackedStopFixture(t, sdkaction.CancellationStop, true).hub, newEndWindow())
			e.Unsaved = func() []Draft {
				return []Draft{{Key: "main/held:1", Title: "New label", Plugin: "peer", Owner: "kube", Stays: true}}
			}
			removes := do == "disable" || do == "uninstall"
			require.Equal(t, asks, len(e.drafts(EndScope{PluginID: "kube", Removes: removes})) == 1)
			require.Len(t, e.drafts(EndScope{PluginID: "peer", Removes: removes}), 1, "its own load takes it")
		})
	}
}
