package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// What a page emits is heard by every page and every socket of the event bus, so that it names no connection. A native window is told through its own.
func TestALinkedNoticeNamesNoConnectionToAPageOfABrowser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var notices linkedNotices
		native, page := &noticedWindow{Window: nil, told: nil}, &noticedPage{noticedWindow{Window: nil, told: nil}}
		retired := func(string) bool { return false }
		notices.remember("native", native, retired)
		notices.remember("page", page, retired)

		notices.changed(ingestConnectionKey{pluginID: "p1", connection: "busy"})
		notices.changed(ingestConnectionKey{pluginID: "p1", connection: "quiet"})
		time.Sleep(linkedNoticeInterval)
		synctest.Wait()

		assert.ElementsMatch(t, []any{
			LinkedChangedPayload{PluginID: "p1", ConnectionID: "busy"},
			LinkedChangedPayload{PluginID: "p1", ConnectionID: "quiet"},
		}, native.told)
		assert.Equal(t, []any{LinkedChangedPayload{PluginID: "", ConnectionID: ""}}, page.told)
	})
}

// noticedWindow records what a native window is told.
type noticedWindow struct {
	application.Window
	told []any
}

func (w *noticedWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.told = append(w.told, event.Data)
}

// noticedPage is the page of a browser, which a client names.
type noticedPage struct{ noticedWindow }

func (w *noticedPage) ClientID() string { return "client" }

func (w *noticedPage) EmitEvent(_ string, data ...any) bool {
	w.told = append(w.told, data...)
	return true
}
