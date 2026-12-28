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
