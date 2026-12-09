package plugin

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The rules that a credential and its material are checked against before anything is stored, against what the plugin pinned
// of its declarations and against the store's own limits; and the layout of the record, which is read strictly.

// invalidBy is the error of a credential that a rule refused.
func invalidBy(reason StoredReason, field string) *CredentialInvalidError {
	return &CredentialInvalidError{Reason: reason, Field: field}
}

// wideFields is the fewest fields that can hold what the store keeps in a record: the store's limit is the whole credential's
// and the SDK's limit of a field is smaller, so only a type of this many fields reaches it.
const wideFields = 4

func wideOf(owner string) string { return owner + ".wide/v1" }

func wideName(i int) string { return "f" + strconv.Itoa(i) }

// declareWide adds a type of wideFields optional fields to what the plugin pinned.
func (f *storedFixture) declareWide(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fields := make([]credential.Field, wideFields)
	for i := range fields {
		fields[i] = credential.Field{Name: wideName(i)}
	}
	inventory := f.bound[owner]
	inventory.Types = append(slices.Clone(inventory.Types), credential.TypeDeclaration{ID: wideOf(owner), Fields: fields})
	// A type that no slot takes is not one that a credential is entered of, so the slot takes it.
	inventory.Slots = slices.Clone(inventory.Slots)
	inventory.Slots[0].Accepts = append(slices.Clone(inventory.Slots[0].Accepts), wideOf(owner))
	f.bound[owner] = inventory
}

// wideMaterial is a material of the wide type that the store keeps in a record of exactly the largest secret, or that many
// bytes more: no field is larger than the SDK admits, so only the size of the whole can be refused.
func wideMaterial(over int) credential.Material {
	fields := make([]storedField, wideFields)
	for i := range fields {
		fields[i] = storedField{name: wideName(i), value: nil}
	}
	room := credentialstore.MaxSecretBytes - storedSecretSize(fields) + over
	m := make(credential.Material, wideFields)
	for i := range fields {
		n := min(room, maxMaterialFieldBytes)
		m[wideName(i)] = bytes.Repeat([]byte{'x'}, n)
		room -= n
	}
	return m
}

func manyFields(n int) credential.Material {
	fields := map[string]string{"token": "t"}
	for i := range n - 1 {
		fields["f"+strconv.Itoa(i)] = "v"
	}
	return material(fields)
}

