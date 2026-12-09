package credentialstore

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// What this file holds: the stores that the builds before this one wrote, which are of version 1, and what a build that knows version 1
// alone makes of the files of version 2.

// lineage is what the generations of one store have in common: its id, and the key that seals it.
type lineage struct {
	storeID [storeIDSize]byte
	keyID   keycustody.KeyID
}

// newLineage makes a key in the custody of the fixture and an id, for the generations that a test writes by hand.
func (f *fixture) newLineage() lineage {
	f.t.Helper()
	l := lineage{keyID: keycustody.NewKeyID()}
	_, _ = rand.Read(l.storeID[:])
	key, err := f.custody.Create(context.Background(), l.keyID)
	require.NoError(f.t, err)
	key.Destroy()
	return l
}

// generation makes the bytes of one generation of the store: the file of the version, with the number, holding the records, under the
// id and the key of the lineage. The records are sealed as a build that wrote that version sealed them.
func (f *fixture) generation(l lineage, version uint16, number uint64, records ...Record) []byte {
	f.t.Helper()
	image := &fileImage{
		header: header{version: version, storeID: l.storeID, generation: number, custody: f.custody.Kind(), keyID: l.keyID}, entries: nil,
	}
	keys, err := newKeySet(f.custody.material(l.keyID), l.storeID)
	require.NoError(f.t, err)
	defer keys.wipe()
	for _, rec := range records {
		rec.Updated = f.clock.Now()
		require.NoError(f.t, image.put(keys, &rec))
	}
	return image.file(keys)
}

// putVersion1 makes the store of the fixture a store of version 1, as the builds before this one made it, holding the records in its first
// generation, and opens it.
func (f *fixture) putVersion1(records ...Record) lineage {
	f.t.Helper()
	l := f.newLineage()
	require.NoError(f.t, os.WriteFile(f.storePath(), f.generation(l, legacyFormatVersion, 1, records...), 0o600))
	f.reopen()
	require.Equal(f.t, Ready, f.store.State())
	return l
}

// frozenFormatVersion is the one version that the build before this one read.
const frozenFormatVersion uint16 = 1

// frozenParseFile is parseFile as it was in the build before this one (origin/main 51da70bc7), which read version 1 alone: what such a
// build makes of a file that this one writes. The records are parsed by the code that is here, which did not change.
func frozenParseFile(data []byte, limit int) (*fileImage, error) {
	if len(data) >= len(fileMagic)+lenSize16 && string(data[:len(fileMagic)]) == fileMagic &&
		binary.BigEndian.Uint16(data[len(fileMagic):]) != frozenFormatVersion {
		return nil, errUnsupportedVersion
	}
	if len(data) < minFileBytes || len(data) > limit {
		return nil, errMalformed
	}
	cur := cursor{b: data[:len(data)-fileTagSize], bad: false}
	if string(cur.take(len(fileMagic))) != fileMagic {
		return nil, errMalformed
	}
	var h header
	h.version = cur.u16()
	copy(h.storeID[:], cur.take(storeIDSize))
	h.generation = cur.u64()
	h.custody = keycustody.Kind(cur.take(int(cur.u8())))
	h.keyID = keycustody.KeyID(cur.take(keycustody.KeyIDLength))
	count := cur.u32()
	if cur.bad || h.generation == 0 || !validCustodyKind(h.custody) || !h.keyID.Valid() || count > MaxRecords {
		return nil, errMalformed
	}
	image := &fileImage{header: h, entries: make([]entry, 0, count)}
	for range count {
		e := parseEntry(&cur)
		if cur.bad || (len(image.entries) > 0 && e.id <= image.entries[len(image.entries)-1].id) {
			return nil, errMalformed
		}
		image.entries = append(image.entries, e)
	}
	if cur.bad || len(cur.b) != 0 {
		return nil, errMalformed
	}
	return image, nil
}

// frozenStructureOf is structureOf as it was in the build before this one, over frozenParseFile.
func frozenStructureOf(data []byte, limit int) (*fileImage, State) {
	image, err := frozenParseFile(data, limit)
	switch {
	case errors.Is(err, errUnsupportedVersion):
		return nil, LockedUnsupportedVersion
	case err != nil:
		return nil, LockedDamaged
	}
	return image, Ready
}

