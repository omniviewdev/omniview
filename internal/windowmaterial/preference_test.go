package windowmaterial

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

func TestAnOrdinaryThemeChangeDoesNotRebuildTheWindow(t *testing.T) {
	request := settings.AppearanceRequest{Glass: true, Theme: "void"}
	before := nativePreference(request, "", "", "")
	request.Theme = "solarized-light"
	if after := nativePreference(request, "normal", "any", ""); after != before || !after.glass {
		t.Fatalf("an ordinary theme change would cause a native update: %+v, %+v", before, after)
	}
}

func TestSameIDThemePolicyChangesBackingWithoutChangingSelection(t *testing.T) {
	request := settings.AppearanceRequest{Glass: true, Theme: "plugin:arctic/arctic/night"}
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
	if got := p.native(1); got != (preference{}) {
		t.Fatalf("unconfirmed paint must start solid without claiming a policy: %+v", got)
	}
	current = plugin.ThemeMaterialPolicy{Contrast: "high", Material: "opaque-only"}
	other := settings.ThemeSelection{ID: "plugin:arctic/arctic/other"}
	if p.confirm(1, other.ID, "revision-1", other, true) || confirmed != (plugin.ThemeMaterialPolicy{Pending: true}) {
		t.Fatal("a confirmation for an unselected variant changed native policy")
	}
	want := settings.AppearanceMaterial{
		ForcedOpaque: true, Reason: "accessibility",
	}
	if !p.confirm(1, request.Theme, "revision-1", selection, true) || p.native(1).solid() != want {
		t.Fatalf("high-contrast theme did not force opacity: %+v", p.native(1).solid())
	}
	current.Contrast = "normal"
	want.Reason = "opaque-only"
	if p.update(nil) || !p.confirm(1, request.Theme, "revision-2", selection, true) || p.native(1).solid() != want {
		t.Fatalf("opaque-only theme did not force opacity with its own reason: %+v", p.native(1).solid())
	}
	current.Material = "any"
	glass := preference{glass: true}
	if p.update(nil) || !p.confirm(1, request.Theme, "revision-3", selection, true) || p.native(1) != glass || p.request != request {
		t.Fatalf("same-ID replacement failed to restore glass without changing selection: %+v", p.native(1))
	}
	current.Material = "opaque-only"
	if p.update(nil) || p.native(1) != glass {
		t.Fatalf("rejected same-ID update changed effective glass: %+v", p.native(1))
	}
}

