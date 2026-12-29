package organization

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// protected is a store with one revision after another: a mark before the last change, and one in it.
func protected(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}, {Connection: "b", Target: "t2"}})
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("a", "environment", "prod"))
	r.must("ann", r.sets("b", "environment", "prod"))
	return r
}

func TestAHostWithoutTheFileStartsAsBefore(t *testing.T) {
	r := newRig(t)
	assert.Equal(t, Opening{State: StateNew}, r.Opening())
	assert.Zero(t, r.Snapshot().Revision())
	r.restart()
	assert.Equal(t, StateNew, r.Opening().State)
	assert.Empty(t, r.names(), "a host that has nothing to say writes nothing")
	assert.Empty(t, r.settings.held)
}

// One bit is flipped in every byte of the file, and the file is cut at every length. None is read as something else than it was.
func TestEveryDamagedByteAndEveryCutIsNoticed(t *testing.T) {
	r := protected(t)
	r.Close()
	good := r.read(FileName)
	_, err := decode(good)
	require.NoError(t, err)
	for i := range good {
		bad := slices.Clone(good)
		bad[i] ^= 1 << (i % 8)
		_, err = decode(bad)
		require.ErrorIs(t, err, errDamaged, "byte %d", i)
		_, err = decode(good[:i])
		require.ErrorIs(t, err, errDamaged, "cut at %d", i)
	}
	_, err = decode(append(slices.Clone(good), ' '))
	require.ErrorIs(t, err, errDamaged)
}

