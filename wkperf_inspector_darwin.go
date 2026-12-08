//go:build darwin && cgo && wkperf && !production && !server

package main

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdint.h>
#include <stdlib.h>

const char *wkperfInspectorOpen(void *window, uintptr_t handle, const char *source);
void wkperfInspectorSend(uintptr_t handle, const char *payload, size_t length);
void wkperfInspectorClose(uintptr_t handle);
void wkperfInspectorCloseActive(void);
*/
import "C"

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/coder/websocket"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

//go:embed wkperf_inspector_frontend.js
var wkperfInspectorFrontend string

const wkperfInspectorQueueBytes = 128 << 20

var wkperfInspectorService struct {
	sync.Mutex
	stop    func()
	started bool
	stopped bool
}

func startWKPerfInspector(window *application.WebviewWindow, path string, allowScript bool, perf *wkperf.Recorder) {
	wkperfInspectorService.Lock()
	defer wkperfInspectorService.Unlock()
	if wkperfInspectorService.started || wkperfInspectorService.stopped {
		return
	}
	wkperfInspectorService.started = true
	stop, err := serveWKPerfInspector(window, path, allowScript, perf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wkperf inspector:", err)
		return
	}
	wkperfInspectorService.stop = stop
}

func stopWKPerfInspector() {
	wkperfInspectorService.Lock()
	defer wkperfInspectorService.Unlock()
	wkperfInspectorService.stopped = true
	if stop := wkperfInspectorService.stop; stop != nil {
		stop()
		wkperfInspectorService.stop = nil
	}
}

// Wails runs this hook on AppKit before closing the application's windows.
func shutdownWKPerfInspector() {
	stopWKPerfInspector()
	C.wkperfInspectorCloseActive()
}

func serveWKPerfInspector(window *application.WebviewWindow, path string, allowScript bool, perf *wkperf.Recorder) (func(), error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("OMNIVIEW_WKPERF_INSPECTOR_ENDPOINT_FILE must be an absolute path")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := listener.Addr().String()
	var token [32]byte
	rand.Read(token[:])
	source := wkperfInspectorFrontend
	if allowScript {
		source = "const omniviewWKPerfAllowScript = true;\n" + source
	}
	route := "/inspector/" + hex.EncodeToString(token[:])
	ctx, cancel := context.WithCancel(context.Background())
	var busy atomic.Bool
	server := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host || len(r.Header.Values("Origin")) != 0 || r.URL.RawQuery != "" ||
				subtle.ConstantTimeCompare([]byte(r.URL.EscapedPath()), []byte(route)) != 1 {
				http.NotFound(w, r)
				return
			}
			if !busy.CompareAndSwap(false, true) {
				http.Error(w, "WebKit inspector already has a recorder", http.StatusConflict)
				return
			}
			defer busy.Store(false)
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			conn.SetReadLimit(1 << 20)
			// The socket is a client of the recorder, and the WebKit capture it carries, while it is connected: the status bar says so.
			defer perf.AttachInspector()()
			bridgeWKPerfInspector(ctx, window, conn, source)
		}),
	}
	remove, err := publishWKPerfInspectorEndpoint(path, "ws://"+host+route)
	if err != nil {
		cancel()
		listener.Close()
		return nil, err
	}
	go func() {
		defer remove()
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "wkperf inspector listener:", err)
		}
	}()
	return func() {
		cancel()
		server.Close()
		remove()
	}, nil
}

// Publish the complete private file without overwriting an existing path.
func publishWKPerfInspectorEndpoint(path, endpoint string) (func(), error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".wkperf-inspector-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	info, statErr := file.Stat()
	_, writeErr := file.WriteString(endpoint + "\n")
	if err := errors.Join(statErr, writeErr, file.Close()); err != nil {
		return nil, err
	}
	if err := os.Link(file.Name(), path); err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() {
		if current, err := os.Lstat(path); err == nil && os.SameFile(info, current) {
			os.Remove(path)
		}
	}), nil
}

type wkperfInspectorSession struct {
	ready  chan struct{}
	sent   chan struct{}
	frames chan []byte
	queued atomic.Int64
	fail   context.CancelCauseFunc
}

func bridgeWKPerfInspector(parent context.Context, window *application.WebviewWindow, conn *websocket.Conn, frontendSource string) {
	ctx, fail := context.WithCancelCause(parent)
	session := &wkperfInspectorSession{
		ready: make(chan struct{}, 1), sent: make(chan struct{}, 1),
		frames: make(chan []byte, 256), fail: fail,
	}
	handle := cgo.NewHandle(session)
	defer func() {
		fail(nil)
		application.InvokeSync(func() { C.wkperfInspectorClose(C.uintptr_t(handle)) })
		handle.Delete()
	}()

	source := C.CString(frontendSource)
	openErr := application.InvokeSyncWithResult(func() string {
		if err := ctx.Err(); err != nil {
			return err.Error()
		}
		return C.GoString(C.wkperfInspectorOpen(window.NativeWindow(), C.uintptr_t(handle), source))
	})
	C.free(unsafe.Pointer(source))
	if openErr != "" {
		conn.Close(websocket.StatusInternalError, openErr)
		return
	}
	timer := time.NewTimer(8 * time.Second)
	select {
	case <-session.ready:
	case <-timer.C:
		conn.Close(websocket.StatusInternalError, "native WebKit Inspector frontend did not load")
		return
	case <-ctx.Done():
		timer.Stop()
		conn.Close(websocket.StatusInternalError, context.Cause(ctx).Error())
		return
	}
	timer.Stop()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-session.frames:
				writeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				err := conn.Write(writeCtx, websocket.MessageText, frame)
				cancel()
				session.queued.Add(-int64(len(frame)))
				if err != nil {
					fail(err)
					return
				}
			}
		}
	}()

	for {
		kind, payload, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText || len(payload) == 0 {
			conn.Close(websocket.StatusUnsupportedData, "expected a WebKit Inspector JSON command")
			return
		}
		application.InvokeSync(func() {
			if ctx.Err() != nil {
				return
			}
			C.wkperfInspectorSend(C.uintptr_t(handle), (*C.char)(unsafe.Pointer(unsafe.SliceData(payload))), C.size_t(len(payload)))
		})
		select {
		case <-session.sent:
		case <-ctx.Done():
			conn.Close(websocket.StatusInternalError, "native WebKit Inspector command failed")
			return
		}
	}
}

//export wkperfInspectorReady
func wkperfInspectorReady(handle C.uintptr_t) {
	s := cgo.Handle(handle).Value().(*wkperfInspectorSession)
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

//export wkperfInspectorSent
func wkperfInspectorSent(handle C.uintptr_t) {
	cgo.Handle(handle).Value().(*wkperfInspectorSession).sent <- struct{}{}
}

//export wkperfInspectorFailed
func wkperfInspectorFailed(handle C.uintptr_t, reason *C.char) {
	cgo.Handle(handle).Value().(*wkperfInspectorSession).fail(errors.New(C.GoString(reason)))
}

//export wkperfInspectorFrame
func wkperfInspectorFrame(handle C.uintptr_t, data *C.char, length C.int) {
	s := cgo.Handle(handle).Value().(*wkperfInspectorSession)
	if s.queued.Add(int64(length)) <= wkperfInspectorQueueBytes && len(s.frames) < cap(s.frames) {
		// WebKit invokes this on the UI thread. Never wait on a recorder.
		s.frames <- C.GoBytes(unsafe.Pointer(data), length)
		return
	}
	s.queued.Add(-int64(length))
	s.fail(errors.New("native WebKit Inspector output exceeded the recorder queue"))
}
