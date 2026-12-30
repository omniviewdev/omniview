package organization

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// FileName is the name of the document in the state root.
const FileName = "organization.json"

const (
	previousName = "organization.previous.json"
	copyPrefix   = "organization.copy-"
	copyPattern  = copyPrefix + "????-??-??.json"
	keptCopies   = 3
	// setAside stands before the seconds of the time at which a file that could not be read was set aside. The state root's own set-aside files are
	// named so (appstate.IsQuarantineName).
	setAside = ".invalid."

	privateFile = 0o600
)

// files are the document and its copies in one folder.
type files struct {
	dir string
	// sync flushes a file or a folder to the disk.
	sync func(*os.File) error
}

func filesIn(dir string) files { return files{dir: dir, sync: (*os.File).Sync} }

func (f files) path(name string) string { return filepath.Join(f.dir, name) }

// found is what a folder holds of the document.
type found struct {
	// best is the sound document of the highest revision: nil when there is none. from is its file, asOf when it was written, and raw what it holds.
	best *document
	from string
	asOf time.Time
	raw  []byte
	// damaged are the files that cannot be read as a document, and unread the copies that could not be read at all.
	damaged, unread []string
	// wasSetAside says that one was set aside before, in this run of the host or an earlier one.
	wasSetAside bool
}

// find reads the document and the one before it, which the next write takes the place of. The copies are read unless the document is sound and at
// the known revision or later, and are only opened then. It writes nothing. An error is of the document itself when it could not be read at all: nobody knows whether it is sound. A copy that
// cannot be read is left out.
func (f files) find(known uint64) (found, error) {
	var out found
	copies := f.named(copyPattern)
	slices.Reverse(copies)
	for _, name := range slices.Concat([]string{FileName, previousName}, copies) {
		if name != previousName && out.from == FileName && out.best.Revision >= known {
			if err := openable(f.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				out.unread = append(out.unread, name)
			}
			continue
		}
		raw, written, readErr := readFile(f.path(name))
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil {
			if name == FileName {
				return out, fmt.Errorf("read the organization file: %w", withoutPath(readErr))
			}
			out.unread = append(out.unread, name)
			continue
		}
		d, decodeErr := decode(raw)
		if decodeErr != nil {
			out.damaged = append(out.damaged, name)
			continue
		}
		if out.best != nil && d.Revision <= out.best.Revision {
			continue
		}
		out.best, out.from, out.asOf, out.raw = d, name, written, raw
	}
	out.wasSetAside = len(f.named("organization.*"+setAside+"*")) != 0
	return out, nil
}

// named are the names in the folder that match a pattern, in their order. The folder itself is no part of the pattern: it may have any name.
func (f files) named(pattern string) []string {
	entries, _ := os.ReadDir(f.dir) // A folder that cannot be listed shows none.
	var out []string
	for _, entry := range entries {
		if matched, _ := filepath.Match(pattern, entry.Name()); matched { // The one error is of the pattern.
			out = append(out, entry.Name())
		}
	}
	return out
}

var errNotRegular = errors.New("not a regular file")

// regular is what is known of a file that can be read without waiting for who writes to it, as a pipe has one wait.
func regular(path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = errNotRegular
	}
	return info, err
}

// openable says why a file cannot be read, without reading it.
func openable(path string) error {
	if _, err := regular(path); err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}

// readFile is what a file holds, and when it was written.
func readFile(path string) ([]byte, time.Time, error) {
	info, err := regular(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	raw, err := os.ReadFile(path)
	return raw, info.ModTime(), err
}

// withoutPath is the cause of an error of a file. The path is of the person's own folder and is in no error that leaves this package.
func withoutPath(err error) error {
	if of, is := errors.AsType[*fs.PathError](err); is {
		return of.Err
	}
	if of, is := errors.AsType[*os.LinkError](err); is {
		return of.Err
	}
	return err
}

// Cause is what can be logged of why a file failed: what the system or this package says of it, which holds neither a path nor anything of the file.
func Cause(err error) string {
	if errno, is := errors.AsType[syscall.Errno](err); is {
		return errno.Error()
	}
	if errors.Is(err, errNotRegular) {
		return errNotRegular.Error()
	}
	return telemetryutil.ErrorClass(err)
}

// setAside keeps a file that cannot be read under another name.
func (f files) setAside(name string, at time.Time) error {
	base := f.path(name) + setAside + strconv.FormatInt(at.Unix(), 10)
	path := base
	for i := 1; ; i++ {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			break
		}
		path = base + "." + strconv.Itoa(i)
	}
	if err := os.Rename(f.path(name), path); err != nil {
		return fmt.Errorf("set a damaged organization file aside: %w", withoutPath(err))
	}
	return nil
}

// errUnsettled says that a file is in its place, and that the folder may forget it if the power fails now.
var errUnsettled = errors.New("the folder of the organization file could not be flushed")

// write puts a document in the place of the present one, which becomes the one before. The file is whole at each moment. errUnsettled is the one error
// after which the new document is in its place. previous is false when the file before is one that could not be read, and stays.
func (f files) write(raw []byte, previous bool) error {
	if err := f.beside(f.path(FileName), raw); err != nil {
		return err
	}
	if previous {
		f.keepPrevious()
	}
	if err := os.Rename(f.path(FileName)+newSuffix, f.path(FileName)); err != nil {
		return fmt.Errorf("replace the organization file: %w", withoutPath(err))
	}
	return f.settle()
}

