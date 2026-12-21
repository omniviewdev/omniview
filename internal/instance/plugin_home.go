package instance

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devsession"
)

// A plugin ID is not a path. Keep even case-folding and long IDs distinct on
// the host filesystem. Never repair a redirected or shared existing home.
func isolatedPluginEnvironment(root, id string, env []string) ([]string, error) {
	if err := devsession.ValidatePrivateDirectory(root); err != nil {
		return nil, err
	}
	parent, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := fmt.Sprintf("plugin-home-%x", sha256.Sum256([]byte(id)))
	home := filepath.Join(root, name)
	created, err := devsession.CreatePrivateDirectoryAt(parent, name)
	if err == nil {
		if closeErr := created.Close(); closeErr != nil {
			return nil, closeErr
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	if validateErr := devsession.ValidatePrivateDirectory(home); validateErr != nil {
		return nil, validateErr
	}
	// ChildEnvironment allocated this slice for the plugin. Preserve provider
	// overrides and session sockets; only redirect user-directory discovery.
	out := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", xdgDataHome, xdgCacheHome, "XDG_STATE_HOME":
			continue
		}
		out = append(out, entry)
	}
	return append(out, "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local")), nil
}
