# Opt-in WKWebView profiling

The profiling experiment leaves the normal host, diagnostics capture API and Wails dependency unchanged unless explicitly enabled. Profiling is compiled in only by the profiling build (`task build:wkperf`: the `wkperf` Go tag and `OMNIVIEW_WKPERF=1` for the frontend). Every other build, release and server builds included, carries inert stubs: no recorder, no loopback listener, no profiling binding, no injected script and no page hook, whatever the environment says. Such a build ignores the controls (with a warning on stderr when one is set) and still removes the `OMNIVIEW_WKPERF_` namespace from the environment. Run the same profiling binary with the variables unset for the overhead control. The `wkperf` recorder lives in the separate profiling repository; this page specifies the application side of that interface.

The page's side is the new UI's: the host injects the probe (`internal/wkperf/boot.js`) into the HTML before any module, and `ui-next/main.tsx` hands it the window's Wails runtime and marks the first render and commit (`ui-next/perf/wkperf.tsx`). The old shell (`ui/`) has no hook, and a build of it records only the host's own marks. The probe is host only: no shared module exports it and no plugin reads it.

## Run

1. Build a real macOS host from this worktree with the profiling build (`task build:wkperf`), a cgo desktop development build, in a named native workspace, with its matching `.app` bundle and workspace manifest. Do not use the `server` or `production` build tags: they carry no recorder and no inspector. A packaged or release build cannot be profiled, because `RELEASE` ignores the tag. See [development instance profiles](development-instance-profiles.md). The trace and the Go listener work in any profiling build; the WebKit inspector and the native samplers need macOS with cgo.
2. Run `uptime` before a timed capture and record the load. Launch the bundle executable directly, preserving the selected workspace or an isolated test profile, with the following opt-ins. The recorder can set these itself. Each path must be absolute and initially absent; use a private directory made with `mktemp -d`.

   | Environment | Purpose |
   |---|---|
   | `OMNIVIEW_WKPERF_TRACE` | Required to enable app probes; app creates a `0600` NDJSON file and registers the profiling binding. |
   | `OMNIVIEW_WKPERF_READY` | Optional with trace; app atomically publishes `0600` JSON `{url,pid,token}` for the ephemeral IPv4 loopback listener. |
   | `OMNIVIEW_WKPERF_INSPECTOR_ENDPOINT_FILE` | Independent development-only opt-in; publishes the native inspector's private one-line WebSocket capability URL. Supported by macOS cgo desktop development builds only. |
   | `OMNIVIEW_WKPERF_PRESENTATION=1` | Optional with trace; macOS cgo desktop development only. Observe native presentation callback timing for the selected main window. |

   Do not archive either discovery file or put their capabilities in logs, URLs for the Go endpoint, or shell history. Discovery is control metadata, not evidence. The Go listener requires `Authorization: Bearer <token>`, exact numeric `Host` including port, and no browser `Origin` or `Sec-Fetch-Site`. Normal macOS Quit closes both listeners, removes their discovery files, and detaches any active native Inspector before window teardown. The NDJSON file remains. A forced kill may leave discovery files behind; capabilities are valid only for their listener's lifetime. The native Inspector is privileged and temporary; never enable it with an untrusted local client.

   Pass these controls only to the app launcher. The host consumes the `OMNIVIEW_WKPERF_` namespace before launching children, including the login shell and integrated terminals. Explicit plugin and build-tool environments strip the namespace as well.
3. Wait for `window.__omniviewWKPerf?.attached === true` in the profiled document. Startup markers are automatic. To collect a sized synthetic bridge control in the actual app, evaluate this through the native inspector:

   ```js
   await window.__omniviewWKPerf.runBridge({ iterations: 20, requestBytes: 1024, responseBytes: 4096 })
   ```

   The probe uses the app bundle's existing `@wailsio/runtime`, not a second copy or a custom transport. It calls a real Go binding sequentially and validates the returned transaction and response size. Range: 1–1000 calls and 0–1 MiB synthetic ASCII payload each way, excluding Wails envelopes. Two extra zero-size calibration calls bracket the series. `runBridge()` flushes browser marks before resolving. `await window.__omniviewWKPerf.flush()` also persists queued startup marks. The caller should wait for the startup stage it needs before flushing; the bridge cannot retroactively recover a page closed before it reports.

