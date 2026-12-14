# Native list-selection probe

Run on a logged-in Mac with Xcode command-line tools, a display that fits a 1440 × 900 window, and the pinned Node dependencies installed in both host and Kubernetes UI checkouts. From a host checkout with this fixture:

```sh
node bench/table/selection-native/run.mjs \
  --host ../ui-next-selection-bench-before \
  --plugin ../kubernetes-selection-bench-before --label before
node bench/table/selection-native/run.mjs \
  --host . --plugin ../kubernetes-list-selection --label after --header
```

Use a fresh label for each capture. `--trials` defaults to 2 and `--repeats` to 24. The runner builds only the kit and this probe in temporary storage, then serves the static bundle on an ephemeral loopback port. It removes the builds after the run and keeps the JSON receipts. It opens a separate, nonactivating AppKit panel with a real `WKWebView` and nonpersistent storage. It does not connect to a cluster or use an existing Omniview window, profile, or preview.

## What runs

- Production React, React Compiler, `PluginHost`, `ListPage`, and the built kit. The Kubernetes Pods list definition, cells, data hook, row transforms, and deletion resolver run from the selected plugin checkout’s source. This is not the packaged SystemJS plugin or the native backend.
- 5,025 deterministic Pod snapshots, expanded from the recorded kube-apiserver objects in `../corpus/pods-table.golden.json`. Entries already marked for deletion are excluded. The fixture supplies new names, namespaces, keys, UIDs and resource revisions. It converts objects with the runtime's `jsonToValue`, registers live collection witnesses with its `CollectionRootSource`, and feeds the resulting records to the plugin through a fixture at the read-hook boundary. Catalog, readiness, and delivery are synthetic.
- Scroll to the real last virtual row and verify its checkbox, total rows, and mounted DOM. Record the first tail select on a fresh mounted list, then repeat select/deselect and toolbar clear. Every sixth pair, publish two changed records while selection is held: the selected tail and one offscreen row, with stable identities and no other objects replaced. Pulses are at least 120 ms apart. Assert the visible tail's new restart count and unchanged selection. This is a controlled sparse update, not a cluster arrival trace.
- Open and cancel the real host Delete confirmation for the tail Pod. Never confirm. The request must name the selected Pod. This gives the target counter a positive control without causing a mutation.
- On versions that expose a header checkbox, mount a fresh list at the same tail position. Record its first Select all, then repeat Select all and Clear all with more two-record pulses while all rows are selected. Check the real header's checked state, toolbar count, and tail state. The pinned baseline has no header checkbox; header timings have no baseline counterpart.

## Reading a receipt

The default output is `bench/table/results/selection-native/<label>/`. `trial-N.json` holds each sample, idle intervals and frame work, pulse indices/revisions, table/viewport facts, and aggregate resolver counters. `summary.json` holds nearest-rank p50/p95/max with sample counts, source identities and digests, and build asset hashes. The checkout identities are their `HEAD`s; source and asset hashes also identify dirty candidate inputs. `--out` can put receipts elsewhere.

- `dispatchMs`: wall time for the actual DOM checkbox or button dispatch (or fixture publish), from inside an animation callback. Input is `.click()`, not an OS-delivered click. It omits native input transit and wait until the first rAF.
- `wallMs`: dispatch through the first post-render task at which the expected DOM state is observed. `extraFrames` records if that took more than the action frame.
- `frameWorkMs`: action-frame callback entry through a posted `MessageChannel` task, as in the table harness. This is a main-thread rendering-work proxy, not the time between rAF frames. It includes script, style/layout and post-task scheduling delay; it does not isolate CPU time or certify paint/compositor presentation. Idle frame-work values show the marker's noise floor.
- `target` and `validTarget`: actual calls to the Kubernetes record resolver (`record`, from which the host derives a row's selection identity and Delete target) and returns of a record, respectively. The wrapper retains the original resolver and its identity across renders. `rowKey` counts calls through the plugin definition, including table work; it is not a count of all iteration.
- `domRows` counts mounted data rows only, excluding the header and virtual spacers. Each sample records scroll offset, viewport and toolbar height, and whether the tail intersects the viewport. The trial requires a stable scroll offset and mounted tail. The tail-click phase must also stay bottom-pinned; header controls can change the viewport height.

Cold means first selection on that list, not cold OS, WebKit, or module cache. Keep cold observations separate from pooled warm percentiles. Warm samples within one trial are not independent; do not treat the result as a statistical guarantee. Compare worktree receipts on the same machine. This does not cover IPC, watch coalescing, network start-up, trusted input delivery, paint, or M1-class acceptance.
