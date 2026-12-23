package derived

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

const (
	// MaxDataPackArchiveEntries and MaxDataPackArchiveBytes bound a compound data archive.
	MaxDataPackArchiveEntries = 4096
	MaxDataPackArchiveBytes   = 64 << 20
)

// BundleFS is a plugin's folder as the pack decoder reads it: nothing outside root is reached, and opening does not
// wait, so a file swapped for a pipe between the decoder's look and its open cannot block the read.
func BundleFS(root *os.Root) fs.FS { return bundleFS{root: root} }

type bundleFS struct{ root *os.Root }

// A backslash separates directories on some systems, so no name in a bundle holds one.
func bundleName(name string) bool { return fs.ValidPath(name) && !strings.Contains(name, `\`) }

// Stat implements fs.StatFS, so a look at a file opens nothing.
func (b bundleFS) Stat(name string) (fs.FileInfo, error) {
	if !bundleName(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	return b.root.Stat(name)
}

// Open implements fs.FS.
func (b bundleFS) Open(name string) (fs.File, error) {
	if !bundleName(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	file, err := b.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return file, nil
}

// ReadDataPackMember reads a bounded regular file without following links.
func ReadDataPackMember(root *os.Root, name string, limit int) ([]byte, error) {
	var opened *os.Root
	defer func() {
		if opened != nil {
			opened.Close()
		}
	}()
	rest := name
	for {
		part, next, hasParent := strings.Cut(rest, "/")
		if !hasParent {
			break
		}
		dir, err := openDataPackParent(root, name, part)
		if err != nil {
			return nil, err
		}
		if opened != nil {
			opened.Close()
		}
		opened = dir
		root, rest = dir, next
	}
	before, err := root.Lstat(rest)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0o111 != 0 {
		return nil, fmt.Errorf("%s must be a regular non-executable file", name)
	}
	if before.Size() > int64(limit) {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	file, err := root.OpenFile(rest, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return data, err
}

func openDataPackParent(root *os.Root, name, part string) (*os.Root, error) {
	before, err := root.Lstat(part)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("%s: %q must be a directory, not a link", name, part)
	}
	dir, err := root.OpenRoot(part)
	if err != nil {
		return nil, err
	}
	after, err := dir.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		dir.Close()
		return nil, fmt.Errorf("%s: %q changed while opening", name, part)
	}
	return dir, nil
}