// A build that knows version 1 alone takes a store that this build made for the store of a newer version, whatever the way it was
// made: it is locked with the words that it has always had for one (the host shows them as a store of a newer version that an update
// reads), and it opens nothing of it. A name that holds one is not settled, moved or removed beside the store file either: the
// candidates that its settlement reads are classified with its parseFile, and the rule that decides from them, which did not change,
// locks the store before anything is touched.
func TestABuildThatKnowsVersion1AloneRefusesTheStoresOfVersion2AsOnesOfANewerVersion(t *testing.T) {
	ctx := context.Background()
	made := map[string]func(t *testing.T) *fixture{
		"a store that this build made": func(t *testing.T) *fixture {
			f := newFixture(t)
			f.put(record("r1", "alpha", KindCredential, "one"), record("r2", "beta", KindBinding, "two"))
			return f
		},
		"a store of version 1 that Reown rewrote": func(t *testing.T) *fixture {
			f := newFixture(t)
			f.putVersion1(record("r1", "alpha", KindCredential, "one"), record("r2", "beta", KindBinding, "two"))
			_, err := f.store.Reown(ctx)
			require.NoError(t, err)
			return f
		},
	}
	for name, build := range made {
		t.Run(name, func(t *testing.T) {
			f := build(t)
			data := f.storeBytes()
			require.Equal(t, formatVersion, f.image().header.version)

			image, state := frozenStructureOf(data, maxFileBytes)

			assert.Nil(t, image, "nothing of it is read")
			require.Equal(t, LockedUnsupportedVersion, state, "it is a file of another version, and not a damaged one")
			err := state.lockError()
			require.ErrorIs(t, err, ErrLocked)
			require.ErrorIs(t, err, ErrUnsupportedVersion)
			assert.Equal(t, "credentialstore: the store file has an unsupported format version", err.Error(), "in the words it always had")

			for slot, slotName := range slotNames() {
				var cands [slots]*candidate
				for other, otherName := range slotNames() {
					cands[other] = absent(otherName)
				}
				cands[slot] = &candidate{name: slotName, class: classUnsupported, data: nil, image: nil, authentic: false}
				locked, found := lockedBy(&cands)
				assert.True(t, found, "the file of version 2 is the %s file", slotName)
				assert.Equal(t, LockedUnsupportedVersion, locked, "it settles nothing beside it")
			}
		})
	}
	t.Run("and it reads a store of version 1, so that the copy is of the build that did", func(t *testing.T) {
		f := goldenFixture(t, false)

		image, state := frozenStructureOf(f.storeBytes(), maxFileBytes)

		require.Equal(t, Ready, state)
		assert.Equal(t, frozenFormatVersion, image.header.version)
		current, err := parseFile(f.storeBytes(), maxFileBytes)
		require.NoError(t, err)
		assert.Equal(t, current, image, "as the build that knows both does")
	})
}

// documentedEntry is what a reader of the format that is written from format.go alone makes of one record of a file.
type documentedEntry struct {
	id, owner, kind string
	opens           bool
	plain           []byte
}

