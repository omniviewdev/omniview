//go:build darwin && cgo && wkperf && !production && !server

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include "wkperf_process_darwin.h"
*/
import "C"

import (
	"sync"
	"time"
	"unsafe"

	"github.com/omniviewdev/omniview/internal/wkperf"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const wkPerfProcessStage = "host.webkit.process.sample"

type wkPerfProcessMetrics struct {
	StartMachTicks uint64 `json:"start_mach_ticks"`
	RSSBytes       uint64 `json:"rss_bytes"`
	UserCPUNS      uint64 `json:"user_cpu_ns"`
	SystemCPUNS    uint64 `json:"system_cpu_ns"`
}

type wkPerfObservedProcess struct {
	Scope           string               `json:"scope"`
	State           string               `json:"state"`
	Source          string               `json:"source,omitempty"`
	PID             int                  `json:"pid,omitempty"`
	Errno           int                  `json:"errno,omitempty"`
	IdentityChanged bool                 `json:"identity_changed,omitempty"`
	Metrics         wkPerfProcessMetrics `json:"metrics,omitzero"`
}

type wkPerfProcessSnapshot struct {
	Target           string                `json:"target"`
	SampleDurationNS int64                 `json:"sample_duration_ns"`
	WebContent       wkPerfObservedProcess `json:"webcontent"`
	GPU              wkPerfObservedProcess `json:"gpu"`
}

type wkPerfProcessIdentity struct {
	pid   int
	start uint64
}

func (previous *wkPerfProcessIdentity) observe(pid int, start uint64) bool {
	current := wkPerfProcessIdentity{pid: pid, start: start}
	changed := previous.pid != 0 && *previous != current
	*previous = current
	return changed
}

func observeWKPerfProcess(native C.struct_wkperf_process_sample, scope string, previous *wkPerfProcessIdentity) wkPerfObservedProcess {
	observed := wkPerfObservedProcess{Scope: scope, PID: int(native.pid), Errno: int(native.error_number)}
	switch native.source {
	case C.process_source_webview_web:
		observed.Source = "WKWebView._webProcessIdentifier"
	case C.process_source_webview_gpu:
		observed.Source = "WKWebView._gpuProcessIdentifier"
	case C.process_source_pool_gpu:
		observed.Source = "WKProcessPool._gpuProcessIdentifier"
	}
	switch native.state {
	case C.process_window_not_ready:
		observed.State = "window_unavailable"
	case C.process_view_missing:
		observed.State = "view_missing"
	case C.process_view_ambiguous:
		observed.State = "view_ambiguous"
	case C.process_selector_unavailable:
		observed.State = "selector_unavailable"
	case C.process_absent:
		observed.State = "absent"
	case C.process_metrics_unavailable:
		observed.State = "metrics_unavailable"
	case C.process_identity_race:
		observed.State = "identity_race"
	case C.process_sampled:
		observed.State = "sampled"
		observed.Metrics = wkPerfProcessMetrics{
			StartMachTicks: uint64(native.start_mach_ticks),
			RSSBytes:       uint64(native.rss_bytes),
			UserCPUNS:      uint64(native.user_cpu_ns),
			SystemCPUNS:    uint64(native.system_cpu_ns),
		}
		observed.IdentityChanged = previous.observe(observed.PID, observed.Metrics.StartMachTicks)
	}
	return observed
}

type wkPerfTimedProcesses struct {
	native   C.struct_wkperf_process_snapshot
	start    time.Time
	duration time.Duration
}

func readWKPerfTimedProcesses(window unsafe.Pointer) wkPerfTimedProcesses {
	start := time.Now()
	native := C.wkperfReadProcesses(window)
	return wkPerfTimedProcesses{native: native, start: start, duration: time.Since(start)}
}

func (sample *wkPerfTimedProcesses) record(recorder *wkperf.Recorder, webContent, gpu *wkPerfProcessIdentity) {
	recorder.MarkDetailAt(wkPerfProcessStage, sample.start, wkPerfProcessSnapshot{
		Target:           "main",
		SampleDurationNS: sample.duration.Nanoseconds(),
		WebContent:       observeWKPerfProcess(sample.native.webcontent, "main-frame-associated", webContent),
		GPU:              observeWKPerfProcess(sample.native.gpu, "shared", gpu),
	})
}

// workers are the window's WebKit workers of this reading, for the recorder's list of processes: the ones whose counters were read.
func (sample *wkPerfTimedProcesses) workers() []wkperf.ProcessSample {
	var workers []wkperf.ProcessSample
	for _, worker := range []struct {
		role    string
		process C.struct_wkperf_process_sample
	}{{"webcontent", sample.native.webcontent}, {"gpu", sample.native.gpu}} {
		if worker.process.state == C.process_sampled {
			workers = append(workers, wkperf.ProcessSample{
				Key: worker.role, Role: worker.role, PID: int(worker.process.pid),
				CPUNS: uint64(worker.process.user_cpu_ns) + uint64(worker.process.system_cpu_ns),
				RSS:   uint64(worker.process.rss_bytes), At: sample.start,
			})
		}
	}
	return workers
}

// readWKPerfPID is the CPU time a process has used and the memory it holds: for the host and its plugins, whose PIDs the host knows.
func readWKPerfPID(pid int) (cpuNS, rss uint64, ok bool) {
	native := C.wkperfReadPID(C.int(pid))
	if native.state != C.process_sampled {
		return 0, 0, false
	}
	return uint64(native.user_cpu_ns) + uint64(native.system_cpu_ns), uint64(native.rss_bytes), true
}

// wkperfPluginsOf lists the running plugins' processes that the host verified as its own.
func wkperfPluginsOf(manager wkperfPluginProcesses) func() []wkperf.PluginProcess {
	return func() []wkperf.PluginProcess {
		var plugins []wkperf.PluginProcess
		for _, entry := range manager.GetPluginProcesses() {
			if entry.Ownership == "verified" && entry.Identity != nil {
				plugins = append(plugins, wkperf.PluginProcess{ID: entry.PluginID, PID: entry.Identity.PID})
			}
		}
		return plugins
	}
}

func startWKPerfProcessSampling(window *application.WebviewWindow, recorder *wkperf.Recorder, plugins wkperfPluginProcesses) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		result := make(chan wkPerfTimedProcesses, 1)
		var webContent, gpu wkPerfProcessIdentity
		source := &wkperf.ProcessSource{Read: readWKPerfPID, Plugins: wkperfPluginsOf(plugins)}
		for {
			// Queue at most one AppKit read. The app may stop its event loop
			// before servicing a read, so shutdown cannot wait on the callback.
			application.InvokeAsync(func() {
				select {
				case <-stop:
					return
				default:
					result <- readWKPerfTimedProcesses(window.NativeWindow())
				}
			})
			select {
			case <-stop:
				return
			case sample := <-result:
				sample.record(recorder, &webContent, &gpu)
				recorder.ObserveProcesses(source.Samples(time.Now(), sample.workers()))
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}
