package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/omniviewdev/omniview/internal/themepack"
)

// ExportUserTheme writes a new portable theme plugin below a locally selected
// destination. The renderer supplies declarative paint, never a path.
// An empty folder means the person canceled the native chooser.
func (s *ThemeService) ExportUserTheme(ctx context.Context, familyID, sourceRevision string, portable json.RawMessage) (string, error) {
	if err := s.authorizeUserThemes(ctx); err != nil {
		return "", err
	}
	if s.ChooseUserThemeExportDirectory == nil {
		return "", errors.New("exporting a plugin folder requires the desktop app")
	}
	source, err := s.UserThemes.Get(familyID)
	if err != nil {
		return "", err
	}
	if source.Revision != sourceRevision {
		return "", errUserThemeConflict
	}
	bundle, err := themepack.PrepareExportBundle(familyID, source.Family, portable)
	if err != nil {
		return "", err
	}
	directory, err := s.ChooseUserThemeExportDirectory(ctx)
	if err != nil || directory == "" {
		return "", err
	}
	// Picking a folder can take arbitrarily long. Recheck under the same lock
	// used by edits, with no copy of the newly refreshed source document.
	var folder string
	err = s.UserThemes.withFiles(ctx, func(*os.Root) error {
		entry, exists := s.UserThemes.entries[familyID]
		if !exists {
			return errUserThemeNotFound
		}
		if entry.revision != sourceRevision {
			return errUserThemeConflict
		}
		var writeErr error
		folder, writeErr = bundle.WriteDirectory(directory)
		return writeErr
	})
	return folder, err
}