// documentedFile reads a file as format.go documents it, with the standard library alone and none of the code under test: it verifies
// the file tag, and opens the wrap and the payload of every record with the associated data that the documentation gives, for the format
// version that the file says or, when aadVersion is not zero, for that one. It answers the version in the file and the records.
func documentedFile(t *testing.T, data, custodyKey []byte, aadVersion uint16) (uint16, []documentedEntry) {
	t.Helper()
	require.Equal(t, "OVCREDS\x00", string(data[0:8]), "magic")
	version := binary.BigEndian.Uint16(data[8:10])
	storeID := data[10:26]
	kindLength := int(data[34])
	keyID := string(data[35+kindLength : 35+kindLength+32])
	at := 35 + kindLength + 32
	count := int(binary.BigEndian.Uint32(data[at : at+4]))
	at += 4

	tagKey, err := hkdf.Key(sha256.New, custodyKey, storeID, "omniview/credentialstore/v1/file-tag-key", 32)
	require.NoError(t, err)
	mac := hmac.New(sha256.New, tagKey)
	mac.Write([]byte("omniview/credentialstore/v1/file-tag"))
	mac.Write(data[:len(data)-32])
	require.True(t, hmac.Equal(mac.Sum(nil), data[len(data)-32:]), "the tag covers the label and every byte before it")

	block, err := aes.NewCipher(custodyKey)
	require.NoError(t, err)
	wrapAEAD, err := cipher.NewGCM(block)
	require.NoError(t, err)
	bound := version
	if aadVersion != 0 {
		bound = aadVersion
	}
	versionBytes := binary.BigEndian.AppendUint16(nil, bound)

	field := func() string {
		size := int(data[at])
		text := string(data[at+1 : at+1+size])
		at += 1 + size
		return text
	}
	entries := make([]documentedEntry, 0, count)
	for range count {
		e := documentedEntry{id: field(), owner: field(), kind: field(), opens: false, plain: nil}
		wrapped := data[at : at+60]
		at += 60
		size := int(binary.BigEndian.Uint32(data[at : at+4]))
		at += 4
		payload := data[at : at+size]
		at += size
		wrapData := bytes.Join([][]byte{
			lengthPrefixed("omniview/credentialstore/v1/wrap"), versionBytes, storeID, lengthPrefixed(keyID), lengthPrefixed(e.id),
		}, nil)
		if dataKey, openErr := wrapAEAD.Open(nil, wrapped[:12], wrapped[12:], wrapData); openErr == nil {
			dataBlock, blockErr := aes.NewCipher(dataKey)
			require.NoError(t, blockErr)
			payloadAEAD, aeadErr := cipher.NewGCM(dataBlock)
			require.NoError(t, aeadErr)
			payloadData := bytes.Join([][]byte{
				lengthPrefixed("omniview/credentialstore/v1/payload"), versionBytes, storeID, lengthPrefixed(keyID),
				lengthPrefixed(e.id), lengthPrefixed(e.owner), lengthPrefixed(e.kind),
			}, nil)
			if plain, plainErr := payloadAEAD.Open(nil, payload[:12], payload[12:], payloadData); plainErr == nil {
				e.opens, e.plain = true, plain
			}
		}
		entries = append(entries, e)
	}
	require.Equal(t, len(data)-32, at, "the tag, and nothing else, follows the last record")
	return version, entries
}

// requireDocumentedRecord checks that the plaintext of a record that opened starts with the id, the owner and the kind that the clear part of
// the file says, as the documentation has it.
func requireDocumentedRecord(t *testing.T, e documentedEntry) {
	t.Helper()
	require.True(t, e.opens, "record %q opens", e.id)
	prefix := append(append(append([]byte{byte(len(e.id))}, e.id...), byte(len(e.owner))), e.owner...)
	prefix = append(append(prefix, byte(len(e.kind))), e.kind...)
	assert.Equal(t, prefix, e.plain[:len(prefix)], "the record says what the clear part says: %q", e.id)
}

// goldenKeyID and goldenKey are the key of testdata/golden-v1/credentials.store. They protect nothing: the records in the file are made up.
const goldenKeyID = keycustody.KeyID("5a2d96b2a931abbe1bc2a06ac37e787e")

func goldenKey() []byte {
	key := make([]byte, keycustody.KeySize)
	for i := range key {
		key[i] = byte(0xa0 + i)
	}
	return key
}

// goldenRecord is what the golden file holds of a record, as it was when the file was made: its id, owner, kind and time of update, and a
// digest of what contentDigest takes of the rest.
type goldenRecord struct {
	id, owner string
	kind      Kind
	updated   string
	digest    string
}

