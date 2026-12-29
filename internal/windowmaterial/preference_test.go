package windowmaterial

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

func TestNativePreferenceOnlyTracksApplicableInputs(t *testing.T) {
	request := settings.AppearanceRequest{WindowMaterial: "translucent", GlassStyle: "regular", Theme: "void"}
	before := nativePreference(request, "", "", "")
	request.GlassStyle, request.Theme = "clear", "solarized-light"
	if nativePreference(request, "normal", "any", "") != before {
		t.Fatal("glass style outside glass mode or an ordinary theme change would cause a native update")
	}
	request.WindowMaterial = "glass"
	if got := nativePreference(request, "", "", ""); got != (preference{mode: "glass", clear: true}) {
		t.Fatalf("glass preference = %+v", got)
	}
}

func TestSameIDThemePolicyChangesBackingWithoutChangingSelection(t *testing.T) {
	request := settings.AppearanceRequest{WindowMaterial: "glass", GlassStyle: "clear", Theme: "plugin:arctic/arctic/night"}
	selection := settings.ThemeSelection{ID: request.Theme}
	confirmed := plugin.ThemeMaterialPolicy{Pending: true}
	var current plugin.ThemeMaterialPolicy
	p := materialProjection{
		themeAppearance: func(string) plugin.ThemeMaterialPolicy { return confirmed },
		confirmPaint: func(string, string, settings.ThemeSelection, bool) bool {
			confirmed = current
			return true
		},
		hasNative: true,
	}
	p.update(&request)
	p.open(1)
	if got := p.native(1); got != (preference{mode: "opaque"}) {
		t.Fatalf("unconfirmed paint must start solid without claiming a policy: %+v", got)
	}
	current = plugin.ThemeMaterialPolicy{Contrast: "high", Material: "opaque-only"}
	other := settings.ThemeSelection{ID: "plugin:arctic/arctic/other"}
	if p.confirm(1, other.ID, "revision-1", other, true) || confirmed != (plugin.ThemeMaterialPolicy{Pending: true}) {
		t.Fatal("a confirmation for an unselected variant changed native policy")
	}
	want := settings.AppearanceMaterial{
		Effective: "opaque", Translucent: true, ForcedOpaque: true, Reason: "accessibility",
	}
	if !p.confirm(1, request.Theme, "revision-1", selection, true) || p.native(1).inPage() != want {
		t.Fatalf("high-contrast theme did not force opacity: %+v", p.native(1).inPage())
	}
	current.Contrast = "normal"
	want.Reason = "opaque-only"
	if p.update(nil) || !p.confirm(1, request.Theme, "revision-2", selection, true) || p.native(1).inPage() != want {
		t.Fatalf("opaque-only theme did not force opacity with its own reason: %+v", p.native(1).inPage())
	}
	current.Material = "any"
	glass := preference{mode: "glass", clear: true}
	if p.update(nil) || !p.confirm(1, request.Theme, "revision-3", selection, true) || p.native(1) != glass || p.request != request {
		t.Fatalf("same-ID replacement failed to restore clear glass without changing selection: %+v", p.native(1))
	}
	current.Material = "opaque-only"
	if p.update(nil) || p.native(1) != glass {
		t.Fatalf("rejected same-ID update changed effective glass: %+v", p.native(1))
	}
}

