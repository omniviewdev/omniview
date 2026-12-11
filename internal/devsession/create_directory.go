package devsession

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CreatePrivateDirectoryAt exclusively creates one current-user-only directory
// relative to a retained parent handle and returns the created object. It never
// repairs, adopts, or changes an existing child. The caller closes the returned
// handle and owns the parent capability and namespace checks.
func CreatePrivateDirectoryAt(parent *os.File, name string) (*os.File, error) {
	if err := validatePrivateCreation(parent, name); err != nil {
		return nil, err
	}
	return createPrivateDirectoryAt(parent, name)
}

// CreatePrivateFileAt exclusively creates a current-user-only read-write file
// relative to a retained parent handle. The caller closes the new file.
func CreatePrivateFileAt(parent *os.File, name string) (*os.File, error) {
	if err := validatePrivateCreation(parent, name); err != nil {
		return nil, err
	}
	return createPrivateFileAt(parent, name)
}

func validatePrivateCreation(parent *os.File, name string) error {
	if parent == nil || !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || strings.ContainsAny(name, "/\\:\x00") {
		return fmt.Errorf("%w: private object name must be one leaf", ErrOwnership)
	}
	info, err := parent.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: private object parent is not a directory handle", ErrOwnership)
	}
	return nil
}
