package credentialstore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// variant is what one of the three names holds in a directory that a test builds.
type variant int

const (
	vAbsent    variant = iota // no file
	vGenN                     // a whole generation, the older of two
	vGenN1                    // a whole generation, the newer of two
	vZeroed                   // a generation overwritten in place with zeros
	vTruncated                // half of a generation
	vGarbage                  // bytes that were never a generation
	vForged                   // the structure of a generation under a tag that does not verify
)

func variantName(v variant) string {
	return map[variant]string{
		vAbsent: "absent", vGenN: "generation N", vGenN1: "generation N+1",
		vZeroed: "zeroed", vTruncated: "truncated", vGarbage: "garbage", vForged: "forged",
	}[v]
}

// everyVariant is each thing a name can hold.
func everyVariant() []variant {
	return []variant{vAbsent, vGenN, vGenN1, vZeroed, vTruncated, vGarbage, vForged}
}

// compactVariants are the five that make the shapes of directory: a generation of each kind, nothing, zeros and a forgery.
func compactVariants() []variant {
	return []variant{vAbsent, vGenN, vGenN1, vZeroed, vForged}
}

// isGenuine says that the variant is a generation of the store: whole, with its tag.
func isGenuine(v variant) bool { return v == vGenN || v == vGenN1 }

// hasStructure says that the variant parses as a generation, whether or not its tag verifies.
func hasStructure(v variant) bool { return isGenuine(v) || v == vForged }

func generationOf(v variant) int {
	if v == vGenN1 {
		return 2
	}
	return 1
}

// generations are the two generations of one store that the directories are built from.
type generations struct {
	older, newer               []byte
	olderRecords, newerRecords map[string]string
}

func newGenerations(t *testing.T) (*fixture, generations) {
	t.Helper()
	base := newFixture(t)
	base.put(record("r1", "alpha", KindCredential, "first"))
	older := base.storeBytes()
	base.put(record("r2", "alpha", KindCredential, "second"))
	newer := base.storeBytes()
	olderRecords := map[string]string{"r1": held("alpha", KindCredential, "first")}
	return base, generations{
		older: older, newer: newer, olderRecords: olderRecords,
		newerRecords: map[string]string{"r1": olderRecords["r1"], "r2": held("alpha", KindCredential, "second")},
	}
}

// bytesOf is the file that holds the variant; nil for no file.
func (g generations) bytesOf(v variant) []byte {
	switch v {
	case vAbsent:
		return nil
	case vGenN:
		return bytes.Clone(g.older)
	case vGenN1:
		return bytes.Clone(g.newer)
	case vZeroed:
		return make([]byte, len(g.newer))
	case vTruncated:
		return bytes.Clone(g.newer[:len(g.newer)/2])
	case vGarbage:
		return []byte("this was never a generation of a store, and has no structure")
	case vForged:
		forged := bytes.Clone(g.newer)
		forged[len(forged)-1] ^= 1
		return forged
	}
	return nil
}

func (g generations) recordsOf(v variant) map[string]string {
	if v == vGenN {
		return g.olderRecords
	}
	return g.newerRecords
}

// expectation is what Open must make of a directory.
type expectation struct {
	state   State
	records map[string]string // What a Ready store holds.
	names   []string          // The names left of the three, sorted.
	// untouched says that not a byte of the directory changed.
	untouched bool
	// winner is the slot of the generation that is the store's, or -1.
	winner int
}

