# Author a resource action

Use [Plugin SDK v0.47.0](https://github.com/omniviewdev/plugin-sdk/tree/v0.47.0) with a host that supports the same action contract. Declare the action once in Go. Kubernetes **Cordon Node** is an instance action that sets `spec.unschedulable` on one node. It does not evict pods.

## 1. Declare what the action does

In [`NodeResourcer.GetActions`][node], `cordon` uses `action.ScopeInstance` and `action.EffectWrite`. Give the action a stable ID and a user-facing label. Declare the actual effect: use `EffectRead` for inspection and `EffectDestructive` for actions such as drain that evict workloads. Destructive actions require a confirmation title, message, and button label. Cordon does not request descriptor confirmation.

Declare inputs with `ParamsSchema`. Cordon uses a closed object with no properties (`AdditionalProperties: new(false)`), so callers pass `{}`. A nil schema is undeclared, not an empty object. Its `Availability` uses the `kubernetes.object.v1/v1` representation: if `spec.unschedulable` is true, the host disables Cordon and explains why. Availability is not authorization.

## 2. Register the descriptor and handler

Advertise `OperationAction` on the resource type for the scope it serves. Bind the same descriptors to `resourcev2.Registration.Actions` and the unary handler to `Registration.Action`. Bind `StreamAction` too if any registered action streams. The Kubernetes [catalog assembly][catalog] gets the descriptors from the Node resourcer and registers them for `k8s:/nodes`. Its handler delegates to `NodeResourcer.ExecuteAction`.

Discover by route and type. Dispatch with the exact discovered `ExpectedDescriptor`, the observed catalog revision, and the original instance `Reference`. The route selects a connection; the reference names the node and carries its observed Kubernetes UID in `Incarnation`. Cordon includes that UID in the same patch that changes `spec.unschedulable`. Kubernetes rejects the patch if the name now identifies a different node. Do not replace the observed UID with a fresh lookup before writing. Return the action's typed `resourcev2.Value` or a provider error; do not replay a mutation automatically.

### Offer a dry run

Only declare `Preview: action.PreviewDryRun` on a non-streaming `write` or `destructive` action. **If the backend ignores a dry run or can perform the change anyway, do not declare one.** Test that the target stays unchanged after both a successful and a blocked preview.

Register `Registration.PreviewAction` alongside `Registration.Action`. A direct provider implements `resourcev2.ActionPreviewer`. The preview handler receives the same pinned `resourcev2.ActionRequest` as a run, without an operation ID. Honor the caller's context and the same target, identity, and revision preconditions. Use the backend's dry-run operation, never the write handler. The host allows at most 30 seconds, less if the descriptor or caller has an earlier deadline.

Return `action.Preview` with `Changes`, `Warnings`, and `Blockers`. Give each `action.Change` a JSON Pointer `Path` and an `Op` of `action.ChangeAdd`, `action.ChangeReplace`, or `action.ChangeRemove`. `Before` and `After` hold JSON text, not display labels. Omit the missing side of an add or remove, values that do not fit, and values that must not be shown. Keep secrets out of paths and messages too. The host redacts text and withholds both values for a type marked `History.Sensitive`.

Report a reason the change cannot succeed in `Blockers`, not as a warning. Return an error when the preview itself fails. Keep the entire preview within 32 KiB: up to 64 changes, 8 warnings, and 8 blockers. Each path, warning, or blocker fits in 256 bytes and each value in 512 bytes. Check `Preview.Validate()` before returning the answer.

**Preview** is optional. The parameters dialog asks the plugin for a dry run of the exact inputs and shows its changes, warnings and blockers as text. Omniview cannot verify that the plugin changed nothing. **Continue** is off while a preview runs and for inputs the plugin blocked or the host refused, even after editing away and back. A failed preview also stops those inputs. Different inputs show **Not previewed** and can run without a preview. If the outcome is unknown, check the target before trying again.

For an action without parameters, **Preview** in the row menu or palette opens the dialog and starts the preview. If the plugin is known not to support dry runs, the host hides the preview option. If the host answers `UNSUPPORTED` after an explicit preview selection, the dialog explains that it cannot preview here and keeps **Continue** off. In the ordinary parameters dialog, `UNSUPPORTED` removes the optional step. A bulk run has no Preview step because one preview cannot cover a batch of targets.

A preview is not bound to the source generation. The run rechecks the action descriptor, policy and required confirmation, not whether the target is unchanged since the preview. Binding a run to the preview's evidence would require a change to the runtime request envelope. Enforce revision preconditions in the action itself.

## 3. Let the host present and record the action

Supply the selected resource reference and its current record to the host's action surfaces. Use the descriptor's presentation fields, not a second action list in TypeScript. Before replacing a dedicated control, check [which actions the host offers](README.md#find-and-run-actions). Hidden actions, `open-ui` actions, and reads requiring confirmation are not offered automatically.

The host owns required confirmation and records writes such as Cordon in Activity before dispatch. Quiet reads do not create Activity entries. Never bypass confirmation with a plugin dialog or treat a lost response as proof that nothing changed.

A page that needs the outcome of a write calls `runAction({ pluginID, request, signal? })` from `@omniviewdev/runtime/ui/v2`, with the action's own plugin id and a resource or type target. It reads `status`: `ok` has the action's `value`; `error` has the host's class (`code`) and public sentence (`message`), and a sent run may have changed something before it failed; `cancelled` is a stop by the page's signal or the host; `denied` means the action did not run because the person declined or the confirmation expired, or the host refused the request before sending it; after a decline the same call is `denied` again for a short time without asking the person again. The person is asked only when the action is destructive or declares a confirmation, and a write is recorded in Activity. The page cannot approve for the person or pass anything that skips a question. Word `denied` as "Not approved", and never retry it automatically: the person's answer stands. A preview is a separate request that `runAction` does not make. `callAction` will refuse an action that is not a read in a following release: run a write with `runAction` now. Neither call is isolated from the rest of the page's code, which shares the window's JavaScript realm: do not rely on them to keep a page from reaching the host.

## Run the example

From the Kubernetes plugin checkout containing the [runnable cordon example][sample], run:

```sh
GOWORK=off go test ./pkg/plugin/resource/resourcers -run '^TestNodeCordonExample$' -count=1 -v
```

The example registers the real Node resourcer on an SDK controller, discovers Cordon, and dispatches it against a fake Kubernetes client. It checks the success result and reads back `spec.unschedulable=true`. It then recreates the node with the same name and a new UID, checks that the stale request fails, and reads back that the replacement remains schedulable. It needs no cluster or host process.

[node]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/resourcers/node_resourcer.go
[catalog]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/native_catalog_assembly.go
[sample]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/resourcers/node_cordon_example_test.go
