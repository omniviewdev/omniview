# Author a resource action

Use [Plugin SDK v0.57.0](https://github.com/omniviewdev/plugin-sdk/tree/v0.57.0) with a host that supports the same action contract. Declare the action once in Go. Kubernetes **Cordon Node** is an instance action that sets `spec.unschedulable` on one node. It does not evict pods.

## 1. Declare what the action does

In [`NodeResourcer.GetActions`][node], `cordon` uses `action.ScopeInstance` and `action.EffectWrite`. Give the action a stable ID and a user-facing label. Declare the actual effect: use `EffectRead` for inspection and `EffectDestructive` for actions such as drain that evict workloads. Destructive actions require a confirmation title, message, and button label. Cordon does not request descriptor confirmation.

Declare inputs with `ParamsSchema`. Cordon uses a closed object with no properties (`AdditionalProperties: new(false)`), so callers pass `{}`. A nil schema is undeclared, not an empty object. Its `Availability` uses the `kubernetes.object.v1/v1` representation: if `spec.unschedulable` is true, the host disables Cordon and explains why. Availability is not authorization.

### Choose the action's id

An action id is a key in your plugin's own catalog. It has no required form. The host does not ask for a `.v1` ending: `cordon` and `kubernetes.data-update.v1` are both valid, and the descriptor's digest, not the spelling, pins what the host runs. Keep an id once you have shipped it. The descriptor pin and the keyboard shortcuts that people have set name it, so a rename breaks them for your users.

Two kinds of id are refused. An id that begins with `omniview/` is in the host's namespace and your catalog may not declare it (a request that names one for your plugin is refused too). The retired host prefix is refused as well (see [the migration note](MIGRATING.md#use-the-hosts-id-form-for-the-hosts-delete)).

If you offer a connection or plugin action to agents (section 4), its tool is named `<plugin id>_<action id>`. A plugin id is at most 63 bytes of lower case letters, digits, hyphens and dots, starts and ends with a letter or a digit, has no two dots in a row and no underscore, and is not `omniview`. A host refuses to load a plugin whose id breaks that rule ([the rule and its sentences](../plugins/MIGRATING.md#plugin-ids-follow-one-rule)). The underscore rule means two tool names that differ name two things. The action id of an agent tool must be a tool id: 1 to 64 bytes of lower case letters, digits and underscores. An id with a dot or a hyphen is not offered to agents. The relay lists it with the status `invalid-name`.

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

### Say what the person's credential allows (the provider arm)

An instance, type or connection action can declare `Availability.Provider` (`action.ProviderAccess{Operations: …}`, one to eight names of what the action will do, in your provider's own words) and a `Reason`. A plugin action cannot, and a connection action with a `ConnectionOwner` cannot: an access question carries no delegation. Implement `resourcev2.ActionAccessor` (`ActionAccess`), which the SDK states as the `actionAccess` trait. A declared arm with no `ActionAccess` fails registration.

The arm is **advisory**. It can disable an item and say why. It never grants anything: Omniview's own admission, policy and confirmation decide every run, and `allowed` skips none of them. The host asks again, before it asks the person or dispatches, whenever it runs an action that declares the arm. Your own check at write time stays the authority: `unknown` never blocks a run and never widens one.

Answer `allowed`, `denied` with a reason, or `unknown`. Answer `unknown` when you cannot tell. The host treats a failed call, a timeout, an invalid answer, a call it stopped waiting for and a plugin that does not state the trait as `unknown` too, never as `denied`. The host waits at most five seconds whatever your handler does with its context, and drops a reply that comes later, so honour the context. `denied` stops the run with `FORBIDDEN`. `unknown` runs on. The host takes an answer only while the connection's credential and profile, and your descriptors, are the ones it asked under: if they change while you answer, the answer is dropped and counts as `unknown`.

The menu shows an item as disabled until it has an `allowed` answer: while it waits ("Checking your access to this action…"), on `unknown` and when nothing was asked, it says why in the host's words. Every sentence that you wrote is shown quoted and attributed to your plugin, as `<your plugin id> says: “…”`: your `denied` reason (or the action's `Reason` when you gave none), and the `Reason` of a failed condition. The same holds when a person takes the item before the answer came, or your answer changed since the menu opened: the person who is refused at run time reads your sentence in the same form. Your text is plugin text: keep it to one plain sentence of at most 200 bytes with no credentials, paths or markup. The host cleans it, drops what looks like a secret or a home path, and never shows it as its own words. An agent that is refused is told the host's fixed sentence, never yours.

**Where the arm is asked, and where an action that declares it cannot run.** Only a row menu opens a question. On every other surface the item is disabled ("Access to this action is unavailable until it has been checked") because nothing there asks: the page header and a detail page's actions, the command palette, Problems fixes and keyboard shortcuts (a shortcut ignores a disabled item). Plan for it: an action whose only way in is one of those surfaces will not be reachable while it declares the arm. Ids over 32 in one menu are sent in requests of at most 32.

**What you are sent.** The connection, the one resource (or type) of the menu a person opened, and the ids of that menu's actions that declare the arm. Nothing else: not the other rows, the parameters, the record, what is on screen, or who the person is beyond the credential you already hold for the connection. The host asks once when a person opens a menu and never for a row that is only drawn; it cancels the call when the menu closes. An action without the arm costs no call. When a run, or each child of a batch, is about to start, you are asked again with the same members for the one target. For a batch run by any caller the host asks about every child, one at a time, within ten seconds in all, before the batch's confirmation: if you deny any child the whole batch is refused and nobody is asked. The window's bulk command for an armed action is offered before a selection, because the targets are not known yet; the check happens once they are selected, before the confirmation. For an agent's run the host asks before it asks the person, and before it records the attempt. You see at most four calls of one caller at once; a further call is answered `unknown` without reaching you.

## 3. Let the host present and record the action

Supply the selected resource reference and its current record to the host's action surfaces. Use the descriptor's presentation fields, not a second action list in TypeScript. Before replacing a dedicated control, check [which actions the host offers](README.md#find-and-run-actions). Hidden actions, `open-ui` actions, and reads requiring confirmation are not offered automatically.

The host owns required confirmation and records writes such as Cordon in Activity before dispatch. Quiet reads do not create Activity entries. Never bypass confirmation with a plugin dialog or treat a lost response as proof that nothing changed.

A page that needs the outcome of a write calls `runAction({ pluginID, request, signal? })` from `@omniviewdev/runtime/ui/v2`, with the action's own plugin id and a resource or type target. It reads `status`: `ok` has the action's `value`; `error` has the host's class (`code`) and public sentence (`message`), and a sent run may have changed something before it failed; `cancelled` is a stop by the page's signal or the host; `denied` means the action did not run because the person declined or the confirmation expired, or the host refused the request before sending it; after a decline the same call is `denied` again for a short time without asking the person again. The person is asked only when the action is destructive or declares a confirmation, and a write is recorded in Activity. The page cannot approve for the person or pass anything that skips a question. Word `denied` as "Not approved", and never retry it automatically: the person's answer stands. A preview is a separate request that `runAction` does not make. `callAction` refuses an action whose descriptor says `write` or `destructive`, before anything is asked or recorded, with a sentence that says to use `runAction`: run a write with `runAction`. An action with no effect or an unknown one never reaches the catalog (`INVALID_REQUEST`). A read that declares a confirmation still asks first. Neither call is isolated from the rest of the page's code, which shares the window's JavaScript realm: do not rely on them to keep a page from reaching the host.

A page may run one action of the host: the apply, `omniview/resource.apply.v1`, which saves a whole edited object. Call `runAction` with your plugin id, the resource as a reference with the incarnation you read, and `{"object": …, "expectedRevision": …}` as the input. Name only the resource your page shows and has published as its instance (the focused or pressed row, or the detail page's resource), in the connection the page is read in: the window refuses any other record, and a page that is not on screen, before anything is sent, and you read `denied`. The person is always asked, with the list of changes. Every other host action, the delete among them, stays refused to a page, and `callAction` refuses the apply.

A destructive instance action that a window starts also shows what depends on the target. The host reads the graph hub's count by resource type, as the person's own window, and puts it in the confirmation. Declare nothing for it: the host reads no dependents link from a plugin, so do not declare `delete.dependent`. The count is advisory. It is read from recorded history when the question is asked and is not read again before the person answers, and the window says so when the graph gave no count. An agent's question carries none.

## 4. Offer a connection or plugin action to agents

Set `Presentation.Agent` to a pointer to `true` on a connection or plugin action to offer it to agents (`new(true)` in Go). Leave it nil to keep the action to windows: for these two scopes nil is not enough. Declare a finite action: a stream and an `open-ui` action are never offered. The host shows an agent your label, description and closed parameter schema, so write them for a model, and declare the real effect. Every call is confirmed by the person before it runs, a read included, as for any tool of a plugin. Declare `Follows` or a dry run if a window needs them: an agent runs the action once and neither applies to it.

To act on a connection that another plugin owns, set `ConnectionOwner` on the connection action and declare the dependency in the manifest. The action runs only on that owner's connections; one without `ConnectionOwner` runs only on your plugin's own. The person decides a borrowed connection for your plugin and its owner together, apart from a connection of your own with the same id. The host sends no token to discovery. It mints a grant for the call only after the person agreed to that call, and the SDK binds it to the call and clears it before your handler runs. Read the borrowed connection with `hostconnections.FromContext(ctx)` during the call and keep nothing of it. The request's `Route` names the owner's connection, which no catalog of your plugin holds. The action must be unary, with no preview and no provider arm of availability.

## Run the example

From the Kubernetes plugin checkout containing the [runnable cordon example][sample], run:

```sh
GOWORK=off go test ./pkg/plugin/resource/resourcers -run '^TestNodeCordonExample$' -count=1 -v
```

The example registers the real Node resourcer on an SDK controller, discovers Cordon, and dispatches it against a fake Kubernetes client. It checks the success result and reads back `spec.unschedulable=true`. It then recreates the node with the same name and a new UID, checks that the stale request fails, and reads back that the replacement remains schedulable. It needs no cluster or host process.

[node]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/resourcers/node_resourcer.go
[catalog]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/native_catalog_assembly.go
[sample]: https://github.com/omniviewdev/omniview-plugin-kubernetes/blob/feature/ui-next/pkg/plugin/resource/resourcers/node_cordon_example_test.go
