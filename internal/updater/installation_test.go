package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectInstallation(t *testing.T) {
	root := t.TempDir()
	caskroom := filepath.Join(root, "Caskroom")
	mkdir := func(path string) string {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	bundle := func(path ...string) string {
		app := filepath.Join(append([]string{root}, path...)...)
		mkdir(filepath.Join(app, "Contents", "MacOS"))
		return app
	}
	cask := func(token, target string) {
		link := filepath.Join(mkdir(filepath.Join(caskroom, token, "1.0.0")), filepath.Base(target))
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	system := bundle("Applications", "Omniview.app")
	home := bundle("home", "Applications", "Omniview (nightly).app")
	feature := bundle("Applications", "Omniview (feature-ui-next).app")
	manual := bundle("manual", "Omniview.app")
	cask("omniview", system)
	cask("omniview@nightly", home)
	cask("omniview-feature-ui-next", feature)
	cask("omniview-gone", filepath.Join(root, "removed", "Omniview.app"))

	for _, tt := range []struct{ name, app, goos, token string }{
		{"system folder", system, "darwin", "omniview"},
		{"home Applications", home, "darwin", "omniview@nightly"},
		{"feature bundle name", feature, "darwin", "omniview-feature-ui-next"},
		{"manual copy beside other casks and a dangling link", manual, "darwin", ""},
		{"not darwin", system, "linux", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			executable := filepath.Join(tt.app, "Contents", "MacOS", "Omniview")
			want := Installation{Path: tt.app, Package: tt.token}
			if tt.token != "" {
				want.Manager = "homebrew"
			}
			if tt.goos != "darwin" {
				want.Path = executable
			}
			if got := DetectInstallation(executable, tt.goos, []string{filepath.Join(root, "none"), caskroom}); got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}
