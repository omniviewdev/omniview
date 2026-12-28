package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"

	"github.com/omniviewdev/omniview/internal/diskspace"
	"github.com/omniviewdev/omniview/internal/instance"
)

// stagingRecordFile holds the folder Wails unpacks into beside the app during a restart, so that the next run can delete
// it when this one did not.
const stagingRecordFile = "update-staging-dir"

// ownsStaging reports whether dir may be deleted: a wails-update-* folder directly inside this app's own parent folder.
// Other apps beside this one stage there too, so only a recorded folder is ever deleted.
func (s *UpdateService) ownsStaging(dir string) bool {
	return s.appDir != "" && filepath.Clean(dir) == dir && filepath.Dir(dir) == s.appDir &&
		strings.HasPrefix(filepath.Base(dir), "wails-update-")
}

func (s *UpdateService) writeStagingRecord(dir string) {
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(s.root, stagingRecordFile), []byte(dir), 0o600); err != nil {
		log.Printf("record staged update: %v", err)
	}
}

func (s *UpdateService) removeStagingRecord() {
	if err := os.Remove(filepath.Join(s.root, stagingRecordFile)); err != nil && !os.IsNotExist(err) {
		log.Printf("remove staged update record: %v", err)
	}
}

// removeStaging deletes a staging folder and its record; the record stays when the folder could not be deleted.
func (s *UpdateService) removeStaging(dir string) {
	if s.ownsStaging(dir) {
		if err := os.RemoveAll(dir); err != nil { //nolint:gosec // ownsStaging: a wails-update-* folder directly beside this app.
			log.Printf("remove staged update: %v", err)
			return
		}
	}
	s.removeStagingRecord()
}

// removeAbandonedStaging deletes the folder recorded by a run that ended without deleting it.
func (s *UpdateService) removeAbandonedStaging() {
	if dir, err := os.ReadFile(filepath.Join(s.root, stagingRecordFile)); err == nil {
		s.removeStaging(string(dir))
	}
}

// stagingFolders lists the wails-update-* folders beside the app, whoever made them.
func (s *UpdateService) stagingFolders() []string {
	entries, err := os.ReadDir(s.appDir)
	if err != nil {
		return nil
	}
	var folders []string
	for _, entry := range entries {
		if dir := filepath.Join(s.appDir, entry.Name()); entry.IsDir() && s.ownsStaging(dir) {
			folders = append(folders, dir)
		}
	}
	return folders
}

// unpackFactor is how many times the size of the archive unpacking it takes.
const unpackFactor = 3

// checkFreeSpace refuses an install that the disk of the app cannot hold: the unpacked archive with what Wails keeps
// while unpacking it, about three times its size, and the helper's backup copy of the installed app. A helper that runs
// out of space leaves a partial backup and counts as a failed start.
func (s *UpdateService) checkFreeSpace(archive int64) error {
	available := s.freeSpace
	if available == nil {
		available = diskspace.Available
	}
	need := uint64(unpackFactor * archive) //nolint:gosec // The size of a verified file is not negative.
	_ = filepath.WalkDir(s.installation.Path, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr == nil && entry.Type().IsRegular() {
			if info, infoErr := entry.Info(); infoErr == nil {
				need += uint64(info.Size()) //nolint:gosec // As above.
			}
		}
		return nil
	})
	// A disk whose free space cannot be read is left to the install, which reports one that cannot hold it.
	if free, err := available(s.appDir); err == nil && free < need {
		return fmt.Errorf("Omniview needs %d MB of free space in %s to install this update. Free some space and try again.", need/1e6+1, s.appDir) //nolint:revive,staticcheck // Shown to a person.
	}
	return nil
}

func (s *UpdateService) setHelper(running bool) {
	s.mu.Lock()
	s.helper = running
	if running {
		s.helperSince = time.Now()
	}
	s.mu.Unlock()
}

// lastChance is the last moment to take a restart back, for the helper waits only so long for this process to end. Neither the unpacking nor the
// helper watches the context: a quit or a cancel stops here, and then the person is asked about what the restart would cut off or lose by now.
func lastChance(ctx context.Context, allow func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return allow(ctx)
}

// unpackAndRestart has Wails unpack the downloaded file into its folder beside the app and start the swap helper. The
// folder is hidden and recorded as soon as it exists; a failure deletes it. target is the version to record as the one
// the restart tries to start, or "" for none; it is written only once a helper is about to run, so that quitting while
// the file unpacks does not count as a failed start.
func (s *UpdateService) unpackAndRestart(
	ctx context.Context, release *wailsupdater.Release, target string, allow func(context.Context) error,
) (err error) {
	if err = s.checkFreeSpace(release.Artifact.Size); err != nil {
		return err
	}
	before := s.stagingFolders()
	folder := ""
	keep := func(dir string) {
		folder = dir
		s.writeStagingRecord(folder)
		hideFolder(folder)
	}
	s.provider.ServeFile(s.cachePath(release), func() {
		var added []string
		for _, dir := range s.stagingFolders() {
			if !slices.Contains(before, dir) {
				added = append(added, dir)
			}
		}
		// With several new folders it is unknown which is this app's until Wails has unpacked.
		if len(added) == 1 {
			keep(added[0])
		}
	})
	defer s.provider.ServeFile("", nil)
	defer func() {
		if err != nil {
			s.removeStaging(folder)
		}
	}()
	// Wails verifies the digest again as it reads the file.
	if err = s.updater.DownloadAndInstall(ctx); err != nil {
		return err
	}
	// Wails puts the payload directly in its folder.
	if dir := filepath.Dir(s.updater.DownloadedPath()); folder == "" && s.ownsStaging(dir) {
		keep(dir)
	}
	if err = lastChance(ctx, allow); err != nil {
		return err
	}
	return s.startHelper(ctx, target)
}

// startHelper records target and starts the swap helper. From then on the quit that the restart makes can be declined, also before the call
// returns (AbandonRestart).
func (s *UpdateService) startHelper(ctx context.Context, target string) error {
	// A switch has no target version to look for after the restart; it has the swap helper leave this channel's profile behind. What an earlier
	// switch left of that goes before an update within the channel.
	switching := filepath.Join(s.root, instance.SwitchRestartFile)
	if target == "" {
		if err := os.WriteFile(switching, nil, 0o600); err != nil {
			return fmt.Errorf("record channel switch restart: %w", err)
		}
	} else {
		if err := os.Remove(switching); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove channel switch restart record: %w", err)
		}
		if err := os.WriteFile(filepath.Join(s.root, restartTargetFile), []byte(target), 0o600); err != nil {
			return fmt.Errorf("record update restart: %w", err)
		}
	}
	restart := s.restartApp
	if restart == nil {
		restart = s.updater.Restart
	}
	s.setHelper(true)
	err := restart(ctx)
	if err != nil {
		s.mu.Lock()
		s.helper, s.helperSince = false, time.Time{} // No helper waits.
		s.mu.Unlock()
		_ = os.Remove(switching)
		if target != "" {
			_ = os.Remove(filepath.Join(s.root, restartTargetFile))
		}
	}
	return err
}
