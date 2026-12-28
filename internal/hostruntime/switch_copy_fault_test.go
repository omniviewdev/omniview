package hostruntime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	failed := instance.ApplySwitchSeed(target)
	if failed == nil {
		t.Fatal("the copy did not fail")
	}
	title, message := SwitchCopyQuestion("Omniview (nightly)", failed)
	if !strings.Contains(title, "Omniview (nightly)") || !strings.Contains(message, "permission denied") {
		t.Fatalf("the question does not say what failed: %q, %q", title, message)
	}
	released, launched := false, false
	code := StartWithoutCopy(target, func() error { released = true; return nil }, func() { launched = released })
	if code != 0 || !launched {
		t.Fatalf("exit %d, started again after the profile was let go: %v", code, launched)
	}
	if err := instance.ApplySwitchSeed(target); err != nil {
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
