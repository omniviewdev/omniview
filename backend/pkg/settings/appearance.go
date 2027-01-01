package settings

import (
	"context"
	"errors"
)

// transparencyStep is the step of the slider: a value between two is shown as the nearer one.
const transparencyStep = 5

// AppearanceChangedEvent carries a revision, never a category map. Each window
// reads its own effective material, which can differ from the one in its peers.
const AppearanceChangedEvent = "appearance/changed"

// AppearancePreviewEvent is what a window says to the others while a person still drags a slider of this category: see AppearancePreview.
const AppearancePreviewEvent = "appearance/preview"

// AppearanceRequest is the complete input to the native material controller.
type AppearanceRequest struct {
	Glass      bool
	Theme      string
	ThemeMode  string
	ThemeDark  string
	ThemeLight string
}

// ThemeSelection identifies a window's committed slot and the media conditions
// under which it resolved that slot. Fixed selections have an empty scheme.
// Epoch and generation order reports from a single window, not its peers.
type ThemeSelection struct {
	ID           string  `json:"id"`
	Scheme       string  `json:"scheme"`
	HighContrast bool    `json:"highContrast"`
	Epoch        float64 `json:"epoch"`
	Generation   uint64  `json:"generation"`
}

func (r AppearanceRequest) MatchesThemeSelection(selection ThemeSelection) bool {
	if r.ThemeMode != "system" {
		return selection.ID == r.Theme && selection.Scheme == "" && !selection.HighContrast
	}
	switch selection.Scheme {
	case "dark":
		return selection.ID == r.ThemeDark
	case "light":
		return selection.ID == r.ThemeLight
	default:
		return false
	}
}

// AppearanceMaterial is what this window shows, which can be less than the person asked for: the choice is kept.
type AppearanceMaterial struct {
	// Glass says that the desktop shows through the ground of this window now.
	Glass bool `json:"glass"`
	// Available says that it can on this system.
	Available    bool `json:"available"`
	ForcedOpaque bool `json:"forcedOpaque"`
	// AccentDark and AccentLight are what the system draws behind a chosen row in each appearance, as #RRGGBB: the accent the
	// person chose for it. Empty where the system has none to say.
	AccentDark  string `json:"accentDark"`
	AccentLight string `json:"accentLight"`
	Reason      string `json:"reason"`
}

type AppearancePreferences struct {
	// Transparency is how much of the desktop shows through the frame: 0 is a solid window, 100 as much as the theme's words allow.
	Transparency int    `json:"transparency"`
	Theme        string `json:"theme"`
	ThemeMode    string `json:"themeMode"`
	ThemeDark    string `json:"themeDark"`
	ThemeLight   string `json:"themeLight"`
	Density      string `json:"density"`
	TextSize     string `json:"textSize"`
	Motion       string `json:"motion"`
	TabLabels    string `json:"tabLabels"`
	// ReduceTransparency asks for a solid window whatever Transparency says. That choice is kept.
	ReduceTransparency bool `json:"reduceTransparency"`
}

type AppearanceSnapshot struct {
	Revision    uint64                `json:"revision"`
	Preferences AppearancePreferences `json:"preferences"`
	Material    AppearanceMaterial    `json:"material"`
}

type appearanceProjection struct {
	preferences  AppearancePreferences
	revision     uint64
	apply        func(AppearanceRequest)
	presentation func(context.Context) AppearanceMaterial
	notify       func(uint64)
	transition   chan struct{}
}

// appearancePreferences takes the service's validated, SDK-normalized category,
// never a UI proposal. Explicitly project public scalars; do not serialize the map.
func appearancePreferences(values map[string]any) AppearancePreferences {
	text := func(key string) string { v, _ := values[key].(string); return v }
	toggle := func(key string) bool { v, _ := values[key].(bool); return v }
	transparency, _ := values["transparency"].(int)
	return AppearancePreferences{
		ReduceTransparency: toggle("reduceTransparency"),
		Transparency:       (transparency + transparencyStep/2) / transparencyStep * transparencyStep,
		Theme:              text("theme"), ThemeMode: text("themeMode"), ThemeDark: text("themeDark"), ThemeLight: text("themeLight"),
		Density: text("density"), TextSize: text("textSize"), Motion: text("motion"), TabLabels: text("tabLabels"),
	}
}

