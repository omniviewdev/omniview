package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"
	"golang.org/x/mod/semver"
)

// Releases are downloaded into the profile, not beside the app, where Wails would put them: a folder that appears next to
// an app on the Desktop is seen by the person. Wails only unpacks the file, during Restart.
const (
	downloadDir      = "updates"
	partialSuffix    = ".partial"
	progressInterval = 100 * time.Millisecond
	// minRateSeconds keeps the download rate finite for the first bytes.
	minRateSeconds = 0.001
)

func (s *UpdateService) cachePath(release *wailsupdater.Release) string {
	return filepath.Join(s.root, downloadDir, release.Artifact.Filename)
}

// verifyDownload checks a file against the size and digest of the signed manifest.
func verifyDownload(path string, release *wailsupdater.Release) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	if size != release.Artifact.Size || !bytes.Equal(hash.Sum(nil), release.Verification.Digest) {
		return errors.New("the downloaded update does not match the release")
	}
	return nil
}

// pruneDownloads deletes every file in the download folder that keep rejects. The folder is the updater's alone.
func (s *UpdateService) pruneDownloads(keep func(name string) bool) {
	dir := filepath.Join(s.root, downloadDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !keep(entry.Name()) {
			if removeErr := os.Remove(filepath.Join(dir, entry.Name())); removeErr != nil {
				log.Printf("remove downloaded update: %v", removeErr)
			}
		}
	}
}

// pruneInstalled deletes, at start, partial files and releases that are not newer than the running one.
func (s *UpdateService) pruneInstalled() {
	s.pruneDownloads(func(name string) bool {
		// Omniview_<version>_<platform>_<arch>
		parts := strings.Split(name, "_")
		return !strings.HasSuffix(name, partialSuffix) && len(parts) > 1 && semver.Compare("v"+parts[1], "v"+s.version) > 0
	})
}

// download makes the verified file of the release, which makes it ready. The caller holds the flow lock.
func (s *UpdateService) download(ctx context.Context, release *wailsupdater.Release) error {
	s.setPhase(wailsupdater.StateDownloading)
	err := s.fetch(ctx, release)
	s.mu.Lock()
	s.ready = err == nil
	s.phase = ""
	s.mu.Unlock()
	if err == nil {
		s.pruneDownloads(func(name string) bool { return name == release.Artifact.Filename })
	}
	return err
}

func (s *UpdateService) fetch(ctx context.Context, release *wailsupdater.Release) (err error) {
	path := s.cachePath(release)
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create the download folder: %w", err)
	}
	partial := path + partialSuffix
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		// Closing twice is harmless; the file is gone after a successful rename.
		_ = file.Close()
		if err != nil {
			_ = os.Remove(partial)
		}
	}()
	start := time.Now()
	var last time.Time
	err = s.provider.Download(ctx, release, file, func(written, total int64) {
		now := time.Now()
		if s.emit == nil || (now.Sub(last) < progressInterval && written < total) {
			return
		}
		last = now
		rate := float64(written) / max(now.Sub(start).Seconds(), minRateSeconds)
		s.emit(wailsupdater.EventDownloadProgress, wailsupdater.Progress{Written: written, Total: total, Rate: rate, Provider: ""})
	})
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	s.setPhase(wailsupdater.StateVerifying)
	if err = verifyDownload(partial, release); err != nil {
		return err
	}
	return os.Rename(partial, path)
}

// setPhase publishes what the service is doing.
func (s *UpdateService) setPhase(phase wailsupdater.State) {
	s.mu.Lock()
	s.phase = phase
	s.mu.Unlock()
	s.publish()
}