// goldenRecords are the ten records of testdata/golden-v1/credentials.store. That file was made by the store of origin/main 51da70bc7
// (version 1: the only one the build before this one wrote), through its Put, with the encoders of the host's records (backend/pkg/plugin) for
// each of them: two credentials of the Kubernetes plugin entered by hand and one of the Vault plugin (format "1"), a recipe of the Vault
// issuer in each of the formats "2", "3" and "4" (the last has typed parameters and an input, which is the Vault credential), the records of
// bindings of two connections of the Kubernetes plugin, the second pinned to a server (format "2"), and one of the AWS plugin's, and a credential
// that a test damages by hand. They are in the order of their ids, which is the order of the file.
func goldenRecords() []goldenRecord {
	return []goldenRecord{
		{"bind-385e2fa9b36b39208b0137cf738020744668edd9683f220f", "kubernetes", KindBinding, "2026-12-08T12:07:00Z", "70a353be441043ee"},
		{"bind-7817aeddc53ce1628b5267c71b59d2b5673ddbe94ea61492", "kubernetes", KindBinding, "2026-12-08T12:08:00Z", "4a4540c276dee48e"},
		{"bind-94ad8d241c243535692e266949fb56985799b7bbe854a343", "aws", KindBinding, "2026-12-08T12:09:00Z", "ce326c191f7f36a0"},
		{"cred-basic-0001", "kubernetes", KindCredential, "2026-12-08T12:01:00Z", "08fabb4316d88b2f"},
		{"cred-bearer-0002", "kubernetes", KindCredential, "2026-12-08T12:02:00Z", "4c163203d566ed7c"},
		{goldenDamaged, "kubernetes", KindCredential, "2026-12-08T12:10:00Z", "56fd7445f932da4f"},
		{"cred-vault-0003", "vault", KindCredential, "2026-12-08T12:03:00Z", "2c6f7094e7e3a9a3"},
		{"issue-GOLDENRECIPEFORMATFOUR003", "kubernetes", KindCredential, "2026-12-08T12:06:00Z", "d5284487f97feb85"},
		{"issue-GOLDENRECIPEFORMATTHREE02", "kubernetes", KindCredential, "2026-12-08T12:05:00Z", "d4645d9b31f16b53"},
		{"issue-GOLDENRECIPEFORMATTWO001", "aws", KindCredential, "2026-12-08T12:04:00Z", "8f9710a5c3c186a0"},
	}
}

// goldenDamaged is the credential of the golden file that a test damages by hand.
const goldenDamaged = "cred-damaged-0099"

// contentDigest stands for what a record holds but its owner: its id, kind, time of update, meta and secret, in a short digest, so that a
// comparison of records fails without printing a secret.
func contentDigest(rec Record) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", rec.ID, rec.Kind, rec.Updated.UTC().Format(time.RFC3339Nano))
	for _, key := range slices.Sorted(maps.Keys(rec.Meta)) {
		fmt.Fprintf(h, "%s=%d:%s\x00", key, len(rec.Meta[key]), rec.Meta[key])
	}
	fmt.Fprintf(h, "%d:", len(rec.Secret()))
	h.Write(rec.Secret())
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// goldenFixture is a fixture whose store is the golden file, opened with its key. With damaged set, the credential goldenDamaged is
// damaged by hand: one byte of its payload is changed and the tag of the file is made again with the key, as only the holder of the key can
// make it, so that the file is whole and one record of it fails authentication.
func goldenFixture(t *testing.T, damaged bool) *fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "golden-v1", "credentials.store"))
	require.NoError(t, err)
	f := newFixture(t)
	f.custody.keys[goldenKeyID] = goldenKey()
	if damaged {
		image, parseErr := parseFile(data, maxFileBytes)
		require.NoError(t, parseErr)
		index, found := image.find(goldenDamaged)
		require.True(t, found)
		payload := bytes.Clone(image.entries[index].payload)
		payload[len(payload)/2] ^= 1
		image.entries[index].payload = payload
		data = signed(t, image, goldenKey())
	}
	require.NoError(t, os.WriteFile(f.storePath(), data, 0o600))
	f.reopen()
	require.Equal(t, Ready, f.store.State())
	return f
}

