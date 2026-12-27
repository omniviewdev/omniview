# Migrate plugin actions

Upgrade directly to [Omniview Plugin SDK v0.57.0](https://github.com/omniviewdev/plugin-sdk/tree/v0.57.0) and rebuild the plugin for a host that supports the same contracts. See the [action model](README.md) and the [author guide](AUTHORING.md) for a runnable Kubernetes cordon example.

```sh
GOWORK=off GOTOOLCHAIN=local go get github.com/omniviewdev/plugin-sdk@v0.57.0
```

| Contract | Value |
| --- | --- |
| Go Plugin SDK | `v0.57.0` |
| Resource wire | `5` |
| gRPC metadata | `omniview-protocol-version: 2` |
| SDK handshake | `1` |
| Curated UI runtime | `@omniviewdev/runtime/ui/v2` |

The SDK release and desktop releases are separate. A successful SDK handshake alone does not establish resource compatibility. Resource descriptors still travel as JSON inside protobuf; their semantics broke in `v0.37.0`. Prepared dispatch, affected receipts, and action previews are negotiated extensions, not changes to the handshake.

## The host catalog phase at a glance

Each row is one rename or removal that the host catalog phase made, and where to read it. Nothing here is a plugin change unless the last column says so.

| What changed | Where | A plugin must |
| --- | --- | --- |
| The host runs an action only by prepared dispatch. A run of a plugin that did not state `preparedActions` is refused with `UNSUPPORTED`, and none of its actions is listed. | [Reuse discovered actions at dispatch](#reuse-discovered-actions-at-dispatch) | Nothing when built with an SDK of resource wire 5, which states it. A hand-written provider must implement the prepared methods and state the trait. |
| The host's delete id is `omniview/resource.delete.v1`, in the host id form. The history digest of a delete run follows it, and the old id is refused. | [Use the host's id form](#use-the-hosts-id-form-for-the-hosts-delete) | Nothing. A plugin may not declare an id that begins with `omniview/`. |
| The ids of a row menu item and a bulk command are `omniview.menu:row:…` and `omniview.menu:bulk:<id>`. `hostActionPrefix` and `reservedHostActionID` are gone. | The same section | Nothing. |
| `mcprelay.HostTools` is `actions.HostFamily`. `actions.HostCatalog` lists the hub's entries and every family's tools, and `Service.ListHost` reads them. The UI's copy of the delete descriptor is gone. | [List the host's own entries](#list-the-hosts-own-entries-in-one-catalog) | Nothing. |
| A run keeps no digest of its parameters. `ActionRun.ParamsHash`, `paramsHash` in the answers of a graph read and `actions.WithRunParamsKey` are gone. A run that was recorded with one still opens. | [README](README.md) | Nothing. A history provider built against the host drops the field from what it sets and checks. |
| `referenceTarget` and `actionTarget` are `actions.Target`; the UI's `ActionTargetV1` takes an optional `part`. | [Name an action's target one way](#name-an-actions-target-one-way) | Nothing. |
| The `delete.dependent` link and the host's reading of it are gone. A destructive window run's confirmation carries a dependents count. | [Show what depends on a target](#show-what-depends-on-a-target-in-a-confirmation) | Stop declaring `delete.dependent`. |
| A provider's field map reaches `runAction` as `fields` and the parameters dialog, and the palette finds an action by its `Keywords`. Both are additions. | [Say which input is wrong](AUTHORING.md#say-which-input-is-wrong) and [Words a search finds the action by](AUTHORING.md#words-a-search-finds-the-action-by) | Nothing. A plugin on SDK `v0.59.0` may set `ResourceOperationError.Fields` and `Descriptor.Keywords`. |
| `Service.Preview` and the Preview step in the parameters dialog. | [Adopt action previews](#adopt-action-previews) | Nothing. |
| A page runs an action of its plugin with no connection. An addition. | [An action with no connection](AUTHORING.md#an-action-with-no-connection) | None. |
| `callAction` runs reads only. `runAction` starts a plugin page's own action and answers an outcome. | [Run an action from a plugin page](#run-an-action-from-a-plugin-page) | A page that wrote through `callAction` moves to `runAction`. |
| `Availability.Provider` and `ActionAccessor`; `Service.Access`. | [Ask the provider what the person's credential allows](#ask-the-provider-what-the-persons-credential-allows) | Nothing, unless it declares the arm. |
| `Presentation.Agent` set to `true` offers a connection or plugin action to agents. `ActionRequest.DelegationToken` lets a `ConnectionOwner` action run on a borrowed connection. | [Offer connection and plugin actions to agents](#offer-connection-and-plugin-actions-to-agents) | Opt in with `new(true)` to be offered. |
| A plugin's id follows `ident.CheckPluginID` (no underscore, not `omniview`), so `<plugin id>_<action id>` names one tool. An action id needs no `.vN` form. | [The plugin id rule](../plugins/MIGRATING.md#plugin-ids-follow-one-rule) and [the author guide](AUTHORING.md#choose-the-actions-id) | Have an id that passes the rule. |
| `RelationshipProvider.ResolveRelationships` and its types are removed from the SDK. | [Delete `ResolveRelationships`](#delete-resolverelationships) | Delete the method. |
| The host's tools controller (`backend/pkg/plugin/tools`) and the SDK's tools lane (`pkg/v1/tools`, the `tools` capability) are deleted. `plugin.NewManager` takes the `*invocation.Boundary` that connection sharing admits a delegated call with, in place of the tools controller. | [A plugin's custom tool is not offered to agents](#a-plugins-custom-tool-is-not-offered-to-agents) | Drop `tools` from `capabilities` and move each tool to a connection or plugin action. |
| An extension menu item takes its target from a linked read's handle. | Not built. It waits for plugin pages to receive handles. | Nothing yet. |

## Adopt action previews

The optional descriptor member `preview: "dryRun"` is a version gate. An older host whose strict descriptor decoder does not recognize `preview` rejects that declaration, even if the wire version matches. Upgrade the host before advertising previews. Leaving `Preview` unset omits the member and preserves the descriptor's digest.

[Register a separate preview handler](AUTHORING.md#offer-a-dry-run) only where the backend guarantees a dry run. The SDK negotiates `resourcev2.FeatureActionPreview`. Without both that trait and the declaration, the host refuses the preview with `UNSUPPORTED`. It never falls back to executing the action.

Native callers use `actions.Hub.Preview` with the same target, input, and descriptor pin as a run. A preview returns blockers as data. It neither asks for consent nor creates an Activity or history entry. It does not authorize a future run. A window asks for one with `actions.Service.Preview(pluginID, request)`, which decodes the request as a unary run is decoded (an origin, a context or an operation ID is refused) and answers the changes, warnings and blockers as JSON. The parameters dialog calls it as a **Preview** step for an action that declares `preview: "dryRun"`, and the [author guide](AUTHORING.md#offer-a-dry-run) says what the step shows. There is no agent tool for a preview.

## Move resource descriptors and events

Import `github.com/omniviewdev/plugin-sdk/pkg/action` for descriptors, scopes, confirmation, availability, cancellation, and schemas. Keep `pkg/resource/v2` (shown as `resourcev2`) for `ActionRequest`, target routing, and resource payloads.

**Before (v0.36):**

```go
remove := resourcev2.ActionDescriptor{
    ID: "remove_snapshot", Label: "Remove snapshot",
    Scope: resourcev2.ActionScopeInstance, Dangerous: true,
    Confirmation: &resourcev2.ActionConfirmation{
        Title: "Remove {name}?", Message: "This cannot be undone.", Label: "Remove",
    },
    ParamsSchema: (resourcev2.Schema{
        Properties: map[string]resourcev2.SchemaProperty{
            "revision": {Type: resourcev2.SchemaInteger, Minimum: resourcev2.PtrFloat64(1)},
        },
        Required: []string{"revision"},
    }).Ptr(),
}
```

**After:**

```go
agentVisible := false
remove := action.Descriptor{
    ID: "remove_snapshot", Label: "Remove snapshot",
    Scope: action.ScopeInstance, Effect: action.EffectDestructive,
    Confirmation: &action.Confirmation{
        Title: "Remove {name}?", Message: "This cannot be undone.", Label: "Remove",
    },
    ParamsSchema: (action.Schema{
        Properties: map[string]action.SchemaProperty{
            "revision": {Type: action.SchemaInteger, Minimum: action.Number("1")},
        },
        Required: []string{"revision"},
    }).Ptr(),
    Presentation: &action.Presentation{Agent: &agentVisible},
}
```

Keep the actual scope: `ScopeInstance`, `ScopeType`, `ScopeConnection`, or `ScopePlugin`. Use `action.Scalar` for a comparison value in `action.Condition`, not `resourcev2.Value`. Use `action.Validate` for one descriptor and `action.ValidateCatalog` for a catalog.

Choose the effect by what the handler does, not by the old `Dangerous` flag:

| Effect | Use it for |
| --- | --- |
| `EffectRead` | No target change. A sensitive read can still require confirmation. |
| `EffectWrite` | A change such as restarting a workload. Keep any required confirmation. |
| `EffectDestructive` | Deletion, eviction, drain, or an irreversible change. Set confirmation title, message, and label, even if hidden or idempotent. |
| `EffectOpenUI` | Local presentation only. Do not set streaming or cancellation. Keep dedicated controls for starting remote sessions. |

Split an action that both reads and writes, such as inspecting versus updating replica count, into distinct IDs. `Bulk` is instance-only. `Idempotent`, `OpenWorld`, and presentation are not authorization.

Change stream channel types as well as event literals:

```go
// Before
event := resourcev2.ActionEvent{Type: resourcev2.ActionEventComplete, Data: &value}

// After
event := action.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]{
    Type: action.EventComplete, Data: &value,
}
```

Return a setup error before `EventReady` if work cannot start. Otherwise emit one `EventReady`, any `EventProgress` or `EventAffected`, and one terminal event: `EventComplete`, `EventError`, `EventCancelled`, or `EventUnknown`. Keep typed `Error` and `Activity` fields. Use `ProgressSchema` for progress data and `OutputSchema` for a finite result or `complete.Data`. Remove the old `output` event. Denial is an outcome before dispatch, not a stream event. `CancellationStop` requests a stop; `CancellationDetach` ends observation without stopping work. The execution deadline defaults to 600 seconds and cannot exceed `action.MaxDeadlineSeconds` (21,600).

Keep a confirmed refusal distinct from losing observation of a dispatched mutation. Kubernetes can accept a Deployment, DaemonSet, or StatefulSet restart before the rollout watch fails to open or stops reporting. Report the outcome as unknown, not as a failed or cancelled restart. Do not send another mutation to recover observation. The host stops dispatching further bulk targets when it loses observation of a dispatched child. The user must verify provider state before submitting a new request for any target that still needs the change.

Apply the same distinction to finite actions. Kubernetes **Run Command** attempts pod exec once and does not retry the command if the stream times out or disconnects. Closing the stream does not prove the process exited. If the reply to a CronJob **Run Now** call leaves Job creation uncertain, report **Unknown** and do not replay the create. The user must inspect the CronJob's Jobs before deciding whether to submit another request.

If upgrading from v0.35.0 or earlier, also update plugin-reported tasks: `BeginTask` takes an `activity.BeginTaskRequest` containing the `Spec` and, if offered, the cancellation mode and callback. The producer reports the final outcome with `FinishTask`. Activity subscribers apply `Change.Records` and `RemovedIDs` together at the published revision. Do not assume one record per update or replay a removal as an upsert.

## Report affected resources from streams

SDK v0.40.0 introduced `resourcev2.FeatureActionReceipts` for both ordinary and prepared action streams. The SDK server omits receipt events for peers that do not announce support. Do not write a fallback into progress or result payloads.

Emit an `action.EventAffected` with only its `Affected` field set to an `action.AffectedFrame`. After `ready`, number frames from 1 with no gaps. Each non-final frame holds up to 256 distinct `AffectedResource` identities and fits within 64 KiB of JSON. Set `Type`, canonical `Scope` sorted by dimension, `ID`, `Incarnation`, and `Disposition`. Use `action.DispositionAccepted` when the native system accepted the mutation, and `action.DispositionUncertain` when dispatch may have changed it. Do not report preview candidates or operations the native system refused. The host supplies the route, environment, and run identity.

Finish the receipt sequence with the next sequence number, `Final: true`, and an empty resource list. Only progress and the terminal event may follow the watermark. Do not send a watermark if reporting was cut short. No frames make no claim about coverage. Previously admitted receipts survive partial failure, cancellation, and an unknown outcome; they do not prove the whole action succeeded.

The host, not the plugin, records resource history. Keep raw inputs, results, and secrets out of receipts and action presentation. On hosts with history, extend the existing **History** tab with optional `ctx.history.actionRuns` and pass the exact resource reference, including its incarnation. Respect missing history, unavailable or excluded connections, and opaque page cursors. Do not populate a replacement list from Activity or issue another mutation to repair a local history failure.

## Schemas of actions

Action and native-query schemas use the same bounded Draft 2020-12 subset. Use an explicit object root in JSON; `action.Schema` emits it for you. Preserve nested `properties` and `required`, boolean `additionalProperties`, string `enum` and `minLength`, inclusive numeric bounds, and a single `items` schema for arrays. Use `action.Number` with a decimal string, not a `float64` bound. Validation rejects references, formats, defaults, and duplicate keys. It does not coerce values.

A declaration with `uniqueItems` fails admission. If a required constraint is outside the subset, enforce it explicitly in the native handler before accepting input or publishing output. Otherwise do not register the declaration. Never silently drop a constraint.

A nil schema is undeclared. Use a closed object with no properties for a no-argument action; it accepts only `{}`.

## Presentation and the UI version

`Presentation.Primary` is a header suggestion. `Palette` and `Agent` are `*bool`: leave them nil for no preference; use a pointer to `false` for an opt-out. Hidden actions, `open-ui` actions, and actions without a parameter schema are not eligible for automatic agent discovery. Agent dispatch remains unary. Opt sensitive utility reads out with `Agent` set to false and preserve any existing confirmation. `Hidden` and availability conditions do not replace access checks. A `Keybinding` is a chord suggestion, not an active shortcut; the user must accept it.

Change curated runtime imports to `@omniviewdev/runtime/ui/v2` and rebuild for the matching host. The host does not serve `/ui/v1` or an alias. The page contribution contract and `@omniviewdev/runtime/ui/extensions/v1` stay at v1.

In `/ui/v2`, action schema `minimum`, `maximum`, and `minLength` are exact JSON number lexemes represented as strings, such as `minimum: '9007199254740993'` and `minLength: '0'`. Do not convert them to JavaScript numbers. Native-query schemas still use `Schema<number>`. When invoking a discovered action, always echo the newly discovered descriptor unchanged as `request.expectedDescriptor`. Do not substitute a provider proposal or rebuild the descriptor from form values.

## Replace backend commands and synthetic resource types

- Replace `exec.ActionTargetBuilder` and `logs.ActionTargetBuilder` with `action.TargetBuilder`. Replace the package-specific `ActionTargetBuilderFromProto` helpers with `action.TargetBuilderFromProto`. The shared protobuf target builder stays.
- Move operations from the removed `pkg/v1/command` package into `resourcev2.Config.ConnectionActions` or `resourcev2.Config.PluginActions` when they do not have a resource type. Use typed parameters and results. Keep local UI commands and session controls.
- Remove synthetic resource types used only to run connection queries. For example, Kubernetes registers server version, API discovery, adapter metrics, and Tigera evidence as connection-scoped reads instead of advertising `kubernetes:editor-queries`. Use the correct scope at dispatch. The curated `callAction` does not accept connection or plugin targets.

## Reuse discovered actions at dispatch

Advertise the exact descriptor in public discovery and register the handler at that scope. A matching ID or private registration is not enough. Ordinary SDK `Action` and `StreamAction` still discover normally; they require no new handler callback.

A Go transport consumer holding an admitted catalog observation can use `ActionPrepared` or `StreamActionPrepared` after negotiating `FeaturePreparedActions`. Pass the descriptor in `ExpectedDescriptor` and pin the observed catalog revision in the context for routed actions. Use the observed `ResourceType` for instance or type scope and a zero `ResourceType` for connection or plugin scope. Plugin scope has no catalog revision. The SDK server checks public membership and exact scoped registration before dispatch.

The Omniview host uses only the prepared methods. Another consumer of the transport selects the ordinary method before dispatch for a same-wire peer that does not support prepared dispatch. Do not fall back after rejection. On `RESET_REQUIRED`, discard the stale declaration and rediscover the affected catalog. Require the user to review the current target and select the action again. Do not automatically submit the request after refresh.

For MCP `write` and `destructive` actions on a resource instance, submit the exact observed resource `reference`, including its nonempty `incarnation`. Both direct and grouped calls require it, even if policy already approved connection startup. Keep the same reference through authorization, confirmation, and native dispatch. Reject absent or invalid incarnation evidence rather than inferring identity from the name. Preserve the provider's incarnation precondition so a replacement cannot receive a request intended for its predecessor.

## Switch host bindings and approval

- Next-shell plugins use the curated `@omniviewdev/runtime/ui/v2` entry, which exposes owner-bound `callAction` for a finite instance or type action that reads, and owner-bound `runAction` for one that changes something (see "Run an action from a plugin page"). It does not expose action discovery or `useActivityActions`. Keep sensitive results local to the calling page rather than putting them in a shared cache.
- In the current shell, the main `@omniviewdev/runtime` entry provides resource action discovery and execution hooks, and `useActivityActions().startResourceAction` for adopted work. Do not import the main entry in a next-shell plugin; the next shell rejects it.
- The contributor runtime does not grant either execution capability.

When invoking a discovered action, pass its current descriptor unchanged in `request.expectedDescriptor`. Preserve typed `Value` input and output; do not convert exact numeric values to JavaScript numbers.

Host code that called generated Wails bindings directly must switch to `actions.Service`. There is no compatibility binding.

| Removed Wails binding | Replacement |
| --- | --- |
| Resource `GetActions` | `List`; use `Get` for one descriptor or `ListPinned` for a catalog with descriptor digests |
| Resource `Action` | `Run` with `unary` |
| Resource `StreamAction` | `Run` with `stream` |
| Activity `StartResourceAction` | `Run` with `tracked` |
| Resource `AttachStreamAction` and `CancelStreamAction` | `Attach` and `Cancel` with the owner-bound stream handle |

Remove UI dialogs that only duplicate host action confirmation. Remove old MCP approval event listeners and calls to `ListPendingConfirmations` and `ResolveConfirmation`. There is no replacement JavaScript approval API. Do not remove input forms or confirmations for separate controls, such as starting a privileged shell. Keep confirmation text on destructive descriptors and on any action, including a read, that explicitly requires approval.

Expect the native host to deny a confirmation-required call when the user declines, the request expires or is cancelled, its authority changes, or the private window is unavailable. Browser/server mode and native builds with the optional Wails MCP inspector cannot approve. Display the host's error; do not fall back to a different binding, supply an approval flag, or retry automatically.

Quiet reads stay with the caller and create no Activity entry. Approval, when required, does not change that. Track admitted changes through Activity, not through transport success. A denial can be recorded without dispatch. A **Retry** offered in Operations starts a new user request with current discovery, access checks, and any required confirmation. It is not an automatic replay. For an unknown outcome, the user must inspect provider state before deciding whether to submit another request.

## Ask through one approver

This changes host code, not plugins. The question that the consent window shows and the interface that answers it moved from the `actions` package to `backend/pkg/access`, which the graph already reads from. There is no alias.

| Before | After |
| --- | --- |
| `actions.Confirmation` | `access.Confirmation`, the same members and the same JSON |
| `actions.Presenter` and its `Present` method | `access.Approver` and its `Approve` method |

`actions.NewBroker` takes an `access.Approver`, and `consent.NewPresenter` returns one: the consent window on the desktop, and nil in a build with no native surface, where every question is refused. Nothing about who is asked, for how long or in what order changed.

## Ask an automation's approver

This adds host code, not plugins, and nothing registers an automation yet: a later phase issues the grants. A run that a standing grant starts is a caller of kind `automation`, issued by `invocation.ForAutomation` for one `invocation.GrantHandle`, which names the grant and the one plugin and connection it is for.

- **What it reaches.** Its grant's connection and no other. The graph's rule (`access.Policy`) lets it read that one connection. `access.AuthorizeAutomation`, which is the whole of its admission today, lets it list the actions of a type, run one and preview one on the grant's plugin and connection, and refuses every other operation. So it cannot yet read the graph, stream, delete, run an extension command or change a record, whatever its approver says.
- **What it runs.** One finite action that changes its target and is not destructive. The hub refuses a stream, a read, an action that opens a view and a destructive action with `FORBIDDEN`, before any question and whatever the approver would say; it reads the descriptor it resolved, not the request.
- **Who is asked.** Always the approver of its grant, whatever the descriptor declares, and never the person. `actions.NewBroker(person, actions.WithAutomation(grant))` takes it as an option; with none, the question is `unavailable` and the window is not asked in its place. The broker keeps a line for it with the person's bounds (one at a time, sixteen waiting, two minutes), so a burst of automation never makes the person's question wait or fail.
- **The question.** `access.Confirmation.Kind` is `automation` and the new `GrantID` holds the grant's id. Both come from the admitted principal, never from the caller: the broker chooses the line from the principal that was admitted, and refuses a question whose kind is not its principal's as `INTERNAL`. `GrantID` is left out of the JSON when it is empty, so every other question encodes as it did. The consent window still refuses a kind it does not know, and its Go side (`internal/consent`) refuses every kind but `window` and `agent` before it starts a child.
- **What it may hold.** At most 8 runs of one grant are in flight at once, whatever scopes make them (`RESOURCE_LIMIT` beyond), on the unary, tracked and staged lanes. An automation never takes the last 64 of a plugin's 128 active tasks (`hostactivity.BeginAutomationTask`), so the person's next action on the plugin always begins.
- **A grant has no lifetime yet.** Revoking a grant while its question stands cancels nothing: the handle holds no context, so the question ends with its caller, the two minutes or the approver's answer. The permissions phase (Z0) gives the handle a context and ends the grant's runs and questions with it.

## Read who ran an action and why

The journal adds a third actor, `automation`, beside `person` and `agent`. Activity calls the person `you`. A run by an automation belongs to its grant, never to the person who issued it. Where a session label is shown, an automation's label is the first eight bytes of its grant ID. Neither the journal nor an Activity view includes the full grant ID.

Host code can attach `access.Origin` with `actions.WithOrigin` to a write or destructive action for a window, an automation grant, or an agent whose relay recorded that origin. Host lifecycle calls, raw deletions and batches refuse an origin. No plugin action parameter or window request can set it.

The optional `origin` names the check, its version, the finding and the fix. Its `kind` is `fix` or `rollback`; a rollback is a new run and `ofRun` names the run it undoes. Only the full journal view includes `evidenceHash`. Plugin pages receive the trimmed view: `runID` and `ofRun` link rows using the same keyed names, not Activity IDs. Existing records need no migration.

Host code that starts an Activity action or agent task now passes the origin, or `nil` for an ordinary run. `BeginAutomationTask` also takes the admitted grant ID. No plugin SDK request changes.

## Confirm a fix or rollback

Pair `actions.WithOrigin` with `actions.WithRunContext(ctx, access.RunContext{...})` to supply the check title, finding message, up to 16 evidence rows and the verification sentence. The check ID must match the origin. The hub ignores caller-supplied changes and preview times. A window or grant is asked on every attempt. For an agent, the relay requires the person's approval of the exact call even when the tool's policy normally waives consent. The relay must have recorded the same origin.

For `preview: "dryRun"` the hub previews inside the run's admission. A blocker returns `CONFLICT` with the blockers as suggestions. The question shows at most 16 changes and the number omitted. An absent `context.previewedAt` means there was no preview; a preview can report zero changes. After approval the hub repeats the preview inside the same admission. A blocker or any difference in the redacted changes, including omitted rows, refuses dispatch with `CONFLICT`. The pre-image uses the second preview and its timestamp. A successful previewed fix therefore costs three warm plugin calls: two previews and the write. Ordinary runs and fixes without a preview still cost one. A value returned instead of a preview records an unknown outcome, not a safe refusal.

Native callers can use `activity.Service.PreImageOf` for the redacted paths and before values of replacements and removals. A sensitive type retains paths only. Do not offer rollback from a truncated image. No Activity view or plugin request includes the image.

`access.Confirmation` adds optional `subject`, `origin` and `context` members. Native delete callers now pass the admitted type's display name to `ConfirmDelete` or `NativeDeletePlan.DisplayName`. The name is display text, not a source of target identity or permission.

The next shell's consent window reads these members strictly: a member of the wrong type, one it does not know, or changes with no preview time make the question unreadable, and nothing can be approved. It draws the subject above the message, asks for the subject's name (or the word `delete`, for a batch, a name it cannot show as it is, and a question with no subject) to be typed before a destructive request can be approved, starts every question on **Cancel** with **Allow** held for half a second, and shows a fix's context in a section called **Why**, the changes first. The window the stable build ships (`ui/consent`) draws none of this: it ignores `context` and shows `subject` and `origin` only as rows in its details. A declined delete shows no error in the resource list, as a cancelled one never did.

## Offer actions in the next shell

Replace a duplicate TypeScript command only when the host catalog offers the operation on the intended surface. Use the admitted Go descriptor for the label, effect, confirmation, group, order, and `Presentation.Primary`. Give the page the current target reference, including its incarnation.

Automatic next-shell surfaces omit hidden actions, `open-ui` actions, and reads that declare confirmation. Keep local commands for local presentation. Keep a dedicated owner control for any omitted action users still need. For a finite instance or type action that reads, the owner can use `callAction` (an action that changes something goes through `runAction`); neither bypasses native approval. Do not remove confirmation to make a read appear in the catalog. Keep dedicated session controls, including separate approval for opening a privileged Kubernetes node shell.

Declare a closed `OutputSchema` for a result shown in the action UI and return only the fields the user needs. Kubernetes **Read scale** (`kubernetes.scale-replicas.v1`) returns two integer fields: `currentReplicas` and `desiredReplicas`. The existing `kubernetes.scale.v1` is a separate hidden action that still returns the full Scale object to the editor. Scale updates are unchanged.

For an extension menu offer, import the published contribution types from `@omniviewdev/runtime/ui/extensions/v1` instead of vendoring them. Use `{ kind: 'action', id }` for the contributor's own advertised plugin-scoped action. The same exclusions apply, so an extension offer cannot restore a read that requires confirmation. The menu does not confer the owner's backend permissions.

For a single-instance action, declare `expectedSourceRevision` as a required top-level string to bind it to the displayed resource. The next shell sends the exact nonempty `sourceRevision` from a current record with the same reference, including its incarnation. The field is not editable. The action is unavailable without that evidence. The host rejects conflicting supplied values and does not offer these actions through shared-input bulk. A retry binds current evidence instead of replaying the saved revision. Optional and nested fields remain ordinary inputs. The native handler must enforce the revision precondition when it writes.

## Use the host's id form for the host's delete

This changes host code. A plugin is not rebuilt for it. No SDK change goes with it.

| Before | Now |
| --- | --- |
| The host's delete action is `@host/delete`. | It is `omniview/resource.delete.v1`, the host id form (`ident.HostActionID`). |
| The registry refuses a provider action id that parses as a host id or that has the old host prefix. | It refuses a provider action id that begins with `omniview/`, whatever follows (`omniview/dev.plugins.v0` included), in the provider's catalog, in `Registry.Resolve` and in a bulk member. A plugin's tool id was already refused: a tool id has no `/`. |
| A provider may advertise an id with the old prefix once the host stops reading it. | It may not. The prefix is retired: history holds runs under the old delete id, which mean the host's delete, so no provider may make new rows under that string. A catalog that advertises an id with it is refused. Nothing accepts the old id, and a request with it is refused as an action that does not exist. |
| `hostActionPrefix` and `reservedHostActionID` in `backend/pkg/actions`. | Deleted. `reservedActionID` is the one test for a provider's catalog and a bulk member: the `omniview/` namespace or the retired prefix. `Registry.Resolve` refuses the namespace. |
| The history digest of a delete run hashes the namespace `omniview/native/action/v1:` and the old delete id. | It hashes the same namespace and `omniview/resource.delete.v1`. |
| The ids of a row menu item and of a bulk command begin with the old host prefix, then `action:row` or `action:bulk:<id>`. | They are `omniview.menu:row:…` and `omniview.menu:bulk:<id>`. |
| The consent window's strict decode of a delete request accepts only the old delete id. | It accepts only `omniview/resource.delete.v1`. A delete request with any other action is unreadable, and nothing can be approved. |

- **History.** A run that the history provider recorded before this change keeps its old `actionId` and its old digest. A read of the history lists it, and it does not match a run of the delete made now. There is no alias and no rewrite.
- **Agents.** No tool name changes. The delete has no tool of its own: the relay's resource tools name a delete by resource, and the host's families keep their names. The `action_id` that `omniview/graph.action_runs.v1` reports for a delete run recorded after this change is the new id.
- **Plugins.** A plugin that advertised an id of the host form was already refused, and still is, and so is every id that begins with `omniview/`. No plugin of the Kubernetes (its Helm package included), AWS, Vault or Containers repositories declares an id with that prefix or the retired one.
- **Keymaps, pins and saved menus.** None holds the delete's id or a menu id. The delete is not in the action catalog, so it has no shortcut, and menu ids are made when a menu is drawn.

## List the host's own entries in one catalog

This changes host code. A plugin is not rebuilt for it. No SDK change goes with it.

| Before | Now |
| --- | --- |
| `mcprelay.HostTools` is the interface of a family of host tools, and `mcprelay.Options.HostTools` is a list of it. | The interface is `actions.HostFamily`, with the same four methods (`ID`, `Name`, `Tools`, `Subscribe`). `mcprelay.HostTools` is deleted, and `Options.HostTools` is `[]actions.HostFamily`. `PluginGated` and `SessionEnder` stay in `mcprelay`. |
| The host's delete descriptor is a frozen object in the UI, and the Go side has no descriptor for it. | The Go side declares it (`actions.DeleteHubEntry`). The UI reads it through `Service.ListHost` and holds no copy (P9 PR 5b). The list page's row menu and its bulk Delete take their id, label, icon and effect from the entry. A page offers no Delete, on a list or a detail, while the host lists none, and a call made without one answers with the page's "not available" failure. No keyboard shortcut or palette row runs the delete (no chord can run a host entry, and the Keymap settings list none). The confirmation window is unchanged: it keeps its own singular and plural warnings, and the descriptor's confirmation text ("The selected resources will be deleted.") is not shown there. |
| Nothing tells a window that the host's list changed. | `action/host-catalog/changed` is emitted with no data when the list changes. A window reads `ListHost` again, and also when its events connection comes back (an event told while it was down is not replayed). A read that failed is owed again: it is made when a page opens or the window is focused, with no timer, and the window says "Host actions could not be read. Delete is unavailable." with a Retry until a read works. |
| Nothing lists the host's own entries. | `actions.HostCatalog` lists the entries the hub runs itself and every tool of every host family, with the validation and the digest of a plugin's descriptor. A window reads the entries it may see through `actions.Service.ListHost`. |

- **Families.** A family that changes its tools calls the function it was given in `Subscribe`, as before. The catalog subscribes when it is built and reads each family at the first use of its list, not before (a family can answer from a host that has not loaded its plugins yet). It reads the family again at each later call, never on a timer. The relay lists the same tools by its own rules and is not changed.
- **Finite and bounded.** A family tool that streams is not listed. An entry whose descriptor does not fit the window's JSON transport is not listed either. Neither can take the name of a valid entry.
- **The delete.** A family that declares `omniview/resource.delete.v1` has no entry in the catalog, and the relay still refuses the name. The hub's entry is the only one.
- **Names.** Two family tools that write one MCP name are both left out of the catalog. `RegisterHub` refuses a second hub entry with the id or the MCP name of one it holds, and keeps the first. A hub entry beats a family tool: a family tool that writes the id or the MCP name of a hub entry is left out, whichever came first.

## The host family types are in `toolcatalog`

This changes host code. A plugin is not rebuilt for it. No SDK change goes with it. The tool catalog (`backend/pkg/toolcatalog`) is a leaf package that `actions` imports, and the family interface and its types live there. No alias is left.

| Before | Now |
| --- | --- |
| `actions.HostFamily` | `toolcatalog.HostTools` |
| `actions.MCPHostTool` | `toolcatalog.HostTool` |
| `actions.MCPHostHandler` | `toolcatalog.HostHandler` |
| `actions.MCPHostResult`, with its embedded `MCPReply` field | `toolcatalog.HostResult`, with its embedded `Reply` field |
| `actions.MCPReply` | `toolcatalog.Reply` |
| `actions.MCPText` | `toolcatalog.Text` |
| `actions.MCPErrorReply` | `toolcatalog.ErrorReply` |
| `actions.MCPJSONReply` | `toolcatalog.JSONReply` |
| `actions.MCPEligible` | `toolcatalog.Eligible` |
| `mcprelay.PluginGated` | `toolcatalog.PluginGated` |
| `mcprelay.SessionEnder` | `toolcatalog.SessionEnder` |
| `actions.MCPObjectSchema` | `toolcatalog.ObjectSchema` |
| `actions.MCPCleanSchema`, `actions.MCPShowableSchema` | `toolcatalog.CleanSchema`, `toolcatalog.ShowableSchema` |
| The relay's `validAgentTool`, `toolKind`, `pluginTool` and `hostTool` | `toolcatalog.Admit`, `toolcatalog.ToolKind`, `toolcatalog.PluginKind` and `toolcatalog.HostKind`. The relay and the tool catalog admit a tool by one rule. |

Each graph tool and each development tool now declares `Keywords`, so its descriptor digest differs from the one an earlier build made. The host compares these digests only within one run. No tool name, description, schema or reply changes.

## Name an action's target one way

This changes host code and the host's UI. A plugin is not rebuilt for it. No SDK change goes with it.

| Before | Now |
| --- | --- |
| The Go side built a request's target in two functions, `referenceTarget` and `actionTarget`, and the UI had its own `ActionTargetV1` shape. | `actions.Target{PluginID, Subject, TypeTarget}` holds the plugin, the subject (`resourcev2.Subject`: route, reference, part) and a type target. `Target.Request` builds the `ActionRequest` and `Target.Invocation` builds the target that the host admits a run for. Both old functions are deleted, with no alias. |
| A graph result and a signals subject each had to be converted before an action could run on it. | They carry the same route, reference and part, and the UI's `targetOfSubject(pluginID, subject)` builds one `ActionTargetV1` from either. A test holds that the two give equal targets. No screen calls the helper yet, and no test builds a target from a views `ref` cell. |

- **A part is for display.** The target accepts and checks a part by the SDK's rule (a resource is required, and the kind and the name are each 1 to 256 bytes of valid text). The plugin is not sent it, and neither the request, the admission target nor any record holds it, because an `ActionRequest` has no member for it. An action that needs to know the part takes it from its input.
- **A target is checked before anything is admitted.** `Target.Validate` refuses a target that holds both a reference and a type target, one the SDK refuses, and a plugin target that holds a reference or a part. It answers one `INVALID_REQUEST` sentence that repeats nothing of the target. The unary, tracked, stream, preview and read lanes, a bulk member, and the relay's resource action tool validate first.
- **The lanes keep their decoders.** A run lane takes the same members of a reference that it took, and no lane gained a target member.
- **No `Subject` for a type.** A type action has no subject, so the type target stays its own member of `Target` and a request never holds both a type and a resource.

## Show what depends on a target in a confirmation

This changes host code and a plugin's delete review. The consent window and the host's `access` types change with it. No SDK change goes with it.

| Before | Now |
| --- | --- |
| A type declares the link `delete.dependent`, and its record names the dependents of a deletion with `DerivedLink`s of that relation. The delete review lists them. | The host no longer reads a `DerivedLink` of that relation, and no code names the link. A plugin stops declaring it. A plugin keeps the facts `delete.propagation`, `delete.finalizers` and `delete.warnings`. |
| The delete review lists at most 16 exact, admitted dependents, from the host's ownership walk, and says nothing of how many there are. | It still lists them. It also carries `dependentCounts` for each target: the graph hub's `Dependents` count by resource type, read as the window that deletes. |
| A destructive action that a window starts shows its confirmation and nothing about what depends on the target. | The question carries `dependentCounts` (`access.Confirmation.DependentCounts`) for one resource instance. A bulk batch carries the count of each target in its argument list. An agent's question, an automation's and a write's carry none. |

- **The count is a count.** It names no resource. It is read as the person's own window, never wider, and from the recorded history alone: a connection that records nothing is never read live for it. A type name in it is a plugin's text: the consent window draws it quoted and escaped, and the host leaves out a name that is not plain display text. A resource that depends on the target in two ways is counted once: where both ways reached one type and the graph cannot say whether they reached the same resources, the window says "At least".
- **Advisory.** The count is taken when the question is asked and is not checked again before the person answers, as the ownership list is not. A type that can hold a dependent of a dependent, to the depth of the count, and that the connection does not read also makes the count partial.
- **When the graph cannot answer.** No history, history that is off or absent, an index that is not ready, a connection the person may not read, a busy pool and a read past its bound all give one answer, `notCounted`. The window says `Unknown`, with the reason in its details. It never draws that as none. A count that the graph read only in part is marked partial, and so is one where a type that can hold a dependent is not read (`coverage.unread` of the hub's answer): that never reads as an exact none. A bounded count says "at least".
- **Several targets.** Outside the details the window says how many targets have dependents and how many are incomplete (`At least 12 of 50 targets · 8 incomplete`). "At least" stands when any target is incomplete; when none is known to have a link it says `Unknown`; an uncounted, partial or bounded target is never added up as none.
- **Cost and order.** The review reads its verified evidence first, as it always did, and counts afterwards: all the counts share one bound of five seconds, within what is left of the review's deadline. The question of a single run or a batch counts under the same bound, and the counts stop when the window closes. The caller stops waiting at the bound whether or not the read has returned. A read that never returns keeps its place of the graph's read pool, so the hub allows at most 2 such reads for a window and 4 in all (the pool is 16 and a window's quota 8); past that a count is `notCounted` at once.
- **The in-app delete review.** The review in the page (`resourceDelete.tsx`) shows no evidence, on main or here. The counts are in the native confirmation only.
- **Consent window.** A question with `dependentCounts` on a question that is not a window's destructive one, with a malformed member, or with counts that cannot be true (an exact zero with a type under it, types that add up to more than an exact total, a type twice) is unreadable. A question without it is drawn as it was. The window the stable build ships (`ui/consent`) shows the counts as rows in its details only.

## Run an action from a plugin page

This changes the host and the plugin runtime. No SDK change goes with it, and a plugin backend is not rebuilt.

| Before | Now |
| --- | --- |
| `callAction` runs any finite instance or type action, and the host asks for a confirmation when the action needs one. | **Breaking.** `callAction` runs an action that reads and no other. The host refuses an action whose descriptor says `write` or `destructive` with `FORBIDDEN`, before anything is asked or recorded. The sentence says to use `runAction`. An action whose descriptor has no effect or an unknown one is not admitted to the catalog at all: the host answers `INVALID_REQUEST` for it, with no migration sentence. A read that declares a confirmation (a stored secret shown on request, say) still asks first. |
| A page had no call that answered an outcome. | `runAction({ pluginID, request, signal? })` runs an action of the page's own plugin as a window run, and answers `ok`, `error`, `cancelled` or `denied`. |

- **Breaking: move writes to `runAction`.** This is in the first host release after v0.36.0, and a page runs the host's `callAction`, so every plugin page is held to it on that host whatever runtime version it was built against. The questions that a page's reads put to the person count against the same share of the confirmation line as `runAction`'s, so pages cannot fill the line through reads either. One window holds at most four of the eight places of that share, through runs and confirming reads together, and a read that asks and is declined is remembered with the same 30 seconds as a declined run (the same window, plugin, action, target and input, through either call). A read that asks no one is neither counted nor remembered.
- **Kubernetes plugin.** Its Data tab Save (`kubernetes.data-update.v1`, a write) moved to `runAction` in the plugin's `feature/ui-next` at `b1f65b49`. The plugin needs that commit or a later one. An older Kubernetes build's Data tab Save is refused on this host and shows "You may not update this" until the plugin is updated.
- **Move writes.** A page that used `callAction` to run a write or a destructive action moves to `runAction`. A plugin tests for the name: a host that predates it has an entry without it. The Kubernetes plugin's other `callAction` calls are reads and do not change.
- **Outcomes.** `error` carries the host's class (`code`) and its public sentence (`message`) and nothing else: a connection that is not ready says a fixed sentence of its class, never the provider's text. `denied` is the person's decline or silence (`DECLINED`) or a refusal of permission before dispatch (`code: 'FORBIDDEN'`), or a login of the connection that was not accepted before dispatch (`code: 'UNAUTHORIZED'`). A deadline of the host's own work is an `error` of class `TIMEOUT`. The host's provider errors carry no field map today, so the outcome has none.
- **What the host holds.** The same admission, target check and policy as a row-menu run. The person is asked in the native window when the action is destructive or declares a confirmation, and a write is recorded in Activity. A preview is a separate request that `runAction` does not make. A window has at most four `runAction` runs in flight, from the call to its answer, and the questions of all pages together hold at most eight places in the confirmation line, so that pages alone cannot fill the line (the agents' questions share the rest): a run past either, or one that finds the whole line full, is an `error` of class `RESOURCE_LIMIT`. After the person declines a page's run (or lets it expire, which is also `denied`), the same request (window, action, target and input) is answered as `denied` for 30 seconds without a question, and after three refused questions of one action so is every other of it (`code: 'PAUSED'`, [When the person says no](AUTHORING.md#when-the-person-says-no)); a press in a menu is never held back by it. An action of the host (`omniview/…`) and a connection action are refused, and an action that opens the host's view is refused by the registry. The Wails `Run` method gains two lanes, `run` (`runAction`) and `read` (`callAction`); the `unary` lane that the window's own menus use is unchanged.
- **Streaming actions.** In the first host release after v0.36.0, `runAction` also runs a streaming action that changes something. The page reads `ok` with a null `value` and an `activityId` when the plugin sends its ready event (within 30 seconds). That says the run started, not that it succeeded: the run goes on when the page closes, and its record in Activity ends as the plugin says. The same request asked again while the run goes on is answered with the same `activityId` and starts nothing. If the page stopped the call as the run became ready, the same request is answered with that run until 30 seconds after its end, unless it was told of it before. The pages of one plugin have at most eight such runs going on in a window; one more is an `error` of class `RESOURCE_LIMIT` that says so. A page that stops the call before the plugin is ready stops the work: the plugin gets a `CancelAction`. A plugin that turns a finite action into a streaming one changes its page in the same release, because an earlier host answers `error` of class `UNSUPPORTED`. A finite action, and a plugin built on an older SDK, behave as before. A plugin built on SDK v0.69.0 or earlier loses its stream, and the record is unknown, when the connection's catalog changes while it runs.
- **Not a boundary.** A page shares its window's JavaScript realm. The lanes narrow what the sanctioned calls ask for. Code in the page can still call the host's bindings as the window.
- **Not yet.** The confirmation window does not say which plugin asked: that needs a plugin-UI caller kind that the permission phases add.
## Ask the provider what the person's credential allows

Host and plugin SDK v0.57.0. Nothing breaks: a descriptor with no `Availability.Provider` is read, hashed and run as before.

| Before | Now |
| --- | --- |
| `Availability` is `Representation`, `When` and `Reason`, all evaluated by the UI over the displayed record. | It may also declare `Provider` (`ProviderAccess{Operations}`). Then `Representation` and `When` may be absent, and the UI asks the plugin. |
| An availability with only a provider arm is shown as unavailable evidence. | The menu asks once when it opens, and shows the item disabled until the plugin says `allowed`. |
| No call asks a provider about a credential. | `actions.Service.Access` and `Hub.Access` ask one `ActionAccess` call for the arm-declaring actions of one target. It is admitted for a window and the host only, under `resource.ActionAccess`, with one span, `resource.action.access`. |
| A run asks the person and then the plugin. | A run of an action with the arm asks the plugin first, before any question, record or dispatch. `denied` ends it with `FORBIDDEN`. An action without the arm costs no extra call. |

- **A plugin that does not state the trait.** Each answer is `unknown`. The plugin is sent nothing.
- **`Provider` with `ConnectionOwner`.** The SDK refuses the descriptor. The host adds no rule.
- **Menus other than a row menu.** A page header and detail page actions, the palette, Problems fixes and keyboard shortcuts do not ask, so an action that declares the arm shows as disabled there ("unavailable until it has been checked") and a shortcut for it does nothing. It still runs from a row menu, and the run asks the plugin again.
- **What is sent.** The connection, the one target of the menu and the ids of its arm-declaring actions, in requests of at most 32 ids. Nothing of the other rows, the parameters or the record. The host stops waiting after five seconds whatever the plugin does, drops a late reply, cancels the call when the menu closes, and allows one caller four calls at once, apart from the previews' bound.
- **A reason that a plugin wrote** is shown as `<plugin id> says: “…”` on every path, a failed condition included: `ActionAvailability.reason` was shown as it was before. At run time a denial rides on the error as `AppError.providerAccess` (`reason`, `denied`, `targets`); its `detail` stays the host's words.
- **Batches.** The window's bulk command for an armed action is offered before a selection, because its targets are not known yet. `RunBulk` asks about every child that declares the arm once they are selected, before the confirmation. One denial refuses the batch (`FORBIDDEN`, `providerAccess.denied` of `targets`), and an unanswered pass runs on.
- **Agents.** The relay asks the provider about an agent's exact action before it asks for the exact consent and before it records the attempt. The refusal text an agent reads is the host's fixed sentence. An agent has no access endpoint.
- **A failed access call is not a catalog reset.** `RESET_REQUIRED` from an access call answers `unknown` and retires no pin of the route.
- **Not changed.** No grant, prompt or principal. `Service.Access` admits the callers `Service.Run` admits: an authenticated window of the host, and an authenticated server-mode browser page.

## Offer connection and plugin actions to agents

This changes host code, and it asks a plugin for one new field to be offered. It needs Plugin SDK v0.57.0 (the host pins it).

| Before | Now |
| --- | --- |
| The resource lane refuses a connection action that names a `ConnectionOwner`. The whole catalog of the route is refused with it. | The catalog admits it. The host plans it with no token and runs it only for an agent's call, on a connection the plugin borrows. A window, the host and an automation are not shown it and do not run it. |
| An agent runs a connection or a plugin action only as a tool of the tools controller (`pkg/v1/tools`). The resource lane refuses every call of an agent to these two scopes. | An agent runs a connection or plugin action of the resource lane when its descriptor sets `Presentation.Agent` to a pointer to `true`. A nil or `false` `Agent` is not offered. The relay builds the tool `<plugin id>_<action id>`. |
| The tools lane alone mints the delegation of a borrowed connection. | The hub mints it too (`Hub.SetDelegator`, the same `beginDelegation`), after the person approved that exact call, and retires it when the call ends. The plugin's handler never sees the token. |
| `Boundary.RegisterDelegation` accepts a call of the operation `tools.call`. | It accepts `resource.Action` as well. The authority still binds the grant to that call's operation, plugin, owner, connection and exact target. |

- **A plugin that wants agents to run an action** sets `Presentation.Agent` to `new(true)` on a finite connection or plugin action.
- **No new error text.** The agent reads the relay's closed sentences. A delegation refusal (`OWNER_UNAVAILABLE`, `GRANT_DENIED`, `CONNECTION_NOT_STARTED`, `DELEGATION_NOT_ACTIVE`) is the same sentence as the tools lane's.
- **Records.** A write or destructive run by an agent is one operation in Activity with the actor `agent`; no resource is listed, because the run has no target resource. For a borrowed run the row's title says `<tool> via <owner>/<connection>`, with the person's name for the owner's connection, and the row carries no connection id (an Activity source has no owner member, and the owner's id would point at a connection of the borrowing plugin). The audit line of every call has the owner and the connection id. An owner member of the Activity source needs the history seam, which this change does not touch.
- **Borrowed connections are decided for their owner.** The relay's settings keep a borrowed connection's access, preset and tool overrides under the borrowing plugin, the owner and the connection id (`borrowedConnections` in the settings document; `Scope.ownerID`; `SetConnectionAccess(pluginID, ownerID, connectionID, level)`). A borrowed connection is reached by an agent only when the person allowed it explicitly under its owner: it has no default, and "inherit" on a borrowed row is not an allowance. A saved row under `connections` names no owner and applies only to the plugin's own connection. Where a document saved before this change has such a row for an id that an owner lends the plugin (the relay keeps those rows as `legacyConnections`, and a row saved since is never carried), its restrictions become the first owner-scoped row of that loan, for each owner that lends the id, the first time the relay's inventory sees the loan: a block, the preset "none" or "read-only", a disabled tool and a required confirmation are carried; an allowance, the preset "all", a preset of the person's (its tools may be writes that the global policy does not enable), an enabled tool and a waived confirmation are not. So a borrowed connection that was blocked, narrowed or allowed before is reached by no agent after the update until the person allows it under its owner, and then the carried restrictions still hold. The owner's block of its own connection still wins (`Config.BorrowAllowed`). The rule that an id lent by two owners is lent for neither is gone: a tool's descriptor says which owner's connection it uses. This holds for the tools lane too.
- **Settings list every grantable connection.** The settings list each connection that a plugin may be granted of another plugin's, with its owner, whether or not a tool of the plugin can run on it yet. A change of a connection's access discovers the tools again and tells the agents the list changed. Every edit of a connection's access or preset comes from the person's own window, a restrictive one too, and an edit of a borrowed connection names one that its owner lends the plugin. The person's question names the owner (`<plugin> · <connection> (lent by <owner>)`) and its approval is bound to it. Saving a preset that a borrowed connection uses is asked when it widens there.
- **`list_connections`.** A borrowed row is listed only for an owner that a listed tool of the plugin borrows from, has an `owner` field, and its `enabled_tools` are the tools that borrow from that owner; a row of the plugin's own lists only tools that borrow nothing.
- **Unrunnable actions are not offered.** No action of a plugin that did not negotiate prepared dispatch is listed, borrowed or its own.
- **The grant is pinned and fenced.** The hub's delegation requires the observation of the owner's connection that the person approved (`connshare.WithOwnerPin`), and `connshare.Service.Begin` takes it: a connection replaced under the same id refuses the call. A question still open ends when the borrowed route retires (`WatchBorrowedRoute`): the resource controller tells the plugin manager of every retirement of a source (a stop, a profile change, a native rediscovery, the removal of a watched connection), outside its locks. Shutdown retires a sent grant and refuses to send a new one. The dispatch span ends after the grant is retired.
- **Every call is asked.** A tool of a plugin is approved by the person for every call, a read as well.
- **Replies.** A reply goes through the plugin reply path (redaction, the person's size, one quote with the borrowing plugin as source).
- **Tool projection.** `Follows`, `MinIntervalMs` and a dry run of an opted-in action do not keep it out of the agent list. They have no effect on an agent's call.
- **Streams.** A stream is not offered, and the SDK refuses an owner action that streams or previews.
- **Follow-ups.** The relay stopped offering the tools lane (`pkg/v1/tools`) in the tool catalog change: see [A plugin's custom tool is not offered to agents](#a-plugins-custom-tool-is-not-offered-to-agents).
- **In the SDK.** Plugin SDK v0.57.0 gives `resourcev2.ActionRequest` a `DelegationToken`, which only the host sets, after the person agreed to the call. It has no JSON member, so a window's request cannot carry one, and the host refuses a request from any caller that does. The SDK server binds the borrowed client to the call's context and clears the token before it calls the provider, so a handler reads the connection with `hostconnections.FromContext(ctx)` and never holds the token. A request that carries a token for a descriptor with no `ConnectionOwner` is refused, and so is a `ConnectionOwner` action called with none. `Config.ConnectionActions` accepts a descriptor that names an owner, and the SDK refuses one that streams or previews.

## A plugin's custom tool is not offered to agents

The MCP relay no longer serves a tool that a plugin registered through `pkg/v1/tools`. This changes host code. A plugin changes nothing it builds today, because no first-party plugin registers a custom tool.

| Before | Now |
| --- | --- |
| The relay listed each eligible custom tool as `<plugin id>_<tool id>` and ran a call through the tools controller. `mcprelay.BuildCatalog` built the list and `mcprelay.Options.Tools` fed it. | Both are gone. The relay's catalog is the host's families, the grouped resource tools, `list_connections`, and the connection and plugin actions of the hub that set `Presentation.Agent` to `new(true)`. |
| A plugin and its owners were found for the grant inventory from the plugin's tools. | They are the running plugins (`ListPlugins`). An owner that a connection action borrows from is a running plugin. |
| A plugin's display name fell back to the name its tools declared. | It is the host's name for the plugin, else its id. |
| A reply with an error code was the relay's sentence for `CONFLICT`, `TIMEOUT` or `UNSUPPORTED`, and the plugin's text after it. | `delegatedToolFailure` and the error branch of `pluginToolResult` are gone: the hub's action returns no error reply, and its failure is the relay's closed sentence of the error's code (`safeToolFailure`). |
| The reply of a plugin's tool was checked against the output schema it declared. | Only a host family's tool declares one. An action's tool advertises none, and `outputValidator` is not kept for it. |

- **What a plugin that still registers custom tools sees.** The tools lane is deleted from the SDK (`pkg/v1/tools`, `capability.Tools`) and from the host (its tools controller). A manifest that lists `tools` is refused at install (an incompatible manifest) and at load, with the loader's sentence `unknown capability "tools"`; a process that announces `tools` fails its start with the sentence for a capability that is not on the host's list, which names none.
- **What to do.** Move agent-only work to a connection or plugin action and set `Presentation.Agent` to `new(true)` (see [Offer connection and plugin actions to agents](#offer-connection-and-plugin-actions-to-agents)).
- **Kept.** `safeToolFailure`, which the hub's action uses, and `relayToolResult`, which now makes only the reply of a host family's tool. The consent request no longer reads a tool generation: only a tool of the lane had one.

## Delete `ResolveRelationships`

This changes the plugin SDK and the host's mocks. It is in Plugin SDK v0.57.0, which the host pins. The host never called the method outside its tests.

| Before | Now |
| --- | --- |
| `RelationshipProvider` has `GetRelationships` and `ResolveRelationships`. | `RelationshipProvider` is `GetRelationships` alone. `ResolveRelationships`, `RelationshipResolutionRequest`, `ResolvedRelationship` and their codecs, the client method and the `resolveRelationships` ancillary operation are deleted. A server answers the operation as one it does not know. |
| The host's mocks implemented the method. | They do not. The host reads links from the declarations that `GetRelationships` returns and from its own extractor. |

- **A plugin deletes its method.** The Kubernetes plugin deleted its stub (a method that resolved nothing) when it took v0.57.0. The Vault plugin's `origin/main` has none. The AWS plugin was not checked for this change: it needs the same deletion if it still has one.
- **The runtime.** `ResourceClient.ResolveRelationships` of `@omniviewdev/runtime/api` was removed with the graph service hooks, as a changeset says.
- **Why.** The delete review does not use it, and the host's live ownership walk and the graph hub's `Dependents` count are where a delete's dependents come from.

## `Mutate` updates keep write-only values

An update through `Mutate` of a type whose schema marks a write-only place is checked as the host's apply is: it never removes or moves a stored write-only value, and replaces one only where a field patch sets a new value at its own place. A plugin whose type marks one must answer `Get` with the whole object and its revision, or its updates are refused. A value that `Get` leaves out cannot be protected. See [the views notes](../views/MIGRATING.md).

## `activity.Presentation` is gone

The SDK removed the alias `activity.Presentation` in v0.66.0. Name `resourcev2.ActivityPresentation`, the type it stood for, from `github.com/omniviewdev/plugin-sdk/pkg/resource/v2`. No member and no JSON changed.

## Check the migration

- Run the plugin and matching host together. Exercise discovery and execution for each scope and lane you use. Verify that incompatible wire versions and stale descriptors, resource identities, and declared revisions are refused. After stale catalog rejection, check that refreshed actions require fresh selection and do not dispatch by themselves. A warm menu should not request the action catalog again.
- Approve and decline a destructive action in the native window. Check that a call without native approval cannot dispatch. For MCP instance mutations, check that missing, empty, or stale incarnations cannot mutate the target or a replacement.
- For bulk, check one approval and one Activity child per target, plus rejection of duplicate targets or a selection over 50. After a dispatched child loses observation, check that Activity marks it unknown and the remaining targets skipped. Neither the child nor the batch should run again without a new user request.
- Page and abort a quiet read without Activity or history entries. Check that a schema-backed read displays only its declared result. Verify that a change records Activity and that cancelled, denied, and unknown outcomes remain distinct.
- For custom tools, verify the earlier execution deadline wins. Check that a local rejection before dispatch differs from losing the reply after dispatch.
- For streams that report affected resources, check an accepted receipt, an uncertain receipt, and an interrupted sequence. The optional history should show the same run ID on the intended and affected incarnations, without confusing a recreated resource with its predecessor. Check that Activity still works when history is disabled or absent.

Use PR build and unit checks for correctness and count regressions. The separate [nightly performance gate](README.md#check-action-performance) checks elapsed time and can be run on demand.
