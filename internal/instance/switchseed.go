package instance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

const SwitchSeedFile = "switch-seed.json"
const switchSeedSchema = "omniview-switch-seed/v1"

const (
	switchStagingDir     = ".switch-seed-staging"
	switchStagingEntries = ".entries.json"
)

// ErrSwitchSourceInUse says that the app whose data is to be copied is open.
var ErrSwitchSourceInUse = errors.New("switch seed source profile is in use")

type switchSeed struct {
	Schema    string    `json:"schema"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"createdAt"`
}

// LockSwitchProfile protects production startup and switch seed publication.
func LockSwitchProfile(ctx context.Context, root string) (func() error, error) {
	canonical, err := devcontract.CanonicalPath(root)
	if err != nil {
		return nil, err
	}
	return devcontract.LockProfile(ctx, "", uuid.NewSHA1(uuid.NameSpaceURL, []byte("production-profile:"+canonical)).String())
}

func WriteSwitchSeed(targetRoot, sourceRoot string) (err error) {
	if err := os.Mkdir(targetRoot, 0700); err != nil {
		return fmt.Errorf("create switch target: %w", err)
	}
	defer func() {
		if err != nil {
			if removeErr := os.Remove(targetRoot); removeErr != nil {
				err = errors.Join(err, fmt.Errorf("remove incomplete switch target: %w", removeErr))
			}
		}
	}()
	data, err := json.Marshal(switchSeed{Schema: switchSeedSchema, Source: sourceRoot, CreatedAt: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("encode switch seed: %w", err)
	}
	f, err := os.CreateTemp(targetRoot, ".switch-seed-*")
	if err != nil {
		return fmt.Errorf("create switch seed: %w", err)
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("write switch seed: %w", err)
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("sync switch seed: %w", err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("close switch seed: %w", err)
	}
	if err = os.Rename(f.Name(), filepath.Join(targetRoot, SwitchSeedFile)); err != nil {
		return fmt.Errorf("publish switch seed: %w", err)
	}
	return nil
}

// SwitchCopyPending says that root holds the request of a switch that was never finished, and beside it at most what a copy that failed left:
// the channel has no data of its own.
func SwitchCopyPending(root string) (bool, error) {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect switch target: %w", err)
	}
	if !info.IsDir() {
		return false, nil
	}
	request, err := os.Lstat(filepath.Join(root, SwitchSeedFile))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect switch seed: %w", err)
	}
	if !request.Mode().IsRegular() {
		return false, nil
	}
	installed, err := installedEntries(root)
	if err != nil {
		return false, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, fmt.Errorf("read switch target: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != SwitchSeedFile && (name != switchStagingDir || !entry.IsDir()) && !slices.Contains(installed, name) {
			return false, nil
		}
	}
	return true, nil
}

// installedEntries names what a copy that stopped had already moved from staging into root. A list that cannot be decoded, such as one that a
// power loss cut off, names nothing.
func installedEntries(root string) ([]string, error) {
	staging := filepath.Join(root, switchStagingDir)
	data, err := os.ReadFile(filepath.Join(staging, switchStagingEntries))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read switch staging: %w", err)
	}
	var names []string
	if json.Unmarshal(data, &names) != nil {
		names = nil
	}
	return slices.DeleteFunc(names, func(name string) bool {
		if !isSwitchEntryName(name) || !isSeedTopLevel(name) {
			return true
		}
		// An entry that is no longer staged was installed.
		_, stagedErr := os.Lstat(filepath.Join(staging, name))
		return !errors.Is(stagedErr, fs.ErrNotExist)
	}), nil
}

// ErrSwitchCopyWanted refuses to drop a request whose own app is open: that app may still restart into the channel.
var ErrSwitchCopyWanted = errors.New("another Omniview app that is open asked to copy its data to this channel; quit that app first")