## Evidence and alignment

- NDJSON rows contain `{stage,phase,clock,ts,unit,pid,tx?,detail?}`. `phase` is `mark`, `begin`, or `end`. Go uses `go.process_monotonic` (`ns`) from a `time.Time` baseline during `main`, after helper-mode early exits. Browser rows use `js.performance_now` (`ms`) and add `document` and `timeOrigin`. The browser row's `pid` is the receiving Go host PID, not the WebContent PID. File order is emission order, not cross-clock order.
- `clock.anchor` pairs one exact Go entry sample with observed browser send/receive bounds in `detail`: `jsSend`, `jsReceive`, `goTs`, `goClock`, `goUnit`, `timeOrigin`. With `g = goTs / 1e6`, the offset `Go(ms) − JS(ms)` is bounded by `[g − jsReceive, g − jsSend]`. Intersect nearby anchors within one document only if the interval remains consistent. Midpoint is an estimate, never a measured one-way delay. The automatic startup anchor is one real zero-size extra binding call; its JS begin row carries `detail.calibration: 1`, as do the two per-run anchors.
- `webkit.clock.anchor` brackets `console.timeStamp("wkperf.clock." + tx)` with `{jsBefore,jsAfter}` on the same document clock. Match its `tx` to the recorded Inspector Timeline marker; absence on either side means alignment is unverified. A development launch with both trace and inspector enabled samples on runtime attachment and every 250 ms when scheduled. It sends queued marks through the existing binding after roughly 100 ms without enabling script evaluation. These timer and binding calls add capture overhead; page shutdown flush is best-effort. `runBridge()` adds markers around its sized calls, and an explicit scenario may call `markWebKitClock()` and `flush()`. Do not extrapolate across a reload or renderer replacement.
- `GET /debug/wkperf/clock` returns the same `{ts,clock,unit,pid}` domain for recorder/host bracketing. While Go execution trace is active it emits `wkperf.clock.begin` with `<pid> <nonce>` and `wkperf.clock.end` with `<pid> <nonce> <app-ns>` around the exact sample returned. Only matching pairs in the trace bound conversion. Do not infer an absolute monotonic epoch from wall time.
- `process.host` and `GET /debug/wkperf/processes` report `parentPID`, fenced kernel `identity` (`pid`, `startIdentity`, `executable`) if available, `error` otherwise, and explicit unverified attribution for WebContent/GPU. `host.diagnostics.identity` copies the exact build, config, and instance identity already supplied to application diagnostics. These are observations, not lifecycle authority. An instance ID, parent PID, appearance in `ps`, or a timeline connection alone does not prove a WKWebView worker's PID or stable ownership.
- On macOS desktop development builds, `host.webkit.process.sample` reports WebContent and GPU identity and cumulative counters when available for the main window. The top-level Go timestamp marks the start of the AppKit native read; `detail.sample_duration_ns` bounds its end on the same clock. Neither depends on when the Go consumer receives the result. Compare counter deltas only across compatible samples of the same observed process identity. WebContent attribution is main-frame associated, not exclusive; the GPU worker may be shared.
- Go runtime endpoints include `GET /debug/pprof/heap`, `.../goroutine`, `.../profile?seconds=N` (CPU), and `.../trace?seconds=N`. CPU and execution trace use standard binary formats. Duration is limited to 300 seconds. Each profiler is process-wide; a conflicting existing capture of the same kind fails explicitly. A timed request can send a unique `X-WKPerf-Capture-ID`; `GET /debug/wkperf/capture?id=ID` returns its `{id,kind?,active,start?,stop?}` state. `GET /debug/wkperf/captures` returns the latest state for each of `cpu`/`trace`. An active state means the matching runtime `Start` returned successfully; it clears immediately before `Stop`. Sample the exact ID before and after the workload to establish overlap. Report missing state, early stop or an unavailable profile separately, not as a zero-cost stage.

