package window

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
)

// dialogWindow is what a path dialog needs of the window it belongs to.
type dialogWindow interface {
	application.Window
	OnWindowEvent(eventType events.WindowEventType, callback func(event *application.WindowEvent)) func()
}

// windowLook is how often a dialog looks whether its window is still there.
const windowLook = 250 * time.Millisecond

// PathChooser asks for a path in the native dialog of the window that called. there says whether a window is there for a person, which one is that another covers.
// admitted says whether the call came from a window of the host; a browser's page
// is none that has a dialog. prompt opens the dialog and blocks until it is answered.
func PathChooser(
	admitted func(ctx context.Context) bool, there func(window application.Window) bool, prompt func(window application.Window, request settingsservice.PathRequest) (string, error),
) func(ctx context.Context, request settingsservice.PathRequest) (string, error) {
	return func(ctx context.Context, request settingsservice.PathRequest) (string, error) {
		window, ok := ctx.Value(application.WindowKey).(dialogWindow)
		if _, browser := ctx.Value(application.WindowKey).(interface{ ClientID() string }); !ok || browser || !admitted(ctx) {
			return "", settingsservice.ErrNoDialog
		}
		// The dialog of a window that closes may never answer. What it answers later is not taken.
		closed := make(chan struct{}, 1)
		defer window.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
			select {
			case closed <- struct{}{}:
			default:
			}
		})()
		type answer struct {
			path string
			err  error
		}
		answered := make(chan answer, 1)
		go func() {
			var got answer
			if there(window) {
				got.path, got.err = prompt(window, request)
			}
			answered <- got
		}()
		look := time.NewTicker(windowLook)
		defer look.Stop()
		for missed := false; ; {
			select {
			case got := <-answered:
				return got.path, got.err
			case <-closed:
				return "", nil
			case <-ctx.Done():
				return "", nil
			case <-look.C:
				// Hiding a window ends its dialog, which answers above. This is for one that does not answer. A window may be away for one look, as while the app is shown again.
				gone := !there(window)
				if gone && missed {
					return "", nil
				}
				missed = gone
			}
		}
	}
}

func PromptForPath(window application.Window, request settingsservice.PathRequest) (string, error) {
	message := pathDialogMessage(request)
	dialog := application.Get().Dialog.OpenFile().SetTitle(message).SetMessage(message).SetButtonText("Add").AttachToWindow(window).
		CanChooseDirectories(request.Folder).CanChooseFiles(!request.Folder).CanCreateDirectories(false).
		// A kubeconfig and its like are in folders that are not shown.
		ShowHiddenFiles(!request.Folder).ResolvesAliases(request.Folder)
	if directory := startDirectory(request.Directory); directory != "" {
		dialog.SetDirectory(directory)
	}
	if !request.Folder && len(request.Extensions) > 0 {
		dialog.AddFilter("Files", "*."+strings.Join(request.Extensions, ";*."))
	}
	return dialog.PromptForSingleSelection()
}

// pathDialogMessage says who asks and for what. The label is the plugin's, so it comes last, in quotes that it cannot end, and on one line.
func pathDialogMessage(request settingsservice.PathRequest) string {
	const longest = 80
	label := []rune(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || unicode.In(r, unicode.Quotation_Mark) && r != '\'' && r != '’' {
			return -1
		}
		return r
	}, request.Label))
	if len(label) > longest {
		label = append(label[:longest-1], '…')
	}
	noun := "file"
	if request.Folder {
		noun = "folder"
	}
	owner := request.Plugin
	if owner == "" {
		owner = "Omniview"
	}
	return owner + ": add a " + noun + " to “" + string(label) + "”"
}

// startDirectory is the declared place where it is a folder, or the folder of a file that is there.
func startDirectory(declared string) string {
	if rest, home := strings.CutPrefix(declared, "~"+string(filepath.Separator)); home {
		dir, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		declared = filepath.Join(dir, rest)
	}
	if !filepath.IsAbs(declared) {
		return ""
	}
	for _, path := range []string{declared, filepath.Dir(declared)} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
	}
	return ""
}
