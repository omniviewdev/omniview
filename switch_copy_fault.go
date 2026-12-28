package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/instance"
)

// switchCopyQuestion is what a person is told of a copy for a channel switch that failed, before the channel starts without it.
func switchCopyQuestion(name string, failed error) (string, string) {
	reason := failed.Error()
	if errors.Is(failed, instance.ErrSwitchSourceInUse) {
		reason = "The Omniview app whose data is to be copied is open. Quit it, then open this one again."
	}
	return "Could not copy your data to " + name,
		reason + "\n\nWithout the copy, " + name + " starts without the other channel's data, which stays on this computer."
}

// startWithoutCopy gives up the copy that failed for the state root and starts the app anew, which release lets take the profile. It returns the
// exit code of this start.
func startWithoutCopy(root string, release func() error, launch func()) int {
	if err := errors.Join(instance.DropSwitchCopy(root), release()); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: start without the profile copy: %v\n", err)
		return 1
	}
	launch()
	return 0
}

// offerStartWithoutCopy asks in a native dialog whether to start without the copy that failed, and ends the process with the answer: the app is
// started anew without it, or ends with the copy still asked for. It returns where nobody can be asked: a server has no dialog.
func offerStartWithoutCopy(profile instance.Profile, failed error, release func() error) {
	if application.System.IsServer() {
		return
	}
	app := application.New(application.Options{Name: profile.Descriptor.DisplayName, Icon: icon, Mac: macApplicationOptions(), Linux: application.LinuxOptions{ProgramName: appName}})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		title, message := switchCopyQuestion(profile.Descriptor.DisplayName, failed)
		question := app.Dialog.Question().SetTitle(title).SetMessage(message)
		quit := question.AddButton("Quit").OnClick(func() { os.Exit(1) })
		question.AddButton("Start without the copy").OnClick(func() {
			os.Exit(startWithoutCopy(profile.Descriptor.StateRoot, release, func() {
				launchSelf(os.Environ(), func(err error) {
					fmt.Fprintln(os.Stderr, "could not start again:", telemetryutil.ErrorClass(err))
				})
			}))
		})
		question.SetDefaultButton(quit).SetCancelButton(quit).Show()
	})
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot ask about the profile copy: %v\n", err)
	}
}
