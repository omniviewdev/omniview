//go:build darwin && cgo && wkperf && !production && !server

package main

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include "wkperf_presentation_darwin.h"
*/
import "C"

import (
	"runtime/cgo"

	"github.com/omniviewdev/omniview/internal/wkperf"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func registerWKPerfPresentation(app *application.App, window *application.WebviewWindow, perf *wkperf.Recorder) {
	// This state is confined to the AppKit thread, including OnShutdown.
	var attachedOrStopped bool
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		application.InvokeSync(func() {
			if !attachedOrStopped {
				attachedOrStopped = true
				attachWKPerfPresentation(window, perf)
			}
		})
	})
	app.OnShutdown(func() {
		attachedOrStopped = true
		C.wkperfPresentationStopAll()
	})
}

type wkperfPresentation struct {
	recorder *wkperf.Recorder
	windowID uint
}

const wkperfPresentationAttachPoint = "main_window_runtime_ready; earlier updates not observed"

func attachWKPerfPresentation(window *application.WebviewWindow, perf *wkperf.Recorder) {
	probe := wkperfPresentation{recorder: perf, windowID: window.ID()}
	handle := cgo.NewHandle(probe)
	if failure := C.wkperfPresentationAttach(window.NativeWindow(), C.uintptr_t(handle)); failure != nil {
		handle.Delete()
		perf.MarkDetail("host.presentation.unavailable", struct {
			WindowID    uint   `json:"wails_window_id"`
			AttachPoint string `json:"attach_point"`
			Reason      string `json:"reason"`
		}{probe.windowID, wkperfPresentationAttachPoint, C.GoString(failure)})
	}
}

type wkperfPresentationState struct {
	WindowNumber     int64  `json:"ns_window_number"`
	DisplayID        uint32 `json:"cg_display_id,omitempty"`
	AppActive        bool   `json:"app_active"`
	WindowKey        bool   `json:"window_key"`
	WindowVisible    bool   `json:"window_visible"`
	OcclusionVisible bool   `json:"occlusion_visible"`
	Miniaturized     bool   `json:"window_miniaturized"`
}

func presentationState(state C.WKPerfPresentationState) wkperfPresentationState {
	return wkperfPresentationState{
		WindowNumber: int64(state.window_number), DisplayID: uint32(state.display_id),
		AppActive: state.app_active != 0, WindowKey: state.window_key != 0,
		WindowVisible: state.window_visible != 0, OcclusionVisible: state.window_occlusion_visible != 0,
		Miniaturized: state.window_miniaturized != 0,
	}
}

type wkperfPresentationDrops struct {
	Capacity uint64 `json:"capacity"`
	Timeout  uint64 `json:"timeout"`
	Stalled  uint64 `json:"stalled"`
	Clock    uint64 `json:"invalid_event_clock"`
	Detach   uint64 `json:"detach"`
	Inline   uint64 `json:"inline_completion"`
}

type wkperfPresentationInput struct {
	EventType                uint32                  `json:"ns_event_type"`
	EventNS                  uint64                  `json:"event_ns"`
	ObservedNS               uint64                  `json:"monitor_observed_ns"`
	InputToCallbackNS        uint64                  `json:"input_to_next_observed_callback_ns"`
	InputToMonitorNS         uint64                  `json:"input_to_monitor_ns"`
	RequestBeforeObservation bool                    `json:"request_before_input_observation"`
	State                    wkperfPresentationState `json:"state"`
}

type wkperfPresentationDetail struct {
	WindowID       uint                     `json:"wails_window_id"`
	AttachPoint    string                   `json:"attach_point,omitempty"`
	Clock          string                   `json:"native_clock"`
	AtNS           uint64                   `json:"native_observation_ns"`
	RequestedNS    uint64                   `json:"request_ns,omitempty"`
	RequestAgeNS   uint64                   `json:"request_age_ns,omitempty"`
	State          wkperfPresentationState  `json:"state"`
	VisibilityHint string                   `json:"visibility_context"`
	Input          *wkperfPresentationInput `json:"input,omitempty"`
	Drops          *wkperfPresentationDrops `json:"dropped_inputs_total,omitempty"`
}

//export wkperfPresentationMark
func wkperfPresentationMark(handle C.uintptr_t, nativeStage *C.char, native *C.WKPerfPresentationRecord) {
	key := cgo.Handle(handle)
	probe := key.Value().(wkperfPresentation)
	stage := C.GoString(nativeStage)
	state := presentationState(native.state)
	detail := wkperfPresentationDetail{
		WindowID: probe.windowID, Clock: "darwin.uptime_raw_ns",
		AtNS: uint64(native.at_ns), RequestedNS: uint64(native.requested_ns), State: state,
		VisibilityHint: "foreground_visible",
	}
	if !state.AppActive || !state.WindowVisible || !state.OcclusionVisible || state.Miniaturized {
		detail.VisibilityHint = "inactive_hidden_or_occluded"
	}
	if detail.RequestedNS != 0 && detail.RequestedNS <= detail.AtNS {
		detail.RequestAgeNS = detail.AtNS - detail.RequestedNS
	}
	if stage == "host.presentation.attached" {
		detail.AttachPoint = wkperfPresentationAttachPoint
	}
	if native.event_type != 0 {
		event, observed := uint64(native.input_ns), uint64(native.input_observed_ns)
		detail.Input = &wkperfPresentationInput{
			EventType: uint32(native.event_type), EventNS: event, ObservedNS: observed,
			InputToCallbackNS: detail.AtNS - event, InputToMonitorNS: observed - event,
			RequestBeforeObservation: detail.RequestedNS < observed, State: presentationState(native.input_state),
		}
	} else {
		detail.Drops = &wkperfPresentationDrops{
			Capacity: uint64(native.dropped_capacity), Timeout: uint64(native.dropped_timeout),
			Stalled: uint64(native.dropped_stalled), Clock: uint64(native.dropped_clock),
			Detach: uint64(native.dropped_detach), Inline: uint64(native.dropped_inline),
		}
	}
	probe.recorder.MarkDetail(stage, detail)
	switch stage {
	case "host.presentation.detached", "host.presentation.view_lost", "host.presentation.spi_failed":
		key.Delete()
	}
}