const newSuffix = ".new"

// beside writes the file that is to take the place of path.
func (f files) beside(path string, raw []byte) error {
	file, err := os.OpenFile(path+newSuffix, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, privateFile)
	if err != nil {
		return fmt.Errorf("write the organization file: %w", withoutPath(err))
	}
	_, err = file.Write(raw)
	if err == nil {
		err = f.sync(file)
	}
	if err = errors.Join(withoutPath(err), closed(file)); err != nil {
		_ = os.Remove(path + newSuffix)
		return fmt.Errorf("write the organization file: %w", err)
	}
	return nil
}

func closed(file *os.File) error { return withoutPath(file.Close()) }

// keepPrevious gives the present file its second name, under which it stays when the new one takes the first. There is a file before at each moment. A
// file system without links gets a copy. That none could be kept stops no change: the daily copies are there too.
func (f files) keepPrevious() {
	present, previous := f.path(FileName), f.path(previousName)
	_ = os.Remove(previous + newSuffix)
	if err := os.Link(present, previous+newSuffix); err != nil {
		raw, readErr := os.ReadFile(present)
		if readErr != nil || f.beside(previous, raw) != nil {
			return
		}
	}
	_ = os.Rename(previous+newSuffix, previous)
}

// settle flushes the folder, so that a rename outlives a loss of power. A system that flushes no folder says so, and there is nothing more to do.
func (f files) settle() error {
	dir, err := os.Open(f.dir)
	if err != nil {
		return errors.Join(errUnsettled, withoutPath(err))
	}
	err = f.sync(dir)
	_ = dir.Close()
	if err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) && !flushesNoFolder {
		return errors.Join(errUnsettled, withoutPath(err))
	}
	return nil
}

// copyOf names the copy of a day.
func copyOf(at time.Time) string { return copyPrefix + at.UTC().Format(time.DateOnly) + ".json" }

// keepCopy writes the copy of a day, from memory, reads it back, and only then drops the oldest ones over the limit, but for
// those that nobody could read.
func (f files) keepCopy(raw []byte, at time.Time, unread []string) error {
	path := f.path(copyOf(at))
	if err := f.beside(path, raw); err != nil {
		return err
	}
	back, err := os.ReadFile(path + newSuffix)
	if err != nil {
		return fmt.Errorf("read a copy of the organization file back: %w", withoutPath(err))
	}
	if !bytes.Equal(back, raw) {
		return fmt.Errorf("read a copy of the organization file back: %w", errDamaged)
	}
	if err = os.Rename(path+newSuffix, path); err != nil {
		return fmt.Errorf("keep a copy of the organization file: %w", withoutPath(err))
	}
	copies := slices.DeleteFunc(f.named(copyPattern), func(other string) bool { return other == copyOf(at) || slices.Contains(unread, other) })
	for _, old := range copies[:max(len(copies)-(keptCopies-1), 0)] {
		if err = os.Remove(f.path(old)); err != nil {
			return fmt.Errorf("drop an old copy of the organization file: %w", withoutPath(err))
		}
	}
	return nil
}

// newestCopy is the name of the newest copy, or nothing.
func (f files) newestCopy() string {
	copies := f.named(copyPattern)
	if len(copies) == 0 {
		return ""
	}
	return copies[len(copies)-1]
}

// ErrUnreadable says that the document of the source cannot be read at all, so nothing is staged.
var ErrUnreadable = errors.New("the organization file cannot be read")

// StageForChannel writes the document of one state root into another, without what an undo would need, which holds notes that were deleted. It writes
// nothing to source. The answer is how the document was found: there is one in target now unless it is new. One that is not the last that was saved, or
// that is lost, says so until a person confirms it.
func StageForChannel(source, target string, at time.Time) (Opening, error) {
	held, err := filesIn(source).find(math.MaxUint64) // What the settings know of is not at hand, so all are read.
	if err != nil {
		return Opening{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	var unknown flag
	opening := openingOf(held, "", unknown)
	if opening.State == StateNew {
		return opening, err
	}
	var file []byte
	if opening.State == StateNewer {
		file, err = withoutUndo(held.raw)
	} else {
		doc := held.best
		if doc == nil {
			doc = emptyDocument()
		}
		doc.Undo = nil
		if recovery, is := opening.recovery(); is {
			doc.recovered(recovery, doc.Revision+1, at.UTC())
		}
		file, err = encode(doc)
	}
	if err != nil {
		return opening, err
	}
	into := filesIn(target)
	if err = into.beside(into.path(FileName), file); err != nil {
		return opening, err
	}
	if err = os.Rename(into.path(FileName)+newSuffix, into.path(FileName)); err != nil {
		return opening, fmt.Errorf("stage the organization file: %w", withoutPath(err))
	}
	return opening, nil
}

// withoutUndo is a document of a newer format as it is, without its undo.
func withoutUndo(raw []byte) ([]byte, error) {
	var members map[string]jsontext.Value
	body, _ := bodyOf(raw)
	if json.Unmarshal(body, &members) != nil {
		return nil, errDamaged
	}
	delete(members, "undo")
	body, err := json.Marshal(members, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("write the organization document: %w", err)
	}
	return summed(body), nil
}