// boundIDs are the ids of the credentials that the secret of a record of bindings binds, in the layouts that the host writes (the second has
// the pin of each slot after its credential): u8 layout | u16 connection length | connection | u8 slots | for each: u8 name length | name |
// u8 credential length | credential | and, in the second layout, u8 origins | for each: u16 length | origin.
func boundIDs(t *testing.T, secret []byte) []string {
	t.Helper()
	require.Contains(t, []byte{1, 2}, secret[0], "a layout of bindings")
	at := 1
	at += 2 + int(binary.BigEndian.Uint16(secret[at:]))
	slots := int(secret[at])
	at++
	var ids []string
	for range slots {
		at += 1 + int(secret[at])
		size := int(secret[at])
		ids = append(ids, string(secret[at+1:at+1+size]))
		at += 1 + size
		if secret[0] == 2 {
			origins := int(secret[at])
			at++
			for range origins {
				at += 2 + int(binary.BigEndian.Uint16(secret[at:]))
			}
		}
	}
	require.Equal(t, len(secret), at, "the whole secret is the bindings")
	return ids
}

func TestTheStoreTheBuildBeforeWroteIsReadAsItWasWritten(t *testing.T) {
	ctx := context.Background()
	f := goldenFixture(t, false)

	require.Equal(t, legacyFormatVersion, f.image().header.version, "the golden file is of version 1")
	summaries, err := f.store.List(ctx, "", "")
	require.NoError(t, err)
	assert.Len(t, summaries, len(goldenRecords()))
	for _, want := range goldenRecords() {
		got, getErr := f.store.Get(ctx, want.id)
		require.NoError(t, getErr, want.id)
		assert.Equal(t, want.owner, got.Owner, want.id)
		assert.Equal(t, want.kind, got.Kind, want.id)
		assert.Equal(t, want.updated, got.Updated.UTC().Format(time.RFC3339Nano), want.id)
		assert.Equal(t, want.digest, contentDigest(got), "%s holds what the build before wrote", want.id)
		got.Wipe()
	}
}

// What a person's store looks like after the move to the host: what a store that the build before this one wrote, with every kind of record that the
// host makes, becomes, with one record damaged by hand and without.
func TestAStoreTheBuildBeforeWroteIsRewrittenWithEveryCredentialTheHostsAndNothingLostOrChanged(t *testing.T) {
	for _, damaged := range []bool{false, true} {
		name := "undamaged"
		wantMoved := 7
		if damaged {
			name, wantMoved = "one record damaged by hand", 6
		}
		t.Run(name, func(t *testing.T) {
			f := goldenFixture(t, damaged)
			before := f.image()
			wiped := newRemovals(f.dir)
			f.store = f.open((&recorder{hook: wiped.observe}).fault)

			moved, err := f.store.Reown(context.Background())

			require.NoError(t, err)
			assert.Equal(t, wantMoved, moved, "every credential that opens, and none of the bindings")
			assert.True(t, wiped.zeroed(oldName), "the store of version 1 was overwritten with zeros before it was removed")
			assert.Empty(t, strayNames(t, f.dir), "and no generation is kept")
			requireGoldenImage(t, before, f.image(), damaged)
			requireGoldenRecords(t, f.store, damaged)
			requireGoldenBindingsResolve(t, f.store)
			requireGoldenListing(t, f.store, damaged, wantMoved)

			// A second move writes nothing, and a build that knows version 1 alone refuses the store.
			written := f.storeBytes()
			again, err := f.store.Reown(context.Background())
			require.NoError(t, err)
			assert.Zero(t, again)
			assert.True(t, bytes.Equal(written, f.storeBytes()), "the second move wrote nothing")
			_, state := frozenStructureOf(f.storeBytes(), maxFileBytes)
			assert.Equal(t, LockedUnsupportedVersion, state)
		})
	}
}

// requireGoldenImage checks the file of the golden store after the move: the next generation of the same store, of version 2, with the ids of the
// records the same and in the same order, and a record that does not open the bytes that it was.
func requireGoldenImage(t *testing.T, before, after *fileImage, damaged bool) {
	t.Helper()
	assert.Equal(t, formatVersion, after.header.version)
	assert.Equal(t, before.header.generation+1, after.header.generation, "one generation")
	assert.Equal(t, before.header.storeID, after.header.storeID)
	assert.Equal(t, before.header.keyID, after.header.keyID)
	records := goldenRecords()
	require.Len(t, after.entries, len(records), "nothing is dropped")
	for i, want := range records {
		assert.Equal(t, want.id, after.entries[i].id, "the ids are the same, in the same order")
		if damaged && want.id == goldenDamaged {
			assert.Equal(t, before.entries[i], after.entries[i], "a record that does not open is copied as it was: the same bytes, under the same owner")
		}
	}
}

