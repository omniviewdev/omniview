//go:build !server

package window

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails 3.1.0 on GTK4 empties and refills the menu a window is shown with. A menu that is under the bar of another window
// is then emptied under that bar, and the app crashes at the next pointer that leaves it.
func TestAWindowOnLinuxIsShownWithItsOwnMenu(t *testing.T) {
	appMenu := application.NewMenu()
	file := appMenu.AddSubmenu("File")
	file.Add("Settings…")
	options := application.WebviewWindowOptions{UseApplicationMenu: true}

	first := withOwnMenu("linux", appMenu, options).Linux.Menu
	second := withOwnMenu("linux", appMenu, options).Linux.Menu

	require.NotNil(t, first)
	require.NotNil(t, second)
	for _, menus := range [][2]*application.Menu{
		{first, appMenu},
		{second, appMenu},
		{first, second},
	} {
		assert.NotSame(t, menus[0], menus[1])
		assert.NotSame(t, menus[0].ItemAt(0).GetSubmenu(), menus[1].ItemAt(0).GetSubmenu())
	}
	assert.Equal(t, "Settings…", first.ItemAt(0).GetSubmenu().ItemAt(0).Label())
}

func TestAWindowIsLeftToWailsElsewhereAndWithoutAMenu(t *testing.T) {
	appMenu := application.NewMenu()
	appMenu.AddSubmenu("File")
	options := application.WebviewWindowOptions{UseApplicationMenu: true}

	for _, goos := range []string{"darwin", "windows"} {
		assert.Nil(t, withOwnMenu(goos, appMenu, options).Linux.Menu, goos)
	}
	assert.Nil(t, withOwnMenu("linux", nil, options).Linux.Menu)
	assert.Nil(t, withOwnMenu("linux", appMenu, application.WebviewWindowOptions{}).Linux.Menu)
}