## What each stage proves

| Observed stage | Attribution and limit |
|---|---|
| `host.main.entry`, `host.profile.resolved`, `host.shell.environment.ready`, `host.diagnostics.identity` | Checkpoints in Omniview Go startup. Not kernel process birth, loader start, Go package-init cost, or elapsed Finder launch. Bracket those with the recorder if needed. |
| `host.wails.new.*`, `host.window.new.*`, `host.wails.run.*` | Exact call-site checkpoint times. Before `Run`, Wails queues the window for later native creation; constructor return is not `WKWebView` creation or visibility. |
| `host.wails.application.started`, `host.wails.navigation.*`, `host.wails.runtime.ready` | Go observes Wails events for the main window; AppKit/WebKit callbacks are queued before the Go hook. Runtime readiness is the receipt/dispatch of a JS runtime readiness signal, not a paint or an already validated probe call. |
| `host.asset.root.*`, `js.head.inline`, `js.dom.content.loaded`, `js.window.load` | Go root-asset handler interval and actual document checkpoints. Not the beginning of browser navigation, completion of a frame, or plugin readiness. |
| `js.react.render.request`, `js.react.layout.commit` | Actual application render enqueue and root probe layout effect. Not full shell readiness, plugin content stability, or compositor presentation. `js.paint.*` uses actual performance entries when exposed; `js.paint.unsupported` and `js.raf.*` do not substitute for paint. |
| `bridge.js.call` | `Call.ByName` invocation through promise settlement in the web context. Includes JS request preparation, WebKit async transport, host work, response parsing and JS scheduling; it does not separate them. |
| `bridge.go.http` | Application asset middleware enclosing Wails `/wails/runtime` HTTP processing, including request decode/dispatch and synchronous response handling. Request-context correlation observes only the dispatching request for a chunked call. It excludes prior chunks, WebKit-to-Go queue before middleware and scheme task finalization after it. Other transports may not emit this pair. |
| `bridge.go.handler` | Entry through synthetic result construction in the bound Go method. Excludes Wails argument decoding, reflection and response encoding. NDJSON serialization happens after the sampled endpoint and still adds instrumentation overhead before request completion. |

## Native presentation callback evidence

`host.presentation.attached` marks attachment at the main window's Wails runtime-ready event. The probe requires exactly one attached `WKWebView` in that native window and checks for [`_doAfterNextPresentationUpdate:`](https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/WKWebView.mm). It does not observe earlier updates, secondary windows, or external applications. `host.presentation.first_callback` is the earliest observed asynchronous callback after attaching, not the first frame. WebKit requests the callback through its [drawing area](https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/WebPageProxy.cpp); it can complete inline with no running process or drawing area. The probe reports inline completions separately and does not use them for input latency. It does not generate input, force repaint, run a frame loop, or synthesize frames. The WebKit request itself can influence drawing.

`host.presentation.input_to_callback` pairs a real main-window mouse-down or scroll event with the next eligible callback this probe observes. The monitor records only event type and timestamp, never keyboard events, input content, modifiers, pointer location, or scroll deltas. The row includes the event-to-monitor interval, allows many events to share a callback, and records whether the probe request already existed when the monitor saw the event. This measures time to a callback, not input causation, app handling, compositor presentation, refresh count, or photon latency.

Top-level mark timestamps use the ordinary Go host clock; `detail.native_clock` identifies native uptime nanoseconds for `native_observation_ns`, `request_ns` and input times. Do not subtract native uptime from Go mark times. Rows carry `wails_window_id`; `state` and `input.state` carry the native window number, `cg_display_id` when known, application activity, key state, visibility, miniaturization, and the AppKit occlusion-visible bit. The display ID can join display samples for the same capture; AppKit state does not verify pixels or full visibility. Compare wait and input latency across foreground-visible and inactive, hidden, or occluded contexts. Slower background results may reflect throttling; slow foreground results may reflect scheduling stalls, delayed drawing, or no new work. A callback gap or timeout alone proves neither throttling nor jank.

