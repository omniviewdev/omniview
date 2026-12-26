package menus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Linux and Windows have no application menu: the File menu quits. Its chord on Linux is one a terminal does not use; the page binds Ctrl+Q.
func TestTheFileMenuQuits(t *testing.T) {
	for goos, row := range map[string]menuRow{
		"linux":   {Label: "Quit", Accelerator: rendered("CmdOrCtrl+Shift+Q")}, // Ctrl+Shift+Q on Linux: Ctrl+Q is a terminal's
		"windows": {Label: "Quit"},
	} {
		t.Run(goos, func(t *testing.T) {
			file := application.NewMenu()
			quits := 0

			addQuit(file, func() { quits++ }, goos)

			assert.Equal(t, []menuRow{{Separator: true}, row}, rowsOf(file))
		})
	}
}