func TestEachRuleOfTheCheckRefusesWhatItIsAboutAndWritesNothing(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	f.declareWide(storedPluginA)
	a := storedPluginA
	var withExtra = material(map[string]string{"token": "t", "unknown-" + storedSentinel: "v"})

	for _, c := range []struct {
		name     string
		typeID   string
		label    string
		material credential.Material
		want     *CredentialInvalidError
	}{
		{"a type that the plugin does not declare", a + ".nothing/v1", "l", tokenMaterial("t"), invalidBy(StoredReasonType, "")},
		{"a type of another plugin", tokenOf(storedPluginB), "l", tokenMaterial("t"), invalidBy(StoredReasonType, "")},
		{"a canonical type that no slot accepts", credential.TypeX509, "l", material(map[string]string{"certificate_chain": "c", "private_key": "k"}), invalidBy(StoredReasonType, "")},
		{"no type", "", "l", tokenMaterial("t"), invalidBy(StoredReasonType, "")},
		{"a required field that is missing", tokenOf(a), "l", material(map[string]string{}), invalidBy(StoredReasonFieldMissing, "token")},
		{"a required field that is empty", tokenOf(a), "l", tokenMaterial(""), invalidBy(StoredReasonFieldMissing, "token")},
		{"a required field of the base that is missing", jwtOf(a), "l", material(map[string]string{"audience": "x"}), invalidBy(StoredReasonFieldMissing, "token")},
		{"a required field of the type that is missing", loginOf(a), "l", material(map[string]string{"user": "u"}), invalidBy(StoredReasonFieldMissing, "secret")},
		{"the fields of another type", tokenOf(a), "l", material(map[string]string{"user": "u", "secret": "s"}), invalidBy(StoredReasonFieldMissing, "token")},
		{"a field that the type does not declare, which is not named", tokenOf(a), "l", withExtra, invalidBy(StoredReasonFieldUnknown, "")},
		{"a field that only a canonical base would declare", loginOf(a), "l", material(map[string]string{"user": "u", "secret": "s", "token": "t"}), invalidBy(StoredReasonFieldUnknown, "")},
		{"more fields than the SDK admits", tokenOf(a), "l", manyFields(maxMaterialFields + 1), invalidBy(StoredReasonTooManyFields, "")},
		{"a field beyond what the SDK admits", tokenOf(a), "l", tokenMaterial(strings.Repeat("x", maxMaterialFieldBytes+1)), invalidBy(StoredReasonFieldTooLarge, "token")},
		{"a material beyond what the store keeps", wideOf(a), "l", wideMaterial(1), invalidBy(StoredReasonTooLarge, "")},
		{"a label that is empty", tokenOf(a), "", tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
		{"a label that is too long", tokenOf(a), strings.Repeat("l", maxStoredLabelBytes+1), tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
		{"a label that is not text", tokenOf(a), "bad\xff", tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
		{"a label with a line end", tokenOf(a), "two\nlines", tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
		{"a label with a control character", tokenOf(a), "tab\there", tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
		{"a label with a NUL", tokenOf(a), "nul\x00", tokenMaterial("t"), invalidBy(StoredReasonLabel, "")},
	} {
		t.Run(c.name, func(t *testing.T) {
			id, err := f.stored.Create(context.Background(), NewCredential{Type: c.typeID, Label: c.label, Material: c.material})

			require.Empty(t, id)
			var invalid *CredentialInvalidError
			require.ErrorAs(t, err, &invalid)
			require.ErrorIs(t, err, ErrCredentialInvalid)
			require.Equal(t, c.want, invalid)
			require.NotContains(t, err.Error(), storedSentinel, "what was entered is not in the error")
		})
	}

	// None of them wrote anything: there is no store file, and no key, until a credential is accepted.
	require.NoFileExists(t, filepath.Join(f.svc.Root(), credentialStoreFile))
	entries, err := os.ReadDir(f.svc.Root())
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), developmentKeyPrefix), "no key was made")
	}
}

// A store that cannot take a record, whether for the number of its records or for the size of its file, is the same answer.
func TestAStoreThatIsFullIsTheCredentialLimit(t *testing.T) {
	require.ErrorIs(t, storedFailure(credentialstore.ErrStoreFull), ErrCredentialLimit)
	require.ErrorIs(t, storedFailure(credentialstore.ErrTooLarge), ErrCredentialInvalid)
}

func TestEachRuleOfTheCheckAdmitsWhatItIsAboutAndTheLimitsAreExact(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	f.declareWide(storedPluginA)
	a := storedPluginA
	ctx := context.Background()

	for _, c := range []struct {
		name     string
		typeID   string
		label    string
		material credential.Material
		stored   credential.Material // What is kept of the material, when it is not all of it.
	}{
		{"a declared type", tokenOf(a), "l", tokenMaterial("t"), nil},
		{"a canonical type that a slot accepts", credential.TypeBearer, "l", tokenMaterial("t"), nil},
		{"another canonical type that a slot accepts", credential.TypeBasic, "l", material(map[string]string{"username": "u", "password": "p"}), nil},
		{"a type that extends a canonical one, with its optional field", jwtOf(a), "l", material(map[string]string{"token": "t", "audience": "x"}), nil},
		{"and without it", jwtOf(a), "l", tokenMaterial("t"), nil},
		{"a type with a required, a secret and an optional field", loginOf(a), "l", material(map[string]string{"user": "u", "secret": "s", "note": "n"}), nil},
		{"an optional field that was left empty is not kept", loginOf(a), "l", material(map[string]string{"user": "u", "secret": "s", "note": ""}),
			material(map[string]string{"user": "u", "secret": "s"})},
		{"a field of the most that the SDK admits", tokenOf(a), "l", tokenMaterial(strings.Repeat("x", maxMaterialFieldBytes)), nil},
		{"the longest material that the store keeps", wideOf(a), "l", wideMaterial(0), nil},
		{"the longest label", tokenOf(a), strings.Repeat("l", maxStoredLabelBytes), tokenMaterial("t"), nil},
		{"a label of letters of every script, with spaces", tokenOf(a), "  Production \u65e5\u672c\u8a9e \u2713 \u00e9  ", tokenMaterial("t"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			id, err := f.stored.Create(ctx, NewCredential{Type: c.typeID, Label: c.label, Material: c.material})
			require.NoError(t, err)

			lease, err := f.lease(a, id)
			require.NoError(t, err)
			defer f.stored.Release(lease)
			want := c.stored
			if want == nil {
				want = c.material
			}
			require.Equal(t, want, lease.Material)
			require.Equal(t, c.typeID, lease.Type)
			require.Equal(t, c.label, f.info(a, id).Label)
		})
	}

	// The SDK's own limit of the number of fields: a type of 32 fields takes a material of 32, and no more.
	var fields []credential.Field
	many := credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: a + ".wide/v1", Fields: fields}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{a + ".wide/v1"}}},
	}
	for i := range maxMaterialFields {
		many.Types[0].Fields = append(many.Types[0].Fields, credential.Field{Name: "f" + strconv.Itoa(i)})
	}
	f.mu.Lock()
	f.bound[a] = many
	f.mu.Unlock()
	wide := map[string]string{}
	for i := range maxMaterialFields {
		wide["f"+strconv.Itoa(i)] = "v"
	}
	_, err := f.stored.Create(ctx, NewCredential{Type: a + ".wide/v1", Label: "l", Material: material(wide)})
	require.NoError(t, err, "as many fields as the SDK admits")
	wide["f32"] = "v"
	_, err = f.stored.Create(ctx, NewCredential{Type: a + ".wide/v1", Label: "l", Material: material(wide)})
	require.ErrorIs(t, err, ErrCredentialInvalid)
	require.Equal(t, invalidBy(StoredReasonTooManyFields, ""), err)

	// The material that the caller handed over is not kept, not changed and not wiped by Create.
	given := tokenMaterial("secret-" + storedSentinel)
	f.bind(a)
	_, err = f.stored.Create(ctx, NewCredential{Type: tokenOf(a), Label: "l", Material: given})
	require.NoError(t, err)
	require.Equal(t, "secret-"+storedSentinel, string(given["token"]), "Create leaves the caller's material as it was")
}

