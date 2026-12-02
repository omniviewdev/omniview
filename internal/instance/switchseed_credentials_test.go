package instance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// credentialSentinel is in the clear in the credential store's file: a record's id is the one thing of a record that a
// scan of the files can find.
const credentialSentinel = "credential-record-sentinel-3f9a61c07b2e"

// plantCredentialStore makes a credential store with a record in the state root, under the development custody, and
// the list of erasures owed that the host keeps beside it, and returns the files they and the custody made there.
func plantCredentialStore(t *testing.T, root string) []string {
	t.Helper()
	before := files(t, root)
	service, err := appstate.New(appstate.WithRoot(root), appstate.WithFlock(false))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
		WorkspaceID: fixtureID, InstanceID: fixtureID, Kind: "development", Channel: "local", StateRoot: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	custody, err := keycustody.NewDevelopmentFile(service.RootDir(), marker)
	if err != nil {
		t.Fatal(err)
	}
	store, err := credentialstore.Open(context.Background(), service.RootDir(), custody, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	record := credentialstore.Record{ID: credentialSentinel, Owner: "p1", Kind: credentialstore.KindCredential}.WithSecret([]byte("secret"))
	if err = store.Put(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	// The list is written by the plugin manager's package, which this one cannot import: its name and its form are here, and
	// the tests there pin both.
	const owed = "omniview-credentials-owed 1\np1\n"
	digest := sha256.Sum256([]byte(owed))
	list := owed + "sha256 " + hex.EncodeToString(digest[:]) + "\n"
	if err = os.WriteFile(filepath.Join(root, "credentials.owed"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	var made []string
	for _, name := range files(t, root) {
		if !slices.Contains(before, name) {
			made = append(made, name)
		}
	}
	return made
}

// Neither the credential store nor a key nor the list of erasures owed travels to another profile: a file that the
// allow-list does not name is not carried, and none of the files the store, the development custody and the list make
// is named. A change that names one fails here, and so does a change that carries a directory that holds them.
func TestSwitchSeedCarriesNoCredentialStoreAndNoKeyFile(t *testing.T) {
	source := seedSource(t)
	made := plantCredentialStore(t, source)
	if len(made) < 3 {
		t.Fatalf("the store and the custody made %v: the store file, its lock file and a key file are expected", made)
	}
	for _, name := range made {
		if isSeedTopLevel(name) {
			t.Errorf("%s is on the allow-list of what a channel switch carries", name)
		}
	}

	target := apply(t, source)

	for _, name := range made {
		if _, err := os.Lstat(filepath.Join(target, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("%s was carried to the new profile: %v", name, err)
		}
	}
	for _, name := range files(t, target) {
		data, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(credentialSentinel)) {
			t.Errorf("%s in the new profile holds a record of the credential store", name)
		}
	}
}
