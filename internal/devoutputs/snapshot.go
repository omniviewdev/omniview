package devoutputs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

const (
	directoryKind        = "directory"
	gitMetadata          = ".git"
	absentKind           = "absent"
	fileKindName         = "file"
	treeMode             = "tree"
	maxSnapshotReaders   = 4
	queuedFilesPerReader = 2
)

type item struct {
	Kind     string      `json:"Kind"`
	Hash     string      `json:"Hash"`
	Link     string      `json:"Link"`
	Identity string      `json:"Identity"`
	Mode     os.FileMode `json:"Mode"`
}
type snapshot map[string]item

// Hash state belongs to one observation, never to a path or a prior snapshot.
type snapshotReader struct {
	digest hash.Hash
	sum    [sha256.Size]byte
	source snapshotSource
}

type snapshotSource struct {
	io.Reader
	ctx context.Context
}

func (s *snapshotSource) Read(p []byte) (int, error) {
	if s.ctx != nil {
		if err := s.ctx.Err(); err != nil {
			return 0, err
		}
	}
	return s.Reader.Read(p)
}

// Only scratch bytes are pooled. File metadata and content digests stay fresh.
var snapshotBuffers = sync.Pool{New: func() any { return new([32 * 1024]byte) }}

func snapshotPath(spec specification, exclude []string) (snapshot, error) {
	return snapshotPathContext(context.Background(), spec, exclude)
}

func snapshotPathContext(ctx context.Context, spec specification, exclude []string) (snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := snapshot{}
	var reader snapshotReader
	reader.source.ctx = ctx
	info, err := observeSnapshotPath(spec.Target)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	if spec.Mode == fileKindName {
		value, itemErr := reader.item(spec.Target, info, false)
		if itemErr != nil {
			return nil, itemErr
		}
		result["."] = value
		return result, nil
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, &pathConflict{Path: spec.Target, ActualKind: fileKind(info), ExpectedKind: "directory", Reason: "producer directory was replaced"}
	}
	var walk snapshotWalk
	walk.spec, walk.exclude, walk.result = spec, exclude, result
	walk.reader.source.ctx = ctx
	walk.workers = min(maxSnapshotReaders, runtime.GOMAXPROCS(0))
	err = filepath.WalkDir(spec.Target, walk.visit)
	return result, walk.finish(err)
}

type fileRead struct {
	path, relative string
	info           os.FileInfo
}

// File observations are independent. Join bounded readers before returning
// an image; mutation admission and per-leaf deletion checks remain separate.
type snapshotWalk struct {
	spec                  specification
	exclude               []string
	reader                snapshotReader
	result                snapshot
	resultMu              sync.Mutex
	workers, regularFiles int
	files                 chan fileRead
	readErrors            chan error
	readers               sync.WaitGroup
}

func (w *snapshotWalk) visit(path string, entry os.DirEntry, walkErr error) error {
	if err := w.reader.source.ctx.Err(); err != nil {
		return err
	}
	if walkErr != nil {
		return walkErr
	}
	relative, err := filepath.Rel(w.spec.Target, path)
	if err != nil {
		return err
	}
	if skip, skipErr := w.skip(path, relative, entry); skip || skipErr != nil {
		return skipErr
	}
	for part := range strings.SplitSeq(filepath.ToSlash(relative), "/") {
		if part == gitMetadata {
			return errors.New("producer output overlaps Git metadata")
		}
	}
	info, err := observeSnapshotPath(path)
	if err != nil {
		return err
	}
	// A one-file tree needs neither worker goroutines nor a result mutex.
	if info.Mode().IsRegular() {
		w.regularFiles++
		if w.workers > 1 && w.spec.Mode != filteredOutputMode && w.regularFiles > 1 {
			return w.enqueue(fileRead{path: path, relative: relative, info: info})
		}
	}
	value, err := w.reader.item(path, info, w.spec.Kind == modules)
	if err != nil {
		return err
	}
	w.store(relative, value)
	return nil
}

