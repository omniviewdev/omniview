package devdisk

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Values from <sys/attr.h> and <sys/vnode.h>.
const (
	attrBitMapCount         = 5
	attrCmnName             = 0x00000001
	attrCmnObjType          = 0x00000008
	attrCmnModTime          = 0x00000400
	attrCmnFileID           = 0x02000000
	attrCmnReturnedAttrs    = 0x80000000
	attrFileLinkCount       = 0x00000001
	attrFileAllocSize       = 0x00000004
	attrCmnExtPrivateSize   = 0x00000008
	fsoptNoFollow           = 0x00000001
	fsoptAttrCmnExtended    = 0x00000020
	vnodeRegular            = 1
	vnodeDirectory          = 2
	bulkBufferSize          = 256 << 10
	statBlockSize           = 512
	openDirectoryForListing = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
)

type attrList struct {
	bitmapCount uint16
	_           uint16
	common      uint32
	volume      uint32
	directory   uint32
	file        uint32
	fork        uint32
}

func requestedAttributes() attrList {
	return attrList{ //nolint:exhaustruct // Zero requests nothing.
		bitmapCount: attrBitMapCount,
		common:      attrCmnReturnedAttrs | attrCmnName | attrCmnObjType | attrCmnModTime | attrCmnFileID,
		file:        attrFileLinkCount | attrFileAllocSize,
		fork:        attrCmnExtPrivateSize,
	}
}

//nolint:gochecknoglobals // A process-wide pool.
var bulkBuffers = sync.Pool{New: func() any { return new([bulkBufferSize]byte) }}

type diskEntry struct {
	name      []byte // points into the read buffer
	directory bool
	regular   bool
	modified  time.Time
	id        uint64
	links     uint32
	bytes     int64
}

// parseEntry decodes one record. The attributes are packed in the order of
// getattrlist(2), with four byte alignment, and only those that were returned.
func parseEntry(record []byte) diskEntry {
	var entry diskEntry
	le := binary.LittleEndian
	common, file, fork := le.Uint32(record[4:]), le.Uint32(record[16:]), le.Uint32(record[20:])
	offset := 24 // length and attribute_set_t
	if common&attrCmnName != 0 {
		start := offset + int(int32(le.Uint32(record[offset:]))) //nolint:gosec // The kernel wrote a signed offset.
		length := int(le.Uint32(record[offset+4:]))
		entry.name = record[start : start+length-1] // the length counts the NUL
		offset += 8
	}
	if common&attrCmnObjType != 0 {
		kind := le.Uint32(record[offset:])
		entry.directory, entry.regular = kind == vnodeDirectory, kind == vnodeRegular
		offset += 4
	}
	if common&attrCmnModTime != 0 {
		entry.modified = time.Unix(int64(le.Uint64(record[offset:])), int64(le.Uint64(record[offset+8:]))) //nolint:gosec // The kernel wrote signed values.
		offset += 16
	}
	if common&attrCmnFileID != 0 {
		entry.id = le.Uint64(record[offset:])
		offset += 8
	}
	if file&attrFileLinkCount != 0 {
		entry.links = le.Uint32(record[offset:])
		offset += 4
	}
	if file&attrFileAllocSize != 0 {
		entry.bytes = int64(le.Uint64(record[offset:])) //nolint:gosec // The kernel wrote a signed size.
		offset += 8
	}
	if fork&attrCmnExtPrivateSize != 0 && !entry.directory {
		entry.bytes = int64(le.Uint64(record[offset:])) //nolint:gosec // The kernel wrote a signed size.
	}
	return entry
}

// treeWalk is the state that the workers of one measurement share.
type treeWalk struct {
	ctx    context.Context
	device uint64
	prune  func(dir string) bool

	mu      sync.Mutex
	wake    *sync.Cond
	pending []string
	active  int
	links   map[uint64]struct{}
	usage   Usage
	err     error
}

