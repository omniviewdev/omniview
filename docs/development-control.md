# Development control

The local control service exists only in a host built with the explicit `devcontrol` Go build tag. Normal/release builds contain the client and an inert `Start` returning `ErrDisabled`, but no listener, dispatcher, provider adapter, or native host bridge. Build through the repository Taskfile; binding generation remains `task bindings` only.

## Application diagnostics

Application diagnostics is separate from development control and runs in normal desktop builds too. It owns only the selected profile's private `runtime/diagnostics/` discovery and generation-token files; it never updates control discovery. Agents should use the native-free CLI, which verifies private permissions, selected profile/source, live process start identity, and authenticated endpoint identity. Never copy credentials into flags, URLs, logs, or reports. Saved captures are stored separately, under the selected profile's state root at `diagnostics/captures/`; removing `runtime/diagnostics/` does not delete them. Use `omniview-dev diagnostics delete CAPTURE_ID` (or the Delete action in Developer Tools → Performance) to remove a finished capture and free its slot; at most 20 are kept.

```bash
omniview-dev diagnostics describe --workspace my-workspace
omniview-dev diagnostics snapshot --workspace my-workspace --json
omniview-dev diagnostics capture --workspace my-workspace --duration 60s --name baseline --workload idle
# Keep result.id; captures persist across host restarts and build changes.
omniview-dev diagnostics compare BASELINE_ID CANDIDATE_ID --workspace my-workspace --json
omniview-dev diagnostics snapshot --channel stable --json
```

All commands return JSON envelopes (`schemaVersion`, `result`), or a safe `error` envelope. Capture starts a bounded server-side job, waits with a deadline, and handles SIGINT/SIGTERM with bounded server-side cancellation. Only `complete` exits successfully; error, canceled, interrupted, reset, or incomplete captures exit nonzero and retain safe capture ID/status in `result`. Polling errors retain their original classification; `result.cancellation` reports cancellation confirmation separately. Completed captures retain original build/config identity; comparison reports incompatible or incomplete measurements instead of treating unrelated process counters as deltas.

The authenticated API exposes `GET /diagnostics/v1/identity`, `/catalog`, `/snapshot`, `/history`, `/captures`, `/captures/{id}`, `/compare?baseline=ID&candidate=ID`, and `GET /metrics`. All abbreviated diagnostics paths use the `/diagnostics/v1` prefix. Start jobs with `POST /diagnostics/v1/captures` and JSON `{"name":"baseline","durationSeconds":60,"workload":"idle"}`; fetch and cancel HTTP captures by safe ID with `GET` or `DELETE /diagnostics/v1/captures/{id}`. Every request needs exactly one private bearer capability. JSON APIs also require `X-Diagnostics-Generation`; `/metrics` supports standard Prometheus bearer-only scraping because the capability is already generation-specific. The client disables redirects/proxies and bounds response reads. The server rejects browser Origin, proxy forwarding, wrong Host/peer, stale generations, oversized bodies, unknown fields, and extra JSON values. Safe API errors expose bounded code/message pairs, never filesystem errors. Compare query parameters and CLI compare arguments accept exact IDs or unique persisted names (URL-encode names in query parameters); ambiguous names fail explicitly. The HTTP capture-ID path does not accept arbitrary names. The IDE uses its Wails service, not this HTTP capability.

Polling responses stay metadata-only: `/captures` (`ListCaptures`) returns `CaptureSummary` records with `sampleCount`, never `samples`; `/catalog` returns instrument descriptors without `points`. Fetch a full capture and its bounded samples only through `/captures/{id}` (`GetCapture`).

Local collection stays at two seconds. Remote OTLP forwarding retains the prior 60-second default or positive `OTEL_METRIC_EXPORT_INTERVAL` in milliseconds; the first enabled sample may ship immediately. One owned pending cumulative snapshot coalesces intermediate local updates. Explicit flush/shutdown sends the latest pending snapshot before flushing within the caller deadline. `Identity.configScope` covers telemetry toggles, this remote cadence, and local collection bounds—not full application settings or a workload fingerprint.

