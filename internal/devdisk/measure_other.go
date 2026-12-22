//go:build !darwin

package devdisk

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
)

const statBlockSize = 512

// treeWalk is the state of one measurement.
type treeWalk struct {
	root   string
	device uint64
	prune  func(dir string) bool
	links  map[[2]uint64]bool
	usage  Usage
}

// measureTree measures path. prune may be nil; a directory below path for which
// it returns true is left out.
func measureTree(ctx context.Context, path string, prune func(dir string) bool) (Usage, error) {
	walk := &treeWalk{root: path, device: 0, prune: prune, links: map[[2]uint64]bool{}} //nolint:exhaustruct // Starts empty.
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) || errors.Is(walkErr, fs.ErrPermission) {
				return nil
			}
			return walkErr
		}
		return walk.visit(current, entry)
	})
	if errors.Is(err, os.ErrNotExist) {
		var nothing Usage
		return nothing, nil
	}
	return walk.usage, err
}

func (w *treeWalk) visit(current string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if current == w.root {
		w.device = deviceOf(info)
	}
	if entry.IsDir() {
		if current != w.root && (deviceOf(info) != w.device || w.prune != nil && w.prune(current)) {
			return fs.SkipDir
		}
		w.usage.touch(info.ModTime())
		return nil
	}
	w.usage.touch(info.ModTime())
	if count, ok := statField(info, "Nlink"); ok && count > 1 {
		inode, _ := statField(info, "Ino")
		key := [2]uint64{deviceOf(info), inode}
		if w.links[key] {
			return nil
		}
		w.links[key] = true
	}
	w.usage.Files++
	w.usage.Bytes += allocatedBytes(info)
	return nil
}

// listDirectory returns the entries of dir. Their sizes are allocated bytes.
func listDirectory(dir string) ([]listedEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	listed := make([]listedEntry, 0, len(entries))
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if errors.Is(infoErr, fs.ErrNotExist) {
			continue
		}
		if infoErr != nil {
			return nil, infoErr
		}
		listed = append(listed, listedEntry{
			name: entry.Name(), directory: info.IsDir(), regular: info.Mode().IsRegular(),
			modified: info.ModTime(), bytes: allocatedBytes(info),
		})
	}
	return listed, nil
}

// statField reads a number from the system stat value, whose type and fields
// differ between platforms.
func statField(info fs.FileInfo, name string) (uint64, bool) {
	value := reflect.Indirect(reflect.ValueOf(info.Sys()))
	if value.Kind() != reflect.Struct {
		return 0, false
	}
	field := value.FieldByName(name)
	switch {
	case field.CanUint():
		return field.Uint(), true
	case field.CanInt():
		return uint64(field.Int()), true //nolint:gosec // Stat numbers are not negative.
	}
	return 0, false
}

func deviceOf(info fs.FileInfo) uint64 {
	device, _ := statField(info, "Dev")
	return device
}

func inodeOf(info fs.FileInfo) uint64 {
	inode, _ := statField(info, "Ino")
	return inode
}

// allocatedBytes is the space that the blocks of a file take.
func allocatedBytes(info fs.FileInfo) int64 {
	if blocks, ok := statField(info, "Blocks"); ok {
		return int64(blocks) * statBlockSize //nolint:gosec // A block count fits.
	}
	return info.Size()
}
