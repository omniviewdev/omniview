package hostruntime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/instance"
)

// A copy that fails must not leave a channel that never starts: without it the channel starts, and the other one keeps its data.
func TestStartingWithoutACopyThatFailed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	source, target := filepath.Join(home, ".omniview"), filepath.Join(home, ".omniview-nightly")
	if err := os.MkdirAll(filepath.Join(source, "plugins", "gadget", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A directory that no copy can list stands for any read that fails.
	locked := filepath.Join(source, "plugins", "gadget", "data", "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("this user reads every directory")
	}
	if err := instance.WriteSwitchSeed(target, source); err != nil {
		t.Fatal(err)
	}
	failed := instance.ApplySwitchSeed(target, nil)
	if failed == nil {
		t.Fatal("the copy did not fail")
	}
	title, message := SwitchCopyQuestion("Omniview (nightly)", failed)
	if !strings.Contains(title, "Omniview (nightly)") || !strings.Contains(message, "permission denied") {
		t.Fatalf("the question does not say what failed: %q, %q", title, message)
	}
	released, launched := false, false
	startErr := StartWithoutCopy(target, func() error { released = true; return nil }, func() error { launched = released; return nil })
	if startErr != nil || !launched {
		t.Fatalf("started again after the profile was let go: %v, %v", launched, startErr)
	}
	if err := instance.ApplySwitchSeed(target, nil); err != nil {
		t.Fatalf("the next start still fails: %v", err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("the channel holds %v of the copy: %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(source, "plugins", "gadget")); err != nil {
		t.Fatalf("the source lost data: %v", err)
	}
}

func TestTheQuestionNamesAnOpenApp(t *testing.T) {
	_, message := SwitchCopyQuestion("Omniview (nightly)", errors.Join(instance.ErrSwitchSourceInUse))
	if !strings.Contains(message, "is open. Quit it") {
		t.Fatalf("no way out is named: %q", message)
	}
}

// The person is told why the app did not come back; a start that failed is not a success.
func TestStartingWithoutTheCopyReportsAStartThatFailed(t *testing.T) {
	notStarted := errors.New("no such program")
	err := StartWithoutCopy(t.TempDir(), func() error { return nil }, func() error { return notStarted })
	if !errors.Is(err, notStarted) {
		t.Fatalf("a failed start is answered with %v", err)
	}
}

func TestEveryWayOutOfTheFailedStartDialogQuits(t *testing.T) {
	quits := 0
	told := notStartedDialog(new(application.MessageDialog), "Omniview (nightly)", errors.New("disk full"), func() { quits++ })
	if len(told.Buttons) != 1 {
		t.Fatalf("%d buttons", len(told.Buttons))
	}
	// Windows looks the pressed button up by "OK", Enter takes the default one, and closing takes the cancel one.
	button := told.Buttons[0]
	if button.Label != "OK" || !button.IsDefault || !button.IsCancel {
		t.Fatalf("button %q, default %v, cancel %v", button.Label, button.IsDefault, button.IsCancel)
	}
	button.Callback()
	if quits != 1 {
		t.Fatalf("quit %d times", quits)
	}
	if !strings.Contains(told.Message, "disk full") {
		t.Fatalf("no reason is given: %q", told.Message)
	}
}
