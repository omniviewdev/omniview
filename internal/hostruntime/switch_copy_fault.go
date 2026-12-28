package hostruntime

import (
	"errors"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/internal/instance"
)

// SwitchCopyQuestion is what a person is told of a copy for a channel switch that failed, before the channel starts without it.
func SwitchCopyQuestion(name string, failed error) (string, string) {
	reason := failed.Error()
	if errors.Is(failed, instance.ErrSwitchSourceInUse) {
		reason = "The Omniview app whose data is to be copied is open. Quit it, then open this one again."
	}
	return "Could not copy your data to " + name,
		reason + "\n\nWithout the copy, " + name + " starts without the other channel's data, which stays on this computer."
}

// StartWithoutCopy gives up the copy that failed for the state root and starts the app anew, which release lets take the profile.
func StartWithoutCopy(root string, release func() error, launch func() error) error {
	if err := errors.Join(instance.DropSwitchCopy(root), release()); err != nil {
		return fmt.Errorf("the copy could not be given up: %w", err)
	}
	if err := launch(); err != nil {
		return fmt.Errorf("the copy was given up, but the app did not start again. Open it again: %w", err)
	}
	return nil
}

// notStartedDialog makes told say why the app did not start without the copy. Every way out of it must call quit, or a process with no window stays:
// Windows draws a plain "OK" and answers by that name, and closing the dialog on Linux presses the cancel button.
func notStartedDialog(told *application.MessageDialog, name string, why error, quit func()) *application.MessageDialog {
	told.SetTitle("Could not start " + name).SetMessage(why.Error())
	ok := told.AddButton("OK").OnClick(quit)
	return told.SetDefaultButton(ok).SetCancelButton(ok)
}

// AskAboutFailedCopy runs app to show the question in a native dialog, and ends the process with the answer: accept when the person says to start
// without the copy, and 1, with the copy still asked for, otherwise. Why accept failed is said in a second dialog. It returns only where the
// question could not be shown.
func AskAboutFailedCopy(app *application.App, name string, failed error, accept func() error) {
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		title, message := SwitchCopyQuestion(name, failed)
		question := app.Dialog.Question().SetTitle(title).SetMessage(message)
		quit := question.AddButton("Quit").OnClick(func() { os.Exit(1) })
		question.AddButton("Start without the copy").OnClick(func() {
			err := accept()
			if err == nil {
				os.Exit(0)
			}
			fmt.Fprintf(os.Stderr, "fatal: start without the profile copy: %v\n", err)
			notStartedDialog(app.Dialog.Error(), name, err, func() { os.Exit(1) }).Show()
		})
		question.SetDefaultButton(quit).SetCancelButton(quit).Show()
	})
	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: cannot ask about the profile copy: %v\n", err)
	}
}
