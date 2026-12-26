package menus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/keymap"
)

// Linux and Windows have no application menu: the File menu quits, with Ctrl+Q on Linux.
func TestTheFileMenuQuits(t *testing.T) {
	for goos, row := range map[string]menuRow{
		"linux":   {Label: "Quit", Accelerator: rendered("CmdOrCtrl+Q")}, // Ctrl+Q on Linux
		"windows": {Label: "Quit"},
	} {
		t.Run(goos, func(t *testing.T) {
			file := application.NewMenu()
			quits := 0

			addQuit(file, func() { quits++ }, goos, newFollower(keymap.New(nil)))

			assert.Equal(t, []menuRow{{Separator: true}, row}, rowsOf(file))
		})
	}
}
