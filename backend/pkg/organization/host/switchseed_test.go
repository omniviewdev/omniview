package host

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/internal/instance"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func openOrganization(t *testing.T, root string) *organization.Service {
	t.Helper()
	service, err := organization.Open(organization.Options{
		Dir: root, Channel: "", Settings: nil, Logger: logging.NewNop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service
}

// sentinel is a note that was written over in the source: no file of the new profile may hold its bytes.
const sentinel = "SENTINEL-written-over-7f3a9c1d"

func holdsSentinel(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(data, []byte(sentinel))
}

func files(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

// apply makes a new profile from source, as a switch to another channel does.
func apply(t *testing.T, source string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "target")
	if err := instance.WriteSwitchSeed(target, source); err != nil {
		t.Fatal(err)
	}
	if err := instance.ApplySwitchSeed(target, Stage); err != nil {
		t.Fatal(err)
	}
	return target
}

// organizedSource is a profile in which a note was written over, and evidence was kept.
func organizedSource(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	service := openOrganization(t, source)
	service.Listed("acme", []organization.Listed{{Connection: "c", Name: "prod", Former: nil, Target: "t1", Keys: nil, Version: ""}})
	at := &organization.AddressKey{Plugin: "acme", Connection: "c"}
	was := uint64(0)
	for i, note := range []string{sentinel, "a note that stays"} {
		result, err := service.Change(organization.As(context.Background(), "person"), organization.Change{
			Operation: note[:10], Seen: 0, Steps: []organization.Step{{Do: organization.Set, At: at, Field: "note", Value: jsontext.Value(`"` + note + `"`), Was: &was}},
		})
		if err != nil || len(result.Conflicts) != 0 {
			t.Fatalf("note %d: %v %v", i, result, err)
		}
		was = result.Revision
	}
	service.Close()
	return source
}

func TestSwitchSeedCarriesWhatWasOrganizedAndNoDeletedNote(t *testing.T) {
	source := organizedSource(t)
	if !holdsSentinel(t, filepath.Join(source, organization.FileName)) {
		t.Fatal("the source does not hold the note that was written over")
	}
	before := files(t, source)

	target := apply(t, source)

	if got := files(t, target); len(got) != 1 || got[0] != organization.FileName {
		t.Fatalf("the new profile holds %v", got)
	}
	if holdsSentinel(t, filepath.Join(target, organization.FileName)) {
		t.Error("the new profile holds a note that was written over in the old one")
	}
	if after := files(t, source); len(after) != len(before)+1 { // The lock of the switch.
		t.Errorf("the source held %v and holds %v", before, after)
	}
	service := openOrganization(t, target)
	id, there := service.Snapshot().At("acme", "c")
	marks, _ := service.Snapshot().Marks(id)
	if !there || marks.Note.Value != "a note that stays" || service.Opening().State != organization.StateSound {
		t.Errorf("the new profile says %q, %v", marks.Note.Value, service.Opening())
	}
	revision := service.Snapshot().Revision()
	service.Listed("acme", []organization.Listed{{Connection: "c", Name: "prod", Former: nil, Target: "t1", Keys: nil, Version: ""}})
	if service.Snapshot().Revision() != revision {
		t.Error("the evidence did not come along: the same system is a new one")
	}
}

func TestSwitchSeedIsNotStoppedByACopyThatCannotBeRead(t *testing.T) {
	source := organizedSource(t)
	if err := os.Mkdir(filepath.Join(source, "organization.copy-2020-01-01.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if service := openOrganization(t, apply(t, source)); service.Opening().State != organization.StateSound || len(service.Snapshot().Recoveries()) != 0 {
		t.Errorf("%v", service.Opening())
	}
}

func TestSwitchSeedCarriesTheNewestSoundOrganizationFileOrNone(t *testing.T) {
	source := organizedSource(t)
	if err := os.WriteFile(filepath.Join(source, organization.FileName), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if service := openOrganization(t, apply(t, source)); service.Snapshot().Revision() == 0 {
		t.Error("the copy that is sound was not carried")
	}

	for _, name := range files(t, source) {
		if name != ".lock" {
			if err := os.WriteFile(filepath.Join(source, name), []byte("damaged"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	service := openOrganization(t, apply(t, source))
	if lost := service.Snapshot().Recoveries(); len(lost) != 1 || lost[0].State != organization.StateLost {
		t.Errorf("the new profile does not say that the file was lost: %v", lost)
	}
	kept, err := os.ReadFile(filepath.Join(source, organization.FileName))
	if err != nil || !bytes.Equal(kept, []byte("damaged")) {
		t.Errorf("the source was written to: %q %v", kept, err)
	}
}

// Of the organization file only what stands beside it is left, and none of that can be read: the new profile is told that one was lost.
func TestSwitchSeedSaysThatAFileWasLostOfWhichOnlyLeftoversStand(t *testing.T) {
	source := t.TempDir()
	for _, name := range []string{"organization.previous.json", "organization.copy-2026-12-27.json", "organization.json.new"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service := openOrganization(t, apply(t, source))
	if lost := service.Snapshot().Recoveries(); len(lost) != 1 || lost[0].State != organization.StateLost {
		t.Errorf("the new profile does not say that the file was lost: %v", lost)
	}
}

// The other parts of the profile are carried also when this file cannot be read.
func TestSwitchSeedIsNotStoppedByAFileThatCannotBeRead(t *testing.T) {
	source := t.TempDir()
	if err := os.Mkdir(filepath.Join(source, organization.FileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := files(t, apply(t, source)); len(got) != 0 {
		t.Errorf("the new profile holds %v", got)
	}
}
