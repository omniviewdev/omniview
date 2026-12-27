package actions

import (
	"cmp"
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A write whose answer is outstanding is lost with a quit or a disconnect as a run that stops with the host is: what became of it is then not known. So an
// end asks about it, whatever its lane, and the person's yes ends it.

// AwaitWrite counts a write that is about to be sent, of the admitted call, among what an end asks about, until the returned function is called. owner is the
// plugin whose connection the write borrows, or none. The context it answers is the one to send under: a yes to an end that covers the write ends it. It
// refuses a write in a scope that is ending, of which nothing is then sent.
func (h *Hub) AwaitWrite(ctx context.Context, plugin, owner, label string, recording Recording) (context.Context, func(), error) {
	ctx, stop := context.WithCancel(ctx)
	answered, err := h.awaitAnswer(ctx, plugin, owner, label, recording, stop)
	return ctx, func() { answered(); stop() }, err
}

// awaitAnswer is AwaitWrite for a write that stop ends.
func (h *Hub) awaitAnswer(ctx context.Context, plugin, owner, label string, recording Recording, stop context.CancelFunc) (func(), error) {
	request, _ := invocation.FromContext(ctx)
	connection := request.Target().Connection
	answered, err := h.runs.await(&stoppableRun{
		plugin: plugin, connection: connection, label: label, owner: owner, where: h.connectionName(cmp.Or(owner, plugin), connection),
		recording: recording, stopOpening: stop, order: 0, awaited: true,
	})
	if err != nil {
		return func() {}, err
	}
	return answered, nil
}

func (r *Runs) await(run *stoppableRun) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.endingLocked(run.plugin, run.owner, run.connection); err != nil {
		return nil, err
	}
	r.tracked++
	run.order = r.tracked
	r.awaited[run] = struct{}{}
	r.changedLocked()
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.awaited, run)
		r.changedLocked()
	}, nil
}