func (w *snapshotWalk) skip(path, relative string, entry os.DirEntry) (bool, error) {
	for _, skip := range w.exclude {
		if relative == skip || strings.HasPrefix(relative, skip+string(filepath.Separator)) {
			if entry.IsDir() {
				return true, filepath.SkipDir
			}
			return true, nil
		}
	}
	if w.spec.Mode != filteredOutputMode || relative == "." {
		return false, nil
	}
	temporary := IsViteConfigTemporaryFile(entry.Name())
	if !entry.IsDir() {
		return !temporary, nil
	}
	if temporary {
		return true, &pathConflict{Path: path, ActualKind: "directory", ExpectedKind: fileKindName, Reason: "config-loader artifact was replaced by a directory"}
	}
	return true, filepath.SkipDir
}

func (w *snapshotWalk) enqueue(file fileRead) error {
	if w.files == nil {
		w.files = make(chan fileRead, w.workers*queuedFilesPerReader)
		w.readErrors = make(chan error, w.workers)
		for range w.workers {
			w.readers.Add(1)
			go w.readFiles()
		}
	}
	select {
	case w.files <- file:
		return nil
	case err := <-w.readErrors:
		return err
	}
}

func (w *snapshotWalk) readFiles() {
	defer w.readers.Done()
	var reader snapshotReader
	reader.source.ctx = w.reader.source.ctx
	for file := range w.files {
		value, err := reader.item(file.path, file.info, false)
		if err != nil {
			w.readErrors <- err
			return
		}
		w.store(file.relative, value)
	}
}

func (w *snapshotWalk) store(relative string, value item) {
	if w.files == nil {
		w.result[relative] = value
		return
	}
	w.resultMu.Lock()
	w.result[relative] = value
	w.resultMu.Unlock()
}

func (w *snapshotWalk) finish(walkErr error) error {
	if w.files == nil {
		return walkErr
	}
	close(w.files)
	w.readers.Wait()
	if walkErr != nil {
		return walkErr
	}
	select {
	case err := <-w.readErrors:
		return err
	default:
		return nil
	}
}

