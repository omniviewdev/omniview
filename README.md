<br>

<p align="center">
    <a href="https://omniview.dev#gh-dark-mode-only" target="_blank">
        <img width="600" src="./img/logo.svg" alt="Omniview Logo">
    </a>
    <a href="https://omniview.dev#gh-light-mode-only" target="_blank">
        <img width="600" src="./img/logo.svg" alt="Omniview Logo">
    </a>
</p>

<h3 align="center">The future-proof, highly extendable IDE for DevOps engineering, transforming how you visualize, manage, and interact with your infrastructure.</h3>

<br>

<p align="center">
    <a href="https://github.com/omniviewdev/omniview"><img src="https://img.shields.io/github/v/release/omniviewdev/omniview?color=%23ff00a0&include_prereleases&label=version&sort=semver&style=flat-square"></a>
    &nbsp;
    <a href="https://github.com/omniviewdev/omniview"><img src="https://img.shields.io/badge/built_with-Go-007D9C.svg?style=flat-square"></a>
    &nbsp;
	<a href="https://github.com/omniviewdev/omniview/actions"><img src="https://img.shields.io/github/actions/workflow/status/omniviewdev/omniview/ci.yml?style=flat-square&branch=main"></a>
    &nbsp;
    <a href="https://github.com/omniviewdev/omniview/license"><img src="https://img.shields.io/badge/license-AGPL_3.0-00bfff.svg?style=flat-square"></a>
</p>

<p align="center">
    <a href="https://twitter.com/omniviewdev"><img src="https://img.shields.io/badge/twitter-follow_us-1d9bf0.svg?style=flat-square"></a>
    &nbsp;
    <a href="https://dev.to/omniview"><img src="https://img.shields.io/badge/dev-join_us-86f7b7.svg?style=flat-square"></a>
    &nbsp;
    <a href="https://www.linkedin.com/company/omniviewdev/"><img src="https://img.shields.io/badge/linkedin-connect_with_us-0a66c2.svg?style=flat-square"></a>
</p>

<p align="center">
        <img src="./img/preview.png" alt="Omniview Preview">
</p>


<h2>What is Omniview?</h2>

Omniview is a groundbreaking Integrated Development Environment (IDE) tailored specifically for DevOps engineers. It redefines the concept of infrastructure management by offering a unified platform to visualize, manage, and operate across clouds, environments, and hosting platforms. Inspired by the principles of extensibility and efficiency, Omniview integrates seamlessly with your existing tools, enhancing them with a powerful plugin system that propels your operational workflow into the future.

## Key Features

- **Unified Interface**: A singular, intuitive gateway to manage your entire infrastructure landscape.
- **Extensible Plugin System**: Tailor Omniview to your needs, leveraging an ecosystem of plugins for comprehensive infrastructure management.
- **Cross-Cloud Compatibility**: Seamlessly integrate with AWS, Azure, Google Cloud, and more, for a truly unified cloud management experience.
- **Kubernetes and Cloud-Native Support**: First-class support for Kubernetes and cloud-native technologies, ensuring that you're equipped for the future of infrastructure.
- **Real-Time Visualization**: Dive deep into your infrastructure with dynamic, real-time visualizations that bring clarity to complex environments.

### MCP catalog tools

Every agent session lists five tools that reach the plugins' operations and actions
without listing each of them: `omniview_tools_search` finds them,
`omniview_tools_describe` gives their input schemas, `omniview_tools_call_read` runs one
that only reads and `omniview_tools_call` runs any, and `omniview_connections` lists the
connections and what the agent may do on each. They have no switch of their own: each
entry is judged by the AI Tools policy of the tool that runs it, so an agent finds and
runs only what it could run directly, is asked about the same things, and leaves the
same records. They are listed beside the resource tools below.

### MCP resource tools