func TestSystemMaterialTracksWindowMediaAndRejectsDelayedReports(t *testing.T) {
	request := settings.AppearanceRequest{
		Glass: true, ThemeMode: "system", Theme: "high-contrast-dark",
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
	if got := p.native(1); got.glass || got.opaqueReason != "" {
		t.Fatalf("unknown window media must stay solid without claiming forced opacity: %+v", got)
	}

	dark := settings.ThemeSelection{ID: "void", Scheme: "dark", HighContrast: true, Epoch: 1, Generation: 1}
	light := settings.ThemeSelection{ID: "light", Scheme: "light", Epoch: 1, Generation: 2}
	opaque := preference{opaqueReason: "accessibility"}
	glass := preference{glass: true}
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
	if !p.update(&request) || p.native(1).glass || p.native(2).glass {
		t.Fatal("a newly committed slot must not inherit obsolete native backing")
	}
	light.Generation++
	if p.confirm(1, light.ID, "rev", light, false) || p.native(1).glass {
		t.Fatal("an obsolete slot selection changed backing")
	}
	light.ID = request.ThemeLight
	if !p.confirm(1, light.ID, "rev", light, false) || p.native(1) != glass {
		t.Fatal("the updated light selection did not restore the person's material")
	}
}

func TestAWindowWithNoMaterialSaysSo(t *testing.T) {
	for _, wanted := range []bool{false, true} {
		got := nativePreference(settings.AppearanceRequest{Glass: wanted}, "", "", "").solid()
		if want := (settings.AppearanceMaterial{Reason: "unsupported"}); got != want {
			t.Fatalf("glass %v: got %+v, want %+v", wanted, got, want)
		}
	}
}

func TestTheWindowFollowsAThemeThatDoesNotFollowTheSystem(t *testing.T) {
	request := settings.AppearanceRequest{Glass: true}
	p := materialProjection{
		hasNative: true,
		themeAppearance: func(id string) plugin.ThemeMaterialPolicy {
			return plugin.ThemeMaterialPolicy{Scheme: map[string]string{"light": "light", "void": "dark"}[id]}
		},
	}
	request.ThemeMode, request.Theme = "fixed", "light"
	p.update(&request)
	if got := p.startup; got != (preference{glass: true, scheme: "light"}) {
		t.Fatalf("a light theme has %+v", got)
	}
	request.Theme = "void"
	p.update(&request)
	if got := p.startup; got != (preference{glass: true, scheme: "dark"}) {
		t.Fatalf("a dark theme has %+v", got)
	}
	request.Glass = false
	p.update(&request)
	if got := p.startup; got != (preference{scheme: "dark"}) {
		t.Fatalf("a solid window has %+v", got)
	}
	request.ThemeMode = "system"
	p.update(&request)
	if got := p.portable; got != (preference{}) {
		t.Fatalf("a theme that follows the system has %+v", got)
	}
}

// pages speaks for the windows: each message has the next number of its page.
type pages map[string]float64

func (p pages) say(window, setting string, hold any) any {
	p[window]++
	return map[string]any{"from": "page of " + window, "seq": p[window], "setting": setting, "hold": hold}
}

func (p pages) held(window string, value float64, state string) any {
	return p.say(window, previewedSetting, map[string]any{"value": value, "state": state})
}

func solidProjection() *materialProjection {
	p := &materialProjection{
		hasNative:       true,
		themeAppearance: func(string) plugin.ThemeMaterialPolicy { return plugin.ThemeMaterialPolicy{} },
	}
	p.update(&settings.AppearanceRequest{Theme: "void", ThemeMode: "fixed"})
	p.open(1)
	return p
}

func TestAHeldSliderShowsTheDesktopBeforeItsValueIsSaved(t *testing.T) {
	said := pages{}
	if (&materialProjection{hasNative: true}).preview("settings", said.held("settings", 40, "open")) {
		t.Fatal("a slider has nothing to say before the settings are read")
	}
	p := solidProjection()
	for _, nonsense := range []any{
		nil, "text", map[string]any{}, func() {}, map[string]any{"setting": previewedSetting, "seq": 9.0, "hold": map[string]any{"value": 4}},
		said.say("settings", "appearance.other", map[string]any{"value": 40, "state": "open"}),
		said.held("settings", 0, "open"), said.held("settings", 40, "saved"),
	} {
		if p.preview("settings", nonsense) || p.native(1).glass {
			t.Fatalf("%v put the desktop behind a solid window", nonsense)
		}
	}
	if !p.preview("settings", said.held("settings", 5, "open")) || !p.native(1).glass {
		t.Fatal("a slider that leaves Solid does not show the desktop")
	}
	if p.preview("settings", said.held("settings", 40, "open")) {
		t.Fatal("each further step is native work")
	}
	if p.preview("main", said.held("main", 0, "open")) || !p.native(1).glass {
		t.Fatal("another window takes the desktop from under a held slider")
	}
	if !p.preview("settings", said.say("settings", previewedSetting, nil)) || p.native(1).glass {
		t.Fatal("the window is not solid again after a slider that was let go without a save")
	}
	p.preview("settings", said.held("settings", 40, "sent"))
	request := p.request
	request.Glass = true
	p.update(&request)
	if p.preview("settings", said.held("settings", 40, "saved")) || !p.native(1).glass {
		t.Fatal("the saved choice does not take over from the slider")
	}
	if p.preview("settings", said.held("settings", 0, "open")) || !p.native(1).glass {
		t.Fatal("the page alone draws a slider on its way to Solid")
	}
	request.Glass = false
	p.update(&request)
	if p.native(1).glass {
		t.Fatal("a saved Solid keeps the desktop")
	}
}

func TestAStepThatComesAfterTheEndOfItsSliderIsDropped(t *testing.T) {
	said, p := pages{}, solidProjection()
	first, late, end := said.held("settings", 5, "open"), said.held("settings", 40, "open"), said.say("settings", previewedSetting, nil)
	p.preview("settings", first)
	p.preview("settings", end)
	if p.preview("settings", late) || p.native(1).glass {
		t.Fatal("a late step left the desktop behind a solid window")
	}
	said["settings"] = 0
	reloaded, _ := said.held("settings", 5, "open").(map[string]any)
	reloaded["from"] = "the page, loaded again"
	if !p.preview("settings", reloaded) || !p.native(1).glass {
		t.Fatal("a page that was loaded again is not heard")
	}
}

func TestTheDesktopGoesWithTheWindowWhoseSliderAskedForIt(t *testing.T) {
	said, p := pages{}, solidProjection()
	p.preview("settings", said.held("settings", 40, "open"))
	if message, changed := p.release("main"); message != nil || changed || !p.native(1).glass {
		t.Fatal("another window that goes takes the desktop from under a held slider")
	}
	message, changed := p.release("settings")
	if !changed || p.native(1).glass {
		t.Fatal("a window that died with its slider held left the desktop behind a solid window")
	}
	if want := (previewMessage{From: "page of settings", Seq: 2, Setting: previewedSetting}); message == nil || *message != want {
		t.Fatalf("the other windows hear %+v, want %+v", message, want)
	}
	if p.preview("", *message) {
		t.Fatal("the word of the host is native work")
	}
	if message, changed = p.release("settings"); message != nil || changed {
		t.Fatal("a window that holds nothing has something to say when it goes")
	}
	request := p.request
	request.Glass = true
	p.update(&request)
	p.preview("settings", said.held("settings", 40, "open"))
	p.preview("settings", said.held("settings", 90, "open"))
	if message, changed = p.release("settings"); message == nil || changed || !p.native(1).glass {
		t.Fatal("a window that goes takes the saved choice with it, or leaves its value in the others")
	}
}
