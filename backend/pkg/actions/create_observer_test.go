package actions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// foundAgain is a plugin that answers each look with work that goes on.
type foundAgain struct{ looks chan struct{} }

func (s foundAgain) LookAtRun(context.Context, runs.File) (resourcev2.RunAnswer, error) {
	s.looks <- struct{}{}
	return resourcev2.RunAnswer{Report: new(resourcev2.Going(resourcev2.Handle{}, resourcev2.RunStatus{AgainMS: 3_600_000}))}, nil
}
func (foundAgain) RunNow(context.Context, runs.File, bool) runs.Now { return runs.Now{Up: true} }
func (foundAgain) FindNamed(context.Context, runs.File) (*resourcev2.ResourceReference, error) {
	return nil, nil
}
func (foundAgain) RunWrote(runs.File) {}

// The host has decided to look, and has not begun, when the person presses "Stop checking": nothing may find the run again.
func TestALookThatWasDecidedBeforeStopCheckingDoesNotCount(t *testing.T) {
	files, err := runs.Open(appstate.NewTestService(t).RootDir())
	require.NoError(t, err)
	hub := New(nil, func(string, ActionSnapshot) {})
	source := foundAgain{looks: make(chan struct{}, 8)}
	hub.SetRunSource(source)
	t.Cleanup(hub.FollowRuns(files, nil, nil))
	var f runs.File
	f.Format, f.RunID, f.Press, f.Asked, f.Plugin, f.By, f.Lane, f.Open = 1, resourcev2.NewRunID(), "press-aaaaaaaaaaaaaaaaaaaaaaaa", "asked", "alpha", runs.ByPerson, runs.LaneWrite, true
	f.Began, f.Effect = time.Now().UnixMilli(), string(resourcev2.EffectUnknown)
	f.Head = resourcev2.WriteHead{Route: resourcev2.AccessRoute{Connection: "one"}, RunID: f.RunID, Verb: resourcev2.VerbCreate, Target: resourcev2.TypeActionTarget{Provider: "alpha", Type: "widget"}, Name: "db-1"}
	require.NoError(t, files.Begin(f))
	decided := files.Runs("")
	hub.stopFollowing(f, runs.EndedByPerson)
	hub.startLooks(decided)
	hub.follow.looks.Wait()
	require.Empty(t, source.looks, "no look follows by itself")
	after, _ := files.Run(f.RunID)
	require.False(t, after.Open)
	require.Equal(t, runs.EndedByPerson, after.EndedBy)
	// A person can still ask.
	hub.lookNow(t.Context(), after)
	after, _ = files.Run(f.RunID)
	require.True(t, after.Open)
}
