package mcprelay

import "context"

// Notifier is what the relay core needs from the application it runs in. A nil Options.Notifier means no
// application: the relay runs headless with the no-op notifier, which fails closed for every question that
// needs a person's window.
type Notifier interface {
	// Emit sends an event to the settings page. name is one of the Event constants.
	Emit(name string, payload any)
	// CopyText puts text on the system clipboard from Go, so a value that must not reach JavaScript can still be
	// copied. It answers whether the text was copied.
	CopyText(text string) bool
	// ClearCopied takes text off the clipboard, if that is what the clipboard still holds.
	ClearCopied(text string)
	// NativeWindowCall answers whether the call came from a native window of the person's own, not from a browser
	// document and not from a call with no window. The relay admits a change of its own settings only then.
	NativeWindowCall(ctx context.Context) bool
}

// headless is the Notifier of a relay that runs with no application: events go nowhere, nothing is copied and no
// call comes from a window.
type headless struct{}

func (headless) Emit(string, any)                      {}
func (headless) CopyText(string) bool                  { return false }
func (headless) ClearCopied(string)                    {}
func (headless) NativeWindowCall(context.Context) bool { return false }