RPC call histograms aggregate across private method/peer dimensions using compatible buckets and cumulative start times; only finite protocol/status labels remain. Ambiguous gauges and incompatible histogram families are rejected, not summed. Current collection completeness recovers after a valid batch; lifetime loss/error/gap counters remain cumulative, while capture coverage uses its sample window and retains any incomplete sample in that window. This guarantee covers local diagnostics only: when OTLP export is enabled, the configured collector receives the original attributes, including `rpc.method`.

Host lifecycle calls `diagnostics.StartHTTP(ctx, service, diagnostics.HTTPOptions{RuntimeDirectory: profile.RuntimeRoot, WorkspaceID: profile.Descriptor.WorkspaceID, StateRoot: profile.Descriptor.StateRoot, Source: selectedHostSource})` after profile ownership. Close the returned server before closing the collection service.

## Host integration

The integration owner starts the service after profile ownership, plugin manager, settings providers, and managed devserver configuration are established. A build-tagged host integration file imports `internal/devcontrol/host`; ordinary production files must not import that package.

```go
adapters := host.New(pluginManager, devServerManager, settingsService,
    inspectCurrentDescriptor)
control, err := devcontrol.Start(ctx, devcontrol.Config{
    Descriptor: descriptor, // development identity + captured A06 host process
    Discovery: discoveryStore,
    Adapters: adapters,
})
```

`inspectCurrentDescriptor(context.Context) (devcontract.InstanceDescriptor, error)` must return the current safe host observation, not manufacture readiness from a PID or build completion. `control.Endpoint()` is the full authenticated endpoint URL. `control.Refresh(ctx, descriptor)` publishes changed endpoints/readiness without changing the captured workspace, instance, generation, process identity, or token. Call `control.Close(ctx)` before shutting down injected managers. Close stops accepting mutations, closes HTTP, cancels host-lifetime waits, waits for accepted manager calls within its deadline, and removes only this generation's private discovery. A returned shutdown deadline error means a non-context-aware manager call may still be finishing; do not pretend that mutation was cancelled.

The bridge consumes existing noninteractive plugin manager installation/uninstallation/link APIs. `StopDevPlugin` is the canonical stop boundary: it stops managed processes and backend/controllers while retaining installed metadata and source binding. Start/restart use managed start, canonical reload, and the producer's actual generation-specific `WaitReady`. Rebuild uses `RebuildPluginGeneration`, not a fire-and-forget trigger.

When the host has both a resolved workspace and its validated process-supervisor capability, the outer workspace supervisor owns initial selected-source linking, including warm restarts. Plugin-manager initialization retains persisted development bindings as stopped inventory without loading cached development binaries or starting a second install/watch lifecycle; the supervisor then links each selected source through `plugin.dev.link` and waits for actual capability-aware readiness. Installed non-development plugins still restore during initialization. A configured workspace without that supervisor capability, and legacy non-workspace development, retain their existing initialization-owned startup.

## Authentication and target identity

The listener binds only IPv4 `127.0.0.1` on an OS-assigned port. Every read and mutation requires the per-generation random bearer token. A06 stores that token separately in a private file; discovery contains only its path. No token is included in ordinary inspect, errors, logs, or descriptor JSON.

The service checks the direct loopback peer, exact `127.0.0.1:port` Host, and bearer authorization before decoding a request. All `Origin` headers are rejected, including same-origin and `null`; this is deliberately a non-browser client endpoint with no CORS policy or browser trust exception. Redirects and proxies are disabled in the client. Workspace UUID and host generation must match before operation dispatch. There is no anonymous health shortcut.

The canonical CLI also resolves the selected manifest's `omniview` repository and requires discovery's captured host source to match that canonical path before reading the control token. Reusing a running UUID in a different selected host worktree is a target conflict, not permission to control the original host. Authenticated inspection must still match the captured process, profile, UUID, generation and endpoint.

## Wire protocol

Send `POST /v1/control` with a `devcontract.Request` v1 envelope. Unknown envelope/parameter fields, extra JSON values, null parameter objects, unsupported operations, and mismatched targets are rejected. Request bodies are limited to 1 MiB, IDs to 128 bytes, and encoded results to 2 MiB. A response always includes protocol version, request ID when safely decoded, workspace ID, generation, and status.

