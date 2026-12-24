# Rich source and diff editor: Pods integration

Workspace: `../worktrees/rich-editor-collection/workspaces/rich-editor/{omniview,kubernetes}` relative to the owner's host checkout. Both branches: `feature/rich-editor-efa26e7d`. Host base `93a79160`; Kubernetes base `e3f8710c`. Goal: one plugin-neutral editing surface, first consumed by the real Pods page.

2026-12-03: Opened the native reference app. Traced decisions C2, MNR-E1–E5 and the mock's chapter 12 ET1–ET10. These are requirements, not verification results.

## Requirements and ownership

| Owner | Contract | Observable acceptance |
|---|---|---|
| Kit | Trimmed Monaco behind an engine-independent public API. No arbitrary Monaco options, editor instance, plugin ID, or cluster calls. | Another plugin can open a read-only JSON document or compare two strings without importing Kubernetes or Monaco. |
| Kit | Schema-aware YAML/JSON. Local completion, hover, field descriptions, validation and exact-document diagnostics. No automatic external schema downloads. | A known enum completes; invalid types are marked; unrelated documents do not acquire the schema. Untrusted descriptions cannot execute commands. |
| Kit | One 40px command lane; 28px icon buttons; accessible names, focus tooltips, keyboard reachability. Container-aware overflow. No repeated resource identity. | Find, Symbols, applicable change navigation, and More work at full width and in the narrow inspector. Read-only documents do not expose Replace. |
| Kit | More contains supported go-to-line, folding, wrapping and editor commands. Wrap affects both diff panes. Format is not a synonym for YAML mode. | No enabled dead actions. Do not advertise a formatter or permanent outline tree. Editor widgets consume Escape before their parent. |
| Consumer and kit | YAML first. Review compares a named baseline to the draft. Optional form, sheet, or recovery commands require actual backing capabilities. | Switching review and source preserves draft, Undo, selection, and scroll. One authority for the mutation, never one button per surface. |
| Plugin | Own resource identity, schema request, baseline version, permission, operation errors, conflict handling and acknowledgment. Local diagnostics are not API-server admission. | A watch refresh cannot overwrite a dirty draft. A late reply cannot change a different Pod. Never retry a rejected update by dropping its resourceVersion. |
| Host and kit | No Monaco in initial dependency closure, no startup workers, no CDN/blob workers. Start only the required language services. | Inspect production module graph and network/worker traces before and after first editor mount. |
| Schema owner | No schema calls on list navigation. Coalesce simultaneous registrations. Release exact owner on unmount. | Count calls for list, first editor, second editor, close and reopen. Ensure closed owners leave no associations. |
| Model owner | One live model per URI, detach before disposal. No per-keystroke editor recreation, theme rebuilding or full schema re-registration. | Forty open/close cycles leave zero models. Check undo after source/review toggles. |

References: `docs/ui-next/optimisations.md` §6 and MNR-E1–E5; `docs/ui-next/decisions.md` C2; design lab `frontend/mock/research/int-ui/12-workspace-components.md` ET1–ET10 and `k8s-editor-toolbar-research.md`. Comparison dimensions: 1440×900, 1280×800, and approximately 730px editor width. Record both code viewport and command target geometry.

## Dev tools

`omniview-dev workspace init` and `workspace create` created isolated worktrees and state. Native mock launched with macOS `open`. Use targeted unit tests, a real host surface and a bounded two-CPU performance run; distinguish measured, source-confirmed and unverified behavior.

## Scope decision and kit evidence

2026-12-03: The owner selected local drafts and diff only. No Save, mutation capability, server dry-run, or admission claim. A new live write would require a separate acquisition-bound authority contract.

The [mock catalog](rich-editor-mock-catalog.md) separates working controls from decorative settings and simulated cluster behavior. It records source paths for each feature.

Kit revision `1c691f5089`: Chromium and WebKit each completed 40 open/close cycles with zero remaining models. Reopening did not restore discarded edits through Redo. A 291,700-byte YAML document required 80 full-text reads for 80 edits. This measures buffer access, not end-to-end typing latency. The production entry contained no editor modules; the eager-import negative control failed as intended. Native WKWebView was not exercised in these measurements.

## Final integrated verification

2026-12-03: Verified host `860a5a5031` with Kubernetes `1d0edce45a` in the dedicated `rich-editor-preview` workspace. Real browser-mode host, installed Kubernetes plugin, `kind-kind` connection, live CoreDNS Pod. No cluster mutations. A real launch caught a missing audit-gateway classification; the fixed policy denies audit-gateway access to the new owner-bound method.

| Final browser run | Chromium, 1440×900 | WebKit, 1280×800 |
|---|---:|---:|
| Editor asset requests / workers on Overview | 0 / 0 | 0 / 0 |
| Editor click to rendered source and enabled Find | 1,323 ms | 1,380 ms |
| Diff height, panel closed → open | 605 → 335 px | 505 → 280 px |
| Toolbar height / Find target height | 40 / 28 px | 40 / 28 px |

Each timing is a single development-server observation, not a production latency distribution. Host load averages: 8.17, 10.16, 9.80. Both engines flagged the two deliberately mistyped Pod fields, offered `containers` under `spec`, navigated a diff hunk, and retained the draft when returning from Overview. Fresh navigation loaded no editor worker. The kit's separate lifecycle probe covered model disposal; it did not measure long-session heap growth.

Astra reviews covered owner-bound schema access, lossless YAML, cross-document isolation, clean-baseline undo history, and dirty navigation. Sol corrections were checked with native schema/audit tests, generated binding parity, runtime and kit API checks, focused Pod tests, builds, lint and typechecks. The final icon pass also exercised keyboard focus and tooltip access. No full suite or native application-window proof was run. Drafts are local and volatile: closing the window, quitting, or reloading the plugin can discard them.

## Folded workload editor: native hover regression

On the live `default/web-server-pod`, fold `metadata.managedFields` and hover `spec.containers[].ports`. Browser automation at 1440×900 missed the scrollbar jump in ordinary overlay-scrollbar mode. An isolated macOS WKWebView on the same browser host captured four 12–18 ms pulses of the editor's thumb from 113 to 106 px and back. The schema worker answered in 0–1 ms. No watch event coincided with those hovers.

Monaco's temporarily wide measurement widget overflowed the detail panel horizontally. A classic horizontal scrollbar took 17 px from the editor's height. Its vertical thumb shortened in response. An isolated native WKWebView fixture used trusted mouse events and checked frames from composition through dismissal:

| Widget configuration | Frames with resize | ResizeObserver loop errors |
|---|---:|---:|
| Original | 89 / 253 | 3 |
| Hover fade removed only | 95 / 254 | 3 |
| Fixed-position overflow widgets | 0 / 253 | 0 |

The tooltip remained visible beyond the panel edge under fixed positioning. Its own vertical scrollbar stayed hidden. These are native WKWebView measurements, not measurements inside the user's Wails window.

The plugin now uses the Workloads registry and the detail-page factory to expose local draft and review without per-kind editor registration. The seven supported routes are Pods, Deployments, StatefulSets, DaemonSets, ReplicaSets, Jobs, and CronJobs. Four non-Pod kinds had live objects for end-to-end draft and diff checks; Job and CronJob were empty and were exercised by route tests. Non-workload pages do not request a schema or mount an editor.