// expect is the rule, stated from the outside and without the store's code. The files are in the order
// the temporary file, the store file, the old file.
//
// A store file that is there and is neither a genuine generation nor zeros (torn, garbage, or with the
// structure of a generation and a tag that does not verify) is never replaced from another file: the store
// is locked and nothing is touched. A store file that is zeros is the wipe of this package, and is as good
// as absent for a genuine temporary file, which is made the store's over it. With the store file absent
// (and not zeros) a genuine temporary file can be made the store's or, with no temporary file at all, a
// genuine old file. A directory with no store file that is neither is empty, if all it holds is junk and
// zeros (which are removed), and locked, with nothing touched, if it holds an old file that is junk and not
// zeros, or anything with the structure of a generation that cannot be made the store's (a bad tag, a
// genuine old file beside a temporary file that is not a generation, or beside a store file of zeros). The
// genuine files must not grow in generation along the order, or the directory is not one a write could have
// left: it is locked and not touched. Otherwise the first genuine one is the store's. Everything else is
// removed, whatever it is: no generation older than the store's is kept in either mode.
func (g generations) expect(inOrder [slots]variant) expectation {
	var present []string
	for slot, v := range inOrder {
		if v != vAbsent {
			present = append(present, slotNames()[slot])
		}
	}
	locked := expectation{state: LockedDamaged, records: nil, names: present, untouched: true, winner: -1}
	fresh, store, old := inOrder[slotNew], inOrder[slotStore], inOrder[slotOld]
	if store != vAbsent && store != vZeroed && !isGenuine(store) {
		return locked
	}
	promotable := isGenuine(fresh) || (store == vAbsent && fresh == vAbsent && isGenuine(old))
	if !isGenuine(store) && !promotable {
		if hasStructure(fresh) || hasStructure(old) || old == vTruncated || old == vGarbage {
			return locked
		}
		return expectation{state: Empty, records: map[string]string{}, names: nil, untouched: false, winner: -1}
	}
	winner, last := -1, 0
	for slot, v := range inOrder {
		if !isGenuine(v) {
			continue
		}
		generation := generationOf(v)
		switch {
		case winner == -1:
			winner, last = slot, generation
		case generation > last:
			return locked
		default:
			last = generation
		}
	}
	return expectation{state: Ready, records: g.recordsOf(inOrder[winner]), names: []string{storeName}, untouched: false, winner: winner}
}

// matrixMode is how the matrix's stores flush the directory.
type matrixMode struct {
	name  string
	flush func() (bool, error)
	weak  bool
}

func matrixModes() []matrixMode {
	return []matrixMode{
		{name: "the directory is flushed", flush: flushPretended, weak: false},
		{name: "the directory cannot be flushed", flush: flushUnsupported, weak: true},
	}
}

// storeNames is the names of the files in a directory that belong to the store: the lock file is left out.
func storeNames(t *testing.T, dir string) []string {
	t.Helper()
	return fileNames(t, dir)
}

func onlyZeros(data []byte) bool {
	return !slices.ContainsFunc(data, func(b byte) bool { return b != 0 })
}

// clearDirectory removes the files of the store, and keeps the lock file.
func clearDirectory(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.Name() != lockName {
			require.NoError(t, os.Remove(filepath.Join(dir, entry.Name())))
		}
	}
}

// buildDirectory writes the variants in their names.
func buildDirectory(t *testing.T, dir string, g generations, inOrder [slots]variant) [slots][]byte {
	t.Helper()
	clearDirectory(t, dir)
	var originals [slots][]byte
	for slot, v := range inOrder {
		data := g.bytesOf(v)
		if data == nil {
			continue
		}
		originals[slot] = data
		require.NoError(t, os.WriteFile(filepath.Join(dir, slotNames()[slot]), data, 0o600))
	}
	return originals
}