// What a host does with a file that is not the one it saved last: it says so, it uses the newest sound one, and the write after it works.
func TestAStartAfterDamage(t *testing.T) {
	flip := func(at func(size int) int) func(*rig, string) {
		return func(r *rig, name string) {
			raw := r.read(name)
			raw[at(len(raw))] ^= 4
			r.put(name, raw)
		}
	}
	middle := flip(func(size int) int { return size / 2 })
	remove := func(r *rig, name string) { require.NoError(r.t, os.Remove(r.path(name))) }
	cut := func(to int64) func(*rig, string) {
		return func(r *rig, name string) { require.NoError(r.t, os.Truncate(r.path(name), to)) }
	}
	for name, c := range map[string]struct {
		do func(r *rig, before []byte)
		// want is what is told, and lost whether the last change is.
		want    State
		lost    bool
		nothing bool
		aside   int
	}{
		"nothing":                    {do: func(*rig, []byte) {}, want: StateSound},
		"a bit of the first line":    {do: func(r *rig, _ []byte) { flip(func(int) int { return 3 })(r, FileName) }, want: StateRecovered, lost: true, aside: 1},
		"a bit in the middle":        {do: func(r *rig, _ []byte) { middle(r, FileName) }, want: StateRecovered, lost: true, aside: 1},
		"a bit of the last byte":     {do: func(r *rig, _ []byte) { flip(func(size int) int { return size - 1 })(r, FileName) }, want: StateRecovered, lost: true, aside: 1},
		"a cut":                      {do: func(r *rig, _ []byte) { cut(200)(r, FileName) }, want: StateRecovered, lost: true, aside: 1},
		"no byte left":               {do: func(r *rig, _ []byte) { cut(0)(r, FileName) }, want: StateRecovered, lost: true, aside: 1},
		"zeros":                      {do: func(r *rig, _ []byte) { r.put(FileName, make([]byte, len(r.read(FileName)))) }, want: StateRecovered, lost: true, aside: 1},
		"the file is gone":           {do: func(r *rig, _ []byte) { remove(r, FileName) }, want: StateRecovered, lost: true},
		"the one before is damaged":  {do: func(r *rig, _ []byte) { middle(r, previousName) }, want: StateSound, aside: 1},
		"the one before is gone":     {do: func(r *rig, _ []byte) { remove(r, previousName) }, want: StateSound},
		"an older one in its place":  {do: func(r *rig, before []byte) { r.put(FileName, before); remove(r, previousName) }, want: StateRecovered, lost: true},
		"older than the one before":  {do: func(r *rig, before []byte) { r.put(previousName, r.read(FileName)); r.put(FileName, before) }, want: StateRecovered},
		"both damaged, and the copy": {do: func(r *rig, _ []byte) { middle(r, FileName); middle(r, previousName) }, want: StateRecovered, lost: true, aside: 2},
		"nothing sound is left": {
			do: func(r *rig, _ []byte) {
				middle(r, FileName)
				middle(r, previousName)
				middle(r, r.newestCopyName())
			},
			want: StateLost, lost: true, nothing: true, aside: 3,
		},
		"everything is gone": {
			do: func(r *rig, _ []byte) {
				remove(r, FileName)
				remove(r, previousName)
				remove(r, r.newestCopyName())
			},
			want: StateLost, lost: true, nothing: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := protected(t)
			r.Close()
			r.start()
			before := r.read(FileName)
			_, flagged := r.settings.flag(t)
			last := r.must("ann", r.sets("b", "note", "the last change"))
			r.Close()
			require.Less(t, flagged, last.Revision)
			copied, err := decode(r.read(r.newestCopyName()))
			require.NoError(t, err)
			require.Equal(t, last.Revision, copied.Revision, "the copy of the day is of its last change once the host has ended")
			r.put(r.newestCopyName(), before) // As after a host that did not end by itself.

			c.do(r, before)
			r.start()

			opening := r.Opening()
			assert.Equal(t, c.want, opening.State)
			assert.Len(t, opening.Damaged, c.aside)
			assert.Equal(t, last.Revision, opening.Known)
			assert.Equal(t, c.nothing, opening.AsOf.IsZero(), "how old what was used is")
			if !c.nothing {
				assert.True(t, r.marks("a").Environment.Set, "what was said before the last change is there")
				there := r.marks("b").Note.Set
				assert.NotEqual(t, c.lost, there)
			}
			aside := slices.DeleteFunc(r.names(), func(name string) bool { return !strings.Contains(name, ".invalid.") })
			assert.Len(t, aside, c.aside, "a damaged file is kept")

			told := c.want == StateRecovered || c.want == StateLost
			if told {
				require.Len(t, r.Snapshot().Recoveries(), 1)
				recovery := r.Snapshot().Recoveries()[0]
				assert.Equal(t, c.want, recovery.State)
				assert.Equal(t, opening.From, recovery.From)
				assert.Equal(t, opening.Revision, recovery.Revision)
				assert.Equal(t, last.Revision, recovery.Known)
				assert.Equal(t, r.Snapshot().Revision(), recovery.Noted)
			}
			again := r.must("ann", r.sets("b", "note", "after"))
			assert.Greater(t, again.Revision, last.Revision, "above the file and above what was told")
			r.restart()
			assert.Equal(t, StateSound, r.Opening().State)
			assert.Equal(t, "after", r.marks("b").Note.Value)
			assert.Equal(t, told, len(r.Snapshot().Recoveries()) == 1, "until a person confirms it")
			require.NoError(t, r.Confirm(as("ann"), r.Snapshot().Revision()))
			r.restart()
			assert.Empty(t, r.Snapshot().Recoveries())
		})
	}
}

func (r *rig) newestCopyName() string { return files{dir: r.dir, sync: r.sync}.newestCopy() }

func TestAFileThatIsDamagedUnderTheRunningHostIsWrittenWholeAgain(t *testing.T) {
	for name, do := range map[string]func(path string) error{
		"cut":     func(path string) error { return os.Truncate(path, 100) },
		"emptied": func(path string) error { return os.Truncate(path, 0) },
		"deleted": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			r := protected(t)
			require.NoError(t, do(r.path(FileName)))
			r.must("ann", r.sets("a", "note", "one"))
			r.must("ann", r.sets("b", "note", "two"))
			r.restart()
			assert.Equal(t, StateSound, r.Opening().State)
			assert.Equal(t, "one", r.marks("a").Note.Value)
			assert.Equal(t, "two", r.marks("b").Note.Value)
			assert.True(t, r.marks("b").Environment.Set)
		})
	}
}

