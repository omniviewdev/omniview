package devoutputs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrackedPlaceholderChangesRemainTypedConflicts(t *testing.T) {
	for _, change := range []string{"edited", "removed", "unknown-neighbor"} {
		t.Run(change, func(t *testing.T) {
			w, repo := outputFixture(t)
			placeholder := filepath.Join(repo, "dist/.gitkeep")
			switch change {
			case "edited":
				writeOutput(t, placeholder, "user edit")
			case "removed":
				if err := os.Remove(placeholder); err != nil {
					t.Fatal(err)
				}
			case "unknown-neighbor":
				writeOutput(t, filepath.Join(repo, "dist/user.txt"), "private")
			}
			_, err := Prepare(context.Background(), w, repo, Distribution)
			var c *Conflict
			if !errors.As(err, &c) || c.Target != filepath.Join(repo, "dist") || c.Ownership != "unowned" || c.MetadataPath == "" || len(c.ChangedPaths) == 0 {
				t.Fatalf("lost conflict identity: %v", err)
			}
		})
	}
}

func TestPublicationConflictRetainsExactDestinationStageAndBackup(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	stage, err := Prepare(ctx, w, repo, Distribution)
	if err != nil {
		t.Fatal(err)
	}
	writeOutput(t, filepath.Join(stage.Directory, "index.js"), "managed")
	s, _ := newScope(w)
	var backup string
	err = locked(ctx, s, func(j *journal) error {
		entry := j.Entries[stage.key]
		backup = entry.Pending.Backup
		writeOutput(t, filepath.Join(entry.Spec.Target, "private.txt"), "private")
		writeOutput(t, filepath.Join(backup, "foreign.txt"), "foreign")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = Publish(ctx, stage)
	var c *Conflict
	if !errors.As(err, &c) || c.Target != filepath.Join(repo, "dist") || c.Stage != stage.Directory || c.Backup != backup {
		t.Fatalf("missing publication paths: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(backup, "foreign.txt"))
	if string(raw) != "foreign" {
		t.Fatal("foreign backup lost")
	}
	raw, _ = os.ReadFile(filepath.Join(repo, "dist/private.txt"))
	if string(raw) != "private" {
		t.Fatal("destination changed")
	}
}

// A Vite start refused for a changed dependency tree says where, and how much: the first paths and the count of the rest, whichever tool wrote them.
func TestViteStartRefusalNamesTheFirstPathsThatChanged(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	install, err := BeginInstall(ctx, w, repo)
	if err != nil {
		t.Fatal(err)
	}
	writeOutput(t, filepath.Join(repo, "node_modules/.modules.yaml"), "installed")
	if err = install.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	deps := filepath.Join(repo, "node_modules/.vite/deps")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeOutput(t, filepath.Join(deps, name+".js"), "optimized by a Vite that had no cache directory of its own")
	}
	writeOutput(t, filepath.Join(repo, "node_modules/.modules.yaml"), "rewritten")
	_, err = BeginVite(ctx, w, repo)
	var c *Conflict
	if !errors.As(err, &c) || c.Phase != "vite-start" || len(c.Differences) <= 3 {
		t.Fatalf("the start was not refused for a changed tree: %v", err)
	}
	message := err.Error()
	for _, named := range []string{
		fmt.Sprintf("%q (file changed)", filepath.Join(repo, "node_modules/.modules.yaml")),
		fmt.Sprintf("%q (file, expected absent)", filepath.Join(deps, "a.js")),
		fmt.Sprintf("%q (file, expected absent)", filepath.Join(deps, "b.js")),
		fmt.Sprintf("and %d more", len(c.Differences)-3),
	} {
		if !strings.Contains(message, named) {
			t.Fatalf("the refusal does not say %q: %s", named, message)
		}
	}
	if strings.Contains(message, filepath.Join(deps, "c.js")) {
		t.Fatalf("the refusal names more than the first paths: %s", message)
	}
}

// More changed paths than the conflict keeps (twelve) are said to be more: the count it knows of, and a plus for the others it does not.
func TestViteStartRefusalSaysWhenThereAreMorePathsThanItKeeps(t *testing.T) {
	w, repo := outputFixture(t)
	ctx := context.Background()
	install, err := BeginInstall(ctx, w, repo)
	if err != nil {
		t.Fatal(err)
	}
	writeOutput(t, filepath.Join(repo, "node_modules/.modules.yaml"), "installed")
	if err = install.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range 15 {
		writeOutput(t, filepath.Join(repo, "node_modules/.vite/deps", fmt.Sprintf("chunk-%02d.js", i)), "optimized by a Vite that had no cache directory of its own")
	}
	_, err = BeginVite(ctx, w, repo)
	var c *Conflict
	if !errors.As(err, &c) || !c.MoreChanges {
		t.Fatalf("the start was not refused for more paths than the conflict keeps: %v", err)
	}
	if want := fmt.Sprintf("and %d+ more", len(c.Differences)-3); !strings.Contains(err.Error(), want) {
		t.Fatalf("the refusal does not say %q: %s", want, err.Error())
	}
}
