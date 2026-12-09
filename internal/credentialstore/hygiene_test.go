package credentialstore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The canaries are what a secret, a piece of metadata and a key look like in a test: a rendering,
// an error or a log line that shows any form of one is a leak. A failure names the canary, never
// the text it was found in.
const (
	canarySecret = "CANARY-secret-5d8a31c0e9"
	canaryMeta   = "CANARY-meta-b7e204f9a1"
	canaryKey    = "KEYCANARY-3c9a41e7-f08d52b6-0001"
)

// numbers renders the start of a byte slice as fmt shows one: a list of decimal numbers.
func numbers(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = strconv.Itoa(int(c))
	}
	return "[" + strings.Join(parts, " ") // No closing bracket: a longer list starts the same way.
}

func canaryForms() map[string]string {
	forms := map[string]string{}
	for name, canary := range map[string]string{"secret": canarySecret, "meta": canaryMeta, "key": canaryKey} {
		forms[name] = canary
		forms[name+" in hex"] = hex.EncodeToString([]byte(canary[:12]))
		forms[name+" in base64"] = base64.StdEncoding.EncodeToString([]byte(canary[:12]))
		forms[name+" as numbers"] = numbers([]byte(canary[:4]))
	}
	return forms
}

// requireNoCanary fails, naming what was rendered and which canary showed, never the text.
func requireNoCanary(t *testing.T, what, text string) {
	t.Helper()
	for name, form := range canaryForms() {
		if strings.Contains(text, form) {
			t.Fatalf("%s shows the %s canary", what, name)
		}
	}
}

func canaryRecord() Record {
	return withMeta(record("canary-id", "canary-owner", KindCredential, canarySecret), "label", canaryMeta, "account", canaryMeta)
}

func TestRecordsSummariesAndStoresNeverRenderTheirContents(t *testing.T) {
	f := newFixture(t)
	f.custody.fixed = []byte(canaryKey)
	f.put(canaryRecord())
	ctx := context.Background()
	rec, err := f.store.Get(ctx, "canary-id")
	require.NoError(t, err)
	summaries, err := f.store.List(ctx, "", "")
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	summary := summaries[0]
	type holder struct {
		Record  Record
		Records []Record
		ByID    map[string]Record
		Summary Summary
		Store   *Store
	}
	nested := holder{Record: rec, Records: []Record{rec}, ByID: map[string]Record{"a": rec}, Summary: summary, Store: f.store}
	values := map[string]any{
		"record": rec, "record pointer": &rec, "summary": summary, "summary pointer": &summary,
		"store": f.store, "records": []Record{rec}, "summaries": summaries, "nested": nested, "nested pointer": &nested,
	}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10.4v", "%-30s|", "%T %v"} {
		for name, value := range values {
			requireNoCanary(t, verb+" of "+name, fmt.Sprintf(verb, value))
		}
	}
	requireNoCanary(t, "Sprint", fmt.Sprint(rec, summary, f.store, nested))
	requireNoCanary(t, "Sprintln", fmt.Sprintln(rec, summaries))
	assert.Contains(t, rec.String(), "canary-id", "the id is not secret and the record is still recognisable")
	assert.Contains(t, rec.String(), redacted)
	assert.Equal(t, "credentialstore.Store{state: ready}", f.store.String())
}

func TestRecordsSummariesAndStoresNeverSerializeTheirContents(t *testing.T) {
	f := newFixture(t)
	f.custody.fixed = []byte(canaryKey)
	f.put(canaryRecord())
	ctx := context.Background()
	rec, err := f.store.Get(ctx, "canary-id")
	require.NoError(t, err)
	summaries, err := f.store.List(ctx, "", "")
	require.NoError(t, err)
	type holder struct {
		Record  Record
		Records []Record
		ByID    map[string]Record
		Summary Summary
		Store   *Store
	}
	nested := holder{Record: rec, Records: []Record{rec}, ByID: map[string]Record{"a": rec}, Summary: summaries[0], Store: f.store}
	values := map[string]any{
		"record": rec, "record pointer": &rec, "summary": summaries[0], "store": f.store, "records": []Record{rec},
		"summaries": summaries, "nested": nested, "a map": map[string]any{"r": rec, "s": summaries[0]},
	}

	for name, value := range values {
		encoded, marshalErr := json.Marshal(value)
		require.NoError(t, marshalErr, name)
		requireNoCanary(t, "JSON of "+name, string(encoded))
		indented, indentErr := json.MarshalIndent(value, "", "  ")
		require.NoError(t, indentErr, name)
		requireNoCanary(t, "indented JSON of "+name, string(indented))
	}
	var gobbed bytes.Buffer
	for name, value := range values {
		require.Error(t, gob.NewEncoder(&gobbed).Encode(value), "gob refuses %s", name)
	}
	require.Error(t, gob.NewEncoder(&gobbed).Encode(nested), "gob refuses a struct that holds a record")
	requireNoCanary(t, "gob output", gobbed.String())
	for name, marshal := range map[string]func() ([]byte, error){
		"record text": rec.MarshalText, "record binary": rec.MarshalBinary, "summary text": summaries[0].MarshalText,
		"summary binary": summaries[0].MarshalBinary, "store text": f.store.MarshalText, "store binary": f.store.MarshalBinary,
	} {
		out, marshalErr := marshal()
		if marshalErr != nil {
			require.ErrorIs(t, marshalErr, errNotSerializable, name)
		}
		requireNoCanary(t, name, string(out))
	}

	var logged bytes.Buffer
	for _, handler := range []slog.Handler{slog.NewJSONHandler(&logged, nil), slog.NewTextHandler(&logged, nil)} {
		slog.New(handler).Info("a record", slog.Any("record", rec), slog.Any("pointer", &rec), slog.Any("summary", summaries[0]),
			slog.Any("store", f.store), slog.Any("nested", nested), slog.Group("g", slog.Any("record", rec)))
	}
	requireNoCanary(t, "slog output", logged.String())
	assert.Contains(t, logged.String(), "canary-id")
}

