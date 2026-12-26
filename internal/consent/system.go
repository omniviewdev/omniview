//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// keepRunning is the safe answer of the question about an end, and keepEditing that of one that would lose unsaved changes, as the page words them.
const (
	keepRunning = "Keep running"
	keepEditing = "Keep editing"
)

// runSystemChild asks the question of an end in the system's own dialog. It is for a window whose web view shows nothing, so it has none.
func runSystemChild() int {
	profile, err := childProfile()
	if err != nil || !pipe(os.Stdin) || !pipe(os.Stdout) {
		return exitFailure
	}
	d := newDialog(context.Background(), nil)
	defer d.stop()
	d.onRaise = raiseSystemDialog
	app, finish, ok := newWailsDialog(profile, d, http.NotFoundHandler(), os.Stdout)
	if !ok {
		return exitFailure
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go d.askSystem(app)
	})
	go d.receive(os.Stdin)
	// The open dialog holds the main thread, so a child whose parent is gone cannot quit in order.
	defer context.AfterFunc(d.ctx, func() { os.Exit(exitFailure) })()
	return runWailsDialog(app, nil, d, finish)
}

func (d *dialog) askSystem(app *application.App) {
	select {
	case <-d.armed:
	case <-d.ctx.Done():
		return
	}
	d.mu.Lock()
	d.document, d.issued = true, true
	d.mu.Unlock()
	var also string
	if ends := d.prompt.Request.AlsoEnds; ends != "" {
		also = "Ends: " + ends
		if len(d.prompt.Request.Operations)+len(d.prompt.Request.Discards) != 0 {
			also = "Also ends: " + ends
		}
	}
	if discards := d.prompt.Request.Discards; len(discards) != 0 {
		also = strings.TrimSpace("Unsaved changes in: " + strings.Join(discards, ", ") + "\n" + also)
	}
	question := app.Dialog.Question()
	// macOS draws the title as the question; the other systems draw it in the title bar.
	if runtime.GOOS == "darwin" {
		question.SetTitle(d.prompt.Request.Title).SetMessage(also)
	} else {
		question.SetTitle("Omniview").SetMessage(strings.TrimSpace(d.prompt.Request.Title + "\n" + also))
	}
	question.AddButton(d.prompt.Request.Label).OnClick(func() { d.choose(true) })
	safe := keepRunning
	if d.prompt.Request.Unsaved {
		safe = keepEditing
	}
	keep := question.AddButton(safe).OnClick(func() { d.choose(false) })
	question.SetDefaultButton(keep).SetCancelButton(keep)
	go func() {
		signs := time.NewTicker(aliveInterval / 4) //nolint:mnd // Often enough for the first to come soon.
		defer signs.Stop()
		for {
			select {
			case <-d.chosen:
				return
			case <-d.ctx.Done():
				return
			case <-signs.C:
				if systemDialogShown() {
					d.beat()
				}
			}
		}
	}()
	question.Show()
}
