package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/instance"
)

// helperOfARestart gives this test the environment of the swap helper that a running app of profile starts: the app's own, with what the
// host published for its children, and Wails' word that it is the helper. It runs what the helper runs before the swap.
func helperOfARestart(t *testing.T, profile instance.Profile) func(context.Context) error {
	t.Helper()
	published, err := profile.ChildEnvironment([]string{}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range published {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	return func(context.Context) error {
		t.Setenv(swapHelperVariable, "1")
		leaveProfileInSwapHelper()
		return nil
	}
}

// stableProfile is the profile of a stable app with its state in a new home.
func stableProfile(t *testing.T) instance.Profile {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile, err := instance.Resolve(instance.Options{Channel: "stable", Home: home, StateRoot: filepath.Join(home, ".omniview"), Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(profile.Descriptor.StateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestTheHelperOfAChannelSwitchNamesNothingOfTheOldProfile(t *testing.T) {
	profile := stableProfile(t)
	s := &UpdateService{root: profile.Descriptor.StateRoot, restartApp: helperOfARestart(t, profile)}
	if err := s.startHelper(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	// What the other channel's app inherits from the helper.
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "OMNIVIEW_") {
			continue
		}
		for _, of := range []string{profile.Descriptor.StateRoot, profile.Descriptor.InstanceID, profile.Descriptor.WorkspaceID, profile.Descriptor.Generation} {
			if of != "" && value == of {
				t.Errorf("the helper passes on %s of the channel that is left", key)
			}
		}
	}
}

func TestTheHelperOfAnUpdateKeepsTheProfile(t *testing.T) {
	profile := stableProfile(t)
	root := profile.Descriptor.StateRoot
	s := &UpdateService{root: root, restartApp: helperOfARestart(t, profile)}
	// An earlier switch whose helper never ran left its record.
	if err := os.WriteFile(filepath.Join(root, switchRestartFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.startHelper(context.Background(), "1.1.0"); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("OMNIVIEW_STATE_DIR"); got != root {
		t.Fatalf("the updated app starts on %q, not on %q", got, root)
	}
}

func TestTheRunningAppKeepsItsEnvironmentThroughASwitch(t *testing.T) {
	profile := stableProfile(t)
	root := profile.Descriptor.StateRoot
	helperOfARestart(t, profile)
	t.Setenv(swapHelperVariable, "")
	if err := os.WriteFile(filepath.Join(root, switchRestartFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	leaveProfileInSwapHelper()
	if got := os.Getenv("OMNIVIEW_STATE_DIR"); got != root {
		t.Fatalf("a process that is no helper lost its state root: %q", got)
	}
}

// switchedWithACopy is a stable app that has downloaded nightly with a copy asked for, and nightly's state root.
func switchedWithACopy(t *testing.T) (*UpdateService, string) {
	t.Helper()
	started, _, target := abandonedSwitch(t)
	s := started()
	if err := s.SwitchChannel("nightly", true); err != nil {
		t.Fatal(err)
	}
	return s, target
}

func TestQuitTakesBackTheCopyOfASwitchThatWasNotRestarted(t *testing.T) {
	s, target := switchedWithACopy(t)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the other channel still has the request after the quit: %v", err)
	}
}

func TestQuitKeepsTheCopyOfARestartUnderWay(t *testing.T) {
	for name, afterRestart := range map[string]func(*UpdateService){
		"the quit of the restart":                   func(*UpdateService) {},
		"a quit that was declined, with its helper": (*UpdateService).abandonRestart,
	} {
		t.Run(name, func(t *testing.T) {
			s, target := switchedWithACopy(t)
			s.restartApp = func(context.Context) error { return nil }
			if err := s.Restart(false); err != nil {
				t.Fatal(err)
			}
			afterRestart(s)
			if err := s.ServiceShutdown(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(target, instance.SwitchSeedFile)); err != nil {
				t.Fatalf("the restart lost its copy: %v", err)
			}
		})
	}
}

func TestQuitTakesBackTheCopyAfterARestartThatStartedNoHelper(t *testing.T) {
	s, target := switchedWithACopy(t)
	s.restartApp = func(context.Context) error { return errors.New("no helper") }
	if err := s.Restart(false); err == nil {
		t.Fatal("the restart did not fail")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the other channel still has the request after the quit: %v", err)
	}
}
