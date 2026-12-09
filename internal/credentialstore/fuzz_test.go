package credentialstore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// fuzzKey is the custody key of the files the fuzz seeds are made with.
func fuzzKey() []byte { return bytes.Repeat([]byte{0x11}, 32) }

// fuzzSeedFile makes a valid file, keyed by fuzzKey, holding the records, in the way the store would.
func fuzzSeedFile(tb testing.TB, records ...Record) []byte {
	tb.Helper()
	image := &fileImage{
		header: header{
			version:    formatVersion,
			storeID:    [storeIDSize]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			generation: 3,
			custody:    keycustody.KindDevelopmentFile,
			keyID:      keycustody.KeyID(strings.Repeat("ab", 16)),
		},
		entries: nil,
	}
	keys, err := newKeySet(fuzzKey(), image.header.storeID)
	require.NoError(tb, err)
	defer keys.wipe()
	for _, rec := range records {
		rec.Updated = time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
		err = image.put(keys, &rec)
		require.NoError(tb, err)
	}
	return image.file(keys)
}

func fuzzSeedRecords() []Record {
	return []Record{
		withMeta(record("db-1", "kubernetes", KindCredential, "s3cret"), "account", "ops"),
		record("db-1-binding", "kubernetes", KindBinding, ""),
	}
}

// checkAccepted checks what must hold of a file the parser accepted: it is one that the store would
// have written, byte for byte, within the limits; and each of its records, opened under a key whose
// tag is not in question, either fails to authenticate or comes back as the record it is labelled.
func checkAccepted(t *testing.T, data []byte, image *fileImage) {
	t.Helper()
	tag := data[len(data)-fileTagSize:]
	if !bytes.Equal(append(image.encode(), tag...), data) {
		t.Fatalf("an accepted file of %d bytes is not written back as it was", len(data))
	}
	if len(image.entries) > MaxRecords || len(data) > maxFileBytes {
		t.Fatalf("a file beyond the limits was accepted")
	}
	keys, err := newKeySet(fuzzKey(), image.header.storeID)
	if err != nil {
		t.Fatalf("keys: %v", err)
	}
	defer keys.wipe()
	for i := range image.entries {
		e := &image.entries[i]
		record, openErr := keys.open(&image.header, e)
		if openErr == nil && (record.ID != e.id || record.Owner != e.owner || record.Kind != e.kind) {
			t.Fatalf("a record opened as another")
		}
		if openErr != nil && !errors.Is(openErr, ErrRecordDamaged) {
			t.Fatalf("opening a record failed with an unclassed error")
		}
	}
}

// FuzzParseFile feeds arbitrary bytes to the parser of the store file. Whatever they are, the parser
// must not panic or allocate beyond the size of the input, and it must answer malformed or unsupported
// and nothing else; checkAccepted says what holds of a file it accepts.
//
// Run it with
//
//	go test ./internal/credentialstore -run '^$' -fuzz FuzzParseFile -fuzztime 60s
//
// and the seeds in testdata run with every ordinary test run.
func FuzzParseFile(f *testing.F) {
	valid := fuzzSeedFile(f, fuzzSeedRecords()...)
	f.Add(valid)
	version1 := bytes.Clone(valid) // The parser reads the structure and not the tag: the same file, in the number of the version before.
	binary.BigEndian.PutUint16(version1[len(fileMagic):], legacyFormatVersion)
	f.Add(version1)
	f.Add(fuzzSeedFile(f))
	f.Add(valid[:len(valid)/2])
	f.Add(valid[:len(valid)-1])
	f.Add([]byte(fileMagic))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		image, err := parseFile(data, maxFileBytes)
		if err != nil {
			if !errors.Is(err, errMalformed) && !errors.Is(err, errUnsupportedVersion) {
				t.Fatalf("the parser answered with an error that is neither malformed nor unsupported")
			}
			return
		}
		checkAccepted(t, data, image)
	})
}