func TestTheFlagTellsAnInstallationFromALoss(t *testing.T) {
	r := protected(t)
	r.Close()
	channel, revision := r.settings.flag(t)
	assert.Equal(t, "stable", channel)
	assert.Equal(t, r.Snapshot().Revision(), revision)
	emptied := t.TempDir()
	full := r.dir

	r.dir = emptied
	r.start()
	assert.Equal(t, StateLost, r.Opening().State, "this channel had a file")
	r.Close()

	r.dir, r.channel = t.TempDir(), "feature-x"
	r.start()
	assert.Equal(t, StateNew, r.Opening().State, "an older version copied the settings and not the file")
	assert.Equal(t, "stable", r.Opening().OtherChannel)
	assert.Equal(t, StateMissing, r.Snapshot().Recoveries()[0].State)
	assert.Equal(t, "stable", r.Snapshot().Recoveries()[0].Channel)
	r.must("ann", r.sets("a", "note", "x"))
	r.restart()
	assert.Equal(t, Opening{State: StateSound, From: FileName, AsOf: r.Opening().AsOf, Revision: r.Snapshot().Revision(), Known: r.Snapshot().Revision()}, r.Opening())
	assert.Len(t, r.Snapshot().Recoveries(), 1)
	r.Close()

	r.dir, r.settings = full, &keptSettings{held: map[string][]byte{}}
	r.start()
	assert.Equal(t, StateSound, r.Opening().State, "a file without a flag is used")
	assert.True(t, r.marks("a").Environment.Set)
}

func TestTheFlagIsWrittenOnceASecondAndNeverLeads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		first := r.must("ann", r.sets("c", "note", "0"))
		synctest.Wait()
		_, flagged := r.settings.flag(t)
		require.Equal(t, first.Revision, flagged)
		var last Result
		for i := range 5 {
			last = r.must("ann", r.sets("c", "note", strconv.Itoa(i)))
			synctest.Wait()
		}
		_, flagged = r.settings.flag(t)
		assert.Equal(t, first.Revision, flagged, "it lags")
		time.Sleep(flagEvery)
		synctest.Wait()
		_, flagged = r.settings.flag(t)
		assert.Equal(t, last.Revision, flagged)

		r.flushes(func(*os.File) error { return errors.New("no space left") })
		r.Listed("acme", []Listed{{Connection: "c", Target: "t1"}})
		time.Sleep(2 * flagEvery)
		synctest.Wait()
		_, flagged = r.settings.flag(t)
		assert.Equal(t, last.Revision, flagged, "what is not in the file is not in the flag")
		r.flushes(memoryOnly)
		time.Sleep(tryAgain + flagEvery)
		synctest.Wait()
		_, flagged = r.settings.flag(t)
		assert.Equal(t, last.Revision+1, flagged, "evidence that could not be saved is written again")
		r.Close()
	})
}

// A byte of the file goes bad while the host runs, for three days. The copies are of memory, so all of them are good.
func TestTheDailyCopiesAreOfMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := protected(t)
		synctest.Wait()
		for day := range 5 {
			raw := r.read(FileName)
			raw[len(raw)/2] ^= 1
			r.put(FileName, raw)
			r.must("ann", r.sets("a", "note", fmt.Sprint("day ", day)))
			r.must("ann", r.sets("a", "owner", fmt.Sprint("day ", day)))
			synctest.Wait()
			time.Sleep(24 * time.Hour)
		}
		synctest.Wait()
		copies, err := filepath.Glob(r.path(copyPattern))
		require.NoError(t, err)
		require.Len(t, copies, keptCopies)
		for _, path := range copies {
			d, readErr := decode(r.read(filepath.Base(path)))
			require.NoError(t, readErr, path)
			assert.NotEmpty(t, d.Marks)
		}
		r.Close()
	})
}

func TestACopyThatCannotBeWrittenDropsNoOlderOne(t *testing.T) {
	r := protected(t)
	r.Close()
	in := files{dir: r.dir, sync: r.sync}
	good := r.read(FileName)
	for day := range 3 {
		require.NoError(t, in.keepCopy(good, time.Date(2020, 1, day+1, 0, 0, 0, 0, time.UTC), nil))
	}
	before := r.names()
	in.sync = func(*os.File) error { return errors.New("no space left") }
	require.Error(t, in.keepCopy(good, time.Date(2020, 1, 9, 0, 0, 0, 0, time.UTC), nil))
	assert.Equal(t, before, r.names())
	in.sync = r.sync
	require.NoError(t, in.keepCopy(good, time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC), nil))
	assert.Contains(t, r.names(), "organization.copy-2019-01-01.json", "the clock went back: the new copy is not the one that goes")
}

