package menus

import (
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
)

func TestTheWindowInFrontIsTheOneWhoseMenuOrKeyWasUsed(t *testing.T) {
	var windows [3]byte
	main, second, other := unsafe.Pointer(&windows[0]), unsafe.Pointer(&windows[1]), unsafe.Pointer(&windows[2])
	shown := func(window unsafe.Pointer) surface {
		return surface{window: window, shown: true, active: false, modal: false}
	}
	active := func(window unsafe.Pointer) surface {
		return surface{window: window, shown: true, active: true, modal: false}
	}
	hidden := func(window unsafe.Pointer) surface {
		return surface{window: window, shown: false, active: false, modal: false}
	}

	// After a start Wails names the hidden window, and GTK may not call the one on screen active yet.
	assert.Equal(t, main, frontSurface([]surface{shown(main), hidden(other)}, other), "the one window, not active")
	assert.Equal(t, main, frontSurface([]surface{active(main), hidden(other)}, other))
	assert.Equal(t, second, frontSurface([]surface{shown(main), active(second)}, main), "the active one, whatever is named")
	assert.Equal(t, second, frontSurface([]surface{shown(main), shown(second)}, second), "none active: the named one")
	assert.Equal(t, other, frontSurface([]surface{shown(main), active(other)}, main), "a dialog is named, and takes no command")
	dialog := surface{window: other, shown: true, active: false, modal: true}
	assert.Nil(t, frontSurface([]surface{shown(main), dialog}, main), "a modal dialog is up")
	assert.Nil(t, frontSurface([]surface{hidden(main)}, main), "no window on screen")
}