In the current shell, Settings → AI Tools controls the loopback MCP relay. The next shell
supports private approval but does not have an AI Tools settings page. Resource tools expose
provider action labels, descriptions and danger notices. Policy controls which tools an agent
can use and when Omniview asks for approval. Destructive operations, actions that explicitly require
confirmation, and the connection and plugin actions that a plugin opted in to agents still require approval with confirmation turned off
in a tool override.
The global tool list shows each tool once and edits its global policy.
Select a plugin connection to see and edit its connection policy.
Search the tool list by name, description, plugin, or route. Resource tools show a
readable title and their MCP name; the MCP name remains the policy and client identifier.

For every plugin that has resources and a configured connection, five grouped resource tools
remain available while the connection is disconnected: `<plugin>_resource_discover`,
`<plugin>_resource_read`, `<plugin>_resource_write`, `<plugin>_resource_action`, and
`<plugin>_resource_telemetry` (`kubernetes_resource_discover` and so on for the Kubernetes
plugin). The relay can start the selected connection on a call, after any required group
approval. Use the `catalog` operation of `<plugin>_resource_discover` to find live resource
types, operations and their argument schemas. The catalog includes action descriptors for
resource types that support actions.
Each tool uses an `operation` argument to select an operation: `catalog` and `scope_values`
(discover); `get`, `enumerate` and `native_query` (read); `create`, `update` and
`delete` (write); `action` (action); `events`, `health`, `metrics` and `logs` (telemetry).
Unsupported operations return an error.

AI Tools applies policy to each grouped tool and connection, not to individual resource
types. A provider other than Kubernetes used to be offered one tool for each resource type
and connection, under a generated name; those are now operations of the grouped tools, and
existing resource-specific overrides and saved presets do not grant or deny them. The
current preset and its defaults apply to the tool names. Review the new policies: the
read-only preset can enable reads that an old override denied. Write and action calls
require approval by default. A mixed group is not read-only. MCP resource actions return
one result and do not support streaming.

When a call needs approval, look for the separate **Action Confirmation** window in the
native desktop app. It shows the full session identifier issued by Omniview and the
credential identifier, not the credential itself or an agent name supplied by the client.
A group can ask before connecting, then ask again for the exact operation and target.
Approving the group does not approve the exact target.

You can decline or close the window. Requests expire, and approval no longer applies if
the call is cancelled or its access is revoked. If the private window is unavailable,
the relay denies the call without running it. Browser/server mode and native builds
with the optional Wails MCP inspector cannot approve. Neither an MCP client nor a plugin
can read the pending approval or answer it through an API.

Enabling the relay, broadening access, reducing optional confirmation, and copying the
relay credential or a client setup that includes it also require native approval.
Restricting access, turning off the relay, and rotating the credential do not require
approval. A saved revocation takes effect immediately, including for pending approvals;
it does not undo work that already ran.

Known reads do not add an Activity entry, even when they require approval. Admitted
changes can appear there as denied without running, labeled with the trusted agent
session. The relay keeps separate redacted security audit records, including for reads.

The `health` operation can return `null` when the provider has no assessment.

Omniview's own tools are listed as `omniview_<area>_<verb>`. Plugin IDs cannot be `omniview`
or start with `omniview_`. These names stay reserved even when no host tools are available.

