package window

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestOnlyTheSettingsWindowHasNoFullScreen(t *testing.T) {
	host := &wailsWindowHost{}
	settings := host.optionsOf(windowSpec{Name: SettingsWindowName, Kind: KindSettings, Width: 1000, Height: 700})
	workspace := host.optionsOf(windowSpec{Name: "w", Kind: KindWorkspace, Width: 1000, Height: 700})

	assert.Equal(t, application.MacWindowCollectionBehaviorMoveToActiveSpace|application.MacWindowCollectionBehaviorFullScreenAuxiliary, settings.Mac.CollectionBehavior)
	assert.Equal(t, application.MacWindowCollectionBehaviorDefault, workspace.Mac.CollectionBehavior)
}

func TestEveryWindowOnAMacHasTheAppsOwnTitleBar(t *testing.T) {
	host := &wailsWindowHost{template: application.WebviewWindowOptions{Mac: application.MacWindow{TitleBar: MacTitleBar()}}}
	for _, kind := range []Kind{KindWorkspace, KindSettings, KindReport} {
		options := host.optionsOf(windowSpec{Name: "w", Kind: kind, Width: 1000, Height: 700})
		assert.Equal(t, MacTitleBar(), options.Mac.TitleBar, kind)
	}
}

func TestTheReportWindowKeepsItsTitleBarAndShowsNoMenuBarWhereWindowsAreFrameless(t *testing.T) {
	report := windowSpec{Name: ReportWindowName, Kind: KindReport, Width: 600, Height: 700}

	frameless := (&wailsWindowHost{template: application.WebviewWindowOptions{Frameless: true}}).optionsOf(report)
	assert.False(t, frameless.Frameless)
	assert.False(t, frameless.UseApplicationMenu)

	framed := (&wailsWindowHost{}).optionsOf(report)
	assert.False(t, framed.Frameless)
	assert.True(t, framed.UseApplicationMenu)
}
