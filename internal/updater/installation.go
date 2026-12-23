package updater

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const goosDarwin = "darwin"

// Installation describes where the running app lives and what manages it.
type Installation struct {
	Path    string `json:"path"`    // the .app bundle or the executable
	Manager string `json:"manager"` // "homebrew" or ""
	Package string `json:"package"` // cask token, e.g. "omniview-feature-ui-next"; "" otherwise
}

// DetectInstallation reports whether a Homebrew cask owns the running app. It
// reads the Caskroom links and never runs brew.
func DetectInstallation(executable, goos string, caskrooms []string) Installation {
	installation := Installation{Path: executable, Manager: "", Package: ""}
	if goos != goosDarwin {
		return installation
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if !strings.HasSuffix(bundle, ".app") || filepath.Join(bundle, "Contents", "MacOS", filepath.Base(executable)) != executable {
		return installation
	}
	installation.Path = bundle
	resolved, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		return installation
	}
	for _, caskroom := range caskrooms {
		// The only Glob error is a malformed pattern, which leaves no matches.
		links, _ := filepath.Glob(filepath.Join(caskroom, "omniview*", "*", "*.app"))
		for _, link := range links {
			if target, linkErr := filepath.EvalSymlinks(link); linkErr == nil && target == resolved {
				installation.Manager = "homebrew"
				installation.Package = filepath.Base(filepath.Dir(filepath.Dir(link)))
				return installation
			}
		}
	}
	return installation
}

// DefaultCaskrooms lists the directories Homebrew keeps installed casks in.
func DefaultCaskrooms() []string {
	caskrooms := []string{"/opt/homebrew/Caskroom", "/usr/local/Caskroom"}
	if prefix := os.Getenv("HOMEBREW_PREFIX"); prefix != "" {
		if custom := filepath.Join(prefix, "Caskroom"); !slices.Contains(caskrooms, custom) {
			caskrooms = slices.Insert(caskrooms, 0, custom)
		}
	}
	return caskrooms
}
