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
	// A slider that leaves Solid shows the desktop while it is still held: the material has to be there before the choice is saved.
	app.OnShutdown(app.Event.On(settings.AppearancePreviewEvent, func(event *application.CustomEvent) {
		if projection.preview(event.Sender, event.Data) {
			publish()
		}
	}))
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
	holder          string // the window whose held slider asks for the desktop, whatever is saved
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

func (p *materialProjection) solid() settings.AppearanceMaterial {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.portable.solid()
}

func (p *materialProjection) update(request *settings.AppearanceRequest) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if request != nil {
		p.request, p.holder = *request, ""
	} else if !p.seeded {
		return false
	}
	return p.projectLocked()
}

// preview hears what a window says of a slider that is held. The pages paint the value themselves: only whether there is
// a desktop to show is native work.
func (p *materialProjection) preview(window string, message any) bool {
	said, _ := message.(map[string]any)
	if said["setting"] != "appearance.transparency" {
		return false
	}
	hold, _ := said["hold"].(map[string]any)
	value, _ := hold["value"].(float64)
	if hold["state"] == "saved" {
		return false // what is saved has come as a request
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.seeded {
		return false
	}
	p.holder = ""
	if value > 0 {
		p.holder = window
	}
	return p.projectLocked()
}

// release is for a window whose page is gone: closed, crashed or loaded again. It says nothing of the slider it held.
func (p *materialProjection) release(window string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.holder == "" || p.holder != window {
		return false
	}
	p.holder = ""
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
	request := p.request
	request.Glass = request.Glass || p.holder != ""
	system := request.ThemeMode == "system"
	if !system {
		fixed = p.themeAppearance(request.Theme)
	}
	portable := nativePreference(request, fixed.Contrast, fixed.Material, fixed.Scheme)
	startup := portable
	// A new native window has no media report. Do not expose the desktop until
	// its system selection is known or a fixed candidate has been admitted.
	if p.hasNative && (system || fixed.Pending) {
		startup = preference{glass: false, scheme: "", opaqueReason: ""}
	}

	changed := !p.seeded || portable != p.portable || startup != p.startup
	p.seeded, p.portable, p.startup = true, portable, startup
	for id, w := range p.windows {
		next := startup
		if w.theme != "" && p.request.MatchesThemeSelection(w.selection) {
			if w.selection.HighContrast {
				next = nativePreference(request, "high", "", p.themeAppearance(w.theme).Scheme)
			} else if system || w.theme != p.request.Theme {
				policy := p.themeAppearance(w.theme)
				if !policy.Pending {
					next = nativePreference(request, policy.Contrast, policy.Material, policy.Scheme)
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

// Only this projection can cause native work: an ordinary theme change does not rebuild a window's material.
type preference struct {
	glass        bool
	scheme       string // light or dark, of a theme that does not follow the system: the system draws its part of the window so
	opaqueReason string
}

const accessibility = "accessibility"

func nativePreference(request settings.AppearanceRequest, contrast, material, scheme string) preference {
	// A page asks the system's scheme of its window: one that follows the system must leave it alone.
	if request.ThemeMode == "system" {
		scheme = ""
	}
	switch {
	case contrast == "high":
		return preference{glass: false, opaqueReason: accessibility, scheme: scheme}
	case material == "opaque-only":
		return preference{glass: false, opaqueReason: "opaque-only", scheme: scheme}
	default:
		return preference{glass: request.Glass, opaqueReason: "", scheme: scheme}
	}
}

// solid is what a window says of itself where there is no material to show.
func (p preference) solid() settings.AppearanceMaterial {
	reason := p.opaqueReason
	if reason == "" {
		reason = "unsupported"
	}
	return settings.AppearanceMaterial{Glass: false, Available: false, ForcedOpaque: p.opaqueReason != "", Reason: reason}
}