func TestErrorsNeverCarryWhatTheyWereCalledWith(t *testing.T) {
	f := newFixture(t)
	f.custody.fixed = []byte(canaryKey)
	f.put(canaryRecord())
	ctx := context.Background()
	bad := canarySecret + " " + canaryMeta + "/../\x00"
	long := strings.Repeat(canarySecret, MaxSecretBytes/len(canarySecret)+1)
	cases := map[string]Record{
		"an id":         Record{ID: bad, Owner: "o", Kind: KindCredential}.WithSecret([]byte(canarySecret)),
		"an owner":      Record{ID: "i", Owner: bad, Kind: KindCredential}.WithSecret([]byte(canarySecret)),
		"a kind":        Record{ID: "i", Owner: "o", Kind: Kind(bad)}.WithSecret([]byte(canarySecret)),
		"a meta key":    {ID: "i", Owner: "o", Kind: KindCredential, Meta: map[string]string{bad: canaryMeta}},
		"a meta value":  {ID: "i", Owner: "o", Kind: KindCredential, Meta: map[string]string{"k": "\xff" + canaryMeta}},
		"a long meta":   {ID: "i", Owner: "o", Kind: KindCredential, Meta: map[string]string{"k": long}},
		"a long secret": Record{ID: "i", Owner: "o", Kind: KindCredential}.WithSecret([]byte(long)),
		"a conflict":    Record{ID: "canary-id", Owner: "another-owner", Kind: KindCredential}.WithSecret([]byte(canarySecret)),
	}
	for name, rec := range cases {
		err := f.store.Put(ctx, rec)
		require.Error(t, err, name)
		requireNoCanary(t, "the error for "+name, err.Error())
	}
	for name, err := range map[string]error{
		"get":   func() error { _, getErr := f.store.Get(ctx, bad); return getErr }(),
		"list":  func() error { _, listErr := f.store.List(ctx, bad, ""); return listErr }(),
		"del":   f.store.Delete(ctx, bad),
		"erase": f.store.EraseOwner(ctx, bad),
	} {
		require.Error(t, err, name)
		requireNoCanary(t, "the error of "+name, err.Error())
	}
	for _, sentinel := range []error{
		ErrLocked, ErrNoCustody, ErrCustodyLocked, ErrKeyMissing, ErrKindMismatch, ErrDamaged, ErrUnsupportedVersion,
		ErrRecordDamaged, ErrNotFound, ErrInvalid, ErrTooLarge, ErrStoreFull, ErrConflict, ErrStoreExhausted, ErrIO,
		ErrCommitIncomplete, ErrNotVerified, errNotSerializable, errMalformed, errUnsupportedVersion, errLockBlocked, errNothingToMove,
	} {
		requireNoCanary(t, sentinel.Error(), sentinel.Error())
	}
}

func TestTheErrorsOfALockedStoreAndOfAFailedWriteNameNoPathAndNoKey(t *testing.T) {
	f := newFixture(t)
	f.custody.fixed = []byte(canaryKey)
	f.put(canaryRecord())
	collected := []error{}
	for _, step := range []string{stepTempCreate, stepParkRename, stepInstallDirSync, stepWipeOld} {
		hook := &recorder{also: map[string]bool{step: true}}
		f.store = f.open(hook.fault)
		collected = append(collected, f.store.Put(context.Background(), canaryRecord()))
	}
	f.custody.set(keycustody.ErrLocked, nil, nil)
	_, getErr := f.store.Get(context.Background(), "canary-id")
	collected = append(collected, getErr)
	f.custody.set(errors.New(f.dir+" "+canaryKey), nil, nil) // A custody that puts a path and a key in its own error.
	locked := f.open(nil)
	collected = append(collected, locked.Delete(context.Background(), "canary-id"))

	for _, err := range collected {
		require.Error(t, err)
		requireNoCanary(t, "an error", err.Error())
		assert.NotContains(t, err.Error(), f.dir, "an error does not name a path")
	}
	assert.Equal(t, LockedNoCustody, locked.State(), "an error of the custody that is none of its own is a lock, and its text is dropped")
}

func TestARecordInAnUnexportedFieldOfAnotherStructShowsNoSecret(t *testing.T) {
	// fmt does not call the methods of a value in an unexported field, so the secret is not a field
	// of the Record: it is behind a pointer to an unexported type, which fmt prints as an address.
	// Meta is not secret and is left out of the canary here.
	rec := record("canary-id", "canary-owner", KindCredential, canarySecret)
	type outer struct {
		byValue    Record
		byPointer  *Record
		inSlice    []Record
		inMap      map[string]Record
		inPointers []*Record
	}
	nested := outer{byValue: rec, byPointer: &rec, inSlice: []Record{rec}, inMap: map[string]Record{"a": rec}, inPointers: []*Record{&rec}}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for name, value := range map[string]any{"outer": nested, "outer pointer": &nested} {
			requireNoCanary(t, verb+" of "+name, fmt.Sprintf(verb, value))
		}
	}
	asJSON, err := json.Marshal(nested) //nolint:staticcheck // SA9005: that JSON skips an unexported field is what this checks
	require.NoError(t, err)
	requireNoCanary(t, "JSON", string(asJSON))
	var encoded bytes.Buffer
	require.Error(t, gob.NewEncoder(&encoded).Encode(nested), "gob has no exported field to encode")
	requireNoCanary(t, "gob", encoded.String())
}