// DiscardPendingSwitchCopy removes the request SwitchCopyPending tells of, so that
// the channel does not take a copy that is no longer wanted. It leaves a root that
// holds anything else, and refuses when the request is that of another app, of a
// profile other than ownRoot, that is open. The caller holds the guard of LockSwitchProfile.
func DiscardPendingSwitchCopy(root, ownRoot string) error {
	pending, err := SwitchCopyPending(root)
	if err != nil || !pending {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, SwitchSeedFile))
	if err != nil {
		return fmt.Errorf("read switch seed: %w", err)
	}
	var seed switchSeed
	// A request that cannot be read is nobody's: the channel could not start with it.
	if json.Unmarshal(data, &seed) == nil && filepath.IsAbs(seed.Source) {
		// Compared as places, not as text: the same profile can be spelled in two ways.
		own, pathErr := devcontract.ProfilePathsOverlap(seed.Source, ownRoot)
		if pathErr != nil {
			return fmt.Errorf("compare switch source: %w", pathErr)
		}
		inUse, useErr := false, error(nil)
		if !own {
			inUse, useErr = profileInUse(seed.Source)
		}
		if useErr != nil {
			return useErr
		}
		if inUse {
			return ErrSwitchCopyWanted
		}
	}
	if err = DropSwitchCopy(root); err != nil {
		return err
	}
	if err = os.Remove(root); err != nil {
		return fmt.Errorf("remove switch target: %w", err)
	}
	return nil
}

// profileInUse says whether an app runs on the profile at root. It takes the guard
// first, as ApplySwitchSeed does: an app that starts in that moment is refused at once, and not halfway.
func profileInUse(root string) (_ bool, err error) {
	path := filepath.Join(root, ".lock")
	if _, err = os.Stat(path); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("inspect switch source lock: %w", err)
	}
	release, err := LockSwitchProfile(context.Background(), root)
	if err != nil {
		return false, fmt.Errorf("acquire switch source profile guard: %w", err)
	}
	defer func() { err = errors.Join(err, release()) }()
	lock := flock.New(path)
	locked, err := lock.TryLock()
	if err != nil {
		return false, fmt.Errorf("acquire switch source lock: %w", err)
	}
	if !locked {
		return true, nil
	}
	return false, lock.Unlock()
}

// ApplySwitchSeed fills a new profile from the one that its request names, once. organization stages the organization file, which is not
// carried without it.
//
//nolint:gocognit,gocyclo,cyclop,funlen // The steps of one copy are read in the order they run, and each can be the first of the next start.
func ApplySwitchSeed(stateRoot string, organization StageFile) error {
	path := filepath.Join(stateRoot, SwitchSeedFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read switch seed: %w", err)
	}
	var seed switchSeed
	if err := json.Unmarshal(data, &seed); err != nil {
		return fmt.Errorf("decode switch seed: %w", err)
	}
	if seed.Schema != switchSeedSchema || !filepath.IsAbs(seed.Source) {
		return fmt.Errorf("invalid switch seed source or schema")
	}
	info, err := os.Stat(seed.Source)
	if err != nil {
		return fmt.Errorf("stat switch seed source: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("switch seed source is not a directory")
	}
	overlap, err := devcontract.ProfilePathsOverlap(seed.Source, stateRoot)
	if err != nil {
		return fmt.Errorf("check switch seed overlap: %w", err)
	}
	if overlap {
		return fmt.Errorf("switch seed source overlaps target")
	}
	// Startup holds the target guard. Both source locks are nonblocking to
	// avoid deadlock with another channel starting or switching in reverse.
	releaseSource, err := LockSwitchProfile(context.Background(), seed.Source)
	if err != nil {
		return fmt.Errorf("acquire switch source profile guard: %w", err)
	}
	defer func() { _ = releaseSource() }()
	sourceLock := flock.New(filepath.Join(seed.Source, ".lock"))
	locked, err := sourceLock.TryLock()
	if err != nil {
		return fmt.Errorf("acquire switch source lock: %w", err)
	}
	if !locked {
		return ErrSwitchSourceInUse
	}
	defer func() { _ = sourceLock.Unlock() }()
	staging := filepath.Join(stateRoot, switchStagingDir)
	manifest := filepath.Join(staging, switchStagingEntries)
	var names []string
	manifestData, err := os.ReadFile(manifest)
	if os.IsNotExist(err) {
		// A staging directory with no manifest is an unfinished one. It may hold the
		// plain copy of a settings database, which is overwritten before it goes.
		if removeErr := removeStagedDatabase(staging); removeErr != nil {
			return fmt.Errorf("remove stale switch staging: %w", removeErr)
		}
		if err := os.RemoveAll(staging); err != nil {
			return fmt.Errorf("remove stale switch staging: %w", err)
		}
		targetEntries, err := os.ReadDir(stateRoot)
		if err != nil {
			return fmt.Errorf("read switch target: %w", err)
		}
		for _, entry := range targetEntries {
			if entry.Name() != SwitchSeedFile {
				return fmt.Errorf("switch target already contains %q", entry.Name())
			}
		}
		if err := os.Mkdir(staging, 0700); err != nil {
			return fmt.Errorf("create switch staging: %w", err)
		}
		names, err = stageSwitchProfile(seed.Source, staging, organization)
		if err != nil {
			return err
		}
		manifestData, err = json.Marshal(names)
		if err != nil {
			return fmt.Errorf("encode switch staging: %w", err)
		}
		tmpManifest := filepath.Join(staging, ".entries.tmp")
		if err := os.WriteFile(tmpManifest, manifestData, 0600); err != nil {
			return fmt.Errorf("write switch staging: %w", err)
		}
		if err := os.Rename(tmpManifest, manifest); err != nil {
			return fmt.Errorf("publish switch staging: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("read switch staging: %w", err)
	} else if err := json.Unmarshal(manifestData, &names); err != nil {
		return fmt.Errorf("decode switch staging: %w", err)
	}
	for _, name := range names {
		if !isSwitchEntryName(name) {
			return fmt.Errorf("invalid switch entry %q", name)
		}
		if !isSeedTopLevel(name) {
			// A staging an earlier build made, naming what this build does not carry.
			continue
		}
		src, dst := filepath.Join(staging, name), filepath.Join(stateRoot, name)
		_, srcErr := os.Lstat(src)
		_, dstErr := os.Lstat(dst)
		if os.IsNotExist(srcErr) && dstErr == nil {
			continue
		}
		if srcErr != nil {
			return fmt.Errorf("stat staged switch entry %q: %w", name, srcErr)
		}
		if !os.IsNotExist(dstErr) {
			if dstErr == nil {
				return fmt.Errorf("switch target already contains %q", name)
			}
			return fmt.Errorf("stat target switch entry %q: %w", name, dstErr)
		}
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("install switch entry %q: %w", name, err)
		}
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove switch seed: %w", err)
	}
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("remove switch staging: %w", err)
	}
	return nil
}

// isSwitchEntryName says whether name can stand in the list of what a staging holds.
func isSwitchEntryName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name && name != switchStagingEntries
}

