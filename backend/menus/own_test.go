package menus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/keymap"
)

func newTerminalItem(t *testing.T, menu *application.Menu) *application.MenuItem {
	t.Helper()
	for _, item := range itemsOf(menu) {
		if item.Label() == "New Terminal" {
			return item
		}
	}
	t.Fatal("no New Terminal item")
	return nil
}

// Wails on GTK4 names an item's action by the item, so a chord set on one menu reaches its own actions alone: every
// window's menu has items of its own, and each follows the bindings until its window is let go of.
func TestEveryWindowsOwnMenuFollowsARebindUntilItIsLetGoOf(t *testing.T) {
	own := newOwnMenus(func(keys keymap.Keymap) (*application.Menu, *follower) {
		follow := newFollower(keys)
		menu := application.NewMenu()
		addCommands(menu.AddSubmenu("View"), viewCommands(), &recordedEvents{}, "linux", follow)
		return menu, follow
	}, keymap.New(nil))
	first, _ := own.add()
	second, release := own.add()
	custom := "Ctrl+Alt+N"
	rebound := rendered("Ctrl+Alt+N")

	own.update(keymap.New(keymap.Bound{"host.terminal.new": &custom}))

	assert.NotSame(t, newTerminalItem(t, first), newTerminalItem(t, second))
	assert.Equal(t, rebound, newTerminalItem(t, first).GetAccelerator())
	assert.Equal(t, rebound, newTerminalItem(t, second).GetAccelerator())
	later, _ := own.add()
	assert.Equal(t, rebound, newTerminalItem(t, later).GetAccelerator(), "a window opened after the change")

	held := itemsOf(second)
	release()
	own.update(keymap.New(nil))

	for _, item := range held {
		assert.Empty(t, item.GetAccelerator(), "the system keeps a key bound to a closed window's item: %s", item.Label())
	}
	assert.Equal(t, rendered("Ctrl+Shift+T"), newTerminalItem(t, first).GetAccelerator())
}