func (reader *snapshotReader) item(path string, info os.FileInfo, allowLinks bool) (item, error) {
	result := item{Mode: info.Mode().Perm()}
	switch {
	case info.IsDir():
		result.Kind = "directory"
		id, err := directoryIdentity(path)
		result.Identity = id
		return result, err
	case info.Mode()&os.ModeSymlink != 0:
		if !allowLinks {
			return result, &pathConflict{Path: path, ActualKind: "link", ExpectedKind: "file-or-directory", Reason: "producer source/output contains a symlink"}
		}
		result.Kind = "link"
		target, err := os.Readlink(path)
		if err != nil {
			return result, snapshotPathError(path, info, err)
		}
		after, err := observeSnapshotPath(path)
		if os.IsNotExist(err) {
			return result, changedPath(path, info, nil, "producer link disappeared during snapshot")
		}
		if err != nil {
			return result, err
		}
		if !os.SameFile(info, after) || after.Mode()&os.ModeSymlink == 0 {
			return result, changedPath(path, info, after, "producer link was substituted during snapshot")
		}
		result.Link = target
		return result, nil
	case info.Mode().IsRegular():
		result.Kind = fileKindName
		stream, err := openObservedSnapshotFile(path, info)
		if err != nil {
			return result, err
		}
		if reader.digest == nil {
			reader.digest = sha256.New()
		}
		reader.digest.Reset()
		// Expose only Read: os.File.WriteTo would bypass CopyBuffer's scratch.
		reader.source.Reader = stream
		buffer := snapshotBuffers.Get().(*[32 * 1024]byte)
		_, copyErr := io.CopyBuffer(reader.digest, &reader.source, buffer[:])
		snapshotBuffers.Put(buffer)
		reader.source.Reader = nil
		closeErr := stream.Close()
		if copyErr != nil {
			return result, copyErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		after, err := observeSnapshotPath(path)
		if os.IsNotExist(err) {
			return result, changedPath(path, info, nil, "producer file disappeared during snapshot")
		}
		if err != nil {
			return result, err
		}
		if !after.Mode().IsRegular() || !os.SameFile(info, after) || info.Mode() != after.Mode() || info.Size() != after.Size() || info.ModTime() != after.ModTime() {
			return result, changedPath(path, info, after, "producer output changed during snapshot")
		}
		result.Hash = hex.EncodeToString(reader.digest.Sum(reader.sum[:0]))
		return result, nil
	default:
		return result, &pathConflict{Path: path, ActualKind: "special", ExpectedKind: "file-or-directory", Reason: "producer output contains a special file"}
	}
}
func sameSnapshot(left, right snapshot) bool {
	if len(left) != len(right) {
		return false
	}
	for path, value := range left {
		if right[path] != value {
			return false
		}
	}
	return true
}
func baselineSnapshot(files map[string]committedFile) snapshot {
	result := snapshot{}
	for path, file := range files {
		sum := sha256.Sum256(file.Data)
		result[path] = item{Kind: fileKindName, Link: "", Identity: "", Hash: hex.EncodeToString(sum[:]), Mode: file.Mode}
		if path != "." {
			for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
				result[directory] = item{Kind: "directory", Mode: 0755}
				if directory == "." {
					break
				}
			}
		}
	}
	return result
}
func equalCommitted(actual item, exists bool, committed item, tracked bool) bool {
	if exists != tracked {
		return false
	}
	if !exists {
		return true
	}
	if actual.Kind != committed.Kind {
		return false
	}
	if actual.Kind == "directory" {
		return true
	}
	return actual.Kind == fileKindName && actual.Hash == committed.Hash && (actual.Mode&0111 != 0) == (committed.Mode&0111 != 0)
}
func matchesOwnedOrCommitted(actual, expected, baseline snapshot) error {
	paths := map[string]bool{}
	for path := range actual {
		paths[path] = true
	}
	for path := range expected {
		paths[path] = true
	}
	for path := range baseline {
		paths[path] = true
	}
	for path := range paths {
		value, present := actual[path]
		owned, wasOwned := expected[path]
		if owned.Kind == absentKind {
			if !present {
				continue
			}
			wasOwned = false
		}
		if present && wasOwned && value.Kind == "directory" && owned.Kind == "directory" && (value.Identity != owned.Identity || value.Mode != owned.Mode) {
			return fmt.Errorf("owned producer directory was replaced or changed: %s", path)
		}
		if present && wasOwned && value == owned {
			continue
		}
		if !present && !wasOwned {
			if _, tracked := baseline[path]; !tracked {
				continue
			}
		}
		committed, isTracked := baseline[path]
		if !equalCommitted(value, present, committed, isTracked) {
			return fmt.Errorf("producer path has unknown or uncommitted user changes: %s", path)
		}
	}
	return nil
}
func requireBaseline(actual snapshot, baseline snapshot) error {
	for path, value := range actual {
		committed, ok := baseline[path]
		if !equalCommitted(value, true, committed, ok) {
			return fmt.Errorf("preexisting producer output is not a clean tracked baseline: %s", path)
		}
	}
	for path, value := range baseline {
		current, ok := actual[path]
		if !equalCommitted(current, ok, value, true) {
			return fmt.Errorf("tracked producer baseline was edited or removed: %s", path)
		}
	}
	return nil
}
func removeSnapshot(spec specification, expected snapshot) error {
	actual, err := snapshotPath(spec, nil)
	if err != nil {
		return err
	}
	for path, value := range actual {
		if expected[path] != value {
			return fmt.Errorf("producer cleanup snapshot changed: %s", path)
		}
	}
	return removeSnapshotLeaves(spec, expected)
}

// The caller must freshly admit the complete tree immediately before this call,
// with no intervening checkpoint or mutation. Rehash every leaf before removal.
func removeSnapshotLeaves(spec specification, expected snapshot) error {
	paths := make([]string, 0, len(expected))
	for path := range expected {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) })
	var reader snapshotReader
	for _, relative := range paths {
		if spec.Mode == filteredOutputMode && relative == "." {
			continue
		}
		path := spec.Target
		if relative != "." {
			path = filepath.Join(path, relative)
		}
		current, err := observeSnapshotPath(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		value, err := reader.item(path, current, spec.Kind == modules)
		if err != nil {
			return err
		}
		if value != expected[relative] {
			return errors.New("producer cleanup path changed")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}