// requireGoldenRecords checks each record of the golden store after the move, through the store: a credential that opens is the host's and any other
// record is its owner's, and each holds what it held when the file was made, to the digest.
func requireGoldenRecords(t *testing.T, store *Store, damaged bool) {
	t.Helper()
	ctx := context.Background()
	for _, want := range goldenRecords() {
		got, err := store.Get(ctx, want.id)
		if damaged && want.id == goldenDamaged {
			require.ErrorIs(t, err, ErrRecordDamaged)
			continue
		}
		require.NoError(t, err, want.id)
		owner := want.owner
		if want.kind == KindCredential {
			owner = HostOwner
		}
		assert.Equal(t, owner, got.Owner, want.id)
		assert.Equal(t, want.kind, got.Kind, want.id)
		assert.Equal(t, want.digest, contentDigest(got), "%s holds what it held, to the byte", want.id)
		got.Wipe()
	}
	chained, err := store.Get(ctx, "issue-GOLDENRECIPEFORMATFOUR003")
	require.NoError(t, err)
	assert.Contains(t, string(chained.Secret()), "cred-vault-0003", "the recipe of format 4 still names its input by the id that the credential has")
	chained.Wipe()
}

// requireGoldenBindingsResolve checks that every credential that a record of bindings of the golden store binds is in the store under the id that the
// binding names, and opens.
func requireGoldenBindingsResolve(t *testing.T, store *Store) {
	t.Helper()
	for _, want := range goldenRecords() {
		if want.kind != KindBinding {
			continue
		}
		binding, err := store.Get(context.Background(), want.id)
		require.NoError(t, err)
		for _, bound := range boundIDs(t, binding.Secret()) {
			target, targetErr := store.Get(context.Background(), bound)
			require.NoError(t, targetErr, "the binding %s resolves: the credential it binds is in the store under the same id, and opens", want.id)
			assert.Equal(t, HostOwner, target.Owner)
			target.Wipe()
		}
		binding.Wipe()
	}
}

// requireGoldenListing checks what the store lists of the golden credentials after the move: the host's are those that were moved, and the one that
// does not open is still listed under the owner that the file says, as damaged, which is what lets a person remove it.
func requireGoldenListing(t *testing.T, store *Store, damaged bool, wantMoved int) {
	t.Helper()
	hosts, err := store.ListWithDamaged(context.Background(), HostOwner, KindCredential)
	require.NoError(t, err)
	assert.Len(t, hosts, wantMoved, "the host holds every credential that was moved")
	if !damaged {
		assert.Empty(t, damagedIDs(t, store))
		return
	}
	assert.Equal(t, []string{goldenDamaged}, damagedIDs(t, store))
	others, err := store.ListWithDamaged(context.Background(), "kubernetes", KindCredential)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(others, func(s Summary) bool { return s.ID == goldenDamaged && s.Damaged }),
		"it is still the Kubernetes plugin's, as the file says")
}

// The reader of the format that is written from its documentation reads both versions, each under the associated data of its own: no record of
// one opens under the other, which is why a rewrite into the other seals every record again.
func TestTheFilesOfVersions1And2AreTheBytesTheFormatDocumentsEachUnderItsOwnVersionAlone(t *testing.T) {
	f := goldenFixture(t, false)
	golden := f.storeBytes()

	version, entries := documentedFile(t, golden, goldenKey(), 0)

	assert.Equal(t, legacyFormatVersion, version)
	require.Len(t, entries, len(goldenRecords()))
	for _, e := range entries {
		requireDocumentedRecord(t, e)
	}
	_, other := documentedFile(t, golden, goldenKey(), formatVersion)
	for _, e := range other {
		assert.False(t, e.opens, "a record of version 1 does not open under the associated data of version 2: %q", e.id)
	}

	_, err := f.store.Reown(context.Background())
	require.NoError(t, err)
	rewritten := f.storeBytes()

	version, entries = documentedFile(t, rewritten, goldenKey(), 0)
	assert.Equal(t, formatVersion, version)
	require.Len(t, entries, len(goldenRecords()))
	for i, e := range entries {
		requireDocumentedRecord(t, e)
		wantOwner := goldenRecords()[i].owner
		if goldenRecords()[i].kind == KindCredential {
			wantOwner = HostOwner
		}
		assert.Equal(t, wantOwner, e.owner, "the clear owner of %q", e.id)
	}
	_, other = documentedFile(t, rewritten, goldenKey(), legacyFormatVersion)
	for _, e := range other {
		assert.False(t, e.opens, "and a record of version 2 does not open under the associated data of version 1: %q", e.id)
	}
}

