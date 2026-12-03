# Resource list filtering — design and first slice

Goal: give Pods one filter row that other resource lists can use. This record distinguishes the design studies, the paired host/plugin implementation, and verification.

Managed workspace: `../worktrees/resource-filter-design-collection/workspaces/resource-filter-design/` relative to the owner's host checkout. Host worktree: `omniview/`; plugin: `kubernetes/`; SDK: `plugin-sdk/`; previous UI library: `ui/`. Workspace branch: `feature/resource-filter-design-77822165`.

- 2026-12-02 — Created the source-only workspace. Host source: `origin/main`; Kubernetes source: `origin/feature/ui-next`; SDK source: `v0.28.0`. Traced the wrap to the kit's capped search lane and the independent quick-filter and toolbar slots. Next: compare real contracts and IDE interaction patterns.
- 2026-12-02 — Traced both previous IDE paths (host resource browser and Kubernetes table), the current list seam, and the separate finite query, live acquisition and CEL authoring paths. Sol researched these and the vendor references. The Pods Node facet exists; the adapter drops it.
- 2026-12-02 — Wrote the [proposal](../slices/resource-list-filtering.md) and [static state studies](../slices/resource-filter-studies.html) against kit tokens. Submitted the interaction and contract designs for independent Astra review. No package or application source changed.
- 2026-12-02 — Incorporated both Astra reviews. The design now separates reply receipt, scope coverage, row coverage and access; fences late option scans; blocks incompatible tab restores in either direction; and requires eligible, current action targets. The split study keeps namespace visible and reanchors the open picker.
- 2026-12-02 — Verified the static studies in WebKit and Chromium at viewport widths 1440, 1280, 360 and 320 px. All three list bars stayed 28 px high; controls and popup stayed inside the pane. This is design evidence, not a live Pods test or a performance measurement. Design ready for owner review; no application build, PR or cluster changes.
- 2026-12-02 — Owner approved the paired first slice and local workspace commits, with no push or release. Implementation covers literal search, grouped State and exact Node, including the kit row, host admission, local matching, source evidence, migration and live Pods checks. Later filter kinds, bulk selection and CEL are not part of this slice.

## Paired implementation and evidence

Tested host `8066cefc86` with Kubernetes `f011de98ae`. The plugin's checked-in contract, kit and runtime come from host `2becb76f68`. The subsequent host change restores the virtual table's scroll position; it does not change the vendored inputs. No release or remote branch was created.

- The real Pods page passed **332 checks** across Chromium and WebKit at 1440×900 and 1280×800. Both engines also kept an open State picker usable in a **320 px** pane. The row stayed **28 px** high.
- The installed plugin agreed with `kubectl` on scoped rows and all four State buckets. The live watch followed a Pod created and deleted during the test. Search, field discovery and Node selection made **zero** extra resource requests; explicit Refresh triggered the same request observer.
- Keyboard selection, command-palette entry, Back, scroll restoration and narrow-pane reanchoring were exercised against the production UI. Axe reported no serious or critical findings in seven states per engine and viewport, including the open picker. This was not a manual screen-reader audit.
- The original host refused the actual new Pods bundle with a named `pages.pods.kind` contract error. Host, runtime and plugin tests cover legacy search migration, incompatible rollback, lost authority, replay while hidden, and retired action targets. A native macOS `WKWebView` served from `wails://localhost` computed the standard SHA-256 empty-input test vector. An origin with no usable digest cannot restore a readable filter context.
- The focused tests, TypeScript checks, changed-source lint, API reports, sealed bundle check and Linux plugin packaging passed. The legacy layout probe and the `healthy` and `kept` seam phases passed in both engines. The full `pages` seam has a pre-existing palette oracle mismatch: it omits Accessible Scrollback, Show extension slots and Extensions. Those commands already exist on the host baseline; this work does not change that oracle.

**Sparse update measurement.** Chromium in a two-CPU container; 5,000 synthetic Pods, one changed record per publication, four warm-ups and 32 measured publications. Both implementations use their actual Pod adapters. Times below include projection, sort and filtering, not React rendering or backend acquisition.

| Closed-picker state | Prior field reads/update | New field reads/update | Prior p95 | New p95 |
|---|---:|---:|---:|---:|
| Idle | 20,000 | 0 | 5.2 ms | 2.8 ms |
| Literal text + State | 25,000 | 5,000 | 2.2 ms | 2.4 ms |

Idle work fell. Active filtering read fewer fields; this sample did **not** improve its p95. The workspace's `resource-filter-proof/` directory holds screenshots, the real-page results and the benchmark source and output.