func (p AppearancePreferences) request() AppearanceRequest {
	return AppearanceRequest{
		Glass: p.Transparency > 0 && !p.ReduceTransparency,
		Theme: p.Theme, ThemeMode: p.ThemeMode, ThemeDark: p.ThemeDark, ThemeLight: p.ThemeLight,
	}
}

// MatchesThemeSelection verifies that a cache operation still addresses a
// committed slot without consulting the renderer or changing the preference.
func (s *Service) MatchesThemeSelection(selection ThemeSelection) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.appearance
	return p != nil && p.transition == nil && p.preferences.request().MatchesThemeSelection(selection)
}

// SetupAppearance seeds the next build's material controller from durable settings
// after hydration and before creating any windows or accepting commits.
func (s *Service) SetupAppearance(
	apply func(AppearanceRequest), presentation func(context.Context) AppearanceMaterial, notify func(uint64),
) {
	preferences := appearancePreferences(s.CategoryValues("appearance"))
	s.mu.Lock()
	s.appearance = &appearanceProjection{
		preferences: preferences, revision: 1, apply: apply, presentation: presentation, notify: notify, transition: nil,
	}
	s.mu.Unlock()
	apply(preferences.request())
}

// ApplyAppearance is a committed effect, not a writer. The settings service already
// serializes host commits; never hold a projection lock across native UI dispatch.
func (s *Service) ApplyAppearance(values map[string]any) {
	s.mu.Lock()
	p := s.appearance
	if p == nil {
		s.mu.Unlock()
		return
	}
	next := appearancePreferences(values)
	previous := p.preferences
	if next == previous {
		s.mu.Unlock()
		return
	}
	if request := next.request(); request != previous.request() {
		// Only material transitions cross the UI thread. A concurrent reader waits
		// for the same publication rather than pairing the old backing with a new revision.
		p.transition = make(chan struct{})
		s.mu.Unlock()
		p.apply(request)
		s.mu.Lock()
		close(p.transition)
		p.transition = nil
	}
	p.preferences = next
	p.revision++
	revision, notify := p.revision, p.notify
	s.mu.Unlock()
	notify(revision)
}

// AppearanceChanged invalidates cached projections after a native window changes
// readiness, material or accessibility state. It never rewrites a preference.
func (s *Service) AppearanceChanged() {
	s.mu.Lock()
	if s.appearance == nil || s.appearance.transition != nil {
		s.mu.Unlock()
		return
	}
	s.appearance.revision++
	revision, notify := s.appearance.revision, s.appearance.notify
	s.mu.Unlock()
	notify(revision)
}

func (s *Service) getAppearance(ctx context.Context) (AppearanceSnapshot, error) {
	for {
		s.mu.RLock()
		p := s.appearance
		if p == nil {
			s.mu.RUnlock()
			return AppearanceSnapshot{}, errors.New("window appearance is unavailable in this build")
		}
		prefs, revision, transition := p.preferences, p.revision, p.transition
		s.mu.RUnlock()
		if transition != nil {
			select {
			case <-ctx.Done():
				return AppearanceSnapshot{}, ctx.Err()
			case <-transition:
				continue
			}
		}

		// Consult the caller's cached presentation without holding a service lock.
		material := p.presentation(ctx)
		s.mu.RLock()
		current := p.revision == revision && p.transition == nil
		s.mu.RUnlock()
		if current {
			return AppearanceSnapshot{Revision: revision, Preferences: prefs, Material: material}, nil
		}
	}
}