func runMatrixCase(t *testing.T, f *fixture, g generations, mode matrixMode, inOrder [slots]variant) {
	t.Helper()
	originals := buildDirectory(t, f.dir, g, inOrder)
	before := snapshot(t, f.dir)
	want := g.expect(inOrder)
	wiped := newRemovals(f.dir)
	hook := &recorder{hook: wiped.observe}

	store, err := open(context.Background(), f.root, f.custody, f.clock.Now, hook.fault, withFlush(mode.flush))

	require.NoError(t, err)
	assert.Equal(t, want.state, store.State(), "the state")
	assert.ElementsMatch(t, want.names, storeNames(t, f.dir), "the files that are left")
	if want.untouched {
		assert.Equal(t, before, snapshot(t, f.dir), "a locked directory is not touched")
		assert.Empty(t, wiped.seen, "and nothing was overwritten or removed")
	}
	for name, data := range wiped.seen {
		assert.True(t, onlyZeros(data), "%s was overwritten with zeros before it was removed", name)
	}
	if want.state == Ready {
		live, readErr := os.ReadFile(f.storePath())
		require.NoError(t, readErr)
		assert.True(t, bytes.Equal(originals[want.winner], live), "the store file is the winner's, byte for byte")
		assert.Equal(t, want.records, contents(t, store), "the records")
	}
}

func runMatrix(t *testing.T, variants []variant) {
	t.Helper()
	for _, mode := range matrixModes() {
		t.Run(mode.name, func(t *testing.T) {
			f, g := newGenerations(t)
			for _, s := range variants {
				for _, n := range variants {
					for _, o := range variants {
						name := fmt.Sprintf("store %s, new %s, old %s", variantName(s), variantName(n), variantName(o))
						t.Run(name, func(t *testing.T) {
							var inOrder [slots]variant
							inOrder[slotNew], inOrder[slotStore], inOrder[slotOld] = n, s, o
							runMatrixCase(t, f, g, mode, inOrder)
						})
					}
				}
			}
		})
	}
}

func TestEveryDirectoryOfThreeFilesEndsOnTheNewestWholeGenerationOrIsLockedWithEveryFileKept(t *testing.T) {
	runMatrix(t, compactVariants())
}

func TestEveryDirectoryOfThreeFilesEndsOnTheNewestWholeGenerationOrIsLockedWithEveryFileKeptExhaustively(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every one of the 343 directories, in both flush modes")
	}
	runMatrix(t, everyVariant())
}

// A power loss where the directory is not flushed can undo the renames of a change that removed records and
// keep the overwrite of the generation it replaced: zeros are then under the name that generation had. They
// are this package's own wipe, and are as good as no file. A whole temporary file is made the store's over
// them (rolled forward, never back); with a whole old file and no temporary file the old file is; with
// neither the store is empty. A store file that is half zeros, or has a bit flipped, is not the wipe: it is
// damaged, and is never repaired from a candidate.
func TestAPowerLossWithoutAFlushedDirectoryNeverLeavesNeitherGeneration(t *testing.T) {
	for _, mode := range matrixModes() {
		t.Run(mode.name, func(t *testing.T) {
			base, g := newGenerations(t)
			for _, shape := range powerLossShapes(g) {
				t.Run(shape.name, func(t *testing.T) { requirePowerLossShape(t, base, mode, shape) })
			}
		})
	}
}

// powerLossShape is a directory that a power loss can leave, and what Open makes of it.
type powerLossShape struct {
	name             string
	store, temp, old []byte
	state            State
	records          map[string]string
}

func powerLossShapes(g generations) []powerLossShape {
	halfZeroed := bytes.Clone(g.older)
	clear(halfZeroed[len(halfZeroed)/2:])
	flipped := bytes.Clone(g.older)
	flipped[len(flipped)-1] ^= 1
	zeros := make([]byte, len(g.newer))
	nothing := map[string]string{}
	return []powerLossShape{
		{"the old file is zeros, and the new file is whole", nil, g.newer, zeros, Ready, g.newerRecords},
		{"the old file is half zeros, and the new file is whole", nil, g.newer, halfZeroed, Ready, g.newerRecords},
		{"the store file is zeros, and the new file is whole", zeros, g.newer, nil, Ready, g.newerRecords},
		{"the store file is zeros and the old file is zeros", zeros, g.newer, zeros, Ready, g.newerRecords},
		{"the store file is zeros and the old file is whole", zeros, nil, g.older, LockedDamaged, nil},
		{"the store file is zeros, alone", zeros, nil, nil, Empty, nothing},
		{"the store file is zeros, and so are the others", zeros, zeros, zeros, Empty, nothing},
		{"the store file is half zeros, and the new file is whole", halfZeroed, g.newer, nil, LockedDamaged, nil},
		{"the store file has a bit flipped, and the new file is whole", flipped, g.newer, nil, LockedDamaged, nil},
		{"the store file has a bit flipped, and the old file is whole", flipped, nil, g.older, LockedDamaged, nil},
	}
}

