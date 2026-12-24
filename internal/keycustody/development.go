package keycustody

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	// developmentInstanceKind and developmentChannel are the Kind and Channel that
	// instance.Resolve gives a development instance's descriptor.
	developmentInstanceKind = "development"
	developmentChannel      = "local"

	// keyFilePrefix starts the name of every key file; the KeyID follows.
	keyFilePrefix = "devkey-"
	// privateFileMode is the mode a key file is created with.
	privateFileMode fs.FileMode = 0o600
	// maxKeyFileBytes bounds what Delete overwrites: a key file is KeySize bytes, and
	// anything larger is not one.
	maxKeyFileBytes = 4096
)

// errNotKeyFile is the internal answer for a file that is not a key file.
var errNotKeyFile = errors.New("keycustody: not a key file")

// DevelopmentMarker proves that its holder is a development instance. The only way
// to get one is DevelopmentFrom, which refuses the descriptor of anything else, and
// the zero value is refused by NewDevelopmentFile. A boolean could not tell a
// development instance from a caller that passes true; a marker is made from the
// instance's own descriptor, and it names the state root of that instance, which the
// key directory must lie in. It is not a capability against hostile code in the host
// process: a caller can write a descriptor by hand. It stops a development custody
// from being wired into a production instance by accident.
type DevelopmentMarker struct {
	stateRoot string
}

// DevelopmentFrom returns the marker of a development instance, taken from the
// descriptor instance.Resolve built for it (Profile.Descriptor). Of every other
// descriptor, production ones included, it answers ErrNotDevelopment.
func DevelopmentFrom(descriptor devcontract.InstanceDescriptor) (DevelopmentMarker, error) {
	if descriptor.Kind != developmentInstanceKind || descriptor.Channel != developmentChannel ||
		descriptor.WorkspaceID == "" || !filepath.IsAbs(descriptor.StateRoot) {
		return DevelopmentMarker{stateRoot: ""}, ErrNotDevelopment
	}
	root, err := devcontract.CanonicalPath(descriptor.StateRoot)
	if err != nil {
		return DevelopmentMarker{stateRoot: ""}, ErrNotDevelopment
	}
	return DevelopmentMarker{stateRoot: root}, nil
}

// DevelopmentFile keeps the key of a scope in a private file of a development
// instance: mode 0600, created exclusively, flushed with its directory. It is the
// custody of development only: the key sits next to what it protects, so it keeps
// a stolen copy of the store file out and nothing that can read the same files.
//
// A key file is read back only if appstate's OpenPrivateFile accepts it: a regular
// file, not a link, owned by the user, and on Unix with no group or other
// permission bit. On Windows a file has no such bits and nothing here reads or
// sets its ACL: the file takes the ACL of its directory, and the check is the owner
// and the file type that OpenPrivateFile makes. The private-file ACL code the host
// has for connection profiles is unexported in another package, so Windows gets
// less than Unix here, and nothing claims more.
type DevelopmentFile struct {
	root *appstate.ScopedRoot
}

var _ Custody = (*DevelopmentFile)(nil)

// NewDevelopmentFile returns the development custody whose key files live in root.
// It refuses, with ErrNotDevelopment, a zero marker and a root that is not in the
// state root the marker names.
func NewDevelopmentFile(root *appstate.ScopedRoot, marker DevelopmentMarker) (*DevelopmentFile, error) {
	if root == nil || marker.stateRoot == "" {
		return nil, ErrNotDevelopment
	}
	directory, err := devcontract.CanonicalPath(root.ResolvePath(""))
	if err != nil || !within(marker.stateRoot, directory) {
		return nil, ErrNotDevelopment
	}
	return &DevelopmentFile{root: root}, nil
}

