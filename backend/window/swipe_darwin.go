//go:build darwin && cgo && !ios && !server && !purego

package window

/*
void ovWatchSwipes(void);
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
*/
import "C"

// WatchSwipes tells the page of a window each step of a two-finger swipe sideways over it, which the page takes for Back and
// Forward or leaves (ui-next/shell/swipe.ts): a page hears how far a wheel turned, and nothing of when the fingers touch and
// leave the trackpad. WebKit's own gesture is no use here: it walks the history of the document, not that of a tab. Nothing is
// told while "Swipe between pages" is off in System Settings. Call it once, on the main thread.
func WatchSwipes() {
	C.ovWatchSwipes()
}