// A copy that nobody can read says nothing of a document that is sound, or of another copy.
func TestAnUnreadableCopyBlocksNothing(t *testing.T) {
	r := protected(t)
	r.Close()
	folder := func(name string) {
		_ = os.Remove(r.path(name))
		require.NoError(t, os.Mkdir(r.path(name), 0o700))
	}
	folder("organization.copy-2020-01-01.json")
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Equal(t, []string{"organization.copy-2020-01-01.json"}, r.Opening().Unread)
	r.must("ann", r.sets("a", "note", "x"))
	opening, err := StageForChannel(r.dir, t.TempDir(), r.now())
	require.NoError(t, err)
	assert.Equal(t, StateSound, opening.State)
	r.Close()
	folder(previousName)
	r.put(FileName, []byte("damaged"))
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State)
	assert.True(t, r.marks("a").Environment.Set)
}

// A file that nobody could read may be the last good one.
func TestAnUnreadableFileIsNeverWrittenOver(t *testing.T) {
	r := protected(t)
	r.Close()
	good := r.read(FileName)
	r.put(previousName, good)
	r.put("organization.copy-2020-01-01.json", good)
	require.NoError(t, os.Chmod(r.path(previousName), 0))
	require.NoError(t, os.Chmod(r.path("organization.copy-2020-01-01.json"), 0))
	if _, err := os.ReadFile(r.path(previousName)); err == nil {
		t.Skip("this user reads a file without permission")
	}
	copies, err := filepath.Glob(r.path("organization.copy-2*.json"))
	require.NoError(t, err)
	for _, path := range copies {
		if filepath.Base(path) != "organization.copy-2020-01-01.json" {
			require.NoError(t, os.Remove(path))
		}
	}
	r.put(FileName, []byte("damaged"))
	r.start()
	assert.Equal(t, StateLost, r.Opening().State)
	r.must("ann", r.sets("a", "note", "x"))
	r.must("ann", r.sets("a", "note", "y"))
	r.Close()
	kept := 0
	for _, name := range r.names() {
		require.NoError(t, os.Chmod(r.path(name), 0o600))
		if string(r.read(name)) == string(good) {
			kept++
		}
	}
	assert.Equal(t, 2, kept)
}

// A copy that cannot be set aside stays, and what a person changes is saved all the same. The main file is the one that a change would write over.
func TestOnlyTheMainFileBlocksAChange(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("a file is locked with chflags")
	}
	r := protected(t)
	r.Close()
	lock := func(flag, name string) {
		require.NoError(t, exec.Command("chflags", flag, r.path(name)).Run())
	}
	r.put(previousName, []byte("damaged"))
	lock("uchg", previousName)
	r.start()
	r.must("ann", r.sets("a", "note", "x"))
	r.must("ann", r.sets("a", "note", "y"))
	assert.Equal(t, "damaged", string(r.read(previousName)))
	lock("nouchg", previousName)
	r.must("ann", r.sets("a", "note", "z"))
	assert.NotEqual(t, "damaged", string(r.read(previousName)), "it is set aside when it can be")
	r.Close()

	r.put(FileName, []byte("damaged"))
	lock("uchg", FileName)
	defer lock("nouchg", FileName)
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State)
	_, err := r.change("ann", r.sets("a", "note", "x"))
	require.Error(t, err)
	assert.Equal(t, "damaged", string(r.read(FileName)))
}

// The host may end between the moment at which a damaged file is set aside and the first save.
func TestAFileThatWasSetAsideIsNoNewInstallation(t *testing.T) {
	r := protected(t)
	r.Close()
	for _, name := range r.names() {
		require.NoError(t, os.Remove(r.path(name)))
	}
	r.settings = &keptSettings{held: map[string][]byte{}}
	r.put(FileName, []byte("damaged"))
	held, err := filesIn(r.dir).find(0)
	require.NoError(t, err)
	require.NoError(t, filesIn(r.dir).setAside(held.damaged[0], time.Now()))
	r.start()
	assert.Equal(t, StateLost, r.Opening().State)
	r.must("ann", r.sets("a", "note", "x"))
	r.restart()
	assert.Equal(t, StateSound, r.Opening().State)
}