func TestSystemMaterialTracksWindowMediaAndRejectsDelayedReports(t *testing.T) {
	request := settings.AppearanceRequest{
		WindowMaterial: "glass", ThemeMode: "system", Theme: "high-contrast-dark",
		ThemeDark: "void", ThemeLight: "light",
	}
	p := materialProjection{
		themeAppearance: func(string) plugin.ThemeMaterialPolicy { return plugin.ThemeMaterialPolicy{} },
		confirmPaint: func(id, revision string, selection settings.ThemeSelection, _ bool) bool {
			return id == selection.ID && revision == "rev"
		},
		hasNative: true,
	}
	p.update(&request)
	p.open(1)
	p.open(2)
	if got := p.native(1); got.mode != "opaque" || got.opaqueReason != "" {
		t.Fatalf("unknown window media must stay solid without claiming forced opacity: %+v", got)
	}

	dark := settings.ThemeSelection{ID: "void", Scheme: "dark", HighContrast: true, Epoch: 1, Generation: 1}
	light := settings.ThemeSelection{ID: "light", Scheme: "light", Epoch: 1, Generation: 2}
	opaque := preference{mode: "opaque", opaqueReason: "accessibility"}
	glass := preference{mode: "glass"}
	if !p.confirm(1, dark.ID, "rev", dark, false) || !p.confirm(2, light.ID, "rev", light, false) {
		t.Fatal("both windows must receive their committed media policy")
	}
	if p.native(1) != opaque || p.native(2) != glass {
		t.Fatalf("a peer's media state changed native backing: %+v / %+v", p.native(1), p.native(2))
	}
	if !p.confirm(1, light.ID, "rev", light, false) {
		t.Fatal("switching the first window to light did not restore glass")
	}
	if p.confirm(1, dark.ID, "rev", dark, false) || p.native(1) != glass {
		t.Fatal("a delayed dark report from the same catalog changed current backing")
	}

	light.Epoch, light.Generation = 2, 0
	p.confirm(1, light.ID, "rev", light, false)
	dark.Generation = 99
	if p.confirm(1, dark.ID, "rev", dark, false) || p.native(1) != glass {
		t.Fatal("a report from the previous document changed backing after navigation")
	}

	request.ThemeLight = "solarized-light"
	if !p.update(&request) || p.native(1).mode != "opaque" || p.native(2).mode != "opaque" {
		t.Fatal("a newly committed slot must not inherit obsolete native backing")
	}
	light.Generation++
	if p.confirm(1, light.ID, "rev", light, false) || p.native(1).mode != "opaque" {
		t.Fatal("an obsolete slot selection changed backing")
	}
	light.ID = request.ThemeLight
	if !p.confirm(1, light.ID, "rev", light, false) || p.native(1) != glass {
		t.Fatal("the updated light selection did not restore the person's material")
	}
}

func TestUnconfirmedThemeKeepsPortableInPageMaterial(t *testing.T) {
	request := settings.AppearanceRequest{WindowMaterial: "glass", Theme: "plugin:arctic/arctic/night"}
	p := materialProjection{
		themeAppearance: func(string) plugin.ThemeMaterialPolicy { return plugin.ThemeMaterialPolicy{Pending: true} },
	}
	p.update(&request)
	if got := p.inPage(); got.Effective != "in-page" || got.ForcedOpaque {
		t.Fatalf("a pending catalog confirmation blocked portable material: %+v", got)
	}
}

func TestUnsupportedDesktopNeverClaimsGlassOrTransparency(t *testing.T) {
	for _, mode := range []string{"opaque", "translucent", "glass"} {
		request := settings.AppearanceRequest{WindowMaterial: mode, GlassStyle: "clear"}
		got := nativePreference(request, "", "", "").inPage()
		want := settings.AppearanceMaterial{Effective: "opaque", Translucent: true}
		if mode != "opaque" {
			want.Effective, want.Reason = "in-page", "unsupported"
		}
		if got != want {
			t.Fatalf("%s: got %+v, want %+v", mode, got, want)
		}
	}
}

func TestTheWindowFollowsAThemeThatDoesNotFollowTheSystem(t *testing.T) {
	request := settings.AppearanceRequest{WindowMaterial: "translucent"}
	p := materialProjection{
		hasNative: true,
		themeAppearance: func(id string) plugin.ThemeMaterialPolicy {
			return plugin.ThemeMaterialPolicy{Scheme: map[string]string{"light": "light", "void": "dark"}[id]}
		},
	}
	request.ThemeMode, request.Theme = "fixed", "light"
	p.update(&request)
	if got := p.startup; got != (preference{mode: "translucent", scheme: "light"}) {
		t.Fatalf("a light theme has %+v", got)
	}
	request.Theme = "void"
	p.update(&request)
	if got := p.startup; got != (preference{mode: "translucent", scheme: "dark"}) {
		t.Fatalf("a dark theme has %+v", got)
	}
	request.WindowMaterial = "opaque"
	p.update(&request)
	if got := p.startup; got != (preference{mode: "opaque", scheme: "dark"}) {
		t.Fatalf("a solid window has %+v", got)
	}
	request.ThemeMode = "system"
	p.update(&request)
	if got := p.portable; got != (preference{mode: "opaque"}) {
		t.Fatalf("a theme that follows the system has %+v", got)
	}
}
