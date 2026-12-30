package plugin

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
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

func (s *ThemeService) ListThemeFamilies(ctx context.Context) ThemeFamiliesSnapshot {
	parent := trace.SpanFromContext(ctx)
	pm, host := s.Mgr.(*pluginManager)
	var times themeCatalogTimes
	var snapshot ThemeFamiliesSnapshot
	sampled := host && parent.IsRecording() && parent.SpanContext().IsSampled()
	if sampled {
		snapshot = pm.listThemeFamilies(&times)
	} else {
		snapshot = s.Mgr.ListThemeFamilies()
	}
	var read, done time.Time
	if s.Cache != nil {
		if sampled {
			read = time.Now()
		}
		snapshot.LastSelected = s.Cache.LastSelected()
		if sampled {
			done = time.Now()
		}
	}
	if sampled {
		tracer := parent.TracerProvider().Tracer("omniview.binding")
		phase := func(name string, start, end time.Time) {
			_, span := tracer.Start(ctx, name, trace.WithTimestamp(start))
			span.End(trace.WithTimestamp(end))
		}
		phase(telemetrykeys.SpanBindingThemeRecordsWait, times.wait, times.acquired)
		phase(telemetrykeys.SpanBindingThemeCatalogLocked, times.acquired, times.released)
		phase(telemetrykeys.SpanBindingThemeClone, times.released, times.cloned)
		if s.Cache != nil {
			phase(telemetrykeys.SpanBindingThemeReceiptRead, read, done)
		}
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