// A copy that is ahead of the file would be taken for the last document at the next start.
func TestACopyIsNeverNewerThanTheFile(t *testing.T) {
	r := newRig(t)
	r.must("ann", r.sets("a", "note", "x"))
	r.Close()
	r.start()
	r.must("ann", r.sets("a", "note", "y"))
	r.writing.Lock()
	r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}})
	r.copied = ""
	require.NoError(t, r.copyOfTheDay(true))
	copied, err := decode(r.read(r.copied))
	require.NoError(t, err)
	assert.Equal(t, r.saved, copied.Revision)
	r.writing.Unlock()
	assert.Less(t, copied.Revision, r.Snapshot().Revision())
}

func TestAReadOnlyFolderStillShowsTheSoundFile(t *testing.T) {
	r := protected(t)
	r.Close()
	good := r.read(FileName)
	r.put(FileName, []byte("damaged"))
	r.put(previousName, good)
	require.NoError(t, os.Chmod(r.dir, 0o500))
	defer func() { require.NoError(t, os.Chmod(r.dir, 0o700)) }()
	if os.WriteFile(r.path("probe"), nil, 0o600) == nil {
		t.Skip("this user writes to a read-only folder")
	}
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State)
	assert.True(t, r.marks("a").Environment.Set)
	_, err := r.change("ann", r.sets("a", "note", "x"))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), r.dir)
	require.NoError(t, os.Chmod(r.dir, 0o700))
	r.must("ann", r.sets("a", "note", "x"))
	r.restart()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Len(t, r.Snapshot().Recoveries(), 1)
}

// A file that is there and cannot be read may be a good one: the host leaves it as it is.
func TestAFileThatCannotBeOpenedIsLeftAlone(t *testing.T) {
	r := protected(t)
	r.Close()
	good := r.read(FileName)
	require.NoError(t, os.Remove(r.path(FileName)))
	require.NoError(t, os.Mkdir(r.path(FileName), 0o700)) // Nobody can read a folder as a file, root neither.
	names := r.names()
	_, err := r.open()
	require.Error(t, err)
	assert.Equal(t, names, r.names())
	require.NoError(t, os.Remove(r.path(FileName)))
	r.put(FileName, good)
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State, "the run that could not open it is told")
}

func TestTheFilesArePrivate(t *testing.T) {
	r := protected(t)
	r.Close()
	for _, name := range r.names() {
		info, err := os.Stat(r.path(name))
		require.NoError(t, err)
		if os.PathSeparator == '/' {
			assert.Equal(t, os.FileMode(privateFile), info.Mode().Perm(), name)
		}
	}
	assert.Len(t, r.names(), 4, "the document, the one before, a copy and the cache")
}

func TestAChannelGetsTheDocumentWithoutWhatWasDeleted(t *testing.T) {
	const secret = "a note that was deleted"
	r := protected(t)
	r.must("ann", r.sets("a", "note", secret))
	r.must("ann", r.sets("a", "note", "a note that stays"))
	r.Close()
	require.Contains(t, string(r.read(FileName)), secret, "an undo needs it")
	names, target := r.names(), t.TempDir()

	opening, err := StageForChannel(r.dir, target, r.now())
	require.NoError(t, err)
	assert.Equal(t, StateSound, opening.State)
	assert.Equal(t, names, r.names())
	staged, err := os.ReadFile(filepath.Join(target, FileName))
	require.NoError(t, err)
	assert.NotContains(t, string(staged), secret)

	was, addresses := asPerson(r), len(r.doc().Addresses)
	r.dir, r.channel = target, "feature-x"
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Equal(t, was, asPerson(r))
	assert.Equal(t, "a note that stays", r.marks("a").Note.Value)
	assert.Len(t, r.doc().Addresses, addresses, "the evidence comes along")
	r.must("ann", r.sets("a", "note", "more"))
}

