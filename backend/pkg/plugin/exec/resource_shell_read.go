package exec

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

const (
	resourceShellPendingLimit = 256 << 10
	resourceShellLimit        = 128
	// resourceShellKeep is how long the last frame of a shell that ended waits for its window's read.
	resourceShellKeep = 90 * time.Second
	shellRunning      = "running"
	shellEnded        = "ended"
	shellFailed       = "failed"
	shellDetached     = "detached"
)

// ResourceShellRead is one ordered piece of the private exec stream. Data is always base64 text,
// including an empty final frame. A final state may accompany the last bytes: consume the bytes first.
// A failed final frame carries a Reason when the provider ended a shell that never wrote anything and said why.
// Shell is set once, on the first read after the provider reported the shell it started (unless the attachment had it already);
// a running frame with a Shell may have no bytes.
type ResourceShellRead struct {
	Data   []byte                 `json:"data"`
	State  string                 `json:"state"`
	Reason *ResourceShellReason   `json:"reason,omitempty"`
	Shell  *ResourceShellIdentity `json:"shell,omitempty"`
}

// ResourceShellReason is the provider's own account of why it ended a shell before it wrote anything: the title and the suggestion of its classified error,
// cleaned and bounded by the host's text gate. It is the provider's text, shown as the cause of a shell that did not start, and never an identifier or a diagnostic of the host.
type ResourceShellReason struct {
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// The bounds of a reason's texts, in characters: the host's own bound of a title and of provider text in an error (apperror.ForResource).
const (
	shellReasonTitleLimit  = 256
	shellReasonDetailLimit = 512
)

// What the screen of a shell says of a moved connection where the resource controller has no words for it: the person had answered already.
const shellMovedWords = "This connection now points at another cluster."

// toldMoved ends the last frame of a shell of a moved connection with what is said of the move, after the shell's own output and whatever
// else was to be said of its end.
func (c *controller) toldMoved(s *resourceShell, frame *ResourceShellRead) *ResourceShellRead {
	// The plugin may end the shell before the host has closed it.
	words := s.moved
	if words == "" && c.moved != nil {
		words = c.moved(s.plugin, s.route.Connection)
	}
	if words != "" {
		frame.State, frame.Reason = shellEnded, nil
		frame.Data = append(frame.Data[:len(frame.Data):len(frame.Data)], "\r\n"+words+"\r\n"...)
	}
	return frame
}

// Protected by controller.mu. No fanout, polling, unbounded channel, or per-keystroke provider read.
// A stalled window cannot block the shared provider mux. Overflow fails this session explicitly.
type shellOutput struct {
	wake      chan struct{}
	pending   []byte
	reading   bool
	accepting bool
	// produced says the process wrote something: its replay, or a frame, was not empty.
	produced bool
	final    string
	// reason is why the provider ended a shell that never wrote anything, when it said so (see shellReasonOf).
	reason *ResourceShellReason
	expiry *time.Timer
	// examined says the first output was read for the provider's report of its shell (identify); shell is that report, and shellSent says the window has it.
	examined  bool
	shell     *ResourceShellIdentity
	shellSent bool
}

func (o *shellOutput) notify() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// enqueue takes the immutable frame from the provider stream. The common case (one frame, one
// waiting reader) does not copy its bytes. Batch a burst, keeping the backing allocation bounded.
func (o *shellOutput) enqueue(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if len(data) > resourceShellPendingLimit-len(o.pending) {
		return false
	}
	if o.pending == nil && cap(data) <= resourceShellPendingLimit {
		o.pending = data[:len(data):len(data)]
	} else {
		if size := len(o.pending) + len(data); size > cap(o.pending) {
			const growthFactor = 2
			next := make([]byte, len(o.pending), min(resourceShellPendingLimit, max(size, growthFactor*len(o.pending))))
			copy(next, o.pending)
			o.pending = next
		}
		o.pending = append(o.pending, data...)
	}
	o.notify()
	return true
}

func shellRead(data []byte, state string) *ResourceShellRead {
	if data == nil {
		data = []byte{}
	}
	return &ResourceShellRead{Data: data, State: state, Reason: nil}
}

func (c *controller) readResourceShell(ctx context.Context, owner shellOwner, id, attachment string) (*ResourceShellRead, error) {
	c.mu.Lock()
	s := c.resourceShells[id]
	if s == nil || s.owner != owner || s.attachment != attachment || s.created.IsZero() {
		c.mu.Unlock()
		return shellRead(nil, shellDetached), nil
	}
	if s.output.reading {
		c.mu.Unlock()
		return nil, resourcev2.NewError("INVALID_REQUEST", "A resource shell read is already pending.")
	}
	s.output.reading = true
	defer func() { s.output.reading = false; c.mu.Unlock() }()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c.resourceShells[id] != s {
			return c.toldMoved(s, shellRead(nil, shellDetached)), nil
		}
		// The output is read for the provider's report in the order the window gets it, the replay first: a report that has not all come yet waits for the rest.
		data, final := s.output.pending, s.output.final
		data, ready := s.output.identify(data, final != "")
		shell := s.output.takeShell()
		if ready && (data != nil || final != "" || shell != nil) {
			s.output.pending = nil
			if final == "" {
				frame := shellRead(data, shellRunning)
				frame.Shell = shell
				return frame, nil
			}
			frame := shellRead(data, final)
			frame.Reason = s.output.reason // only the provider's error sets one, and it fails the shell in the same step
			frame.Shell = shell
			c.forgetResourceShellLocked(s)
			return c.toldMoved(s, frame), nil
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-s.output.wake:
		}
		c.mu.Lock()
	}
}

