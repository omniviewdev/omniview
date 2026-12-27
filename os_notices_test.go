package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/osnotice"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// aCenter is the notifications of a system that no person sees.
type aCenter struct {
	mu                      sync.Mutex
	allowed, answers, front bool
	asked, cleared          int
	refuses                 error
	err                     error
	pressed                 func(string)
	watch                   func()
}

func (c *aCenter) with(do func())             { c.mu.Lock(); defer c.mu.Unlock(); do() }
func (c *aCenter) Allowed() bool              { c.mu.Lock(); defer c.mu.Unlock(); return c.allowed }
func (c *aCenter) Show(osnotice.Notice) error { return nil }
func (c *aCenter) Remove(string)              {}
func (c *aCenter) Check() (bool, error)       { c.mu.Lock(); defer c.mu.Unlock(); return c.allowed, c.err }
func (c *aCenter) Front() bool                { c.mu.Lock(); defer c.mu.Unlock(); return c.front }
func (c *aCenter) Ask() (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	if c.refuses != nil {
		return false, c.refuses
	}
	c.allowed = c.answers
	return c.allowed, c.err
}
func (c *aCenter) Watch(changed func()) { c.watch = changed }
func (c *aCenter) Clear()               { c.cleared++ }

type aDesk struct {
	center  *aCenter
	notices *osNotices
	runs    *activity.Service

	mu       sync.Mutex
	on       bool
	did      []string
	question string
	window   string
}

func (d *aDesk) add(what string) { d.mu.Lock(); defer d.mu.Unlock(); d.did = append(d.did, what) }
func (d *aDesk) isOn() bool      { d.mu.Lock(); defer d.mu.Unlock(); return d.on }
func (d *aDesk) set(on bool)     { d.mu.Lock(); defer d.mu.Unlock(); d.on = on }

// commit is what the settings do with a switch that a person turned.
func (d *aDesk) commit(next func(context.Context, map[string]any) error, on bool) error {
	err := d.notices.before(next)(context.Background(), map[string]any{systemNoticesSetting: on})
	if err == nil {
		d.set(on)
	}
	return err
}

func none(context.Context, map[string]any) error { return nil }

func atDesk(t *testing.T, on, allowed bool, test func(t *testing.T, d *aDesk)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		state, err := appstate.New(appstate.WithRoot(t.TempDir()))
		require.NoError(t, err)
		runs, err := activity.NewService(state.RootDir(), nil)
		require.NoError(t, err)
		d := &aDesk{center: &aCenter{allowed: allowed}, runs: runs, on: on, window: window.MainWindowName}
		d.notices = newOSNotices(func(pressed func(string)) osnotice.Center { d.center.pressed = pressed; return d.center }, osNoticesHost{
			runs: runs, isOn: d.isOn, turnOff: func() error { d.set(false); return nil },
			place:    func(string, string) string { return "" },
			question: func(id string) (bool, bool) { d.add("question " + id); return id == d.question, false },
			windowOf: func(string) string { return d.window },
			focus:    func(name string) error { d.add("focus " + name); return nil },
			tell:     func(event string) { d.add(event) },
		})
		defer func() { d.notices.close(); require.NoError(t, runs.Shutdown()) }()
		synctest.Wait()
		test(t, d)
	})
}

func TestThePermissionIsAskedByThePressOfTheSwitchAlone(t *testing.T) {
	atDesk(t, false, false, func(t *testing.T, d *aDesk) {
		d.center.watch()
		d.notices.changed()
		synctest.Wait()
		require.NoError(t, d.notices.before(none)(t.Context(), map[string]any{"notifications.toastDuration": 5}))
		require.NoError(t, d.commit(none, false))
		require.Zero(t, d.center.asked)

		refused := errors.New("the person said no to something else")
		require.ErrorIs(t, d.commit(func(context.Context, map[string]any) error { return refused }, true), refused)
		require.Zero(t, d.center.asked)

		require.ErrorIs(t, d.commit(none, true), errNoticesOff)
		require.False(t, d.isOn())
		d.center.answers = true
		require.NoError(t, d.commit(none, true))
		require.True(t, d.isOn())
		require.Equal(t, 2, d.center.asked)
		require.NoError(t, d.commit(none, true))
		require.Equal(t, 2, d.center.asked, "it is on")
	})
}

// After an earlier no the system may answer with an error of its own words.
func TestAnErrorAfterAnEarlierNoIsThatNo(t *testing.T) {
	atDesk(t, false, false, func(t *testing.T, d *aDesk) {
		d.center.refuses = errors.New("notifications are not allowed for this application")
		require.ErrorIs(t, d.commit(none, true), errNoticesOff)
		d.center.with(func() { d.center.err = errors.New("no answer") })
		require.ErrorIs(t, d.commit(none, true), d.center.refuses, "it is not known")
	})
}

func TestTheRunOfAWindowThatHasNoRunsOpensInTheMainOne(t *testing.T) {
	kinds := []window.Info{{Name: "main", Kind: window.KindWorkspace}, {Name: "second", Kind: window.KindWorkspace}, {Name: window.SettingsWindowName, Kind: window.KindSettings}}
	require.Equal(t, "second", workspaceOf("second", kinds))
	for _, name := range []string{window.SettingsWindowName, "closed", ""} {
		require.Equal(t, window.MainWindowName, workspaceOf(name, kinds))
	}
}