func TestAChannelGetsNoDamagedDocument(t *testing.T) {
	r := protected(t)
	r.Close()
	target := t.TempDir()
	r.put(FileName, []byte("damaged"))
	opening, err := StageForChannel(r.dir, target, r.now())
	require.NoError(t, err)
	assert.Equal(t, StateRecovered, opening.State, "the one before is used, and that is told")
	stage := func() []Recovery {
		raw, readErr := os.ReadFile(filepath.Join(target, FileName))
		require.NoError(t, readErr)
		d, decodeErr := decode(raw)
		require.NoError(t, decodeErr)
		return d.Recoveries
	}
	require.Len(t, stage(), 1)
	assert.Equal(t, StateRecovered, stage()[0].State)
	assert.Equal(t, opening.From, stage()[0].From)
	there := &rig{t: t, dir: target, settings: r.settings, channel: "feature-x", now: time.Now, log: &keptLog{}}
	there.flushes(memoryOnly)
	there.start()
	there.restart()
	assert.Len(t, there.Snapshot().Recoveries(), 1, "it is told there, once")
	there.Close()
	r.settings = &keptSettings{held: map[string][]byte{}}

	target = t.TempDir()
	for _, name := range r.names() {
		r.put(name, []byte("damaged"))
	}
	names := r.names()
	opening, err = StageForChannel(r.dir, target, r.now())
	require.NoError(t, err)
	assert.Equal(t, StateLost, opening.State)
	require.Len(t, stage(), 1)
	assert.Equal(t, StateLost, stage()[0].State)
	assert.Equal(t, names, r.names(), "nothing is written to the source")

	opening, err = StageForChannel(t.TempDir(), t.TempDir(), r.now())
	require.NoError(t, err)
	assert.Equal(t, StateNew, opening.State)
}

const killedDir = "OMNIVIEW_TEST_ORGANIZATION_KILLED"

// killedSteps writes one note on 500 cards. A half of it would be two notes.
func killedSteps(r *rig, note string) []Step {
	steps := make([]Step, 500)
	for i := range steps {
		steps[i] = r.sets(fmt.Sprint("c", i), "note", note)
	}
	return steps
}

// TestKilledWriter is the process that TestAKillLeavesAllOrNothing ends.
func TestKilledWriter(t *testing.T) {
	dir := os.Getenv(killedDir)
	if dir == "" {
		t.Skip("it runs in a process of its own")
	}
	r := &rig{t: t, dir: dir, settings: &keptSettings{held: map[string][]byte{}}, channel: "stable", now: time.Now, log: &keptLog{}}
	r.flushes((*os.File).Sync)
	r.start()
	for {
		note := strconv.FormatUint(r.Snapshot().Revision(), 10)
		result, err := r.Change(as("ann"), Change{Operation: "killed-" + note, Seen: r.Snapshot().Revision(), Steps: killedSteps(r, note)})
		require.NoError(t, err)
		_, _ = fmt.Fprintf(os.Stdout, "told %d %s\n", result.Revision, note)
	}
}

func TestAKillLeavesAllOrNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: ends a process that writes, again and again")
	}
	r := newRig(t)
	last, lastNote := uint64(0), ""
	random := rand.New(rand.NewPCG(1, 1))
	for round := range 12 {
		r.Close()
		var out strings.Builder
		child := exec.Command(os.Args[0], "-test.run=^TestKilledWriter$", "-test.v")
		child.Env = append(os.Environ(), killedDir+"="+r.dir)
		child.Stdout = &out
		require.NoError(t, child.Start())
		time.Sleep(time.Duration(150+random.IntN(250)) * time.Millisecond) // Where it is ended is left to chance.
		require.NoError(t, child.Process.Kill())
		_ = child.Wait()
		for line := range strings.Lines(out.String()) {
			var revision uint64
			var note string
			if n, _ := fmt.Sscanf(line, "told %d %s", &revision, &note); n == 2 {
				last, lastNote = revision, note
			}
		}
		r.start()
		require.Contains(t, []State{StateSound, StateNew}, r.Opening().State, "round %d", round)
		require.GreaterOrEqual(t, r.Snapshot().Revision(), last, "what was told is there")
		if r.Snapshot().Revision() == 0 {
			continue
		}
		notes := map[string]int{}
		for i := range 500 {
			notes[r.marks(fmt.Sprint("c", i)).Note.Value]++
		}
		require.Len(t, notes, 1, "a half of a change is there")
		if lastNote == "" {
			continue
		}
		retry := r.doc().Operations[slices.IndexFunc(r.doc().Operations, func(o operation) bool { return o.ID == "killed-"+lastNote })]
		assert.Equal(t, last, retry.Revision, "a retry gets the first answer")
	}
	require.NotZero(t, last, "the process never made a change")

	// The steps of the retry are those of the first try, with what was seen then.
	r.must("ann", Step{Do: AddTag, At: at("retry"), Value: raw("x")})
	change := Change{Operation: "again", Seen: 0, Steps: killedSteps(r, "again")}
	first, err := r.Change(as("ann"), change)
	require.NoError(t, err)
	r.restart()
	again, err := r.Change(as("ann"), change)
	require.NoError(t, err)
	assert.True(t, again.Again)
	assert.Equal(t, first.Revision, again.Revision)
}