// The SDK removes an exited process from GetSession before sending its last ordered frames.
// Fence commands now, but let the reader drain the stream. A broken provider that never sends
// CLOSE eventually yields an explicit failure instead of retaining a blocked read forever.
func (c *controller) resourceProcessGone(s *resourceShell) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resourceShells[s.id] != s || s.output.final != "" || s.output.expiry != nil {
		return
	}
	s.cancel()
	s.output.expiry = time.AfterFunc(resourceShellKeep, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.resourceShells[s.id] == s && s.output.final == "" {
			c.finishResourceShellLocked(s, shellFailed)
		}
	})
}

// finishResourceShellLocked fences input/origin immediately, but keeps the final bytes for one
// authenticated read. A window that never reads them holds at most one bounded buffer for the TTL.
func (c *controller) finishResourceShellLocked(s *resourceShell, state string) {
	if s.output.final != "" {
		return
	}
	s.output.final = state
	s.cancel()
	s.output.notify()
	if !s.created.IsZero() {
		if s.output.expiry != nil {
			s.output.expiry.Stop()
		}
		s.output.expiry = time.AfterFunc(resourceShellKeep, func() { c.dropResourceShell(s) })
	}
}

func (c *controller) forgetResourceShellLocked(s *resourceShell) {
	delete(c.resourceShells, s.id)
	s.cancel()
	s.output.pending = nil
	if s.output.expiry != nil {
		s.output.expiry.Stop()
		s.output.expiry = nil
	}
	s.output.notify()
}

// Private IDs never go through Wails' broadcast bus. The existing provider stream already orders
// stdout, stderr, error and final close. The SDK emits data only after its first attach cut; do not
// accept any data while create is still pending. Stream replacement and enqueue share controller.mu.
func (c *controller) dispatchResourceOutput(output execProviderOutput, id string) {
	c.mu.Lock()
	s := c.resourceShells[id]
	if s == nil || s.stream.done != output.done || c.streams[output.pluginID].done != output.done || s.stream.ctx.Err() != nil ||
		s.plugin != output.pluginID || s.process != output.SessionID || s.output.final != "" {
		c.mu.Unlock()
		return
	}
	var overflow bool
	switch output.Signal {
	case sdkexec.StreamSignalNone:
		if s.output.accepting {
			s.output.produced = s.output.produced || len(output.Data) > 0
			if !s.output.enqueue(output.Data) {
				overflow = true
				c.finishResourceShellLocked(s, shellFailed)
			}
		}
	case sdkexec.StreamSignalError:
		// A shell that never wrote anything and ends with an error did not start: the provider's own account of why goes to the person in place of the diagnostic it sent as bytes.
		if !s.output.produced {
			s.output.reason = shellReasonOf(output.Error)
		}
		if s.output.accepting && s.output.reason == nil {
			// Preserve the provider's diagnostic in private stderr if it fits. The stream is
			// explicitly failed either way, never reported as a successful truncated read.
			s.output.enqueue(output.Data)
		}
		c.finishResourceShellLocked(s, shellFailed)
	case sdkexec.StreamSignalClose:
		c.finishResourceShellLocked(s, shellEnded)
	case sdkexec.StreamSignalSigint, sdkexec.StreamSignalSigquit, sdkexec.StreamSignalSigterm,
		sdkexec.StreamSignalSigkill, sdkexec.StreamSignalSighup, sdkexec.StreamSignalSigusr1,
		sdkexec.StreamSignalSigusr2, sdkexec.StreamSignalSigwinch:
		// Process-control signals are neither shell output nor a terminal read state.
		c.mu.Unlock()
		return
	}
	created := s.created
	c.mu.Unlock()
	if overflow && !created.IsZero() {
		// Closing can wait for this mux to take CLOSE. Never block the mux or another window's IO.
		go c.cleanupResourceProcess(s, created)
	}
}

// shellReasonOf is what a provider says, in the error it ends a shell with, of why it did: its title, and its suggestion as the detail. Each is cleaned and bounded by the host's text
// gate (apperror.PublicText), and one the gate refuses is left out. The error's message is the provider's account of what happened, which a provider that does not classify its errors
// fills with the text of the error itself: it is never shown. Nil when the provider said nothing the gate lets through.
func shellReasonOf(failure *sdkexec.StreamError) *ResourceShellReason {
	if failure == nil {
		return nil
	}
	title, _ := apperror.PublicText(failure.Title, shellReasonTitleLimit)
	detail, _ := apperror.PublicText(failure.Suggestion, shellReasonDetailLimit)
	if title == "" && detail == "" {
		return nil
	}
	return &ResourceShellReason{Title: title, Detail: detail}
}
