package actions

import (
	"cmp"
	"context"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	answered, err := h.runs.await(h.awaitedRun(ctx, plugin, owner, label, recording, stop))
	if err != nil {
		return func() {}, err
	}
	return answered, nil
}

func (h *Hub) awaitedRun(ctx context.Context, plugin, owner, label string, recording Recording, stop context.CancelFunc) *stoppableRun {
	request, _ := invocation.FromContext(ctx)
	connection := request.Target().Connection
	return &stoppableRun{
		plugin: plugin, connection: connection, label: label, owner: owner, where: h.connectionName(cmp.Or(owner, plugin), connection),
		recording: recording, stopOpening: stop, order: 0, awaited: true, within: batchIn(ctx),
	}
}

type countedBatchKey struct{}

// countedBatch is a batch that an end asks about as one run, from the yes to its last member: between two of its writes there would else be nothing to
// ask about.
type countedBatch struct {
	// run is nil until the person said yes.
	run *stoppableRun
	// answered ends the count.
	answered func()
	// stopped says that a person stopped the batch or allowed an end: no member is sent any more.
	stopped atomic.Bool
	// gentle, once set, is what else a stop does. Until then nothing is sent, and it cuts what is under way.
	gentle atomic.Pointer[func()]
	// cut ends the context that the members run under.
	cut context.CancelFunc
	// last says that no member follows the one that is under way.
	last atomic.Bool
}

func (b *countedBatch) stop() {
	b.stopped.Store(true)
	if gentle := b.gentle.Load(); gentle != nil {
		(*gentle)()
		return
	}
	b.cut()
}

// stopGently has a stop call stop, which lets what is sent be answered. What has no answer in time is cut.
func (b *countedBatch) stopGently(stop func()) {
	gentle := func() {
		stop()
		time.AfterFunc(endStopLimit, b.cut)
	}
	b.gentle.Store(&gentle)
	if b.stopped.Load() {
		stop()
	}
}

// count has an end ask about the batch, until answered is called. ctx is of its members.
func (b *countedBatch) count(ctx context.Context, h *Hub, plugin, owner, label string, parent Recording) error {
	run := h.awaitedRun(ctx, plugin, owner, label, parent, b.stop)
	run.awaited = false // More than one answer: it runs.
	answered, err := h.runs.await(run)
	if err != nil {
		return err
	}
	b.run, b.answered = run, answered
	return nil
}

func countedBatchIn(ctx context.Context) *countedBatch {
	batch, _ := ctx.Value(countedBatchKey{}).(*countedBatch)
	return batch
}

// Stopped says that the write of ctx is of a batch that is to send nothing more. The context itself may go on, for the answer to what was sent.
func Stopped(ctx context.Context) bool {
	batch := countedBatchIn(ctx)
	return batch != nil && batch.stopped.Load()
}

// UnsentIfStopped answers for a write that its plugin proved it did not make for its catalog had moved, and that is not sent again as its batch is stopped:
// it was stopped, and did not fail. Any other err is as it was.
func UnsentIfStopped(ctx context.Context, err error) error {
	if !Stopped(ctx) || !RefusedForCatalog(err) {
		return err
	}
	return MarkRefused(resourcev2.WriteRefused(resourcev2.NewError(actionCancelledCode, "It was stopped before anything was written.")))
}

// batchIn is the run of the batch that the context is of, or nil.
func batchIn(ctx context.Context) *stoppableRun {
	if batch := countedBatchIn(ctx); batch != nil {
		return batch.run
	}
	return nil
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
