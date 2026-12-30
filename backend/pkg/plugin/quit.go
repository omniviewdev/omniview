package plugin

import (
	"cmp"
	"context"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// Includes the credential drain, controller retirement and go-plugin close,
	// across all processes. Local retirement and reaping still run to completion.
	remoteQuitBudget = 5 * time.Second
	// Local RPCs after credential revocation share the same failure policy:
	// the first missed deadline retires that process, not its healthy peers.
	retirementRPCBudget = 200 * time.Millisecond
	// go-plugin's internal controller uses process lifetime as its only deadline.
	controllerShutdown = "/plugin.GRPCController/Shutdown"
)

// callbackServer stops an optional broker server whose authority has already
// been revoked. Calling stop synchronously joins the transport.
type callbackServer func()

func (s callbackServer) stop() {
	if s != nil {
		s()
	}
}

// pluginQuit owns the process context independently of the application context:
// cancelling Wails must leave working plugins time to close their sessions.
type pluginQuit struct {
	init     sync.Once
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
	started  atomic.Bool
	retiring atomic.Bool
	timer    *time.Timer
	// rpcBudget is what one RPC of a quit is given; zero is retirementRPCBudget. A test of what a healthy plugin is told
	// sets it before the quit, so that the speed of the machine does not decide what the plugin hears.
	rpcBudget time.Duration
}

func (q *pluginQuit) processContext() context.Context {
	q.init.Do(func() { q.ctx, q.cancel = context.WithCancel(context.Background()) })
	return q.ctx
}

func (q *pluginQuit) begin() {
	q.once.Do(func() {
		q.processContext()
		q.started.Store(true)
		// Kill via exec.Cmd, not go-plugin.Kill: the latter first asks the
		// unresponsive peer to shut down over the very same transport.
		q.timer = time.AfterFunc(remoteQuitBudget, q.cancel)
	})
}

func (q *pluginQuit) finish() {
	q.timer.Stop()
	q.cancel()
}

// Bound go-plugin's close even outside application quit (reload, uninstall,
// failed startup). During quit, a failed transport must not receive further
// optional work from later controllers, including SDK StopAll's session loop.
func (q *pluginQuit) interceptor(stopProcess func() error) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		retiring := q.retiring.Load()
		if method != controllerShutdown && !retiring {
			return invoke(ctx, method, req, reply, conn, opts...)
		}
		budget := time.Second
		if retiring {
			budget = cmp.Or(q.rpcBudget, retirementRPCBudget)
		}
		deadline := time.Now().Add(budget)
		if caller, ok := ctx.Deadline(); ok && !caller.After(deadline) {
			// A shorter caller deadline says nothing about process health.
			return invoke(ctx, method, req, reply, conn, opts...)
		}
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		err := invoke(ctx, method, req, reply, conn, opts...)
		code := status.Code(err)
		if retiring && code == codes.DeadlineExceeded && ctx.Err() == context.DeadlineExceeded {
			// Even ClientConn.Close waits on transport writers. Interrupt the
			// owned child first; go-plugin still joins and reaps it.
			_ = stopProcess()
		}
		// go-plugin closes the channel itself after this RPC. A healthy server
		// can exit before its reply arrives; double-close would fail the unload.
		// The peer may report the propagated deadline before our timer fires.
		if method != controllerShutdown && (code == codes.Unavailable || code == codes.DeadlineExceeded) {
			_ = conn.Close()
		}
		return err
	}
}
