// Package notices tells of the runs of actions through the notifications of the system.
package notices

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/osnotice"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
)

// openedEvent tells the windows that one of them has a run to open. It does not say which: that window asks.
const openedEvent = "activity/opened"

// Setting is the switch, as a commit names it.
const Setting = "notifications." + coresettings.SettingSystemNotifications

const (
	// arrival is how long the system may take to bring the application to the front after a press.
	arrival     = time.Second
	arriveCheck = 20 * time.Millisecond
)

var (
	errNoticesOff = apperror.Forbidden("Notifications are off", "Notifications are off for Omniview in System Settings.")
	errNoNotices  = apperror.Forbidden("No notifications", "This build has no notifications.")
)

// Host is what the notifications of the system need of the application.
type Host struct {
	Runs *activity.Service
	// IsOn reads the person's switch, and TurnOff turns it off.
	IsOn    func() bool
	TurnOff func() error
	Place   func(plugin, connection string) string
	// Question brings an open question to the front, by its id. It is nil where the build has none.
	Question func(id string) (shown, another bool)
	// WindowOf is the name of the window that a run opens in, see [WorkspaceOf]. Focus brings a window to the front.
	WindowOf func(run string) string
	Focus    func(name string) error
	Tell     func(event string)
}

// System tells of runs through the system. A nil one is that of a build without them.
type System struct {
	host    Host
	center  osnotice.Center
	notices *osnotice.Notices
	// ready is closed once there are windows: what started the application may have been a press.
	ready chan struct{}
	// ending is closed as the application ends: a press leads nowhere then.
	ending chan struct{}
	once   sync.Once
}

// New shows nothing before the person turned the switch on, and asks for nothing.
func New(newCenter func(pressed func(id string)) osnotice.Center, host Host) *System {
	o := &System{host: host, center: nil, notices: nil, ready: make(chan struct{}), ending: make(chan struct{}), once: sync.Once{}}
	o.center = newCenter(o.press)
	if o.center == nil {
		return nil
	}
	o.center.Clear()
	o.notices = osnotice.New(o.center, osnotice.Host{Runs: host.Runs, On: host.IsOn, Front: o.center.Front, Place: host.Place})
	host.Runs.OnRunsChange(o.notices.Changed)
	// The person changes the permission in another application, and comes back from it.
	o.center.Watch(func() {
		o.notices.Changed()
		go o.check()
	})
	go o.check()
	return o
}

// check reads the permission. Without it the switch would say what is not so.
func (o *System) check() {
	if !o.host.IsOn() {
		return
	}
	allowed, err := o.center.Check()
	if err != nil {
		return
	}
	if !allowed {
		if err = o.host.TurnOff(); err != nil {
			slog.Warn("The switch of the notifications could not be turned off", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		}
	}
	o.notices.Changed()
}

// before asks the system for the permission as the person turns the switch on, and at no other time.
func (o *System) Before(next func(context.Context, map[string]any) error) func(context.Context, map[string]any) error {
	return func(ctx context.Context, values map[string]any) error {
		if err := next(ctx, maps.Clone(values)); err != nil {
			return err
		}
		if values[Setting] != true {
			return nil
		}
		if o == nil {
			return errNoNotices
		}
		if o.host.IsOn() {
			return nil
		}
		allowed, err := o.center.Ask()
		if err != nil {
			// It may say so after an earlier no.
			if known, checkErr := o.center.Check(); checkErr != nil || known {
				return err
			}
		}
		if !allowed {
			return errNoticesOff
		}
		return nil
	}
}

func (o *System) Changed() {
	if o != nil {
		o.notices.Changed()
	}
}

func (o *System) WindowsReady() {
	if o != nil {
		close(o.ready)
	}
}

func (o *System) Close() {
	if o != nil {
		o.once.Do(func() { close(o.ending) })
		o.notices.Close()
	}
}

// WorkspaceOf is the window that a person started a run in, if it is there and shows runs, or the main one.
func WorkspaceOf(starter string, windows []window.Info) string {
	for _, info := range windows {
		if info.Name == starter && info.Kind == window.KindWorkspace {
			return starter
		}
	}
	return window.MainWindowName
}

// arrive waits for the application to be in front. The system tells of a press before it brings the application there, and would take the front
// from the window of a question, which is a process of its own.
func (o *System) arrive() {
	for until := time.Now().Add(arrival); !o.center.Front() && time.Now().Before(until); {
		select {
		case <-o.ending:
			return
		case <-time.After(arriveCheck):
		}
	}
}

func (o *System) ends() bool {
	select {
	case <-o.ending:
		return true
	default:
		return false
	}
}

// showQuestion brings the question of a run to the front, if it is the one that is asked now.
func (o *System) showQuestion(run string) bool {
	question := o.host.Runs.QuestionOf(run)
	if question == "" || o.host.Question == nil {
		return false
	}
	o.arrive()
	if o.ends() {
		return false
	}
	shown, _ := o.host.Question(question)
	return shown
}

// press leads to what a notice was of, and does nothing else.
func (o *System) press(id string) {
	select {
	case <-o.ready:
	case <-o.ending:
	}
	if o.ends() {
		return
	}
	run, asks := osnotice.Pressed(id)
	if asks && o.showQuestion(run) || o.ends() {
		return
	}
	name := o.host.WindowOf(run)
	o.host.Runs.AskToOpen(name, run)
	if err := o.host.Focus(name); err != nil {
		slog.Warn("The window of a run could not be shown", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	o.host.Tell(openedEvent)
}
