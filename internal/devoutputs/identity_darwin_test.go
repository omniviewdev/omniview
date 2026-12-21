package devoutputs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

func TestDarwinUnsupportedVolumeRefusesOwnership(t *testing.T) {
	var attrs volumeAttributes
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	attrs.Valid[0], attrs.Capabilities[0] = 1, 1
	if _, err := attrs.persistentUUID(); err == nil {
		t.Fatal("missing UUID accepted")
	}
	attrs.UUID = uuid.MustParse("1681ec55-0a2b-4f93-923a-caa971a63541")
	attrs.Valid[0] = 0
	if _, err := attrs.persistentUUID(); err == nil {
		t.Fatal("unverified persistent object IDs accepted")
	}
}

func TestDarwinHeldIdentitySurvivesPathReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "original")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	original, err := directoryIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	// Cold lookup must resolve the volume from the handle, not file.Name().
	actual, err := directoryHandleIdentity(held)
	if err != nil || actual != original {
		t.Fatalf("renamed handle lost its identity: %s vs %s: %v", actual, original, err)
	}
	defer observeVolumes()()
	replacement, err := directoryIdentity(path)
	if err != nil || replacement == original {
		t.Fatalf("replacement accepted: %s vs %s: %v", replacement, original, err)
	}
	if _, err = pinDirectory(path, original); err == nil {
		t.Fatal("replacement authorized by original capability")
	}
}

func TestDarwinLegacyPreservationParents(t *testing.T) {
	w, repo := outputFixture(t)
	s, err := newScope(w)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := s.spec(repo, YAMLWorker)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	source := filepath.Dir(spec.Target)
	legacy := func(path string) string {
		var st unix.Stat_t
		if statErr := unix.Lstat(path, &st); statErr != nil {
			t.Fatal(statErr)
		}
		return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	}
	j := emptyJournal(s)
	j.Version, j.RootIdentity = 1, ""
	j.RepositoryIdentities = map[string]string{"omniview": legacy(repo)}
	j.Entries[keyOf(spec)] = &outputEntry{Spec: spec, Preservation: &preservation{
		Path: filepath.Join(parent, "saved"), Head: outputGit(t, repo, "rev-parse", "HEAD"),
		ParentIdentity: legacy(parent), SourceParentIdentity: legacy(source),
	}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	migrated, err := decodeJournal(s, raw, true)
	if err != nil {
		t.Fatal(err)
	}
	p := migrated.Entries[keyOf(spec)].Preservation
	for path, recorded := range map[string]string{parent: p.ParentIdentity, source: p.SourceParentIdentity} {
		held, pinErr := pinDirectory(path, recorded)
		if pinErr != nil {
			t.Fatalf("legacy preservation parent %q cannot be reopened: %v", path, pinErr)
		}
		held.Close()
	}
}

func TestDarwinLegacyOutputAuthority(t *testing.T) {
	ctx := context.Background()
	w, repo := outputFixture(t)
	stage, err := Prepare(ctx, w, repo, Distribution)
	if err != nil {
		t.Fatal(err)
	}
	s := stage.s
	j, err := readJournal(s)
	if err != nil {
		t.Fatal(err)
	}
	legacy := func(path string, shift int32) string {
		var st unix.Stat_t
		if e := unix.Lstat(path, &st); e != nil {
			t.Fatal(e)
		}
		return fmt.Sprintf("%d:%d", st.Dev+shift, st.Ino)
	}
	j.Version, j.RootIdentity = 1, ""
	entry := j.Entries[stage.key]
	entry.Pending.ContainerIdentity = legacy(stage.Directory, 0)
	entry.Pending.ParentIdentity = legacy(repo, 0)
	for _, image := range []snapshot{entry.Expected, entry.Original, entry.Pending.Before} {
		for relative, value := range image {
			if value.Kind == "directory" {
				value.Identity = legacy(filepath.Join(entry.Spec.Target, relative), 0)
				image[relative] = value
			}
		}
	}
	checkLegacyDevice(t, stage, &j, repo, legacy)
	writeOutput(t, filepath.Join(stage.Directory, "nested", "app.js"), "generated")
	if err = Publish(ctx, stage); err != nil {
		t.Fatal(err)
	}
	checkMigratedJournal(t, s)
	if err = Restore(ctx, w); err != nil {
		t.Fatal(err)
	}
}

func checkLegacyDevice(t *testing.T, stage *Stage, j *journal, repo string, legacy func(string, int32) string) {
	t.Helper()
	s := stage.s
	ctx := t.Context()
	for _, shift := range []int32{1, 0} {
		j.RepositoryIdentities["omniview"] = legacy(repo, shift)
		if err := save(s, j); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(s.path)
		if err != nil {
			t.Fatal(err)
		}
		err = ValidateJournalIdentity(ctx, s.workspace)
		if shift != 0 {
			if err == nil || !strings.Contains(err.Error(), s.path) || !strings.Contains(err.Error(), repo) || !strings.Contains(err.Error(), legacy(repo, shift)) || !strings.Contains(err.Error(), legacy(repo, 0)) {
				t.Fatalf("changed device with identical inode must fail with exact evidence: %v", err)
			}
			if err = stage.Abort(ctx); err == nil {
				t.Fatal("mutation accepted unverified legacy device")
			}
		} else if err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(s.path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("preflight or refusal rewrote legacy evidence: %v", err)
		}
	}
}
func checkMigratedJournal(t *testing.T, s scope) {
	t.Helper()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	var migrated journal
	if err = json.Unmarshal(raw, &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.Version != 2 || migrated.RootIdentity != s.rootIdentity || migrated.RepositoryIdentities["omniview"] != s.identities["omniview"] {
		t.Fatalf("incomplete migration: %+v", migrated)
	}
	// A copied journal on another volume can have the same object numbers.
	// Decoding must not merge its claims into the fresh scope's identity map.
	observed := s.identities["omniview"]
	_, suffix, ok := strings.Cut(observed, ":")
	_, inode, found := strings.Cut(suffix, ":")
	if !ok || !found {
		t.Fatalf("missing persistent volume/object pair: %q", observed)
	}
	migrated.RepositoryIdentities["omniview"] = "darwin:1681ec55-0a2b-4f93-923a-caa971a63541:" + inode
	foreign, err := json.Marshal(migrated)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodeJournal(s, foreign, false); err == nil || s.identities["omniview"] != observed {
		t.Fatalf("foreign volume adopted: %v", err)
	}
}