The recorded graph of your resources is read with twelve tools: `omniview_graph_neighbourhood`,
`omniview_graph_linked`, `omniview_graph_path`, `omniview_graph_explain`, `omniview_graph_diff`,
`omniview_graph_changes`, `omniview_graph_history`, `omniview_graph_find`, `omniview_graph_catalog`,
`omniview_graph_coverage`, `omniview_graph_statement` and `omniview_graph_action_runs`.
`omniview_graph_statement` runs one read-only statement over the connections the session may read.
The host refuses comments, procedures, writes, `PROFILE` and inline `EXPLAIN`. For refused keywords,
put property and variable names in backticks and rename matching parameters.
The hub refuses a plan over the agent's budget (2 rounds, 6 reads of the history,
50 starting resources and 500 rows) before running it. Set `explain` to read the plan and its cost
beside the budget. Credential-like values are withheld. Withholding by column name is best-effort:
an alias can rename a sensitive attribute and hide its original name. `omniview_graph_linked` lists, for up
to 50 resources of one connection, the resources of the kinds you name that they are related to,
and how many there are in all. The neighbourhood, history, find and linked tools can return the
recorded facts you name, and the neighbourhood, history and find tools can count instead of list.
`omniview_graph_changes` reads what changed over a window and
follows changes. The last page of a window ending now gives a `follow` cursor. Pass it with
the same target or connections. Call again immediately only when `more` is true; otherwise
wait for the next change (`wait_seconds` defaults to 20, maximum 30). A cut follow includes
a new `follow` cursor and `settled` at the last change shown. Use that cursor to continue.
Turn on **Graph reads** in AI Tools to allow these tools. The switch
is off by default, including for existing relays and every built-in preset. A connection must
also allow agent access, have a preset other than `none` and allow its resource read group.
For `omniview_graph_changes`, both windows and follows read the permitted connections in
a list, regardless of order. The answer says if some were left out, not why. If none is
readable, the call is refused. Blocked, unknown and disconnected connections look alike.
Answers are trimmed for agents: no relationship that is made by a
key, no facts recorded with a relationship, and only action runs with proven readable targets, without who ran them or with what.
An answer fits one reply of the size the person set (8 KiB to 256 KiB, 32 KiB by default), with the text and the structured content both counted, so it holds about half of what one copy would, and says when entries were withheld. The audit records the
session, tool and admitted connections, never arguments or answers. A resource whose
name looks like a credential is left out of an answer with its relationships. The tools declare no
output schema, because the schema check of the relay cannot hold a graph answer to one: the text
and the structured content of an answer are the same JSON. The relay no longer has a `related`
operation; `omniview_graph_neighbourhood` takes its place.

While at least one plugin is linked for development from a checkout, the relay offers `omniview_dev_plugins`,
`omniview_dev_load`, `omniview_dev_unload`, `omniview_dev_reload`, `omniview_dev_rebuild`,
`omniview_dev_logs` and `omniview_dev_problems`: they list the linked plugins with their state
and the actions each offers now, start, stop, reload and rebuild one, and read the output and
the compiler and bundler problems of its source. They are the service the Dev plugins page
drives. Unload is destructive and always asks for approval. The relay does not pass a
plugin's own tool error text to an agent. Development tools are the exception: their answers
include build output and compiler messages, with checkout paths, that agents need to fix a build.
The per-plugin AI Tools switch applies here too: a plugin switched off for agents is not
listed by `omniview_dev_plugins`, and the other development tools report that it is off
instead of reading or acting on it.

Plugins may declare access to selected resource types exported by another installed
plugin. The host checks both manifests and routes each call through the owning plugin;
the consumer never receives the owner's connection profile or credentials. AI Tools
policy and consent still apply to the consumer and selected connection. Only started
owner connections appear in the consumer's connection list. A named tool remains
available for a stopped configured connection and reports that the connection is not
started; it does not start the connection.

Connection lists use sanitized host observations without native readiness probes.
Starting an already-started connection preserves existing resource handles.
Stop or configuration reset retires delegated calls; a later start requires a fresh call.

## Why Omniview?

In the fast-paced world of DevOps, engineers need tools that are not only powerful but also adaptable and intuitive. Omniview bridges the gap between complexity and usability, offering a platform that grows with you. It's not just about managing infrastructure; it's about empowering DevOps engineers with a workflow that’s as innovative as they are.

## Getting Started

To begin transforming your DevOps experience with Omniview, follow these steps:

1. **Install Omniview**: Download the latest version from our [releases page](https://github.com/omniviewdev/omniview/releases).
2. **Explore Plugins**: Dive into our plugin ecosystem and customize your environment. [Discover plugins](https://omniview.dev/plugins).
3. **Connect Your Infrastructure**: Easily connect Omniview to your cloud and hosting platforms, setting up your unified workspace.
4. **Enjoy Unified DevOps**: Start managing and visualizing your infrastructure like never before.

### Plugin compatibility

This build's UI runs on `@omniviewdev/base-ui` and no longer ships MUI, Emotion or the legacy `@omniviewdev/ui` design system to plugins. Plugins whose UI still imports those packages (older releases from the upstream marketplace) will not load; use plugin releases built against base-ui.

The shared UI cohort uses Base UI `~0.17.0`, AI UI `~6.1.11`, and Editors `~6.2.2`. The runtime's development and peer dependencies must use the same Base UI minor. Plugins using in-flow Card actions, outline StatusDot indicators, or in-picker upload metadata require the matching host cohort; the development/nightly compatibility baseline is `0.32.1`.

Compose card content and independent actions through the shared Card slots. Base UI owns the token-driven frame, rounded selection rail, hover/focus states, density and motion; consumer views must not replace that chrome with local colors or positioning overrides.

For contributors: resource-toolbar controls should consistently request `size="sm"` and rely on the shared density scale rather than fixed pixel heights.

Neutral buttons and labeled selection controls share quiet decorative borders
and opaque interaction surfaces. Keep required input/choice boundaries and
keyboard focus distinct; do not restore bright idle borders with local CSS.
See the [shared control design language](https://github.com/omniviewdev/ui/blob/main/docs/THEMING.md#native-control-language)
for contrast measurements, nested-theme behavior, and screenshots.

The titlebar search owns a flexible 500px preferred-width region; adjacent header regions share the remaining width. Keep sizing on the region rather than imposing a minimum width on the input, so narrow windows can shrink without clipping decorators.

Plugin imports of `@omniviewdev/base-ui/styles.css` must resolve through `ui/theme/base-ui.css`, the same layered entry used by the host. Loading the package stylesheet directly a second time bypasses the cascade layer and can override host component sizing and spacing after plugin startup.

Compact filter popovers use `size="sm"` and let the shared popup own outer padding and inter-section gaps. Group headings and controls into sections instead of adding another padded surface inside the popup.

### Developing against published UI patches

`task dev` starts an explicitly selected development workspace; it no longer mutates dependency versions implicitly. Use `task ui:update` separately to refresh published Base UI, AI UI, and Editors within their declared ranges, then review and commit intended lockfile changes.

Named workspaces use selected local source overlays rather than consuming unpublished sibling changes accidentally. Running `pnpm dev` directly starts only Vite, not an isolated host. See [development workspaces](docs/development-workspaces.md) and the [native toolchain](docs/development-native-toolchain.md) for explicit state selection and bootstrap-aware Go commands.

The root manifest’s `packageManager` field declares the repository's pnpm version. Keep workflow setup pins and managed policy aligned with it. CI and release workflows use frozen lockfile installs; review and commit intended lockfile changes from development.

The Homebrew package check uses the current run's artifact for reusable workflow calls. A direct dispatch validates the supplied source run and commit before downloading its artifact.

`task check:ui-typecheck` checks application and test programs separately. The test configuration explicitly loads React diagnostic augmentation types, so component flags such as `whyDidYouRender` do not depend on unrelated imports being present.

Drag-and-drop handlers preserve domain IDs: homepage contributions use strings; bottom-drawer tab positions use numbers, including zero. The owned Playwright drawer journey verifies real terminal-tab reordering rather than simulated drag callbacks.

The frontend source cohort uses Node.js 26.13.0 LTS, pnpm 12.14.0, React 19.3.1, and the native TypeScript 7 compiler. TypeScript's JavaScript tooling uses the separate TypeScript 6 compatibility package. Nx is not required; pnpm workspace scripts own package builds.

Monaco stays pinned to 0.52.2 while the current YAML worker integration requires its legacy API. A maintained YAML fork and coordinated newer-Monaco upgrade are tracked in the UI repository's `packages/editors/docs/MONACO_YAML_COMPAT.md`.

The host and standalone Kubernetes plugin declare the same Monaco 0.52.2
word-highlighter lifecycle backport from [upstream VS Code](https://github.com/microsoft/vscode/blob/e57fbd7a49486f12be089ec5800293f3453eefbd/src/vs/editor/contrib/wordHighlighter/browser/wordHighlighter.ts#L294-L315).
The two asynchronous highlight callers own their cancellation promises while
unexpected failures still reach Monaco's error handler. Editors and their models
continue to dispose immediately; highlighting and Find remain enabled.

Managed workspaces can compose byte-identical patches declared independently by
multiple repositories. Each declaration must reference its own repository-owned
file, and each standalone lock retains its originating source authority.
Changing either patch invalidates the composition; conflicting bytes, redirected
paths, and borrowing another repository's declaration remain refused.

CI uses the SDK declared by the host `go.mod`. Managed workspaces identify the
selected SDK checkout by its current commit and source digest. Live-source
validation rejects records and removals outside the admitted catalog contract.

Vite remains on 7.3.7 to preserve SystemJS plugin output. Vite 8 and newer pnpm versions require separate loader/backend work and are not part of this frontend-only upgrade. Keep strict peer validation and the 24-hour release-age policy enabled.

Build the runtime before the Vite plugin: shim generation verifies the current runtime's exports. Host lint excludes generated bindings and linked plugin repositories; run each plugin's own lint and behavior suite. Owned Playwright runs use an isolated workspace with the SDK commit resolved from the host `go.mod`, UI packages from the host lockfile, and Kubernetes from the host gitlink, not ambient marketplace plugins or cluster credentials.

Keep tracked `dist/.gitkeep` for Go's `all:dist` embed during clean pre-frontend compile checks. Production and application acceptance still require actual built frontend assets.

Error reports retain their normalized error, reference ID, and timestamp as occurrence-owned state rather than compiler optimization caches. Inspecting or copying a report must not replace its identity; a new failure must. Metric stream starts capture the current resource payload, including payload-only updates.

### Connection startup readiness

The host publishes a successful connection-status event only after relationship
bootstrap, eager-source admission, and connection-start commit finish. Native
provider registration alone must not release resource pages while startup can
still retire persisted catalog authority. This ordering preserves source-epoch
fences without replaying stale queries. Source inventory can continue syncing
after the connection becomes ready; readiness is not a network-health probe.

### Continuous profiling in the UI Next release

In **Privacy & Diagnostics**, choose **Crashes, errors and performance** and turn on **Continuous profiling** in advanced settings. No restart, separate endpoint or Grafana credentials are required. The packaged UI Next host sends CPU, memory and goroutine profiles through the same authenticated Omniview gateway as performance telemetry. A custom collector, a policy that prohibits profiling, or a lower sharing level disables hosted profiling.

Allow a minute for the first upload. Look for `service_name="omniview"` in Pyroscope. CPU samples can link to sampled Go spans; short spans may have no samples. Browser and plugin processes are not part of the host profile. Turn off continuous profiling before taking a local CPU profile.

### Host profiling

Open **Settings → Developer Settings**, enable **Local profiling (pprof)**, choose **Profiling port**, then save and restart Omniview. These settings work in development and production builds. Profiling is off by default; the default port is `6060`. Saving does not start, stop, or rebind the current listener.

The footer's **pprof** indicator shows actual listener status: green when running, gray when off, and red on error. Click it for the active endpoint, errors, and configuration source. Crucial safety and override details are available through help tooltips. Its **Developer Settings** action opens the controls. Restart-required markers distinguish saved preferences from the configuration currently running. Port `0` selects an available port. The indicator reports listener state, not live client connections or capture activity.

For an explicit launch-time override, set `OMNIVIEW_PPROF_PORT`. A nonempty value enables profiling and overrides the saved port without changing saved preferences:

```sh
OMNIVIEW_PPROF_PORT=6067 omniview-dev workspace up \
  --workspace /absolute/path/to/workspace --mode browser --watch=false --json

GOWORK=off go tool pprof 'http://127.0.0.1:6067/debug/pprof/profile?seconds=10'
GOWORK=off go tool pprof 'http://127.0.0.1:6067/debug/pprof/heap'
curl --fail -o host.trace 'http://127.0.0.1:6067/debug/pprof/trace?seconds=5'
GOWORK=off go tool trace host.trace
```

The listener binds only `127.0.0.1`. Invalid environment port values fail startup; bind failures leave the IDE usable and appear in profiling status. The actual endpoint appears in the footer popover and host logs. Remove the environment override to let saved settings control the next startup.

Local access is unauthenticated and profiles can contain sensitive information. Do not publish or forward the port. Use the numeric `127.0.0.1` URL; requests with a different Host header or any Origin header are rejected.

CPU captures are capped at 120 seconds and execution traces at 15 seconds; larger `seconds` values are clamped. Standard default durations remain unchanged. Both capture routes reject HEAD requests without starting a capture. Request reads, including bodies, time out after 10 seconds; this does not limit capture response duration.

This endpoint profiles the host, not the UI. Disable continuous Pyroscope profiling before capturing CPU through pprof: Go permits only one CPU profiler per process. Block/mutex sampling remains disabled by default.

Core startup hydration, durable writes and reusable restart-state semantics are documented in [Settings validation and lifecycle](docs/settings-validation.md).

### Plugin process profiling

Enable **Settings → Developer Settings → Plugin profiling (pprof)**, save, and restart Omniview. The preference is off by default and works in development and production. Each running plugin built with the profiling-capable SDK receives its own automatically allocated `127.0.0.1` port; no plugin port configuration is needed.

Open the footer's **pprof** popover to find each plugin's actual endpoint. Use that endpoint with the same `go tool pprof` and `go tool trace` commands shown above. Host and plugin profiling are independent. Older plugin binaries show **SDK update required** and must be rebuilt with the updated SDK; restarting an old binary does not add profiling support. Verified process identities appear separately under **Processes**.

Saving never opens or closes an existing plugin listener. Restart Omniview after enabling or disabling the preference. Plugin reloads replace the process, PID, and endpoint; do not reuse an endpoint from a previous process. Status requests run only while the popover is open and pause while the window is hidden. The display reports listeners, not client connections or active captures.

The host explicitly supplies `OMNIVIEW_PLUGIN_PPROF_ENABLED=true` or `false` from its startup preference and removes inherited host profiling ports. The SDK accepts only the exact value `true` as opt-in. Listeners use the same unauthenticated local-only access, request guards, capture caps, and shutdown cleanup as host profiling. Disable **Telemetry → Profiling** before restarting plugins for CPU captures when continuous Pyroscope profiling is enabled; Omniview does not pause it automatically.

For a seeded, isolated workspace and verified host/plugin captures, use the
[performance profiling skill](.agents/skills/omniview-performance-profiling/SKILL.md).
The [2026-11-02 investigation](docs/performance-profiling-2026-11-02.md) records
the controlled timeout reproduction, setup issues, and evidence boundaries.

### Process identification

Open **pprof → Processes** for the host and running plugin processes, even when their profiling listeners are off. Expand a row for its kernel start identity and executable. External plugin identities come from the launched backend and are revalidated against the current process lifetime; a plugin-reported profiling PID is not ownership evidence. Known in-process plugins are marked **shared** with the verified host identity.

The inventory is a point-in-time observation, not a liveness guarantee or permission to signal a process. It refreshes every five seconds while the popover is open and the window is visible. Reopening or restoring visibility fetches a fresh snapshot before showing PIDs; lookup failures clear unverified identities. Process restarts replace the PID/start-identity pair. Recheck the lifetime before attaching an external profiler; never reuse a numeric PID alone.

On macOS, public AppKit and CoreGraphics APIs verify each available native window ID against the host PID. **Wails ID** identifies an application window; **Native ID** identifies its WindowServer window. Neither identifies its renderer. A hidden or otherwise unavailable native window can remain **unverified** while other windows retain verified IDs. Other platform/server builds do not claim native window ownership.

Public WKWebView APIs do not provide a supported window-to-WebContent/GPU PID join. Those rows remain **unverified**, without PIDs or inferred sharing. The inventory does not enumerate machine-wide WebKit candidates, use private WebKit APIs, request privileges, or sum worker CPU. Use Safari Timelines for native UI profiling; host/plugin pprof still profiles only the respective Go process.

The read-only runtime API is `ProcessInventory.GetSnapshot()` from `@omniviewdev/runtime/api`; `InventoryProcess` describes its process rows. Snapshot time, role, evidence, window association and errors accompany the optional PID/start identity/executable. These diagnostics are separate from lifecycle ownership records and never grant process-control authority.

### Native UI profiling (macOS)

On macOS 13.3 or later, enable **Settings → Developer Settings → UI inspection (WebKit)**, save, and restart Omniview. Inspection is off by default. The footer's **pprof** popover shows the current window's actual inspection availability, app name, and page target. **On** means inspectable, not attached or recording. Saving the setting does not change a running view.

1. In Safari **Settings → Advanced**, enable **Show features for web developers** if needed.
2. Open **Develop → your Mac**, find the app name shown in Omniview's popover, and select its page target. Safari lists the app header and page as adjacent items; the page can be named `localhost` rather than the document title.
3. In Web Inspector **Timelines**, enable **JavaScript & Events** and **Layout & Rendering**. Use the inspector's **Record** button, exercise the actual desktop UI, then stop.
4. Select the recorded time range and inspect **Call Trees**, layout, paint, and frame activity. Export the original recording with **⌘S**; retain the unmodified file with the app version, instance, window, and workload.
5. Disable UI inspection and restart Omniview when finished.

Inspection permits JavaScript execution in the app, and captures can expose sensitive UI data. No pprof or remote-debugging HTTP port is opened for this feature. Browser/server builds, Windows, Linux, and older macOS report inspection unavailable; they are not equivalent native profiling targets.

The public WebKit policy covers main, restored, and newly created windows. It applies after initial navigation and before normal presentation, so it does not capture initial startup. Production views start non-inspectable. Pinned Wails development builds already enable inspection before the first navigation completes; this pre-existing development interval is not a strict default-off guarantee. Multiple windows can share Safari's `localhost` label; the native window name is not a proven unique Safari target mapping.

Native verification used Safari's Record button on the actual Omniview WKWebView, with application source frames and layout/paint records. Safari 27.0.1 on the verification machine exported some zero-timestamp JavaScript stacks; console-started recording exported only zero-timestamp stacks. Use the inspector's Record button, inspect the captured interval, and do not treat those receipts as complete temporal alignment or a performance benchmark. Chromium/browser-mode traces are not native WebKit evidence. The outstanding cluster-specific performance measurement remains tracked in [#215](https://github.com/omniviewdev/omniview/issues/215).

### Application performance

Open **Developer Tools → Performance**, or search for **Developer Tools: Performance**.
Overview shows host process measurements; Operations and Metrics pipeline show observed application work.
Choose **All measurements** to browse every catalog instrument, including runtime metrics.
Operations lists each observed dimension set with cumulative observation counts and mean latency or size; select a row to inspect it.
Charts retain collection gaps rather than displaying missing observations as zero.
CPU reports observed host-process cores, Go heap reports live allocation, and peak RSS is not current resident memory.

In **Captures / comparison**, name a capture, describe the workload, and choose its duration in seconds.
Select a saved capture to inspect its samples, or cancel an active capture.
Record the same workload before and after a change, then choose baseline and candidate and click **Compare captures**.
Comparisons show coverage and compatibility warnings; incompatible or missing measurements remain unavailable.
Captures stay in the selected profile across application restarts. Extension Inspector remains a separate developer tool.

## Documentation

For detailed instructions, tutorials, and API documentation, visit our [official documentation](https://docs.omniview.dev/docs/introduction).

## Community and Support

Join the growing community of Omniview users and contributors! For support, discussion, and sharing insights:

- [Discord](https://discord.gg/omniview) - Join our Discord server for live discussions.
- [GitHub Issues](https://github.com/omniviewdev/omniview/issues) - Report bugs or request features directly through our GitHub issues.

## Contributing

We welcome contributions from the community! If you're interested in making Omniview even better, check out our [contributing guidelines](https://github.com/omniviewdev/omniview/blob/main/CONTRIBUTING.md) for more information on getting started.

## License

Omniview is open-source software licensed under the [AGPL-3.0 License](https://github.com/omniviewdev/omniview/blob/main/LICENSE).

---

Transform your DevOps workflow today with **Omniview** - the extendable IDE where innovation meets infrastructure.