// What a run could not save is gone at the next start, which does not call a history complete then.
func TestEvidenceThatARunCouldNotSaveLeavesNoHistoryComplete(t *testing.T) {
	r := protected(t)
	r.flushes(func(*os.File) error { return syscall.ENOSPC })
	r.Listed("acme", []Listed{{Connection: "c", Target: "t3"}})
	r.Close()
	r.flushes(memoryOnly)
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State)
	assert.False(t, r.Snapshot().History("acme", "a").Complete)
	assert.False(t, r.Snapshot().History("acme", "c").Complete)
}

// The folder of a person may have any name.
func TestAFolderWithAPatternInItsNameKeepsItsCopies(t *testing.T) {
	for _, name := range []string{"a[b", "a[x]"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.Close()
			r.dir = filepath.Join(r.dir, name)
			require.NoError(t, os.Mkdir(r.dir, 0o700))
			r.start()
			r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}})
			r.must("ann", r.sets("a", "note", "x"))
			r.Close()
			r.put(FileName, []byte("damaged"))
			_ = os.Remove(r.path(previousName))
			r.start()
			assert.Equal(t, StateRecovered, r.Opening().State)
			assert.Equal(t, "x", r.marks("a").Note.Value)
		})
	}
}

// A start reads no more than it needs: the copies are read when the file is not the last one that was saved.
func TestASoundFileIsReadAlone(t *testing.T) {
	r := protected(t)
	r.Close()
	r.put("organization.copy-2020-01-01.json", []byte("damaged"))
	r.start()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Empty(t, r.Opening().Damaged)
}

func TestAWarningSaysWhatIsSo(t *testing.T) {
	t.Run("a newer file", func(t *testing.T) {
		r := protected(t)
		r.Close()
		d, err := decode(r.read(FileName))
		require.NoError(t, err)
		d.Format = format + 1
		file, err := encode(d)
		require.NoError(t, err)
		r.put(FileName, file)
		r.log = &keptLog{}
		r.start()
		require.Len(t, r.log.warned, 1)
		assert.Contains(t, r.log.warned[0], "the organization file was written by a newer build; it is shown and not changed state")
	})
	t.Run("a file that did not come along", func(t *testing.T) {
		r := protected(t)
		r.Close()
		r.dir, r.channel, r.log = t.TempDir(), "feature-x", &keptLog{}
		r.start()
		require.Len(t, r.log.warned, 1)
		assert.Contains(t, r.log.warned[0], "the organization file of the other channel did not come with its settings state")
		assert.Contains(t, r.log.warned[0], "missing")
	})
	t.Run("why it could not be saved", func(t *testing.T) {
		r := newRig(t)
		r.flushes(func(*os.File) error { return syscall.ENOSPC })
		r.Listed("acme", []Listed{{Connection: "a", Target: "t1"}})
		r.Close()
		warned := strings.Join(r.log.warned, "\n")
		assert.Contains(t, warned, "what is known of the connections could not be saved")
		assert.Contains(t, warned, "causeno space left on device")
		assert.NotContains(t, warned, r.dir)
	})
}

// A run that could not open the file kept nothing, and the next one says so.
func TestARunThatCouldNotOpenTheFileIsTold(t *testing.T) {
	r := protected(t)
	r.Close()
	good := r.read(FileName)
	require.NoError(t, os.Remove(r.path(FileName)))
	require.NoError(t, os.Mkdir(r.path(FileName), 0o700))
	_, err := r.open()
	require.Error(t, err)
	require.NoError(t, os.Remove(r.path(FileName)))
	r.put(FileName, good)
	r.start()
	assert.Equal(t, StateRecovered, r.Opening().State)
	assert.False(t, r.Snapshot().History("acme", "a").Complete)
}