| Operation | Parameters |
| --- | --- |
| `instance.inspect`, `plugin.list` | `{}` |
| `plugin.get`, `plugin.uninstall` | `{"id":"plugin-id"}` |
| `plugin.install-archive`, `plugin.dev.link` | `{"path":"/absolute/source-or-archive"}` |
| `plugin.install-version` | `{"id":"plugin-id","version":"version"}` |
| `plugin.dev.unlink`, `plugin.dev.start`, `plugin.dev.stop`, `plugin.dev.restart`, `plugin.dev.status` | `{"id":"plugin-id"}` |
| `plugin.dev.rebuild` | `{"id":"plugin-id","generation":"managed-plugin-generation"}` |
| `plugin.dev.logs` | `{"id":"plugin-id","cursor":0,"limit":100,"includeOutput":false}` |
| `plugin.dev.dependencies` | `{"id":"plugin-id","generation":"managed-plugin-generation","enabled":false}` |
| `settings.schema` | `{"scope":"host"}` or `{"scope":"plugin","pluginID":"plugin-id"}` |
| `settings.get` | same scope, optional `id`; omission returns all safe values |
| `settings.set` | scope plus `id` and JSON `value` |
| `settings.bulk` | scope plus `values` object keyed by setting ID |
| `operation.get` | `{"operationID":"id","includeOutput":false}` |
| `operation.wait` | `{"operationID":"id","timeoutMS":30000}` |

The envelope generation targets the host; rebuild and dependency-watch parameter generations target the managed plugin. Obtain the latter from dev status. `plugin.dev.dependencies` requires an explicit `enabled` boolean and invokes the canonical generation-checked backend watcher, so the workspace supervisor can transfer dependency-invalidation ownership without a second watcher or a no-op acknowledgment. Wait for the returned operation to succeed before claiming ownership; stale/stopped instances fail. Installed plugin operations target the manager's installed records, never marketplace publisher listings. Archive inputs remain caller-owned. There is no arbitrary filesystem-read, shell, Go-method, bound-method, or cancellation endpoint.

Mutations return `accepted` and an operation ID, then progress through `running` to `succeeded`, `failed`, or host-shutdown `cancelled`. Completion means the underlying manager/provider returned, and development startup/rebuild/link also completed actual capability-aware readiness. Wait accepts 1–30000 milliseconds, with omitted/zero selecting 30000; a wait timeout returns the current operation status and timeout error without cancelling the mutation. A terminal `failed` or `cancelled` result carrying a timeout error is returned immediately, not retried as a pending long poll. Operations use the host lifetime, not the HTTP request lifetime. At most 1024 operations are retained; completed operations may be evicted when capacity is required, while active operations are never evicted.

The native-free `NewClient(endpoint, token, workspaceID, generation)` client provides `Call`, bounded `Wait`, and `Close` for idle connection cleanup. It checks response identity/request correlation and reconstructs local exit codes omitted from JSON. Interrupted waits preserve the operation ID/current known status. Exit codes are success 0, usage 2, missing target 3, conflict 4, runtime/dependency failure 5, unauthorized 6, and timeout 7.

## Transactional plugin inventory

An accepted operation is not a committed installation change. Archive inputs remain caller-owned, and a failed uninstall retains non-running inventory and its recovery evidence rather than announcing success.

Before uninstall unloads or moves an installation, the manager durably records its original metadata/source binding and profile, plugins-directory, staging-directory and installation identities in a private profile-local recovery marker. Pre-disposal rollback uses an atomic directory-only no-replace rename: a replacement at the canonical plugin path is never overwritten or adopted. Startup excludes unresolved recovery paths from migration/loading; installation, managed-source selection and loading refuse pending or malformed recovery proof. Retry through the canonical manager operation; do not delete the marker/stage or edit the installed-state JSON to force a retry.

Recursive disposal begins only after a cleanup-started phase is published through the validated existing marker file descriptor and synced. A failed publication prevents deletion. Once disposal intent has been attempted, incomplete artifacts remain Failed/staged rather than being rolled back as a complete installation. Persisted disposal intent survives restart: retry may clean only the owned stage and refuses every canonical entry, even one with the original inode identity.