One callback request can be outstanding and at most 64 inputs can wait for it. The two-second AppKit timer reports a timeout at the time the run loop can deliver it. A timeout drops pending inputs and counts subsequent inputs as stalled until the callback arrives; it does not enqueue more requests. Callback and terminal rows record cumulative input loss counts by capacity, timeout, stall, invalid input clock, detach, and inline completion. Trace writes run on the AppKit thread after the native timestamp is sampled and can affect later observations. Missing callback or detach evidence, including after a forced exit, is not evidence of zero losses.

To check the probe, launch the same development binary with and without the presentation opt-in. With it enabled, click or scroll in the selected app window and inspect `host.presentation.*` rows. Compare input and callback timestamps only within native uptime. Foreground, occlusion, input samples, and loss rows are evidence only when actually observed.

An isolated AppKit/WKWebView smoke run linked the native probe unchanged. It posted one mouse-down to its own `NSApplication` queue and observed attachment, the first WebKit callback, an input/callback pair, and detachment. Event, monitor, request, and callback timestamps were ordered in native uptime, and both snapshots matched the harness window. The single event-to-callback interval was 10.409 ms. This checks native event pairing, not physical input latency, Omniview's Go serialization, or scanout.

## Wails source checks

The actual host build remains pinned to Wails Go and npm `v3.1.0`. Compared with [upstream master `26809ff6`](https://github.com/wailsapp/wails/tree/26809ff62e7c257725432e92e6be6538347b2c1d); the relevant default transport boundaries agree. These links name source seams, not measurements from a Wails source patch:

- [`calls.ts` `Call`/`ByName`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/internal/runtime/desktop/%40wailsio/runtime/src/calls.ts#L77-L122) allocates a Wails call ID and settles the binding promise. [`runtime.ts` `runtimeCallWithID`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/internal/runtime/desktop/%40wailsio/runtime/src/runtime.ts#L133-L184) stringifies the envelope, calls `fetch`, and parses success/error bodies. This binding uses a custom-scheme fetch path, not the `external.postMessage` readiness path. Wails' own call ID is distinct from `tx` passed as a binding argument.
- Size changes can switch paths: [`runtime.ts` `sendChunked`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/internal/runtime/desktop/%40wailsio/runtime/src/runtime.ts#L189-L229) sends serialized requests above its 512 KiB envelope threshold in sequential byte chunks. The [Darwin fetch shim](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/darwin_body_fetch_shim.js#L4-L12) base64-encodes binary chunk bodies for WebKit's custom-scheme bridge. The payload size is not the wire size, and chunked and unchunked middleware intervals do not cover the same work.
- The [Darwin scheme delegate](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/webview_window_darwin.m#L550-L559) forwards into [`processURLRequest`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/application_darwin.go#L581). Wails then runs the asset chain and [`HTTPTransport`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/transport_http.go#L156-L203). In [`processBody`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/transport_http.go#L283-L388) request context survives envelope parsing; the call dispatcher preserves values with `context.WithoutCancel`. [`BoundMethod.Call`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/bindings.go#L308-L395) decodes parameters and uses reflection. Response serialization and the [Darwin response writer](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/internal/assetserver/webview/responsewriter_darwin.go#L40-L60) deliver data and finish the native scheme task.
- [`runOrDeferToAppRun`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/application.go#L1058-L1072) queues native window run before the application starts. [`index.ts` runtime ready](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/internal/runtime/desktop/%40wailsio/runtime/src/index.ts#L102) and [`webview_window.go`](https://github.com/wailsapp/wails/blob/26809ff62e7c257725432e92e6be6538347b2c1d/v3/pkg/application/webview_window.go#L880-L884) mark a distinct message path from binding fetches.

To attribute serialization, Go queue, dispatch, or reply sub-stages, use explicit Wails probes or traces from the respective stacks. The separate profiling repository's `contrib/wails/v3.1.0/bridge-trace.patch` and `docs/WAILS-UPSTREAM.md` cover finer seams. Replacing the Go module alone does not replace the bundled npm runtime. Even markers on both sides of WebKit's API do not expose its internal process scheduling, IPC handoff, or compositor work. Do not label the remainder of a round trip as any one of those costs.

### Trace real application calls in a patched build

Build the client with the patched `@wailsio/runtime`. To align client stages with Wails Go runtime regions, also build the host with the matching Go patch and record a Go execution trace. Use the existing application runtime; importing `/wails/runtime.js` as a second runtime can replace the app event dispatcher.

In a trusted scenario bundled with the app, await normal probe attachment and wrap the existing binding calls or UI workload. This example uses a read-only host binding:

```js
import { Call } from '@wailsio/runtime';

const report = await window.__omniviewWKPerf.traceWailsCalls(async () => {
  await Call.ByName('main.AppService.GetOperatingSystem');
});
```

The helper returns `{status, stages, droppedStages}`, not the workload result. `observed` means at least one stage interval persisted. `no-stages-observed` means no matching measures appeared, as with the stock runtime, an idle workload, or a different transport. `unsupported` means the browser cannot observe measures; the helper still runs the workload. A workload rejection is propagated after restoring the runtime flag and attempting to persist any observed stages. Keep runs small: the helper retains at most 1,024 stage intervals.

Only in-window `wails.bridge.<stage>:<id>` measures are converted to begin/end NDJSON rows. Stages are `serialize`, `fetch`, `receive-json`, `parse-json` and `receive-text`; `tx` is the exact Wails-generated 21-character call ID. No arguments, results, method names, or measure detail are collected. The helper observes rather than clears the performance timeline, and flushes only outside the workload. Await the operations you want measured, and use a quiet window: concurrent app calls in the same document may also emit valid stages, and the probe does not use timing alone to identify a method.

## Verification plan

```sh
pnpm install --frozen-lockfile
task packages
GOWORK=off task bindings
GOWORK=off go test -tags wkperf ./internal/wkperf ./internal/instance ./internal/auditgate . \
  -run 'TestOptInAndListener|TestBridgeTransactionTrace|TestBootMiddleware|TestWKPerfControlsRemainHostOnly|TestEveryBoundMethodIsClassified|TestStartupAuditCheckCoversRegisteredServices|TestBoundServiceTypesDeclareEveryRegisteredService|TestPolicyMatchesGeneratedBindings'
pnpm exec tsc -p tsconfig.app.json --noEmit
node --test internal/wkperf/boot.test.mjs
task build:wkperf
```

The untagged build (`GOWORK=off go build .`) must stay free of the recorder: `go list -tags production -deps . | grep internal/wkperf` lists only the stub package, and `GOWORK=off task bindings` (no tag) generates no `internal/wkperf` binding.

For the patched client integration test, set `WKPERF_PATCHED_WAILS_CALLS` to the patched runtime's built `dist/calls.js` and run the same `node --test` command. The test uses actual patched `ByName` and a controlled fetch responder, not WKWebView IPC.

On the native executable, first launch with no opts (no trace, service or listener). Launch again in a private scratch profile, validate readiness modes and unauthorized/cross-origin rejection, record CPU/trace while driving the actual WKWebView probe, and reconcile every non-calibration transaction across the JS, Go HTTP and Go handler pairs. Check `begin <= end` within each clock, validate anchors and negotiated profile PID, then retain uncertainty and unavailable fields explicitly. Repeat with the other UI flavour if reporting its startup behavior. Source review and unit tests alone do not prove runtime probe delivery or a cold-start timing result.

For a manual launch with trace and Inspector discovery enabled, confirm that normal macOS Quit removes both discovery paths while retaining the trace. A forced kill is not a test of this cleanup path.
