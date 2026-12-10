//go:build !ios && cgo && !server

package resource

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdint.h>
#include <stdlib.h>

void *ovInlineEditorCreate(void *window, uintptr_t handle, const char *sessionID);
int ovInlineEditorPlace(void *editor, double x, double y, double width, double height, double viewportWidth, double viewportHeight, int inspector, double panelHeight);
void ovInlineEditorHide(void *editor);
int ovInlineEditorSend(void *editor, const void *bytes, size_t length);
void ovInlineEditorClose(void *editor);
*/
import "C"

import (
	"encoding/json"
	"io/fs"
	"runtime/cgo"
	"strings"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const nativeResourceEditor = true

type cocoaResourceEditor struct {
	handle  cgo.Handle
	pointer unsafe.Pointer // AppKit main thread only.
	assets  fs.FS
	session *resourceEditorSession
}

func newResourceEditorSurface(window *application.WebviewWindow, assets fs.FS, session *resourceEditorSession) resourceEditorSurface {
	e := &cocoaResourceEditor{assets: assets, session: session}
	return application.InvokeSyncWithResult(func() resourceEditorSurface {
		if session.ctx.Err() != nil {
			return nil
		}
		e.handle = cgo.NewHandle(e)
		id := C.CString(session.key.id)
		defer C.free(unsafe.Pointer(id))
		e.pointer = C.ovInlineEditorCreate(window.NativeWindow(), C.uintptr_t(e.handle), id)
		if e.pointer == nil {
			e.handle.Delete()
			return nil
		}
		return e
	})
}

func (e *cocoaResourceEditor) place(rect *resourceEditorRect) int {
	return application.InvokeSyncWithResult(func() int {
		if e.pointer == nil {
			return 0
		}
		if rect == nil {
			C.ovInlineEditorHide(e.pointer)
			return 1
		}
		return int(C.ovInlineEditorPlace(e.pointer, C.double(rect.X), C.double(rect.Y), C.double(rect.Width), C.double(rect.Height),
			C.double(rect.ViewportWidth), C.double(rect.ViewportHeight), C.int(boolInt(rect.Inspector)), C.double(rect.PanelHeight)))
	})
}

func (e *cocoaResourceEditor) send(packet any, current func() bool) bool {
	data, err := json.Marshal(packet)
	if err != nil || len(data) == 0 || len(data) > maxResourceChangeBytes {
		return false
	}
	return application.InvokeSyncWithResult(func() bool {
		return e.pointer != nil && e.session.ctx.Err() == nil && (current == nil || current()) &&
			C.ovInlineEditorSend(e.pointer, unsafe.Pointer(unsafe.SliceData(data)), C.size_t(len(data))) != 0
	})
}

func (e *cocoaResourceEditor) close() {
	application.InvokeSync(func() {
		if e.pointer != nil {
			C.ovInlineEditorClose(e.pointer)
			e.pointer = nil
			e.handle.Delete()
		}
	})
}

//export ovInlineEditorWithdraw
func ovInlineEditorWithdraw(handle C.uintptr_t) {
	cgo.Handle(handle).Value().(*cocoaResourceEditor).session.cancel()
}

//export ovInlineEditorVisibility
func ovInlineEditorVisibility(handle C.uintptr_t, visible C.int) {
	cgo.Handle(handle).Value().(*cocoaResourceEditor).session.visibility(visible != 0)
}

//export ovInlineEditorRelayout
func ovInlineEditorRelayout(handle C.uintptr_t) {
	session := cgo.Handle(handle).Value().(*cocoaResourceEditor).session
	if session.ctx.Err() == nil {
		go session.notify("relayout")
	}
}

//export ovInlineEditorMessage
func ovInlineEditorMessage(handle C.uintptr_t, data *C.char, length C.size_t, activated C.int) {
	s := cgo.Handle(handle).Value().(*cocoaResourceEditor).session
	if s.ctx.Err() != nil || length == 0 {
		return
	}
	packet := resourceEditorIncoming{activated: activated != 0}
	if length <= maxResourceChangeBytes {
		packet.encoded = C.GoStringN(data, C.int(length))
	}
	select {
	case s.packets <- packet:
	default:
		// Too much queued input retires authority instead of delaying a gesture.
		s.cancel()
	}
}

//export ovInlineEditorAsset
func ovInlineEditorAsset(handle C.uintptr_t, raw *C.char, length *C.size_t) unsafe.Pointer {
	e := cgo.Handle(handle).Value().(*cocoaResourceEditor)
	path := C.GoString(raw)
	if e.session.ctx.Err() != nil || !privateEditorAsset(path) {
		return nil
	}
	data, err := fs.ReadFile(e.assets, path)
	if err != nil || len(data) == 0 || len(data) > 16<<20 {
		return nil
	}
	*length = C.size_t(len(data))
	return C.CBytes(data)
}

func privateEditorAsset(path string) bool {
	if path == "index.html" {
		return true
	}
	name, ok := strings.CutPrefix(path, "assets/")
	if !ok || !fs.ValidPath(path) || len(name) > 128 || !strings.Contains(name, ".") {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	switch name[strings.LastIndexByte(name, '.')+1:] {
	case "js", "mjs", "css", "woff2", "ttf", "svg", "png", "wasm":
		return true
	}
	return false
}