func TestACredentialOfATypeWhoseDeclarerDoesNotRunCannotBeMadeOrReplacedAndEverythingElseStillWorks(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	f.unbind(storedPluginA)

	_, err := f.stored.Create(ctx, NewCredential{Type: tokenOf(storedPluginA), Label: "l", Material: tokenMaterial("t")})
	require.Equal(t, invalidBy(StoredReasonType, ""), err, "a type that nothing declares is not one that a credential is entered of")
	_, err = f.stored.Replace(ctx, id, tokenMaterial("secret-two"))
	require.Equal(t, invalidBy(StoredReasonType, ""), err, "what it is checked against is not known: the credential is left as it is")

	infos, err := f.stored.List(ctx)
	require.NoError(t, err)
	require.Len(t, infos, 1, "a list still works")
	require.NoError(t, f.stored.Rename(ctx, id, "renamed"), "and a rename")
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-one", text, "and a lease, which the SDK checks against its own pin")
	require.NoError(t, f.stored.Delete(ctx, id), "and a delete")
	infos, err = f.stored.List(ctx)
	require.NoError(t, err)
	require.Empty(t, infos)
}

func TestAPluginThatDeclaresNothingAUserCouldEnterIsRefusedAndOneWhoseDeclarationsChangedKeepsItsCredentials(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.create(storedPluginA, loginOf(storedPluginA), "login", material(map[string]string{"user": "u", "secret": "s"}))

	// The plugin is updated: it no longer declares the login type, and its slot takes tokens only.
	f.mu.Lock()
	f.bound[storedPluginA] = credential.Inventory{
		Types: []credential.TypeDeclaration{{ID: tokenOf(storedPluginA), Fields: []credential.Field{{Name: "token", Required: true}}}},
	}
	f.mu.Unlock()

	_, err := f.stored.Replace(ctx, id, material(map[string]string{"user": "u", "secret": "s2"}))
	require.Equal(t, invalidBy(StoredReasonType, ""), err, "the declarations that the plugin pinned now are what the material is checked against")
	require.NoError(t, f.stored.Rename(ctx, id, "old login"))
	require.NoError(t, f.stored.Delete(ctx, id))

	// A plugin that is bound and declares no type, no slot and no issuer input has nothing to enter.
	f.mu.Lock()
	f.bound[storedPluginA] = credential.Inventory{}
	f.mu.Unlock()
	_, err = f.stored.Create(ctx, NewCredential{Type: credential.TypeBearer, Label: "l", Material: tokenMaterial("t")})
	require.Equal(t, invalidBy(StoredReasonType, ""), err)
}