## Metadata and multi-field editing

The prior row capped named fields at two, and opening a field unmounted its predecessor. The new row keeps Filter stationary and puts pinned fields to its right. The panel keeps multiple editors open, side by side on desktop. Per-tab pin changes do not change the query. Pods exposes label keys and exact values, including the empty string. Annotations expose **Present** and **Missing** only; even last-applied configuration has no value editor.

The native `resource-filter-design` workspace used the live `kind-kind` connection. `tier=control-plane` plus `kubernetes.io/config.mirror` present matched the same four of 30 Pods as `kubectl`. Both operator controls were visible and clickable at once. Applying the conditions moved neither the toolbar buttons nor the panel origin. The native screenshot and geometry are in `resource-filter-proof/metadata/` in the workspace.

On 1,200 representative rows, idle filtering made no metadata projections. Opening annotation keys visited the maps but made zero value reads. Requesting values for one label read that label, not annotation keys or values. This is a work-count measurement, not a rendering latency guarantee. No server query, additional watch or CEL service was added.

The production page passed 384 checks across Chromium and WebKit at 1440×900 and 1280×800. Checks included real clicks on option counts, independent keys, stable geometry, and zero acquisition requests during edits. All three scoped cluster parity checks passed. The plugin was packaged against host `744b807a73`; the subsequent host-only dialog focus correction does not change that public contract.

In both engines, a throwaway Pod entered and left the list as its label changed and its annotation was removed. An exact empty label could be selected before any Pod reported it. An empty annotation still counted as present; its large last-applied sibling never became a value control or suggestion. At a 320 px pane width the row stayed 28 px tall, and the open panel fit inside the pane.

One open field gets the full editor width. Two fields sit side by side when each has room for a long metadata key. Narrow panes stack them without closing either field. Selecting a key no longer shrinks the remaining suggestions to two rows. Short lists end at the last option; longer lists scroll.

The native Pods view measured 613 px per editor in a 1,597 px pane, up from 327 px. With the same two filters applied, all five annotation key suggestions fit without scrolling. With no filters applied, 12 of 24 label keys and all 12 annotation keys were visible together.

Metadata suggestions sort by full name, with `zone-2` before `zone-10`. Sorting applies to the first 50 distinct matches; typing narrows the search beyond that set. Selected keys and values stay first in the order they were applied. Matching remains exact and case-sensitive. Annotations offer keys only.

Applied keys sit above the search box. Each key shares one line with its conditions. When the key is too long, hover over its ellipsis to read the full name. A checkmark identifies the active condition; opening **Any of** does not apply it. The value picker and selected values stay below the key. Closing the picker shows each value separately, including values that differ only by case.

The field catalog can give a field or a declared choice a description and a visual. Identity glyphs use kit brand tones; status choices use the same semantic glyphs as table cells. These fields affect presentation only. Search, matching, counts, saved filters and source reads do not depend on them.

The toolbar separates the field name from the selected value or condition. Hover or focus shows a structured preview; opening the field remains the keyboard route to edit it. Each key has its own condition and exact values. If an applied key becomes unavailable, the preview reports only the number of conditions. A section boundary marks every field; opening and applying a field are distinct states.

The preview shows each key and value as its own pill. It does not add quotation marks; quotes that belong to a literal value are retained. In the native `resource-facet-review` workspace, the State card showed Pending and Failed beside their status glyphs, and the Labels card showed `app.kubernetes.io/name` with the values `prometheus` and `grafana`. The kit tests also distinguish an empty operand from the literal words “Empty string”.

## Backend catalog

- **TANGENTIAL to local filters; blocker only for a future server-filtered watch.** `plugin-sdk/pkg/resource/v2/source_phase.go:87–95` rejects native-query updates; `kubernetes/pkg/plugin/resource/native_read.go:87–106` runs a finite label-selector List. Keep the existing admitted collection for Pods filters and hints. Do not downgrade a live view to a finite result.
- **TANGENTIAL to local filters; blocker only for production CEL execution.** `backend/pkg/plugin/resource/query/parse.go:44–87` parses, and `backend/pkg/resourceauthoring/doc.go:1–16` defines completion, not evaluation. The passive observer [receipt](../../roadmap/2026-11-02-ri-p15-observer-acceptance.md) explicitly excludes a bound lease service. No query wire change proposed in this design.

## Dev tools

`omniview-dev workspace init` and `workspace create`, without `--start`. No plugin install, cluster access or launch needed for source and design research.
