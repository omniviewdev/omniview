package update

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	pluginlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	"github.com/omniviewdev/omniview/internal/appstate"
	logssdk "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	networkersdk "github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// The host's sources of active work, each answering only what a restart asks it.
type runningShells struct {
	exec.Controller
	running []terminal.Named
}

func (s *runningShells) RunningTerminals() []terminal.Named { return s.running }

type noLogStreams struct{ pluginlogs.Controller }

func (noLogStreams) ListSessions() ([]*logssdk.LogSession, error) { return nil, nil }

type noForwards struct{ networker.Controller }

func (noForwards) RunningPortForwardSessions() ([]*networkersdk.PortForwardSession, error) {
	return nil, nil
}

// A restart names every running terminal before it ends it. One that was opened in the place of a listed one was named to nobody, so the yes
// does not cover it, though there are no more of them than before.
func TestARestartNamesTheRunningTerminalsAndAsksAgainForAnotherOne(t *testing.T) {
	operations, err := activity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, operations.Shutdown()) })
	s, _, _ := newCachedTestService(t)
	shells := &runningShells{Controller: nil, running: []terminal.Named{{ID: "a", Name: "zsh"}}}
	s.listActiveWork = ActiveWorkLister(shells, noLogStreams{Controller: nil}, noForwards{Controller: nil}, operations,
		actions.NewEndings(actions.New(nil, nil), nil), false)
	s.restartApp = func(context.Context) error { require.Fail(t, "the app restarted"); return nil }

	var named []string
	for _, work := range s.ActiveWork() {
		named = append(named, work.Description)
	}
	require.Equal(t, []string{"Terminal: zsh"}, named)

	shells.running = []terminal.Named{{ID: "b", Name: "zsh"}}
	require.ErrorIs(t, s.Restart(true), errActiveWorkBlocksRestart)
}

// The restart for an update asks of the same terminals as the quit: on macOS none for a shell at its prompt.
func TestARestartAsksOfAShellAtItsPromptOnlyWhereAQuitDoes(t *testing.T) {
	operations, err := activity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, operations.Shutdown()) })
	shells := &runningShells{Controller: nil, running: []terminal.Named{
		{ID: "a", Name: "zsh", AtPrompt: true},
		{ID: "b", Name: "zsh (running top)"},
	}}
	for onlyRunning, want := range map[bool][]string{
		true:  {"Terminal: zsh (running top)"},
		false: {"Terminal: zsh", "Terminal: zsh (running top)"},
	} {
		var named []string
		for _, work := range ActiveWorkLister(shells, noLogStreams{Controller: nil}, noForwards{Controller: nil}, operations,
			actions.NewEndings(actions.New(nil, nil), nil), onlyRunning)() {
			named = append(named, work.Description)
		}
		require.Equal(t, want, named, "onlyRunning %v", onlyRunning)
	}
}