func TestAFailedReplacementLeavesTheCredentialAndItsRevisionAsTheyWere(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	_, told, _ := f.watch(storedPluginA, id)

	for _, bad := range []credential.Material{material(map[string]string{}), tokenMaterial(""), material(map[string]string{"token": "t", "other": "x"})} {
		_, err := f.stored.Replace(ctx, id, bad)
		require.ErrorIs(t, err, ErrCredentialInvalid)
	}

	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-one", text)
	nothingToldYet(t, told, "a replacement that was refused")
}

// layoutSecret is a secret that the layout admits.
func layoutSecret() []byte {
	return encodeStoredSecret(bytes.Repeat([]byte{7}, storedHandleBytes), []storedField{
		{name: "alpha", value: []byte("one")}, {name: "beta", value: []byte("two")},
	})
}

func TestTheSecretOfARecordIsReadBackExactlyAndOnlyWhenItIsOneThatWasMade(t *testing.T) {
	secret := layoutSecret()
	handle, fields, ok := decodeStoredSecret(secret)
	require.True(t, ok)
	require.Equal(t, bytes.Repeat([]byte{7}, storedHandleBytes), handle)
	require.Equal(t, credential.Material{"alpha": []byte("one"), "beta": []byte("two")}, fields)
	require.Equal(t, len(secret), storedSecretSize([]storedField{{name: "alpha", value: []byte("one")}, {name: "beta", value: []byte("two")}}))

	// Every cut of it, and every byte appended, is refused.
	for n := range len(secret) {
		_, _, ok = decodeStoredSecret(secret[:n])
		require.False(t, ok, "a secret cut at %d bytes", n)
	}
	_, _, ok = decodeStoredSecret(append(bytes.Clone(secret), 0))
	require.False(t, ok, "a secret with a byte after it")

	field := func(name string, value []byte) []storedField { return []storedField{{name: name, value: value}} }
	handleOf := func(n int) []byte { return bytes.Repeat([]byte{7}, n) }
	for name, bad := range map[string][]byte{
		"another layout":             append([]byte{2}, secret[1:]...),
		"a handle that is too short": encodeStoredSecret(handleOf(storedHandleBytes-1), field("a", []byte("v"))),
		"a handle that is too long":  encodeStoredSecret(handleOf(storedHandleBytes+1), field("a", []byte("v"))),
		"a name out of order":        encodeStoredSecret(handleOf(storedHandleBytes), []storedField{{name: "b", value: []byte("v")}, {name: "a", value: []byte("v")}}),
		"a name twice":               encodeStoredSecret(handleOf(storedHandleBytes), []storedField{{name: "a", value: []byte("v")}, {name: "a", value: []byte("v")}}),
		"an empty name":              encodeStoredSecret(handleOf(storedHandleBytes), field("", []byte("v"))),
		"an empty value":             encodeStoredSecret(handleOf(storedHandleBytes), field("a", nil)),
		"a name that is too long":    encodeStoredSecret(handleOf(storedHandleBytes), field(strings.Repeat("n", maxStoredNameBytes+1), []byte("v"))),
		"a value beyond the SDK's":   encodeStoredSecret(handleOf(storedHandleBytes), field("a", bytes.Repeat([]byte{1}, maxMaterialFieldBytes+1))),
	} {
		_, _, ok = decodeStoredSecret(bad)
		require.False(t, ok, name)
	}
	count := encodeStoredSecret(handleOf(storedHandleBytes), nil)
	require.Equal(t, byte(0), count[len(count)-1])
	count[len(count)-1] = maxMaterialFields + 1
	_, _, ok = decodeStoredSecret(count)
	require.False(t, ok, "more fields than the SDK admits")

	// What it returns is a view of the secret, which a wipe of the secret wipes, and that cannot be appended into.
	handle, fields, ok = decodeStoredSecret(secret)
	require.True(t, ok)
	require.Equal(t, len(fields["alpha"]), cap(fields["alpha"]))
	require.Equal(t, len(handle), cap(handle))
	clear(secret)
	require.True(t, allZero(handle))
	require.True(t, allZero(fields["alpha"]))
}