Credential-class state kept outside the plugin directory is erased as the last step of the recovery path: after the directory and its staging are disposed of and the inventory is persisted, and before the recovery marker is removed, so disposal is irrevocable by then and a rolled-back uninstall erases nothing. The manager releases the plugin's cached state roots and calls each controller's `OnPluginUninstalled`. The settings controller erases the plugin's `Sensitive`/`Password` setting values and every stored value its last known schema does not declare, and keeps the plugin's other values; the last known schema is the one the running host learned from the plugin, else the one remembered from its last start, and a plugin with neither has every value erased. The resource controller releases its authority resolver and the store root it holds. An erase that fails, or a process that dies first, leaves the marker: the uninstall is incomplete (the plugin stays `Failed`, the ID cannot be installed again, and no inventory change is published), and the host finishes the uninstall without anyone asking: at its next start, before any plugin loads, the recovery pass retries the erase for every marker whose disposal had begun (best effort, within a 30 second budget for the whole pass), removes the marker and leaves no plugin record on success, and otherwise leaves the plugin `Failed` with the class of the cause as its last error, to be retried at the next start and by uninstalling the plugin again. Unlinking a development plugin uses the same transaction and the same erase.

After the controllers, the manager calls the observers registered with it, in the order they were added, each with the context of the attempt: the uninstall's own or, at the start of the host, one that ends with the time budget of the pass. The application registers the credential store's. It takes the store from the one it opened at the start while that one can be used (empty or ready), and otherwise opens one for the attempt, so that a key put back or a custody unlocked since the start is seen. It erases the plugin's records and completes only when the store answers that it did: any error, whatever its class, keeps the uninstall incomplete and retried, as above. That holds for a store that could not be had for the attempt (it could not be opened), for one whose key custody is locked or did not answer, and for a ready store whose erase failed. An ID that the store cannot name (more than 128 bytes) owns no record, and there is nothing to erase. A store that this installation cannot leave without a person's action (the key is missing, the file is damaged or was keyed by another kind of custody, its format version is not supported, or the build has no key custody and a store file exists) does not hold the uninstall: it completes and a fixed reason is logged, and the plugin's records stay in the store file as ciphertext that this host cannot open, until the store is reset. Holding the uninstall instead would keep the plugin's ID from ever being installed again. Known limit: ownership is by plugin ID, so the same ID installed again owns those records once the store can be read. Closing that takes a durable list of the erasures that are owed, applied when the store next opens ready. It is a change of its own, and it has to come before anything in a production host writes a record.

Archive replacement validates the candidate against the same profile/SDK artifact policy before stopping the original. The original complete installation and record/source binding remain in a private same-filesystem backup while the candidate loads and persists. Precommit failure restores that original runtime and durable inventory, or removes a failed fresh installation. A foreign canonical replacement is never overwritten: incomplete rollback retains the owned backup/recovery evidence and refuses automatic adoption. Unrelated plugin state writes continue to publish the original record until this plugin's commit boundary.

Logical archive commit requires both the new durable inventory and a synced committed marker. Only then may old-backup disposal begin. A subsequent maintenance failure keeps the committed candidate and private proof; it does not restore a partially deleted original. Control returns `committed_cleanup_pending` with exit5 and safe `committed: true` / `recoveryRequired: true` details, rather than suggesting the old version is still installed. Raw backup paths and causes remain local diagnostics. Ambiguous ownership or commit proof requires recovery, not an assumed rollback.

If inventory was written but marker publication/sync could not be confirmed, `commit_uncertain` returns exit5 with `commitUncertain: true` / `recoveryRequired: true`, never `committed: true`. Both installations and ownership proof remain for recovery; neither rollback nor committed module/inventory notifications are invented.

Durable installation commit and successful durable uninstall emit the payload-free `plugin/inventory_changed` event exactly once. This is an inventory invalidation fact, not an operation-success signal: a committed installation still invalidates the open UI if later backup cleanup fails. Rejected or rolled-back changes emit none. The frontend invalidates the plugin-query prefix, including navigation/settings consumers, without a window reload. `plugin/init_complete` remains an initialization event; unrelated settings changes are not an inventory refresh mechanism.

Inventory invalidation belongs to the always-mounted read-only startup provider, not the optional plugin-management screen. Install/update completion refreshes module selection from current backend metadata and the actual ready dev-server port; clearing the previous loader uses its previous mode. A committed artifact waits for any in-flight import, including queued startup batches through publication, before replacing it. Failed imports retain their attempted loader mode so a corrected archive evicts the failed installed module rather than reusing it. Explicit unload/force-reset invalidates pending refreshes as well as queued imports. Switching between installed archives and development sources must not keep fetching a retired Vite port.

