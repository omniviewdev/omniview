package plugin

import (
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
	// go-plugin's internal controller uses process lifetime as its only deadline.
	controllerShutdown = "/plugin.GRPCController/Shutdown"
)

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
func (q *pluginQuit) intercept(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if method != controllerShutdown && !q.retiring.Load() {
		return invoke(ctx, method, req, reply, conn, opts...)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	err := invoke(ctx, method, req, reply, conn, opts...)
	// go-plugin closes the channel itself after this RPC. A healthy server
	// can exit before its reply arrives; double-close would fail the unload.
	if method == controllerShutdown {
		return err
	}
	if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded {
		_ = conn.Close()
	}
	return err
}