// A generation of version 1 that a generation of version 2 supersedes is settled as any generation that another supersedes: by the numbers of
// the generations and by their tags. The directories that a rewrite of version 1 into version 2 can leave are the ones that the leftover cases
// list, with the older generation of version 1 and the newer of version 2, and every one of them is settled as it is when both are of one version.
func TestEveryLeftoverStateIsSettledByOpenWhenTheOlderGenerationIsOfVersion1AndTheNewerOfVersion2(t *testing.T) {
	base := newFixtureIn(t, flushModes()[0])
	l := base.newLineage()
	first := record("r1", "alpha", KindCredential, "first")
	older := base.generation(l, legacyFormatVersion, 1, first)
	newer := base.generation(l, formatVersion, 2, first, record("r2", "alpha", KindCredential, "second"))
	require.NoError(t, os.WriteFile(base.storePath(), older, 0o600))
	for _, c := range leftoverCases(older, newer) {
		t.Run(c.name, func(t *testing.T) { requireSettled(t, base, c) })
	}
}

// The directory that a crash leaves between the rename of the new file and the overwrite of the old one: the store file of version 2 and the old
// file of version 1, whole, the same store. Open makes the store the newest and overwrites the older with zeros before it removes it, in either mode.
func TestAStoreFileOfVersion2BesideAnOldFileOfVersion1IsTheStoreAndTheOldFileIsWipedWhateverTheModeIs(t *testing.T) {
	for _, mode := range flushModes() {
		t.Run(mode.name, func(t *testing.T) {
			f := newFixtureIn(t, mode)
			l := f.newLineage()
			old := f.generation(l, legacyFormatVersion, 4, record("r1", "alpha", KindCredential, "first"))
			store := f.generation(l, formatVersion, 5, record("r1", HostOwner, KindCredential, "first"))
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), old, 0o600))
			require.NoError(t, os.WriteFile(f.storePath(), store, 0o600))
			wiped := newRemovals(f.dir)

			f.store = f.open((&recorder{hook: wiped.observe}).fault)

			assert.Equal(t, Ready, f.store.State())
			assert.Equal(t, map[string]string{"r1": held(HostOwner, KindCredential, "first")}, contents(t, f.store))
			assert.True(t, bytes.Equal(store, f.storeBytes()), "the store file was not touched")
			assert.True(t, wiped.zeroed(oldName), "the old file was overwritten with zeros before it was removed")
			assert.Empty(t, strayNames(t, f.dir))
			assert.NotContains(t, wiped.seen, storeName, "and the store file was not removed")
		})
	}
}

// A store file of version 1 that is not whole (cut short after the id of its key) was sealed by that key all the same, as one of version 2 is: Reset
// does not delete a key that nothing authenticates, and its answer says that a key may be left.
func TestAStoreFileOfVersion1ThatIsNotWholeButWhoseHeaderNamesAKeyAnswersThatAKeyMayBeLeft(t *testing.T) {
	f := newFixture(t)
	l := f.putVersion1(record("r1", "alpha", KindCredential, "one"))
	store := f.open(nil)
	data := f.storeBytes()
	clearDirectory(t, f.dir)
	require.NoError(t, os.WriteFile(f.storePath(), data[:bytes.Index(data, []byte(l.keyID))+len(l.keyID)], 0o600))

	result, err := store.Reset(context.Background())

	require.NoError(t, err)
	assert.Equal(t, ResetKeyKept, result.Key, "its header names a key, which may be left")
	assert.Contains(t, f.custody.keyIDs(), l.keyID, "a key that no whole file names is not deleted")
	assert.Empty(t, fileNames(t, f.dir))
}
