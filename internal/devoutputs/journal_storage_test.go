package devoutputs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devsession"
)

func TestPackedJournalRecovery(t *testing.T) {
	ctx := t.Context()
	w, plan, consumer := compositionFixture(t)
	writer, err := BeginCompositionInstall(ctx, w, plan)
	require.NoError(t, err)
	store := filepath.Join(w.Root, "node_modules")
	for i := range packThreshold {
		writeOutput(t, filepath.Join(store, fmt.Sprintf("module-%d.js", i)), "export default 1")
	}
	require.NoError(t, writer.Finish(ctx))
	s, err := newScope(w)
	require.NoError(t, err)
	raw, err := readJournalBytes(s.path)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(raw, []byte(journalMagic)))
	recentSnapshot.Store(nil)
	report, err := Inspect(ctx, w, nil)
	require.NoError(t, err)
	require.True(t, report.Ready)
	after, err := readJournalBytes(s.path)
	require.NoError(t, err)
	require.Equal(t, raw, after)

	// A warm metadata read never exempts the actual store from validation.
	file := filepath.Join(store, "module-0.js")
	writeOutput(t, file, "export default 2")
	_, err = BeginVite(ctx, w, consumer)
	require.Error(t, err)
	writeOutput(t, file, "export default 1")
	require.NoError(t, locked(ctx, s, func(j *journal) error {
		entry := j.Entries[aggregateKey(w.Root)]
		j.Restoring = true
		if allocationErr := allocateRemoval(s, j, entry, "", entry.Expected); allocationErr != nil {
			return allocationErr
		}
		return os.Rename(store, entry.Pending.Backup)
	}))
	recentSnapshot.Store(nil)
	require.NoError(t, Restore(ctx, w))
	require.NoDirExists(t, store)
	require.NoFileExists(t, s.path)
}

func TestPackedJournalMigrationAndIsolation(t *testing.T) {
	w, _ := outputFixture(t)
	s, err := newScope(w)
	require.NoError(t, err)
	require.NoError(t, ensureMetadataDirectory(s, s.directory))
	spec, err := s.spec(w.Root, modules)
	require.NoError(t, err)
	key := keyOf(spec)
	values := snapshot{".": {Kind: "directory", Identity: "root"}}
	for i := range packThreshold {
		values[strconv.Itoa(i)] = item{Kind: "file", Hash: strconv.Itoa(i)}
	}
	j := emptyJournal(s)
	j.Entries[key] = &outputEntry{Spec: spec, Expected: values}
	require.NoError(t, devsession.WritePrivateJSON(s.path, &j))
	legacy, err := readJournal(s)
	require.NoError(t, err)
	require.NoError(t, save(s, &legacy))
	first, err := readJournalBytes(s.path)
	require.NoError(t, err)
	loaded, err := readJournal(s)
	require.NoError(t, err)
	loaded.Entries[key].Expected["1"] = item{Kind: "file", Hash: "2"}
	original, err := readJournal(s)
	require.NoError(t, err)
	require.True(t, maps.Equal(values, original.Entries[key].Expected))
	require.NoError(t, save(s, &loaded))
	recentSnapshot.Store(nil)
	updated, err := readJournal(s)
	require.NoError(t, err)
	require.Equal(t, "2", updated.Entries[key].Expected["1"].Hash)
	old, err := decodeJournal(s, first, false)
	require.NoError(t, err)
	require.True(t, maps.Equal(values, old.Entries[key].Expected))

	const prefix = len(journalMagic) + sha256.Size
	n := int(binary.LittleEndian.Uint64(first[prefix:]))
	bad := bytes.Clone(first)
	bad[prefix+8] ^= 1
	for _, input := range [][]byte{bad, first[:prefix], first[:len(first)-1], first[prefix+8+n:]} {
		_, decodeErr := decodeJournal(s, input, false)
		require.Error(t, decodeErr)
	}
	// Exercise stream validation independently from the frame checksum.
	binary.LittleEndian.PutUint64(bad[prefix:], ^uint64(0))
	sum := sha256.Sum256(bad[prefix:])
	copy(bad[len(journalMagic):], sum[:])
	_, err = decodeJournal(s, bad, false)
	require.Error(t, err)
	_, err = unpackSnapshot(first[prefix+8 : prefix+8+n+1])
	require.Error(t, err)
	updated.Entries[key].Expected["../outside"] = item{Kind: "file"}
	require.NoError(t, save(s, &updated))
	_, err = readJournal(s)
	require.ErrorContains(t, err, "escapes")
}
