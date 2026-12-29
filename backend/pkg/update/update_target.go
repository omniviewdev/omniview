package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	goosDarwin = "darwin"
	goosLinux  = "linux"
)

// appImagePath returns $APPIMAGE when exe runs from that AppImage's mount, as the Wails updater does: the image file is
// what gets replaced, and the mount is read-only. APPIMAGE is inherited by child processes, hence the check of $APPDIR.
func appImagePath(exe string) string {
	image, mount := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
	if image == "" || mount == "" || !strings.HasPrefix(exe, filepath.Clean(mount)+string(filepath.Separator)) {
		return exe
	}
	if info, err := os.Stat(image); err != nil || !info.Mode().IsRegular() { //nolint:gosec // $APPIMAGE is only stat-ed, as the Wails updater does.
		return exe
	}
	return image
}

// updateTargetProblem explains why the running executable cannot replace itself, or returns "".
func updateTargetProblem(executablePath, goos string, writable func(dir string) bool) string {
	dir := filepath.Dir(executablePath)
	bundle := ""
	if goos == goosDarwin {
		if problem := macLocationProblem(executablePath); problem != "" {
			return problem
		}
		if bundleEnd := strings.Index(executablePath, ".app/Contents/MacOS/"); bundleEnd >= 0 {
			bundle = executablePath[:bundleEnd+len(".app")]
			dir = filepath.Dir(bundle)
			if problem := bundleLocationProblem(bundle); problem != "" {
				return problem
			}
		}
	}
	if !writable(dir) {
		return fmt.Sprintf("Omniview cannot replace itself in %s. Move it to a folder you can write to, or update it with the tool that installed it.", dir)
	}
	if bundle != "" {
		for _, path := range []string{bundle, filepath.Join(bundle, "Contents")} {
			if !writableByUser(path) {
				return fmt.Sprintf("Omniview cannot replace itself because your account cannot change %s. Reinstall it from your account, or update it with the tool that installed it.", path)
			}
		}
	}
	return ""
}

// macLocationProblem refuses the places macOS runs an app from without it being installed there.
func macLocationProblem(executablePath string) string {
	if strings.Contains(executablePath, "/AppTranslocation/") {
		return "Move Omniview to your Applications folder and open it again to receive updates."
	}
	if strings.HasPrefix(executablePath, "/Volumes/") {
		return "Omniview is running from a disk image. Copy it to your Applications folder and open it from there to receive updates."
	}
	return ""
}

// bundleLocationProblem refuses a bundle that replacing would not update, or that macOS changes.
func bundleLocationProblem(bundle string) string {
	if info, err := os.Lstat(bundle); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Sprintf("Omniview was opened through a link at %s. Open it from its real location to receive updates.", bundle)
	}
	if syncedByFileProvider(bundle) {
		return "Omniview is in a folder that iCloud syncs, and macOS changes apps there. Move it to your Applications folder to receive updates."
	}
	return ""
}