// within reports whether path is parent or lies beneath it.
func within(parent, path string) bool {
	relative, err := filepath.Rel(parent, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(relative)
}

// Kind returns KindDevelopmentFile.
func (*DevelopmentFile) Kind() Kind { return KindDevelopmentFile }

func (*DevelopmentFile) name(scope KeyID) string { return keyFilePrefix + string(scope) }

// checkScope is the check every method starts with.
func checkScope(ctx context.Context, scope KeyID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !scope.Valid() {
		return ErrInvalidKeyID
	}
	return nil
}

// regular says, without opening the file, whether the name in the root is a regular
// file: Lstat through the root, which follows no link and cannot be led out of the
// directory. A name that is not there is fs.ErrNotExist. A FIFO, a device, a link or a
// directory is not regular, and is never opened here: the open of a FIFO waits for a
// writer, and a context cannot end that wait.
func (d *DevelopmentFile) regular(name string) (bool, error) {
	directory, err := d.root.OpenRoot(".")
	if err != nil {
		return false, err
	}
	defer directory.Close()
	info, err := directory.Lstat(name)
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

// Open reads the key of the scope. It answers ErrNoKey when there is no file,
// ErrLocked when the file cannot be read, and ErrDamaged for a file that is not
// a regular file, that OpenPrivateFile refuses, that is not KeySize bytes, or that
// is all zeros: such a file is never trusted, never replaced, and a FIFO or other
// special file is never opened.
func (d *DevelopmentFile) Open(ctx context.Context, scope KeyID) (Key, error) {
	if err := checkScope(ctx, scope); err != nil {
		return Key{}, err
	}
	name := d.name(scope)
	regular, err := d.regular(name)
	if err != nil {
		return Key{}, openError(err)
	}
	if !regular {
		return Key{}, ErrDamaged
	}
	file, _, err := d.root.OpenPrivateFile(name, os.O_RDONLY)
	if err != nil {
		return Key{}, openError(err)
	}
	defer file.Close()
	// One byte more than a key: a longer file is not a key file.
	buffer := make([]byte, KeySize+1)
	defer clear(buffer)
	read, err := io.ReadFull(file, buffer)
	if transient(err) {
		return Key{}, ErrUnavailable
	}
	if read != KeySize || !errors.Is(err, io.ErrUnexpectedEOF) || allZero(buffer[:KeySize]) {
		return Key{}, ErrDamaged
	}
	return NewKey(buffer[:KeySize])
}

// Create writes a new random key for the scope to a new file. The file is made
// with O_EXCL, so a scope that has a file, whatever is in it, answers
// ErrKeyExists and keeps it. The key is on the disk, with its directory entry,
// before Create returns.
func (d *DevelopmentFile) Create(ctx context.Context, scope KeyID) (Key, error) {
	if err := checkScope(ctx, scope); err != nil {
		return Key{}, err
	}
	material := make([]byte, KeySize)
	defer clear(material)
	_, _ = rand.Read(material) // Read never fails.
	name := d.name(scope)
	file, err := d.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode)
	if err != nil {
		return Key{}, createError(err)
	}
	err = writeAndClose(file, material)
	if err == nil {
		err = d.syncDirectory()
	}
	if err != nil {
		// What was made here is this call's: the file did not exist before.
		_ = d.root.Remove(name)
		return Key{}, ErrUnavailable
	}
	return NewKey(material)
}

// Delete overwrites the key file of the scope with zeros, flushes it and unlinks
// it, as the settings store does with the files it erases. A scope with no file is
// not an error. Whatever regular private file is at the key's path is erased, a
// damaged key (a file that is not KeySize bytes) included: Open never trusts such a
// file, and Delete is how it goes. The overwrite is bounded: a file larger than
// maxKeyFileBytes, a file that OpenPrivateFile refuses and a link are left as they
// are and Delete answers ErrDamaged, so that it never zeroes an arbitrary large file
// and never writes through a link. A key file that has another name (a hard link,
// which only someone who can write the state root can make) is unlinked without
// being overwritten: the zeros would reach the other names, a copy that something
// else keeps among them.
//
// The overwrite wipes the blocks the file system gave the file, in place. A file
// system that never writes in place (APFS, ZFS, btrfs, ReFS), an SSD that remaps
// its blocks, a snapshot and a backup keep older blocks that no program can reach.
func (d *DevelopmentFile) Delete(ctx context.Context, scope KeyID) error {
	if err := checkScope(ctx, scope); err != nil {
		return err
	}
	name := d.name(scope)
	regular, err := d.regular(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return openError(err)
	}
	if !regular {
		return ErrDamaged
	}
	file, _, err := d.root.OpenPrivateFile(name, os.O_RDWR)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return openError(err)
	}
	err = zeroFile(file, hasOneName(file))
	closeErr := file.Close()
	if errors.Is(err, errNotKeyFile) {
		return ErrDamaged
	}
	if err != nil || closeErr != nil {
		return ErrUnavailable
	}
	if err = d.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ErrUnavailable
	}
	if d.syncDirectory() != nil {
		return ErrUnavailable
	}
	return nil
}

// syncDirectory flushes the directory entries of the root to the disk. A file
// system that cannot flush a directory says so with EINVAL or ENOTSUP, and there
// is nothing more to do there. Windows has no directory flush.
func (d *DevelopmentFile) syncDirectory() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := d.root.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	if syncErr != nil && !errors.Is(syncErr, syscall.EINVAL) && !errors.Is(syncErr, syscall.ENOTSUP) {
		return syncErr
	}
	return closeErr
}

// writeAndClose writes data to file, flushes it and closes it.
func writeAndClose(file *os.File, data []byte) error {
	_, err := file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	return err
}

// zeroFile checks that the file is a key file and, if overwrite says so, overwrites the
// whole of it with zeros and flushes it.
func zeroFile(file *os.File, overwrite bool) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxKeyFileBytes {
		return errNotKeyFile
	}
	if !overwrite {
		return nil
	}
	if _, err = file.WriteAt(make([]byte, info.Size()), 0); err != nil {
		return err
	}
	return file.Sync()
}

// openError classifies the failure to open a key file: the errors of the file
// system are reduced to the custody's, and their text, which names a path, is not
// kept.
func openError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ErrNoKey
	case errors.Is(err, fs.ErrPermission):
		return ErrLocked
	case errors.Is(err, os.ErrClosed), transient(err):
		return ErrUnavailable
	default:
		return ErrDamaged
	}
}

// transient says that the file system failed for a reason that a later call may not meet: no
// descriptors left, an interrupted call, a failed read, no memory. It is not a statement about the
// key file, and a key that cannot be read for it is unavailable and not damaged.
func transient(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.EINTR) ||
		errors.Is(err, syscall.EIO) || errors.Is(err, syscall.ENOMEM) || errors.Is(err, syscall.EAGAIN)
}

// createError classifies the failure to create a key file.
func createError(err error) error {
	switch {
	case errors.Is(err, fs.ErrExist):
		return ErrKeyExists
	case errors.Is(err, fs.ErrPermission):
		return ErrLocked
	default:
		return ErrUnavailable
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