The startup inventory also invalidates on managed-source `plugin/dev_install_complete`. A successful early list can be partial while another managed plugin publishes, even when both Vite servers already report ready; stopping initial query polling must not hide that later source from navigation.

Runtime plugin context can request metadata before a managed source publishes its host record. An unavailable context reconciles on `plugin/init_complete`, matching `plugin/dev_install_complete`, or committed inventory invalidation, fetching settings again as well. Request generations discard superseded successes/errors and responses after plugin changes or unmount. Already-loaded metadata is not refreshed by precommit readiness. Initial `Running` is not a reliable publication notification in the current loader, and these subscriptions do not replay events lost during a browser transport disconnect.

## Settings and output safety

Host settings use the actual SDK provider schema and write methods. JSON values are decoded to the declared scalar type before provider validation (for example an integer is an `int`, not a `float64` or `json.Number`). Provider validation, hooks, and persistence remain authoritative; control has no separate settings store.

The single core category-change callback owns persistence, telemetry side effects and value-free `settings/changed` invalidation. Open runtime settings state and category queries refetch backend values after CLI changes; no window reload is required and setting values are not broadcast or logged by the settings context. Instance-local event transports do not update a sibling profile.

Plugin settings reads use A05's `RedactedPluginSettings` via the injected native bridge. Unknown persisted fallback metadata is not evidence of a public value. Sensitive/unknown values, defaults, options, and file-selection defaults remain hidden. The API has no secret reveal mode. Raw provider/build errors and details are not echoed; only bounded safe codes, fixed messages, and nonsecret categories are returned.

Log reads are bounded to at most 500 entries (default 100) from the producer's existing 5000-entry ring. The cursor is an offset into the current snapshot, **not** a stable streaming sequence; ring rollover can change positions. `nextCursor` advances within that snapshot and `truncated` reports remaining entries or clipped message text.

By default logs expose actual timestamps/source/level but hide unstructured message text, which has no authoritative secret classification. A deliberate `includeOutput: true` request returns actual message text, clipped to 2048 bytes per entry and the overall result limit. The CLI exposes this only as `--unsafe-output` and warns on stderr. **Arbitrary plugin/build output may contain secrets**; opt-in output is not claimed secret-safe and is never copied to server telemetry or diagnostics by control itself.

Failed accepted operations retain up to 8192 bytes of their error chain in the host generation's bounded operation store, independent of installed plugin inventory. Traversal visits at most 16 error nodes and 16 levels, prioritizes underlying causes over repeated wrapper text, and shares the byte budget among distinct messages, truncating on UTF-8 boundaries. Default responses hide all unstructured diagnostic text and return a nonsecret operation correlation and retrieval command. Use `omniview-dev operation get ID --workspace WORKSPACE --unsafe-output` only when raw output is needed: it may contain credentials, private paths, or arbitrary compiler/plugin text. The CLI's emitted command selects the original absolute workspace manifest, even when run from another directory. Direct API responses select the original workspace UUID; add `--root COLLECTION` outside its registered collection, or replace `--workspace UUID` with the original absolute manifest path. Retrieval still requires the authenticated workspace and generation; unsafe reads do not change later default reads. Diagnostics expire with host shutdown or completed-operation eviction, so retrieve them before restarting the host. This is not a persistent crash archive.

Archive replacement transfers retained data/store directory capabilities by rename, including rollback. Durable installation success does not prove resource catalog, query, connection, or cold-start provider health. Development unlink removes the installed binding and copied artifacts while preserving source. A later supervisor launch may intentionally relink plugins still selected in the workspace manifest.

## Verification boundary

Authored regressions include a real HTTP client changing a typed SDK-provider setting with hooks and bbolt persistence; invalid validation preserving stored values; denied token/target/Host/origin/peer requests before provider effects; authenticated reads; wait timeout/interruption preserving eventual completion; private discovery publication and generation-owned cleanup; and disabled-build refusal to listen. These tests must be run by the integration owner along with the actual native host/client smoke test. Source authoring alone is not evidence that a host was launched or that checks passed.
