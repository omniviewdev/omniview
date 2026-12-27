package mcprelay

import (
	"context"
	"sync"
)

// recordedEvent is one Emit of a recordingNotifier.
type recordedEvent struct {
	Name    string
	Payload any
}

// recordingNotifier is a Notifier for tests: it records what the relay emits, copies through clipboard (nil: the
// copy fails, as with no application) and takes a call for a native window by the rule of the desktop adapter.
type recordingNotifier struct {
	mu        sync.Mutex
	events    []recordedEvent
	clipboard func(text string) bool
	cleared   []string
	// onClear runs before a removal is recorded, on the caller's goroutine.
	onClear func()
}

func (n *recordingNotifier) Emit(name string, payload any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, recordedEvent{Name: name, Payload: payload})
}

func (n *recordingNotifier) CopyText(text string) bool {
	n.mu.Lock()
	write := n.clipboard
	n.mu.Unlock()
	return write != nil && write(text)
}

func (n *recordingNotifier) ClearCopied(text string) {
	if n.onClear != nil {
		n.onClear()
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cleared = append(n.cleared, text)
}

func (n *recordingNotifier) clearedTexts() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.cleared...)
}

func (*recordingNotifier) NativeWindowCall(ctx context.Context) bool {
	return wailsNotifier{}.NativeWindowCall(ctx)
}

// setClipboard replaces what CopyText does; nil makes it fail.
func (n *recordingNotifier) setClipboard(write func(text string) bool) {
	n.mu.Lock()
	n.clipboard = write
	n.mu.Unlock()
}

// emitted is the events recorded so far.
func (n *recordingNotifier) emitted() []recordedEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]recordedEvent(nil), n.events...)
}

// notifierOf is the recording notifier that a test relay was given, installing one when it has the headless one.
func notifierOf(relay *Relay) *recordingNotifier {
	if n, ok := relay.notifier.(*recordingNotifier); ok {
		return n
	}
	n := new(recordingNotifier)
	relay.notifier = n
	return n
}
