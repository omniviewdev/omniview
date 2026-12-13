# Migrate plugin actions

For the current host bindings and approval behavior, see [P3: host bindings and native confirmation](#p3-host-bindings-and-native-confirmation). For the prepared-dispatch SDK pin, see [P2: prepared dispatch in v0.38.0](#p2-prepared-dispatch-in-v0380).

## P1: the v0.37.0 break

P1 moved plugins from v0.36.0 to [Omniview Plugin SDK v0.37.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.37.0). Use a host built for the same contracts. There are no aliases for the old Go types or defaults for missing effects. The SDK release does not imply a compatible desktop release.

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

**After (v0.37):**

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

Emit `EventReady`, then any `EventProgress`, then one terminal event: `EventComplete`, `EventError`, `EventCancelled`, or `EventUnknown`. Keep the typed `Error` and `Activity` fields. Use `ProgressSchema` for progress data and `OutputSchema` for `complete.Data`. `action.Outcome` distinguishes success, failure, cancellation, unknown, and denial. Lost observation is unknown. `CancellationStop` requests a stop; `CancellationDetach` ends observation without stopping work. The deadline defaults to 600 seconds and cannot exceed `action.MaxDeadlineSeconds` (21,600).

**Affected-resource receipts (planned P6 transport, not shipped in P1):** The host binds the run and environment. Each receipt records resource type, canonical scope, ID, incarnation UID, and disposition (`accepted` or `uncertain`). Frames follow a monotonic sequence and allow at most 256 unique receipts and 64 KiB encoded per frame. Mark evidence incomplete on loss. Never infer receipts from previews or progress counts. Already-accepted receipts survive partial completion, cancellation, or an unknown outcome.

## Move agent-only tools to the shared schema

Keep registering custom tools through `pkg/v1/tools`. Replace the tool's `Name`, `Title`, `InputSchema`, and `Annotations` with `ID`, `Label`, `ParamsSchema`, and an explicit effect.

```go
// Before
readOnly, destructive := true, false
status := tools.Tool{
    Descriptor: tools.Descriptor{
        Name: "status", Title: "Read status", Scope: tools.ScopePlugin,
        InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
        Annotations: tools.Annotations{ReadOnly: &readOnly, Destructive: &destructive},
    },
    Handler: readStatus,
}

// After
closed := false
status := tools.Tool{
    Descriptor: action.Descriptor{
        ID: "status", Label: "Read status", Scope: action.ScopePlugin,
        Effect: action.EffectRead, OpenWorld: true,
        ParamsSchema: (action.Schema{AdditionalProperties: &closed}).Ptr(),
    },
    Handler: readStatus,
}
```

Migrate `Idempotent` and `OpenWorld` separately from `Effect`: neither is inferred from it. Omitted `Idempotent` still means false, but omitted `OpenWorld` used to mean true for tools and now means false. The example sets `OpenWorld: true` to preserve the old hint.

`ListTools` returns `[]action.Descriptor`. If you implement a tool caller, `CallInput.Name` still holds the tool ID. Pass `CallInput.ExpectedDescriptorDigest` from `action.DescriptorDigest` of the listed descriptor. Keep connection ownership and delegation for connection-scoped tools.

Action, tool, and native-query schemas use the same bounded Draft 2020-12 subset. Use an explicit object root in JSON; `action.Schema` emits it for you. Preserve nested `properties` and `required`, boolean `additionalProperties`, string `enum` and `minLength`, inclusive numeric bounds, and a single `items` schema for arrays. Use `action.Number` with a decimal string, not a `float64` bound. Validation rejects references, formats, defaults, and duplicate keys. It does not coerce values.

A declaration with `uniqueItems` fails admission. For any unsupported constraint, enforce the same rule explicitly in native validation before accepting the affected payload. Otherwise do not register the declaration. Never silently drop a constraint.

A nil schema is undeclared. Use a closed object with no properties for a no-argument tool; it accepts only `{}`.

## Presentation and the UI version

`Presentation.Primary` is a header suggestion. `Palette` and `Agent` are `*bool`: leave them nil for no preference; use a pointer to `false` for an opt-out. Hidden actions, `open-ui` actions, and actions without a parameter schema are not eligible for automatic agent discovery. Agent dispatch remains unary. Opt sensitive utility reads out with `Agent` set to false and preserve any existing confirmation. `Hidden` and availability conditions do not replace access checks. A `Keybinding` is a chord suggestion, not an active shortcut; the user must accept it.

The descriptor and schema changes break the curated UI runtime. Change imports to `@omniviewdev/runtime/ui/v2` and rebuild for the matching host. The host does not serve `/ui/v1` or an alias. The page contribution contract and `@omniviewdev/runtime/ui/extensions/v1` stay at v1. P1 adds no UI controls; keep typed local UI commands and dedicated session controls.

In `/ui/v2`, action schema `minimum`, `maximum`, and `minLength` are exact JSON number lexemes represented as strings, such as `minimum: '9007199254740993'` and `minLength: '0'`. Do not convert them to JavaScript numbers. Native-query schemas still use `Schema<number>`. When invoking a discovered action, always echo the newly discovered descriptor unchanged as `request.expectedDescriptor`. Do not substitute a provider proposal or rebuild the descriptor from form values.

## Replace the SDK target builder and command package

- Replace `exec.ActionTargetBuilder` and `logs.ActionTargetBuilder` with `action.TargetBuilder`. Replace the package-specific `ActionTargetBuilderFromProto` helpers with `action.TargetBuilderFromProto`. The shared protobuf target builder stays.
- To migrate off `pkg/v1/command`, move backend operations with no resource type into `resourcev2.Config.ConnectionActions` or `resourcev2.Config.PluginActions`. Use typed parameters and results instead of opaque command payloads. Use connection scope for a selected connection; use plugin scope for work that needs none. The command package removal is separate cleanup; it does not apply to local UI commands.

## Check the version gates

| Contract | P1 value |
| --- | --- |
| SDK release | `v0.37.0` |
| Resource wire | `4` |
| Tools contract | `3` (`tools.v3`) |
| `omniview-protocol-version` metadata header | `2` (required by related reads) |
| SDK handshake | `1` |
| Curated UI runtime | `@omniviewdev/runtime/ui/v2` |

Resource descriptors still travel as JSON inside protobuf. The new descriptor semantics are incompatible despite that unchanged envelope. Tools v3 carries strict descriptor JSON and checks the expected descriptor digest before dispatch. Verify matching host and plugin builds together, and verify that mismatched resource and tools versions are rejected. A successful SDK handshake alone does not establish compatibility.

## P2: prepared dispatch in v0.38.0

P2 moved the host and plugin SDK pin to [v0.38.0](https://github.com/omniviewdev/plugin-sdk/releases/tag/v0.38.0). It kept the P1 descriptor types, resource wire `4`, tools contract `3`, and curated UI runtime `/ui/v2`. Existing controller registrations and typed event handlers did not need new callbacks to opt in. Advertise the exact descriptor for the route and type in public discovery, and keep it consistent with the registration that serves the exact scope. A private scoped registration or matching ID cannot stand in for public descriptor membership.

Most callers keep using ordinary `Action` or `StreamAction`, which still discover. Go transport consumers that already retain an admitted catalog observation can use `ActionPrepared` or `StreamActionPrepared` only after negotiating `FeaturePreparedActions`. Pass the discovered descriptor in `ExpectedDescriptor` and pin the observed catalog revision in the context for routed actions. Pass the observed `ResourceType` for an instance or type target; pass a zero `ResourceType` for connection or plugin scope. Plugin scope needs no revision. The SDK server still verifies both the public declaration and exact scoped admission.

Select the unsuffixed method before dispatch for a same-wire peer that does not support the feature, such as v0.37.0. Do not retry through a different method after rejection or replay when the outcome is unknown. Rediscover and review a changed descriptor before any new attempt.

P2 kept the existing `/ui/v2` helpers, Wails entrypoints, and confirmation paths. It introduced quiet reads and durable change activity, with progress coalesced in 250 ms windows. Attach and cancel remained owner-bound.

## P3: host bindings and native confirmation

SDK action declarations and registrations do not change in P3. Rebuild plugin UI against the runtime for the matching host.

- Next-shell plugins use the curated `@omniviewdev/runtime/ui/v2` entry, which exposes owner-bound `callAction` for a finite call. It does not expose action discovery or `useActivityActions`.
- In the current shell, the main `@omniviewdev/runtime` entry provides resource action discovery and execution hooks, and `useActivityActions().startResourceAction` for adopted work. Do not import the main entry in a next-shell plugin; the next shell rejects it.
- The contributor runtime does not grant either execution capability.

When invoking a discovered action, pass its current descriptor unchanged in `request.expectedDescriptor`. Preserve typed `Value` input and output; do not convert exact numeric values to JavaScript numbers.

Host code that called generated Wails bindings directly must switch to `actions.Service`. There is no compatibility binding.

| Removed Wails binding | Replacement |
| --- | --- |
| Resource `GetActions` | `List`; use `Get` to retrieve one descriptor |
| Resource `Action` | `Run` with `unary` |
| Resource `StreamAction` | `Run` with `stream` |
| Activity `StartResourceAction` | `Run` with `tracked` |
| Resource `AttachStreamAction` and `CancelStreamAction` | `Attach` and `Cancel` with the owner-bound stream handle |

Remove UI dialogs that only duplicate host action confirmation. Remove old MCP approval event listeners and calls to `ListPendingConfirmations` and `ResolveConfirmation`. There is no replacement JavaScript approval API. Do not remove input forms or confirmations for separate controls, such as starting a privileged shell. Keep confirmation text on destructive descriptors and on any action, including a read, that explicitly requires approval.

Expect the native host to deny a confirmation-required call when the user declines, the request expires or is cancelled, its authority changes, or the private window is unavailable. Browser/server mode and native builds with the optional Wails MCP inspector cannot approve. Display the host's error; do not fall back to a different binding, supply an approval flag, or retry automatically. To make a new attempt, rediscover the action when its descriptor or target changed.

Quiet reads stay with the caller and create no activity entry. Approval, when required, does not change that. Track admitted changes through Activity, not through transport success. A denial can be recorded without dispatch. An observed cancellation or denial is not the same as losing observation; verify the provider outcome before retrying an unknown attempt.

## Bind the displayed source revision

For a single-instance action, declare `expectedSourceRevision` as a required top-level string to bind it to the displayed resource. The host sends the exact nonempty `sourceRevision` from a current record with the same reference, including its incarnation. The field is not editable. The action is unavailable without that evidence. The host rejects conflicting supplied values and does not offer these actions through shared-input bulk. A retry binds current evidence instead of replaying a saved revision. Optional and nested fields remain ordinary inputs.
