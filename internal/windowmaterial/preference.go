// Package windowmaterial applies committed material preferences to existing windows.
package windowmaterial

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

func newProjection(manager plugin.Manager, native bool) *materialProjection {
	return &materialProjection{
		themeAppearance: manager.ThemeAppearance,
		confirmPaint:    manager.ConfirmThemeAppearance,
		hasNative:       native,
	}
}

// Keep Wails transport and caller identity out of the native-free settings
// service. Never use a browser tab's media state for a real native window.
func setup(app *application.App, service *settings.Service, projection *materialProjection, apply func(), present func(string) settings.AppearanceMaterial) plugin.ThemeAppearanceConfirmation {
	publish := func() {
		apply()
		service.AppearanceChanged()
	}
	off := app.Event.On(plugin.EventThemesChanged, func(*application.CustomEvent) {
		if projection.update(nil) {
			publish()
		}
	})
	app.OnShutdown(off)
	service.SetupAppearance(func(request settings.AppearanceRequest) {
		if projection.update(&request) {
			apply()
		}
	}, func(ctx context.Context) settings.AppearanceMaterial {
		if w, ok := ctx.Value(application.WindowKey).(*application.WebviewWindow); ok && w != nil {
			return present(w.Name())
		}
		return present("")
	}, func(revision uint64) {
		if app.Context().Err() == nil {
			app.Event.Emit(settings.AppearanceChangedEvent, revision)
		}
	})
	return func(ctx context.Context, id, revision string, selection settings.ThemeSelection, admitted bool) {
		caller := ctx.Value(application.WindowKey)
		var windowID uint
		if application.System.IsServer() {
			// Server tabs can confirm last-good paint, but share a logical window.
			if w, ok := caller.(application.Window); !ok || w == nil {
				return
			}
		} else if w, ok := caller.(*application.WebviewWindow); ok && w != nil {
			windowID = w.ID()
		} else {
			return
		}
		if projection.confirm(windowID, id, revision, selection, admitted) {
			publish()
		}
	}
}

type windowTheme struct {
	selection settings.ThemeSelection
	theme     string
	effective preference
}

// A same-ID update can change backing without a settings commit. Keep the
// durable request and each native window's committed renderer selection separate.
type materialProjection struct {
	mu              sync.RWMutex
	themeAppearance func(string) plugin.ThemeMaterialPolicy
	confirmPaint    func(string, string, settings.ThemeSelection, bool) bool
	hasNative       bool
	request         settings.AppearanceRequest
	portable        preference
	startup         preference
	windows         map[uint]windowTheme
	seeded          bool
}

func (p *materialProjection) open(id uint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.windows == nil {
		p.windows = make(map[uint]windowTheme)
	}
	p.windows[id] = windowTheme{effective: p.startup}
}

func (p *materialProjection) close(id uint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.windows, id)
}

func (p *materialProjection) native(id uint) preference {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if w, ok := p.windows[id]; ok {
		return w.effective
	}
	return p.startup
}

func (p *materialProjection) inPage() settings.AppearanceMaterial {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.portable.inPage()
}

func (p *materialProjection) update(request *settings.AppearanceRequest) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if request != nil {
		p.request = *request
	} else if !p.seeded {
		return false
	}
	return p.projectLocked()
}

func (p *materialProjection) confirm(windowID uint, id, revision string, selection settings.ThemeSelection, admitted bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.seeded || !p.request.MatchesThemeSelection(selection) {
		return false
	}

	w, exists := p.windows[windowID]
	if p.hasNative {
		prior := w.selection
		if !exists || selection.Epoch < prior.Epoch || (selection.Epoch == prior.Epoch &&
			(selection.Generation < prior.Generation || (w.theme != "" && selection.Generation == prior.Generation && selection != prior))) {
			return false
		}
	}
	if !p.confirmPaint(id, revision, selection, admitted) {
		return false
	}
	if p.hasNative {
		w.selection, w.theme = selection, id
		p.windows[windowID] = w
	}
	return p.projectLocked()
}

func (p *materialProjection) projectLocked() bool {
	var fixed plugin.ThemeMaterialPolicy
	system := p.request.ThemeMode == "system"
	if !system {
		fixed = p.themeAppearance(p.request.Theme)
	}
	portable := nativePreference(p.request, fixed.Contrast, fixed.Material, fixed.Scheme)
	startup := portable
	// A new native window has no media report. Do not expose the desktop until
	// its system selection is known or a fixed candidate has been admitted.
	if p.hasNative && (system || fixed.Pending) {
		startup = preference{mode: "opaque"}
	}

	changed := !p.seeded || portable != p.portable || startup != p.startup
	p.seeded, p.portable, p.startup = true, portable, startup
	for id, w := range p.windows {
		next := startup
		if w.theme != "" && p.request.MatchesThemeSelection(w.selection) {
			if w.selection.HighContrast {
				next = nativePreference(p.request, "high", "", p.themeAppearance(w.theme).Scheme)
			} else if system || w.theme != p.request.Theme {
				policy := p.themeAppearance(w.theme)
				if !policy.Pending {
					next = nativePreference(p.request, policy.Contrast, policy.Material, policy.Scheme)
				}
			}
		}
		if next != w.effective {
			w.effective = next
			p.windows[id] = w
			changed = true
		}
	}
	return changed
}

// Only this projection can cause native work. In particular, surface percentages
// are paint settings and ordinary theme changes do not rebuild native materials.
type preference struct {
	mode         string
	scheme       string // light or dark, of a theme that does not follow the system: the system draws its part of the window so
	clear        bool
	opaqueReason string
}

const accessibility = "accessibility"

func nativePreference(request settings.AppearanceRequest, contrast, material, scheme string) preference {
	// A page asks the system's scheme of its window: one that follows the system must leave it alone.
	if request.ThemeMode == "system" {
		scheme = ""
	}
	if contrast == "high" {
		return preference{mode: "opaque", opaqueReason: accessibility, scheme: scheme}
	}
	if material == "opaque-only" {
		return preference{mode: "opaque", opaqueReason: "opaque-only", scheme: scheme}
	}
	switch request.WindowMaterial {
	case "glass":
		return preference{mode: "glass", clear: request.GlassStyle == "clear", scheme: scheme}
	case "translucent":
		return preference{mode: "translucent", scheme: scheme}
	default:
		return preference{mode: "opaque", scheme: scheme}
	}
}

func (p preference) inPage() settings.AppearanceMaterial {
	result := settings.AppearanceMaterial{Effective: "opaque", Translucent: true}
	if p.opaqueReason != "" {
		result.ForcedOpaque, result.Reason = true, p.opaqueReason
	} else if p.mode == "translucent" || p.mode == "glass" {
		result.Effective, result.Reason = "in-page", "unsupported"
	}
	return result
}
