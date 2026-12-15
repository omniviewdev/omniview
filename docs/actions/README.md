# Actions

Declare a backend action once. Omniview uses the admitted declaration to offer the action, collect its inputs, ask for approval, and show the outcome. Resource actions and custom agent tools use the same descriptor and schema types, but register and run through different APIs.

These contracts target [Plugin SDK v0.41.0](https://github.com/omniviewdev/plugin-sdk/tree/v0.41.0) and a matching host. SDK and desktop releases are separate. See the [author guide and runnable Kubernetes cordon example](AUTHORING.md), or [migrate an existing plugin](MIGRATING.md).

## Declare the action

Declare an ID unique to the catalog, a label, a scope, and an effect in `pkg/action.Descriptor`. Use `pkg/resource/v2` for resource routing and `ActionRequest`. Choose instance scope for one resource, type scope for a resource type, connection scope for a particular connection, or plugin scope when no connection is needed. Keep custom agent tools in `pkg/v1/tools`.

| Effect | Meaning |
| --- | --- |
| `read` | Inspects without changing the target. A sensitive read can still require approval. |
| `write` | Changes the target, such as cordoning a node. |
| `destructive` | Deletes, evicts, or makes another destructive change. Always supply a confirmation title, message, and button label. |
| `open-ui` | Opens local UI only. It cannot stream or offer cancellation. Starting a remote shell, tunnel, or session is not local UI. |

Give reads and writes different IDs, even when they share a form. `Bulk` applies only to instance actions. `Hidden`, availability, `Idempotent`, `OpenWorld`, and presentation hints do not grant access or waive confirmation. A plugin may suggest a shortcut; the user must accept it before it becomes active. The host checks for reserved shortcuts and conflicts.

### Parameter and result schemas

Action, custom tool, and native-query declarations use a bounded Draft 2020-12 subset. Each declaration has an explicit `object` root. Nested nodes declare one type: `string`, `integer`, `number`, `boolean`, `object`, or `array`. The subset supports descriptions, nested `properties` and `required`, boolean `additionalProperties`, string `enum` and `minLength`, inclusive `minimum` and `maximum`, and a single `items` schema for arrays. Bounds and tagged numeric values retain their exact representations. Validation rejects duplicate keys, references, formats, defaults, and unsupported assertions. It never coerces input.

The SDK and host validate declarations at admission and check inputs, outputs, and progress against their respective declared schemas. An absent schema leaves that data undeclared and unvalidated by the schema validator. For a no-argument tool, declare `{"type":"object","additionalProperties":false}` to accept only `{}`. Schema validation does not make data safe to publish or retain.

## Find and run actions

- **Use the admitted descriptor.** Menus, page headers, the command palette, bulk selection, Problems fixes, and shortcuts use the same action catalog. Opening a menu can reuse a warm catalog. Each request is tied to the selected plugin generation, route, type or instance, and exact descriptor. For an action bound to the displayed record's revision, the form supplies that revision; the user does not type it.
- **Select again after a stale rejection.** The host rejects stale targets and declarations instead of substituting a replacement. On a stale catalog rejection, the next shell discards stale offers and refreshes the affected catalog if it is still in use. Review the current resource and select the action again. Refreshing the catalog never runs the action.
- **Keep dedicated controls where needed.** Automatic next-shell surfaces and extension action offers omit hidden actions, `open-ui` actions, and reads requiring confirmation. Keep local commands for local presentation. If users still need an action that the catalog omits, keep a control on the owning page and use a supported runtime path. Required confirmation still applies.
- **Use the runtime for your shell.** An owning page in the next shell can use the curated `@omniviewdev/runtime/ui/v2` `callAction` for a finite instance or type action on its own backend. It does not start the connection or cache the result. The current shell still uses the resource action and activity hooks from `@omniviewdev/runtime`. The next shell does not accept that entry.
- **Keep contributions declarative.** A contributor cannot import `callAction` to execute backend actions. A menu offer using `{ kind: 'action', id }` in `@omniviewdev/runtime/ui/extensions/v1` refers to the contributor's own plugin-scoped action. The owner supplies placement, not backend target evidence or approval. Keep local commands and dedicated session controls separate.
- **Use the host service for host integrations.** `actions.Service` provides `List`, `ListPinned`, `Get`, `Run`, `Attach`, and `Cancel`. It replaces the old Wails action bindings. The host authenticates the calling window and issues operation IDs; callers cannot supply their own identity. `Attach` and `Cancel` use the owner's stream handle, not an activity ID. The [audit gateway](../development-audit-gateway.md) does not expose this service.
- **Do not repeat discovery at dispatch.** Where negotiated, prepared dispatch sends the admitted descriptor and catalog observation without a second client-side discovery. The SDK server still checks public catalog membership and registration at the exact scope. Otherwise choose the ordinary discovery path before dispatch. Do not fall back after rejection or replay after losing observation.

## Approval and agent access

Omniview asks in a separate, plugin-free native **Action Confirmation** window. There is no pending-approval list, answer method, or shared approval event available to plugin JavaScript. This protects the approval API; it does not sandbox plugins.

**You** identifies a request from an authenticated IDE window, not proof of a click. **External agent** identifies a host-issued MCP session, not a client-supplied name. Approval applies only to that request's targets, inputs, and admitted action. The host rechecks access before running it. A decline, cancellation, closed window, expiry after two minutes including time in the queue, or loss of authority prevents dispatch.

Destructive resource actions, raw resource deletes, and actions that declare confirmation require native approval. Browser/server mode and native builds with the optional Wails MCP inspector cannot approve. If private approval is unavailable, the host denies the request. Do not substitute a plugin dialog. Keep input forms and confirmations for separate controls, such as a privileged session start.

A **fix or rollback** names the check and finding behind the change. Each run needs its own approval, even when an ordinary run of that action does not. If the action supports a dry run, Omniview previews the exact request first. Blockers stop it before the hub asks or starts a run. The question includes the reason and the time and changes of that preview, or indicates that no preview was available. After approval, Omniview previews the request again. A blocker or a change since the question stops the run. Activity privately keeps the second preview's time and bounded, redacted before values for possible rollback. A rollback is a new confirmed run, never automatic.

The window names what a request acts on, and who asks, above its message. A destructive request asks for a phrase to be typed before **Allow** works: the name of the one resource, or the word `delete` for a batch, for a name too long to read whole or with a character that can only be marked, and for a request that names no subject (an agent's). The word is the host's, never a plugin's label. Escape and **Cancel** deny without it, and Enter in the field never approves. Every question starts on **Cancel**, and its **Allow** command does nothing for the first half second. A fix shows its reason in a section called **Why**: the changes first, with a mark that says whether they were previewed, then the check's own sentences, quoted, each long one in a box that scrolls. Every string from a check or a plugin is escaped and drawn as text. A decline is the person's answer and shows no error.

For MCP, the current shell's **Settings → AI Tools** controls access, presets, and overrides; the next shell can show native approval without providing this settings page. Grouped tools can still discover disconnected profiles. Policy may ask for approval before connection startup and again for the resolved operation. Group approval is not approval of the resolved target. Overrides cannot waive destructive or explicit confirmation. MCP offers resource actions only on the unary lane. Hidden actions, `open-ui`, actions without a parameter schema, and actions opted out of agent presentation do not qualify. MCP hints are not authority, and mixed action groups are not advertised as read-only.

An MCP `write` or `destructive` action on one resource requires the exact observed reference, including a nonempty `incarnation` (the UID for Kubernetes). Read the resource first and use the reference from that observation, not just its name. The host checks for valid incarnation evidence in both direct and grouped calls before approving the resolved operation. It does not substitute a replacement with the same name. Reads and type-scoped actions do not have this requirement.

Custom plugin tools always ask for approval. Once admitted, a tool uses its declared execution deadline (600 seconds by default) or the earlier caller deadline, including any MCP relay limit. A local rejection before the tool call is sent is not an unknown execution outcome. After dispatch, losing the reply can mean the tool ran. A timeout does not prove that the tool stopped or that its changes were undone.

Enabling the MCP relay, increasing MCP access, or copying a relay credential or setup containing it requires native approval. Restricting access, turning off the relay, and rotating the credential do not. Revocation invalidates pending approvals and outstanding authority; it does not undo native work already performed. MCP keeps a separate redacted security audit, including for reads.

## Track, stop, and retry work

- **Activity.** Quiet reads are abortable and do not create Activity or Resource history entries, even if they require approval. In the next shell, Kubernetes **Read scale** displays only current and desired replica counts, not the full Scale object. Admitted mutations get an Activity record before dispatch; a record can show denial without execution. A mixed MCP group denied before the operation is resolved can also show a denied attempt. Activity keeps presentation and outcome, not request arguments or business results. Progress updates for a durable run are coalesced in 250 ms windows; terminal outcomes do not wait for that window.
- **Streams.** After native work is established, emit one `ready`, then any `progress` and `affected` events, then a terminal `complete`, `error`, `cancelled`, or `unknown`. Keep typed data and errors and observe the execution context. The default deadline is 600 seconds; the maximum is 21,600 seconds. `stop` asks native work to stop; `detach` ends observation without stopping it. If Kubernetes accepts a rollout restart but the plugin cannot establish or keep the watch, the outcome is **Unknown**. The rollout may still be running.
- **Bulk.** A batch contains at most 50 distinct instances of the same action. Reject a duplicate or an oversized batch; do not split the request. One native approval covers the exact set of targets and arguments. Each target still needs access and valid preconditions. If a dispatched mutation loses observation, the host stops the batch. Activity shows the unknown child and marks the remaining targets as skipped. A definite rejection is different from an unknown outcome.
- **Retry.** When Operations offers **Retry**, the user starts a new linked attempt with fresh discovery, authorization, and any required confirmation. The host does not replay a mutation or resume a batch automatically. For an **Unknown** outcome, first inspect the workload or other target in the provider. Once you know what happened, select only the targets that still need the change and submit a new request. Do not retain secret inputs for retry.

Kubernetes **Run Command** in a pod attempts finite exec once. If the command stream times out or disconnects, the plugin does not start the command again. The process may still be running. Check whether it ran and what it changed before submitting another command.

If a CronJob **Run Now** attempt returns **Unknown**, Kubernetes may already have created the Job. Check for a manually triggered Job owned by that CronJob in the same namespace. If you cannot establish what happened, do not submit another **Run Now** request.

## Resource history and affected receipts

When the build includes a history provider and recording is enabled for the connection and kind, the host can store one terminal action record per run ID. **Actions** in the Graph page and in Kubernetes' existing **History** tab shows records linked to the selected resource incarnation. The run records the action, who requested it (a person or a short agent session label), times, outcome, and links. It separates the **Target** from resources actually **Affected**. A direct target link does not prove the action changed it; an accepted receipt means the native system accepted a mutation request, not that the change finished.

A streaming handler can report affected identities through the SDK's negotiated `FeatureActionReceipts`. Give each receipt the native type, canonical scope, resource ID, incarnation, and `accepted` or `uncertain` disposition. The host supplies the run and environment. It never derives affected links from previews, result text, or progress counts. For example, a drain can link the node as the target and specific pods as affected by accepted or uncertain eviction requests. A new pod with a reused name does not inherit those links.

Report receipts as `action.EventAffected` with an `AffectedFrame` and no other payload. Start at sequence 1 and advance by one per frame. Each data frame carries up to 256 distinct identities and at most 64 KiB of encoded JSON. Send an empty final frame as a watermark before the terminal event. No frames make no coverage claim. A missing watermark after data, stale or rejected evidence, or an unknown outcome can leave **Incomplete evidence**. The host keeps receipts already admitted even if the run later fails, is cancelled, or becomes unknown. See [how to migrate a stream producer](MIGRATING.md#report-affected-resources-from-streams).

Resource history rechecks access before a read and returns only links to the queried incarnation. It does not invent resource identities for non-resource actions. It keeps action and descriptor identifiers and a keyed digest of allowlisted, non-secret parameters, not raw inputs, results, or credentials. Recording respects the **Resource history** switch, connection and kind selection, Clear, retention, and storage pressure. The defaults are 365 days and 2 GiB, not a promise to keep every run that long. Activity and security audit remain independent of the history provider. A local recording failure does not change the native outcome and must not cause another dispatch.

## Check action performance

[PR Checks](../../.github/workflows/pr-checks.yml) runs build and unit checks for applicable changes. Unit tests guard RPC, render, and persistence counts. **Nightly validation** runs the separate elapsed-time gate for warm row and header menus, visible activity progress, and the 10,000-candidate palette. The elapsed-time gate is not a required pull request check. To run just this gate on a pushed branch, select **Run only the action performance gate** in the workflow's **Run workflow** form, or run:

```sh
gh workflow run pr.yml --ref <branch> -f action_benchmarks_only=true
```

Download the `action-performance` artifact for the raw Go samples, source and fixture manifests, comparison, and UI timings. The job builds both snapshots on the same Ubuntu runner and never reuses timings from past runs.

A package gets five fresh measurements for each snapshot when its compiled benchmark executable or benchmark inputs differ. If the executables are byte-for-byte identical and the arguments and fixture inputs match, the job measures the package once and uses that same set in both reports. `candidate/manifest.txt` identifies those shared measurements and records the executable digest; they are not independent samples. The absolute catalog and RBAC latency probes still run on both snapshots.

Refresh the baseline only after reviewing a known-good run. Update `BASELINE_HOST_SHA`, `BASELINE_KUBERNETES_SHA`, and `BASELINE_SDK_VERSION` together in [the nightly workflow](../../.github/workflows/pr.yml) to the full commits and SDK release recorded for that run. Rerun the action gate against the new baseline before merging the pin changes.