func TestTheSwitchIsOffWhereTheSystemSaysNo(t *testing.T) {
	atDesk(t, true, false, func(t *testing.T, d *aDesk) { require.False(t, d.isOn(), "at the start") })
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		require.True(t, d.isOn())
		require.Equal(t, 1, d.center.cleared, "what an earlier start left")
		d.center.with(func() { d.center.allowed, d.center.err = false, errors.New("no answer") })
		d.center.watch()
		synctest.Wait()
		require.True(t, d.isOn(), "it is not known")
		d.center.with(func() { d.center.err = nil })
		d.center.watch()
		synctest.Wait()
		require.False(t, d.isOn())
	})
}

func TestAPressLeadsToTheRunOnceThereAreWindows(t *testing.T) {
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		go d.center.pressed("run:a")
		synctest.Wait()
		require.Empty(t, d.did, "the press started the application")
		d.notices.windowsReady()
		synctest.Wait()
		require.Equal(t, []string{"focus main", openedEvent}, d.did)

		d.did, d.window = nil, "second"
		d.center.pressed("runs")
		require.Equal(t, []string{"focus second", openedEvent}, d.did)
	})
}

func TestAPressOnAQuestionLeadsToItAndAnswersNothing(t *testing.T) {
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		d.notices.windowsReady()
		require.NoError(t, d.runs.ActivateProducer("native:alpha"))
		run, err := d.runs.BeginOwnedTask("native:alpha", sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: "Work"}}, nil)
		require.NoError(t, err)
		require.NoError(t, d.runs.SetOwnedTaskAsking("native:alpha", run.ID, "q-1", 1))
		d.question = "q-1"
		d.center.pressed("run:" + run.ID + ":asks")
		require.Equal(t, []string{"question q-1"}, d.did)
		require.Equal(t, "q-1", d.runs.QuestionOf(run.ID))

		d.did, d.question = nil, "another"
		d.center.pressed("run:" + run.ID + ":asks")
		require.Equal(t, []string{"question q-1", "focus main", openedEvent}, d.did, "it is not the one that is asked now")
	})
}

// The window of a question is a process of its own. One that asks for the front before the system has brought the application there loses it to the application.
func TestAPressOnAQuestionWaitsForTheApplicationToBeInFront(t *testing.T) {
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		d.notices.windowsReady()
		require.NoError(t, d.runs.ActivateProducer("native:alpha"))
		run, err := d.runs.BeginOwnedTask("native:alpha", sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: "Work"}}, nil)
		require.NoError(t, err)
		require.NoError(t, d.runs.SetOwnedTaskAsking("native:alpha", run.ID, "q-1", 1))
		d.question = "q-1"
		go d.center.pressed("run:" + run.ID + ":asks")
		time.Sleep(arrival / 2)
		synctest.Wait()
		require.Empty(t, d.did)
		d.center.with(func() { d.center.front = true })
		time.Sleep(arrival / 4)
		synctest.Wait()
		require.Equal(t, []string{"question q-1"}, d.did)

		d.center.with(func() { d.center.front = false })
		d.did = nil
		began := time.Now()
		d.center.pressed("run:" + run.ID + ":asks")
		require.Equal(t, []string{"question q-1"}, d.did, "it is shown all the same")
		require.LessOrEqual(t, time.Since(began), arrival+arriveCheck)
	})
}

func TestAPressLeadsNowhereOnceTheApplicationEnds(t *testing.T) {
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		d.notices.windowsReady()
		require.NoError(t, d.runs.ActivateProducer("native:alpha"))
		run, err := d.runs.BeginOwnedTask("native:alpha", sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: "Work"}}, nil)
		require.NoError(t, err)
		require.NoError(t, d.runs.SetOwnedTaskAsking("native:alpha", run.ID, "q-1", 1))
		d.question = "q-1"
		waits := make(chan struct{})
		go func() { d.center.pressed("run:" + run.ID + ":asks"); close(waits) }()
		time.Sleep(arrival / 2)
		began := time.Now()
		d.notices.close()
		<-waits
		require.Less(t, time.Since(began), arrival/4, "it does not wait on")
		d.center.pressed("run:a")
		require.Empty(t, d.did)
	})
	atDesk(t, true, true, func(t *testing.T, d *aDesk) {
		go d.center.pressed("run:a")
		synctest.Wait()
		d.notices.close()
		synctest.Wait()
		d.notices.windowsReady()
		synctest.Wait()
		require.Empty(t, d.did, "it ended before there were windows")
	})
}

func TestABuildWithoutNotificationsHasNone(t *testing.T) {
	var o *osNotices
	o.changed()
	o.windowsReady()
	o.close()
	require.ErrorIs(t, o.before(none)(t.Context(), map[string]any{systemNoticesSetting: true}), errNoNotices)
	require.NoError(t, o.before(none)(t.Context(), map[string]any{systemNoticesSetting: false}))
	require.Nil(t, newOSNotices(func(func(string)) osnotice.Center { return nil }, osNoticesHost{}))
}
