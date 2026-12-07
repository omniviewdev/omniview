# Recording the macOS WKWebView with WKPerf

Use a macOS desktop development build with cgo and a configured development
workspace. `wkperf-wails record --webkit` launches the app and discovers its
endpoint without passing the capability URL on a command line. No Safari
window, standalone proxy, Apple-private entitlement, or change to SIP is required.

```sh
OMNIVIEW_WORKSPACE_FILE=/path/to/workspace.json \
  wkperf-wails record --webkit --duration 8s --out /path/to/new-capture -- /path/to/dev/Omniview
```

For a manual launch, set `OMNIVIEW_WKPERF_INSPECTOR_ENDPOINT_FILE` to an absolute,
absent file path in a private directory. The app publishes one `ws://` URL line
in a `0600` file after the main window's Wails runtime is ready.

The URL is a capability. Keep the file and URL private; do not log or archive
either. The listener uses an ephemeral IPv4 loopback port, an unguessable path,
and an exact Host match. It rejects browser Origin headers and permits one
recorder at a time. The app does not overwrite an existing file. Normal app
shutdown removes the endpoint file; after a force quit, use a fresh path.

By default, the endpoint accepts only capture commands. For a trusted workload,
pass `--script /path/to/workload.js` to `wkperf-wails record --webkit`, or set
`OMNIVIEW_WKPERF_INSPECTOR_ALLOW_SCRIPT=1` on a manual app launch. This also allows
`Runtime.evaluate` and `Runtime.awaitPromise`. A client
holding that endpoint can run JavaScript in the Omniview page, including use of
its Wails bindings. Do not give the URL to an untrusted process or run workload
scripts from an untrusted source. Only the profiling build (`task build:wkperf`) contains the bridge; production, server and ordinary development builds omit it.

## What provides the transport

`WKWebView._inspector` provides the local [`_WKInspector`][inspector] object.
Its `connect` opens WebKit's own Inspector frontend without showing a window.
The host WebView is available through [`extensionHostWebView`][host]. A script
in that frontend, not the Omniview page, sends the caller's messages through
[`InspectorFrontendHost.sendMessageToBackend`][frontend-host] and forwards replies
from [`InspectorFrontendAPI.dispatchMessageAsync`][frontend-api]. Target notifications
and profiling events come from WebKit. The bridge only translates request IDs to
avoid clashes with the native Inspector UI's commands; it does not implement
profilers or synthesize records. The stock Inspector may already have enabled
some domains, in which case the backend returns “domain already enabled.”

The bridge uses private WebKit SPI and frontend internals. It can stop working
on an OS update. Close any open Inspector before starting it. This is a single
main-window recording, not a process-wide debugger or a startup capture before
runtime readiness. WebKit domain and instrument availability depends on the OS
build. Attaching Web Inspector and forwarding its events adds measurement
overhead; keep the capture configuration consistent between comparisons.

## Why not the other APIs?

- [`WKWebView.isInspectable`][inspectable] opts the view into normal Web Inspector
  discovery. It does not publish a WebSocket endpoint.
- [`_WKInspectorDebuggableInfo`][debuggable] describes an existing target, and
  [`_WKInspectorConfiguration`][configuration] configures the frontend.
  [`_WKRemoteWebInspectorViewController`][remote-view] delegates outgoing
  messages but needs a backend transport supplied by the caller.
- [`_WKAutomationSession`][automation] implements WebDriver automation, not a
  page's Inspector Protocol channel. [`JSContext.isInspectable`][jscontext]
  refers to that JavaScriptCore context, not the WKWebView page or its renderer.
- macOS's [WIR transport][wir] uses private XPC Mach services, not the
  [GLib inspector socket][glib]. On macOS 27.0.1 the launch agent advertised
  `com.apple.webinspector` and `com.apple.webinspector.debugger`. Safari's
  signed entitlements include
  `com.apple.private.webinspector.remote-inspection-debugger`; the daemon has
  `com.apple.private.webinspector.webinspectord`. The bridge does not rely on
  third-party debugger registration with that service.

## Host validation

An isolated AppKit host using the app's bridge source opened a real WKWebView
on arm64 macOS 27.0.1 (26A434) with no added entitlements. It received real page
target discovery, recorded twice in succession, and observed WebKit's
Timeline and ScriptProfiler completions. Across the two probe sessions, the
backend sent 902 and 891 Timeline records respectively, plus three CPU updates
and three Memory updates per session. `Runtime.evaluate` and `Runtime.awaitPromise`
resolved a delayed value in the inspected page. This isolated check validates
native attachment, protocol routing, and reconnection, not Wails startup or the
HTTP listener.

[inspector]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKInspector.h
[host]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKInspectorExtensionHost.h
[frontend-host]: https://github.com/WebKit/WebKit/blob/main/Source/WebCore/inspector/InspectorFrontendHost.idl
[frontend-api]: https://github.com/WebKit/WebKit/blob/main/Source/WebInspectorUI/UserInterface/Protocol/InspectorFrontendAPI.js
[inspectable]: https://webkit.org/blog/13936/enabling-the-inspection-of-web-content-in-apps/
[debuggable]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKInspectorDebuggableInfo.h
[configuration]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKInspectorConfiguration.h
[remote-view]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKRemoteWebInspectorViewController.h
[automation]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/UIProcess/API/Cocoa/_WKAutomationSession.h
[jscontext]: https://github.com/WebKit/WebKit/blob/main/Source/JavaScriptCore/API/JSContext.h
[wir]: https://github.com/WebKit/WebKit/blob/main/Source/JavaScriptCore/inspector/remote/cocoa/RemoteInspectorCocoa.mm
[glib]: https://github.com/WebKit/WebKit/blob/main/Source/WebKit/glib/remote-inspector.md.in
