package instance

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/internal/devsession"
)

// NativeQuit joins the Wails quit decision and completed shutdown. On macOS
// AppKit can terminate the process without ever returning from app.Run.
type NativeQuit struct {
	mu        sync.Mutex
	config    devsession.ProcessBridgeConfig
	signals   chan os.Signal
	requested bool
	closed    bool
}

// Start observes the same signals as Wails without replacing its graceful
// shutdown handler or swallowing signals before the app has started.
func (q *NativeQuit) Start(config devsession.ProcessBridgeConfig) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.signals != nil {
		return
	}
	q.config = config
	q.signals = make(chan os.Signal, 1)
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
}

func (q *NativeQuit) ShouldQuit() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.requested = q.signals != nil
	return true
}

func (q *NativeQuit) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed && q.signals != nil {
		signal.Stop(q.signals)
	}
	q.closed = true
}

func (q *NativeQuit) completed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || !q.requested {
		return false
	}
	// Stop synchronizes with signal delivery. Wails itself calls Quit on
	// SIGINT/SIGTERM; a separate observer goroutine could lose that race.
	signal.Stop(q.signals)
	q.closed = true
	select {
	case <-q.signals:
		return false
	default:
		return true
	}
}

func (q *NativeQuit) PostShutdown() {
	if !q.completed() {
		return
	}
	client, err := devsession.NewProcessBridgeClient(q.config)
	if err == nil {
		defer client.Close()
		const confirmationTimeout = 2 * time.Second
		ctx, cancel := context.WithTimeout(context.Background(), confirmationTimeout)
		defer cancel()
		err = client.ConfirmNativeQuit(ctx)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "native quit not confirmed by workspace supervisor:", err)
	}
}
