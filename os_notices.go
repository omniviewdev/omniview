package main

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

// systemNoticesSetting is the switch, as a commit names it.
const systemNoticesSetting = "notifications." + coresettings.SettingSystemNotifications

const (
	// arrival is how long the system may take to bring the application to the front after a press.
	arrival     = time.Second
	arriveCheck = 20 * time.Millisecond
)

var (
	errNoticesOff = apperror.Forbidden("Notifications are off", "Notifications are off for Omniview in System Settings.")
	errNoNotices  = apperror.Forbidden("No notifications", "This build has no notifications.")
)

// osNoticesHost is what the notifications of the system need of the application.
type osNoticesHost struct {
	runs *activity.Service
	// isOn reads the person's switch, and turnOff turns it off.
	isOn    func() bool
	turnOff func() error
	place   func(plugin, connection string) string
	// question brings an open question to the front, by its id. It is nil where the build has none.
	question func(id string) (shown, another bool)
	// windowOf is the name of the window that a run opens in, see [workspaceOf]. focus brings a window to the front.
	windowOf func(run string) string
	focus    func(name string) error
	tell     func(event string)
}

// osNotices tells of runs through the system. A nil one is that of a build without them.
type osNotices struct {
	host    osNoticesHost
	center  osnotice.Center
	notices *osnotice.Notices
	// ready is closed once there are windows: what started the application may have been a press.
	ready chan struct{}
	// ending is closed as the application ends: a press leads nowhere then.
	ending chan struct{}
	once   sync.Once
}

// newOSNotices shows nothing before the person turned the switch on, and asks for nothing.
func newOSNotices(newCenter func(pressed func(id string)) osnotice.Center, host osNoticesHost) *osNotices {
	o := &osNotices{host: host, center: nil, notices: nil, ready: make(chan struct{}), ending: make(chan struct{}), once: sync.Once{}}
	o.center = newCenter(o.press)
	if o.center == nil {
		return nil
	}
	o.center.Clear()
	o.notices = osnotice.New(o.center, osnotice.Host{Runs: host.runs, On: host.isOn, Front: o.center.Front, Place: host.place})
	host.runs.OnRunsChange(o.notices.Changed)
	// The person changes the permission in another application, and comes back from it.
	o.center.Watch(func() {
		o.notices.Changed()
		go o.check()
	})
	go o.check()
	return o
}

// check reads the permission. Without it the switch would say what is not so.
func (o *osNotices) check() {
	if !o.host.isOn() {
		return
	}
	allowed, err := o.center.Check()
	if err != nil {
		return
	}
	if !allowed {
		if err = o.host.turnOff(); err != nil {
			slog.Warn("The switch of the notifications could not be turned off", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		}
	}
	o.notices.Changed()
}

// before asks the system for the permission as the person turns the switch on, and at no other time.
func (o *osNotices) before(next func(context.Context, map[string]any) error) func(context.Context, map[string]any) error {
	return func(ctx context.Context, values map[string]any) error {
		if err := next(ctx, maps.Clone(values)); err != nil {
			return err
		}
		if values[systemNoticesSetting] != true {
			return nil
		}
		if o == nil {
			return errNoNotices
		}
		if o.host.isOn() {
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

func (o *osNotices) changed() {
	if o != nil {
		o.notices.Changed()
	}
}

func (o *osNotices) windowsReady() {
	if o != nil {
		close(o.ready)
	}
}

func (o *osNotices) close() {
	if o != nil {
		o.once.Do(func() { close(o.ending) })
		o.notices.Close()
	}
}

// workspaceOf is the window that a person started a run in, if it is there and shows runs, or the main one.
func workspaceOf(starter string, windows []window.Info) string {
	for _, info := range windows {
		if info.Name == starter && info.Kind == window.KindWorkspace {
			return starter
		}
	}
	return window.MainWindowName
}

// arrive waits for the application to be in front. The system tells of a press before it brings the application there, and would take the front
// from the window of a question, which is a process of its own.
func (o *osNotices) arrive() {
	for until := time.Now().Add(arrival); !o.center.Front() && time.Now().Before(until); {
		select {
		case <-o.ending:
			return
		case <-time.After(arriveCheck):
		}
	}
}

func (o *osNotices) ends() bool {
	select {
	case <-o.ending:
		return true
	default:
		return false
	}
}

// showQuestion brings the question of a run to the front, if it is the one that is asked now.
func (o *osNotices) showQuestion(run string) bool {
	question := o.host.runs.QuestionOf(run)
	if question == "" || o.host.question == nil {
		return false
	}
	o.arrive()
	if o.ends() {
		return false
	}
	shown, _ := o.host.question(question)
	return shown
}

// press leads to what a notice was of, and does nothing else.
func (o *osNotices) press(id string) {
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
	name := o.host.windowOf(run)
	o.host.runs.AskToOpen(name, run)
	if err := o.host.focus(name); err != nil {
		slog.Warn("The window of a run could not be shown", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
	}
	o.host.tell(openedEvent)
}
