package resource

import "github.com/omniviewdev/omniview/internal/appstate"

const (
	// graphHistoryDirectoryName is the directory of the state root that the graph history keeps its files in.
	graphHistoryDirectoryName = "graph-history"
	// graphHistoryDirectoryMode is the mode the directory is created with: the host's state is for the current user
	// alone.
	graphHistoryDirectoryMode = 0o700
)

// GraphHistoryDirectory returns what the graph history is given to find its directory with. The history asks when it
// first needs a file, and the directory is created then, so that a host that records nothing leaves nothing on disk and
// an implementation is never handed a path that is not there. The path is absolute, because the files a database opens
// beside its own file escape a rooted file system.
func GraphHistoryDirectory(root *appstate.ScopedRoot) func() (string, error) {
	return func() (string, error) {
		if err := root.MkdirAll(graphHistoryDirectoryName, graphHistoryDirectoryMode); err != nil {
			return "", err
		}
		return root.ResolvePath(graphHistoryDirectoryName), nil
	}
}