// requirePowerLossShape puts the shape in a copy of the fixture, opens it, and checks the result.
func requirePowerLossShape(t *testing.T, base *fixture, mode matrixMode, shape powerLossShape) {
	t.Helper()
	f := base.clone(t)
	f.flush = mode.flush
	clearDirectory(t, f.dir)
	for name, data := range map[string][]byte{storeName: shape.store, tempName: shape.temp, oldName: shape.old} {
		if data != nil {
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, name), data, 0o600))
		}
	}
	before := snapshot(t, f.dir)
	_, createdBefore, deletedBefore := f.custody.counts()

	store := f.reopen()

	require.Equal(t, shape.state, store.State())
	if shape.state == LockedDamaged {
		assert.Equal(t, before, snapshot(t, f.dir), "a store file that is not a generation or zeros is never repaired from another file, and the directory is as it was")
		return
	}
	assert.Equal(t, shape.records, contents(t, store))
	if shape.state == Ready {
		assert.Equal(t, []string{storeName}, storeNames(t, f.dir), "nothing is left beside the store: the zeros are removed")
	} else {
		assert.Empty(t, storeNames(t, f.dir), "nothing is left: the zeros are removed")
	}
	_, createdAfter, deletedAfter := f.custody.counts()
	assert.Equal(t, createdBefore, createdAfter, "no key was made")
	assert.Equal(t, deletedBefore, deletedAfter, "and none deleted")
	require.NoError(t, store.Put(context.Background(), record("r3", "alpha", KindCredential, "third")), "and the store is writable")
	assert.Len(t, contents(t, f.reopen()), len(shape.records)+1)
}

// Without the key, structure alone does not say which file is the store's, so nothing is moved, and nothing is
// removed, junk included: the store is locked for the cause and the directory is as it was.
func TestWithoutTheKeyNothingIsMovedAndNothingIsRemoved(t *testing.T) {
	base, g := newGenerations(t)
	keyID := base.image().header.keyID
	causes := []struct {
		name  string
		state State
		open  func(f *fixture) keycustody.Custody
	}{
		{"the key is gone", LockedKeyMissing, func(f *fixture) keycustody.Custody {
			require.NoError(t, f.custody.Delete(context.Background(), keyID))
			return f.custody
		}},
		{"the custody is locked", LockedCustodyLocked, func(f *fixture) keycustody.Custody {
			f.custody.set(keycustody.ErrLocked, nil, nil)
			return f.custody
		}},
		{"there is no custody", LockedNoCustody, func(*fixture) keycustody.Custody { return keycustody.Unavailable{} }},
		{"the custody is of another kind", LockedKindMismatch, func(*fixture) keycustody.Custody { return newFakeCustody(productionKind) }},
	}
	directories := map[string][slots]variant{
		"a newer whole file is not made the store's":    {slotNew: vGenN1, slotStore: vGenN, slotOld: vAbsent},
		"an old file is not put back":                   {slotNew: vAbsent, slotStore: vAbsent, slotOld: vGenN},
		"junk beside a generation is not removed":       {slotNew: vGarbage, slotStore: vGenN1, slotOld: vGenN},
		"a whole file is not taken for junk or for not": {slotNew: vForged, slotStore: vAbsent, slotOld: vZeroed},
	}
	for _, cause := range causes {
		t.Run(cause.name, func(t *testing.T) {
			for name, inOrder := range directories {
				t.Run(name, func(t *testing.T) {
					f := base.clone(t)
					buildDirectory(t, f.dir, g, inOrder)
					custody := cause.open(f)
					before := snapshot(t, f.dir)
					created, deleted := madeAndDeleted(f.custody, custody)

					store, err := Open(context.Background(), f.root, custody, f.clock.Now)

					require.NoError(t, err)
					assert.Equal(t, cause.state, store.State())
					assert.Equal(t, before, snapshot(t, f.dir), "not a byte of the directory changed: nothing was moved or removed")
					createdAfter, deletedAfter := madeAndDeleted(f.custody, custody)
					assert.Equal(t, created, createdAfter)
					assert.Equal(t, deleted, deletedAfter)
				})
			}
		})
	}
}

