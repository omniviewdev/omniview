package instance

import (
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