func TestTheMetaOfARecordIsReadBackExactlyAndOnlyWhenItIsOneThatWasMade(t *testing.T) {
	created := time.Date(2026, 12, 1, 10, 20, 30, 123456789, time.UTC)
	meta := storedMeta{typeID: "p.token/v1", label: "a label", created: created, revision: 7}
	encoded := encodeStoredMeta(meta)
	require.Len(t, encoded, storedMetaEntries)
	require.Equal(t, "2026-12-01T10:20:30.123456789Z", encoded[storedMetaCreated])
	require.Equal(t, "7", encoded[storedMetaRevision])

	decoded, ok := decodeStoredMeta(credentialstore.KindCredential, encoded)
	require.True(t, ok)
	require.Equal(t, storedMeta{typeID: "p.token/v1", label: "a label", created: created, revision: 7}, decoded)

	change := func(key, value string) map[string]string {
		changed := map[string]string{}
		for k, v := range encoded {
			changed[k] = v
		}
		if value == "" {
			delete(changed, key)
		} else {
			changed[key] = value
		}
		return changed
	}
	extra := change("extra", "x")
	for name, bad := range map[string]map[string]string{
		"another layout":                         change(storedMetaFormat, "2"),
		"no layout":                              change(storedMetaFormat, ""),
		"no type":                                change(storedMetaType, ""),
		"a type that is too long":                change(storedMetaType, strings.Repeat("t", maxStoredTypeBytes+1)),
		"no label":                               change(storedMetaLabel, ""),
		"a label that is not printable":          change(storedMetaLabel, "a\nb"),
		"a time that is not canonical":           change(storedMetaCreated, "2026-12-01T12:20:30.123456789+02:00"),
		"a time with a zero fraction":            change(storedMetaCreated, "2026-12-01T10:20:30.000000000Z"),
		"a time that is not a time":              change(storedMetaCreated, "yesterday"),
		"a revision of zero":                     change(storedMetaRevision, "0"),
		"a revision with a zero before":          change(storedMetaRevision, "07"),
		"a revision with a sign":                 change(storedMetaRevision, "+7"),
		"a revision that is not a number":        change(storedMetaRevision, "seven"),
		"a revision at the end of the numbers":   change(storedMetaRevision, strconv.FormatUint(^uint64(0), 10)),
		"the status that an earlier layout kept": change("status", "ready"),
		"an entry more":                          extra,
	} {
		_, ok = decodeStoredMeta(credentialstore.KindCredential, bad)
		require.False(t, ok, name)
	}
	_, ok = decodeStoredMeta(credentialstore.KindBinding, encoded)
	require.False(t, ok, "a record of another kind")
	_, ok = decodeStoredMeta(credentialstore.KindCredential, nil)
	require.False(t, ok)
}

func TestAnIdIsTwentySixLettersAndDigitsOfRandomBitsAndSoIsEachOneThatWasMade(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	seen := map[credentialhost.CredentialID]bool{}
	for range 40 {
		id := f.createToken(storedPluginA, "secret")
		require.Len(t, id, 26)
		require.Regexp(t, `^[A-Z2-7]{26}$`, string(id))
		require.False(t, seen[id], "an id is never made twice")
		seen[id] = true
	}
	handles := map[string]bool{}
	for id := range seen {
		lease, err := f.lease(storedPluginA, id)
		require.NoError(t, err)
		require.False(t, handles[string(lease.Handle)], "nor is a handle")
		handles[string(lease.Handle)] = true
		f.stored.Release(lease)
	}
}