// madeAndDeleted is how many keys the custodies that a test gave to a store have made and deleted.
func madeAndDeleted(custodies ...keycustody.Custody) (int, int) {
	made, deleted := 0, 0
	seen := map[*fakeCustody]bool{}
	for _, custody := range custodies {
		fake, ok := custody.(*fakeCustody)
		if !ok || seen[fake] {
			continue
		}
		seen[fake] = true
		_, created, removed := fake.counts()
		made += created
		deleted += removed
	}
	return made, deleted
}

// Generations of two stores are never compared: nothing says which is the store's, so nothing is touched, and the
// custody is not asked for a key at all.
func TestGenerationsOfTwoStoresAreNeverMixed(t *testing.T) {
	f, g := newGenerations(t)
	other := newFixture(t)
	other.put(record("x1", "beta", KindBinding, "foreign"))
	foreign := other.storeBytes()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, oldName), foreign, 0o600))
	f.custody.set(nil, nil, nil)
	before := snapshot(t, f.dir)
	opened, _, _ := f.custody.counts()

	store := f.reopen()

	assert.Equal(t, LockedDamaged, store.State())
	assert.Equal(t, before, snapshot(t, f.dir), "nothing was touched")
	openedAfter, _, _ := f.custody.counts()
	assert.Equal(t, opened, openedAfter, "and the key was not asked for")
	assert.True(t, bytes.Equal(g.newer, f.storeBytes()))
}

// Where the directory cannot be flushed an add overwrites and removes the generation it supersedes too, after the
// new store file has been read back: no generation older than the current one is kept, and a directory that cannot
// be flushed does not bring one back.
func TestWhereTheDirectoryCannotBeFlushedAnAddLeavesNoOldGenerationEither(t *testing.T) {
	f := newFixtureIn(t, flushModes()[1])
	wiped := newRemovals(f.dir)
	steps := &recorder{hook: wiped.observe}
	f.store = f.open(steps.fault)
	f.put(record("r1", "alpha", KindCredential, "first"))
	first := f.storeBytes()
	assert.Empty(t, strayNames(t, f.dir), "the first write has nothing to supersede")
	steps.steps = nil

	f.put(record("r2", "alpha", KindCredential, "second"))

	assert.Empty(t, strayNames(t, f.dir), "an add leaves no old file")
	require.Contains(t, steps.steps, stepVerifyNew, "the new store file is read back")
	require.Contains(t, steps.steps, stepWipeOld)
	assert.Less(t, slices.Index(steps.steps, stepVerifyNew), slices.Index(steps.steps, stepWipeOld), "and then the superseded generation is overwritten")
	assert.True(t, wiped.zeroed(oldName), "with zeros")
	assert.Len(t, wiped.seen[oldName], len(first), "all of it")

	f.put(record("r3", "alpha", KindCredential, "third"))

	assert.Empty(t, strayNames(t, f.dir))
	again := f.reopen()
	assert.Equal(t, Ready, again.State())
	assert.Len(t, contents(t, again), 3)
	assert.Empty(t, strayNames(t, f.dir), "and an Open that can find nothing to clean leaves nothing")
}