// DropSwitchCopy gives up the copy that root asks for: what was already put in place, what is staged and the request go, and the channel starts
// with what it had without the copy. The caller holds the guard of LockSwitchProfile.
func DropSwitchCopy(root string) error {
	installed, err := installedEntries(root)
	if err != nil {
		return err
	}
	for _, name := range installed {
		if removeErr := removeCopied(filepath.Join(root, name)); removeErr != nil {
			return fmt.Errorf("remove copied entry %q: %w", name, removeErr)
		}
	}
	staging := filepath.Join(root, switchStagingDir)
	if err = errors.Join(removeStagedDatabase(staging), removeCopied(staging)); err != nil {
		return fmt.Errorf("remove switch staging: %w", err)
	}
	if err = os.Remove(filepath.Join(root, SwitchSeedFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove switch seed: %w", err)
	}
	return nil
}

// removeCopied removes a copy. A directory is copied with its mode, and one without the write bit would keep its files from being removed.
func removeCopied(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		tree, openErr := os.OpenRoot(path)
		if openErr != nil {
			return openErr
		}
		walkErr := fs.WalkDir(tree.FS(), ".", func(name string, entry fs.DirEntry, entryErr error) error {
			if entryErr != nil || !entry.IsDir() {
				return entryErr
			}
			return tree.Chmod(name, privateDirectoryMode)
		})
		if err = errors.Join(walkErr, tree.Close()); err != nil {
			return err
		}
	}
	return os.RemoveAll(path)
}

// copySwitchEntry copies a file, a directory tree or a link, leaving out, at any
// depth, the names skip reports (nil skips nothing).
func copySwitchEntry(src, dst string, skip func(name string) bool) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode().IsRegular():
		return copySwitchFile(src, dst, info)
	case info.IsDir():
		return copySwitchDirectory(src, dst, info, skip)
	case info.Mode()&os.ModeSymlink != 0:
		target, linkErr := os.Readlink(src)
		if linkErr != nil {
			return linkErr
		}
		return os.Symlink(target, dst)
	default:
		return nil
	}
}

func copySwitchFile(src, dst string, info os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Chmod(dst, keptMode(info))
}

func copySwitchDirectory(src, dst string, info os.FileInfo, skip func(name string) bool) error {
	if err := os.Mkdir(dst, privateDirectoryMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if skip != nil && skip(entry.Name()) {
			continue
		}
		if err = copySwitchEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), skip); err != nil {
			return err
		}
	}
	return os.Chmod(dst, keptMode(info))
}
