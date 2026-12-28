package instance

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A copy that stopped after some entries were put in place leaves none of them behind when it is given up, and nothing else goes.
func TestDropSwitchCopyRemovesWhatWasInstalled(t *testing.T) {
	root := t.TempDir()
	staging := filepath.Join(root, switchStagingDir)
	for path, data := range map[string]string{
		filepath.Join(root, SwitchSeedFile):                     `{}`,
		filepath.Join(root, "plugin_state.json"):                "installed",
		filepath.Join(root, "plugins", "gadget", "plugin.yaml"): "installed",
		filepath.Join(root, "own.txt"):                          "not from the copy",
		filepath.Join(staging, "activities.json"):               "still staged",
		filepath.Join(root, "activities.json"):                  "in the way of the staged one",
		filepath.Join(staging, switchStagingEntries):            `["plugin_state.json","plugins","activities.json","own.txt",".."]`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A directory keeps the mode it was copied with.
	if err := os.Chmod(filepath.Join(root, "plugins", "gadget"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := DropSwitchCopy(root); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	left := []string{}
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if len(left) != 2 || left[0] != "activities.json" || left[1] != "own.txt" {
		t.Fatalf("left in the channel: %v", left)
	}
}

// A copy that failed and was quit leaves its staging beside the request. The channel has no data of its own, and a later "no" takes all of it back.
func TestAFailedCopyIsStillAPendingRequest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	source, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
	if err := WriteSwitchSeed(target, source); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(target, switchStagingDir)
	for path, data := range map[string]string{
		filepath.Join(staging, "activities.json"):    "still staged",
		filepath.Join(staging, switchStagingEntries): `["plugin_state.json","activities.json"]`,
		filepath.Join(target, "plugin_state.json"):   "installed",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := SwitchCopyPending(target)
	if err != nil || !pending {
		t.Fatalf("an unfinished copy counts as the channel's data: %v %v", pending, err)
	}
	release, err := LockSwitchProfile(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()
	if err := DiscardPendingSwitchCopy(target, source); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the request or its copy is still there: %v", err)
	}
}

// A power loss can cut off the list of what was staged; the channel must still be able to start without the copy.
func TestDropSwitchCopyWithADamagedList(t *testing.T) {
	for name, damaged := range map[string]string{"empty": "", "cut off": `["plugin_sta`} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, switchStagingDir), 0o700); err != nil {
				t.Fatal(err)
			}
			for path, data := range map[string]string{SwitchSeedFile: `{}`, filepath.Join(switchStagingDir, switchStagingEntries): damaged} {
				if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := DropSwitchCopy(root); err != nil {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Fatalf("left in the channel: %v %v", entries, err)
			}
		})
	}
}
