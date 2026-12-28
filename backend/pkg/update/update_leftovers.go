package update

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Older builds left their staging folders beside the app. No record names them, so one is deleted only when everything in
// it shows that it is Omniview's and it is old. An older build still running with an update waiting there would lose it,
// which the age makes unlikely and cannot rule out.
const leftoverAge = 14 * 24 * time.Hour

// archiveHeadBytes holds the header of the first entry of a zip.
const archiveHeadBytes = 512

func (s *UpdateService) removeLeftovers() {
	for _, dir := range s.stagingFolders() {
		if isOwnLeftover(dir, time.Now()) {
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("remove leftover update: %v", err)
			}
		}
	}
}

func isOwnLeftover(dir string, now time.Time) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < leftoverAge {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	ours := false
	for _, entry := range entries {
		switch name := entry.Name(); {
		case name == ".DS_Store": // Finder adds it to a folder that a person opens.
		case name == "Omniview.app", strings.HasPrefix(name, "Omniview_"):
			ours = true
		case name == ".artifact":
			// A zip names its first entry near its start.
			ours = ours || startsWithBundle(filepath.Join(dir, name))
		case !strings.HasPrefix(name, ".payload-"):
			return false
		}
	}
	return ours
}

func startsWithBundle(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	head := make([]byte, archiveHeadBytes)
	n, _ := io.ReadFull(file, head)
	return bytes.Contains(head[:n], []byte("Omniview.app/"))
}