// measureTree measures path. prune may be nil; a directory below path for which
// it returns true is left out.
func measureTree(ctx context.Context, path string, prune func(dir string) bool) (Usage, error) {
	if err := ctx.Err(); err != nil {
		return Usage{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if unreadable(err) {
			var nothing Usage
			return nothing, nil
		}
		return Usage{}, err
	}
	if !info.IsDir() {
		return measureFile(path)
	}
	walk := &treeWalk{ //nolint:exhaustruct // The rest starts at zero.
		ctx: ctx, device: deviceOf(info), prune: prune,
		pending: []string{path}, links: map[uint64]struct{}{},
	}
	walk.usage.touch(info.ModTime())
	walk.wake = sync.NewCond(&walk.mu)
	var workers sync.WaitGroup
	for range min(maxWalkers, runtime.NumCPU()) {
		workers.Go(walk.work)
	}
	workers.Wait()
	if walk.err != nil {
		return Usage{}, walk.err
	}
	return walk.usage, nil
}

func (w *treeWalk) work() {
	buffer := bulkBuffers.Get().(*[bulkBufferSize]byte) //nolint:errcheck,forcetypeassert // The pool holds only these.
	defer bulkBuffers.Put(buffer)
	w.mu.Lock()
	defer w.mu.Unlock()
	for {
		for len(w.pending) == 0 && w.active > 0 && w.err == nil {
			w.wake.Wait()
		}
		if len(w.pending) == 0 || w.err != nil {
			w.wake.Broadcast()
			return
		}
		dir := w.pending[len(w.pending)-1]
		w.pending = w.pending[:len(w.pending)-1]
		w.active++
		w.mu.Unlock()
		walkers <- struct{}{}
		err := w.list(dir, buffer[:])
		<-walkers
		w.mu.Lock()
		w.active--
		if err != nil && w.err == nil {
			w.err = err
		}
		w.wake.Broadcast()
	}
}

// listing is what one directory adds to a walk.
type listing struct {
	usage    Usage
	children []string
	// linked are the files that other names may also hold.
	linked []diskEntry
}

// collect sorts the records of one read into found.
func (w *treeWalk) collect(dir string, record []byte, count int, found *listing) {
	for range count {
		entry := parseEntry(record)
		record = record[binary.LittleEndian.Uint32(record):]
		found.usage.touch(entry.modified)
		switch {
		case entry.directory:
			child := filepath.Join(dir, string(entry.name))
			if w.prune == nil || !w.prune(child) {
				found.children = append(found.children, child)
			}
		case entry.links > 1:
			entry.name = nil
			found.linked = append(found.linked, entry)
		default:
			found.usage.Files++
			found.usage.Bytes += entry.bytes
		}
	}
}

// list adds the entries of one directory to the walk.
func (w *treeWalk) list(dir string, buffer []byte) error {
	fd, err := unix.Open(dir, openDirectoryForListing, 0)
	if err != nil {
		// Running out of descriptors would silently lose a whole subtree.
		if errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE) {
			return fmt.Errorf("open %s: %w", dir, err)
		}
		return nil
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || uint64(uint32(stat.Dev)) != w.device { //nolint:gosec // A device number is only compared.
		return nil // a mount point
	}

	attributes := requestedAttributes()
	var found listing
	for {
		if err = w.ctx.Err(); err != nil {
			return err
		}
		//nolint:staticcheck // libSystem has no wrapper without cgo, which this build disables.
		count, _, errno := unix.Syscall6(unix.SYS_GETATTRLISTBULK, uintptr(fd),
			uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(len(buffer)), fsoptAttrCmnExtended, 0)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 || count == 0 {
			break // an unreadable directory is skipped
		}
		w.collect(dir, buffer, int(count), &found)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, entry := range found.linked {
		if _, seen := w.links[entry.id]; !seen {
			w.links[entry.id] = struct{}{}
			found.usage.Files++
			found.usage.Bytes += entry.bytes
		}
	}
	w.usage.add(found.usage)
	w.pending = append(w.pending, found.children...)
	return nil
}

// listDirectory returns the entries of dir, which must not be a symlink. Their
// sizes are allocated bytes.
func listDirectory(dir string) ([]listedEntry, error) {
	fd, err := unix.Open(dir, openDirectoryForListing, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: dir, Err: err}
	}
	defer unix.Close(fd)
	buffer := bulkBuffers.Get().(*[bulkBufferSize]byte) //nolint:errcheck,forcetypeassert // The pool holds only these.
	defer bulkBuffers.Put(buffer)
	attributes := attrList{ //nolint:exhaustruct // Zero requests nothing.
		bitmapCount: attrBitMapCount,
		common:      attrCmnReturnedAttrs | attrCmnName | attrCmnObjType | attrCmnModTime,
		file:        attrFileAllocSize,
	}
	var listed []listedEntry
	for {
		//nolint:staticcheck // libSystem has no wrapper without cgo, which this build disables.
		count, _, errno := unix.Syscall6(unix.SYS_GETATTRLISTBULK, uintptr(fd),
			uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(len(buffer)), 0, 0)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 {
			return nil, &fs.PathError{Op: "list", Path: dir, Err: errno}
		}
		if count == 0 {
			return listed, nil
		}
		record := buffer[:]
		for range count {
			entry := parseEntry(record)
			record = record[binary.LittleEndian.Uint32(record):]
			listed = append(listed, listedEntry{
				name: string(entry.name), directory: entry.directory, regular: entry.regular,
				modified: entry.modified, bytes: entry.bytes,
			})
		}
	}
}

// measureFile measures one entry that is not a directory.
func measureFile(path string) (Usage, error) {
	name, err := unix.BytePtrFromString(path)
	if err != nil {
		return Usage{}, err
	}
	attributes := requestedAttributes()
	// Room for the fixed attributes and a name of the longest length.
	var buffer [2048]byte
	//nolint:staticcheck // libSystem has no wrapper without cgo, which this build disables.
	_, _, errno := unix.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(len(buffer)), fsoptNoFollow|fsoptAttrCmnExtended, 0)
	if errno != 0 {
		if unreadable(errno) {
			var nothing Usage
			return nothing, nil
		}
		return Usage{}, errno
	}
	entry := parseEntry(buffer[:])
	return Usage{Bytes: entry.bytes, Files: 1, Newest: entry.modified}, nil
}

func unreadable(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ENOTDIR)
}

func deviceOf(info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(uint32(stat.Dev)) //nolint:gosec // A device number is only compared.
	}
	return 0
}

func inodeOf(info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Ino
	}
	return 0
}

// allocatedBytes is the space that the blocks of a file take.
func allocatedBytes(info fs.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Blocks * statBlockSize
	}
	return info.Size()
}
