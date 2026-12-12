package plugin

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

// ThemeAppearanceConfirmation applies a selection report in the caller's window.
type ThemeAppearanceConfirmation func(ctx context.Context, effectiveID, revision string, selection settings.ThemeSelection, admitted bool)

// ThemeService is the window's boundary for theme family sources and paint.
type ThemeService struct {
	Mgr                            Manager
	Cache                          *CompiledThemeStore
	ConfirmAppearance              ThemeAppearanceConfirmation
	UserThemes                     *UserThemeStore
	AuthorizeUserThemes            func(context.Context) bool
	ChooseUserThemeExportDirectory func(context.Context) (string, error)
}

//nolint:revive,staticcheck // These binding errors return stable codes followed by complete user-facing sentences.
var (
	errUserThemesDisabled  = errors.New("user_theme_unavailable: User themes are not enabled.")
	errUserThemePermission = errors.New("user_theme_forbidden: Open Appearance in a local Omniview window to edit themes.")
)

func (s *ThemeService) authorizeUserThemes(ctx context.Context) error {
	if s.UserThemes == nil {
		return errUserThemesDisabled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.AuthorizeUserThemes == nil || !s.AuthorizeUserThemes(ctx) {
		return errUserThemePermission
	}
	return nil
}

// ListUserThemes returns editable and versioned user families, not installed themes.
func (s *ThemeService) ListUserThemes(ctx context.Context) ([]UserThemeRecord, error) {
	if err := s.authorizeUserThemes(ctx); err != nil {
		return nil, err
	}
	return s.UserThemes.list(ctx)
}

// SaveUserTheme creates a family when expectedRevision is empty. Otherwise it
// replaces only the file with the exact current revision for the document's ID.
func (s *ThemeService) SaveUserTheme(ctx context.Context, familyJSON, expectedRevision string) (UserThemeRecord, error) {
	if err := s.authorizeUserThemes(ctx); err != nil {
		return UserThemeRecord{}, err
	}
	return s.UserThemes.save(ctx, familyJSON, expectedRevision)
}

// RenameUserTheme changes the display name without changing any theme ID.
func (s *ThemeService) RenameUserTheme(ctx context.Context, id, name, expectedRevision string) (UserThemeRecord, error) {
	if err := s.authorizeUserThemes(ctx); err != nil {
		return UserThemeRecord{}, err
	}
	return s.UserThemes.rename(ctx, id, name, expectedRevision)
}

// DeleteUserTheme removes a user family at the supplied revision.
func (s *ThemeService) DeleteUserTheme(ctx context.Context, id, expectedRevision string) error {
	if err := s.authorizeUserThemes(ctx); err != nil {
		return err
	}
	return s.UserThemes.delete(ctx, id, expectedRevision)
}

func (s *ThemeService) ListThemeFamilies() ThemeFamiliesSnapshot {
	snapshot := s.Mgr.ListThemeFamilies()
	if s.Cache != nil {
		snapshot.LastSelected = s.Cache.LastSelected()
	}
	return snapshot
}

// ReportThemeRefusals writes bounded renderer admission diagnostics to the plugin's log.
func (s *ThemeService) ReportThemeRefusals(ownerID, revision string, refusals []ThemeVariantRefusal) {
	s.Mgr.ReportThemeRefusals(ownerID, revision, refusals)
}

// ConfirmThemeAppearance reports the committed paint for this caller's slot and media.
// Admitted is false when the window paints a built-in or retains last-good paint.
func (s *ThemeService) ConfirmThemeAppearance(ctx context.Context, effectiveID, revision string, selection settings.ThemeSelection, admitted bool) {
	if (themeOwnerFromID(effectiveID) == userThemeCatalogKey || themeOwnerFromID(selection.ID) == userThemeCatalogKey) &&
		s.authorizeUserThemes(ctx) != nil {
		return
	}
	if s.ConfirmAppearance != nil {
		s.ConfirmAppearance(ctx, effectiveID, revision, selection, admitted)
	}
}
