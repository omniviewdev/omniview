# Contract migrations

One entry per breaking change to a surface the host or the plugin SDK owns. A break is a new major of the surface, with the old major deleted in the same release and every first-party plugin updated alongside it. There is no compatibility code: a plugin moves to the new SDK and rebuilds. See the [contract model](README.md).

Entries are newest first, keyed by surface id. Surfaces with a persisted format also state the data migration step.

A new entry for an SDK surface (`sdk/*`) goes in the [SDK's log](https://github.com/omniviewdev/plugin-sdk/blob/main/docs/plugins/MIGRATING.md#when-a-surface-changes-its-major), not here.

## Entry template

```md
### `owner/name@N` → `owner/name@N+1` (host v0.0.0 / SDK v0.0.0)

**What broke.** One sentence naming the items removed or changed.

**Why.** One sentence on why the new shape is better.

**Before.**

    // code, manifest or JSON the old major accepted

**After.**

    // the same thing on the new major

**Plugin changes.** The steps an author takes, in order. For a persisted format: the data migration the host runs or the author's one-time step.

**First-party plugins.** The plugin PRs that moved in the same release.
```

## Entries

### `host/ui-runtime@2`, `host/kit@0`: the host orders and colors the lines of a log (in place)

**What broke.** These are gone: `LogBatch`, `LogSessionContinuation`, `LogSession.continuation`, `LogLine.replay`, `SignalLogRequest.opening`, `maxBufferedLines` and `maxBufferedChars` of `LogSessionOpenOptions`, and `droppedBySource` of a batch from `@omniviewdev/runtime/ui/v2`; `droppedBySource`, `LogFeedLine.replay`, `LogSourceCounts.exact`, `LogViewControls.showAsWritten` and `LogViewState.asWritten` from the kit. `LogView` shows the lines of a feed in the order in which the feed gives them, with the level and the colors that come with them.

**Why.** The host holds the lines of a log, puts them in order and reads them once, for every view of it. The window did that again, and lost what it had when it was loaded again.

| Before | After |
|---|---|
| `openSignalLogs(request)`, and its session given to `LogView` | The same. The lines have `spans`, which the view draws |
| `createPushLogFeed()` with lines as a program wrote them | The same. The feed reads the escape sequences and the level of a line as it is pushed |
| A `LogFeed` of the plugin's own, with lines of several sources in any order | The feed gives the lines in order |
| The same, with escape sequences in `text` | `createPushLogFeed`, or `text` without them: the view shows what is there |
| The same, with no `level` | The feed says it, or the line has none |
| `continuation()` to read a log on after a reload | `handover()`, whose `session` goes to `openSignalLogs(request, { resume })` |
| `droppedBySource` | `dropped`, the count of all |
| `controls.showAsWritten(true)` for lines of JSON | Nothing: every line is shown as it was written |
| `opening`, a line that the log began with | Nothing takes its place |

**Plugin changes.** None for a plugin that gives `openSignalLogs` or `createPushLogFeed` to the view. Else move each use as above.

**First-party plugins.** `omniview-plugin-kubernetes` uses none of them.

### `host/ui-runtime@2`, the capabilities `log` and `log.v2`: logs are read as signals (in place)

**What broke.** `openLogSession`, `LogSessionOpenRequest`, `LogSessionOrigin` and `LogSessionSnapshot.endMessage` are gone from `@omniviewdev/runtime/ui/v2`, and the host starts nothing for a plugin's capability `log` or `log.v2`.

**Why.** There were three ways to a log. Signals is the one that windows, agents and checks share.

| Before | After |
|---|---|
| The SDK's `pkg/v1/logs` or `pkg/v2/logs`, and `log` or `log.v2` in `plugin.yaml` | The SDK's `pkg/signals/logs`, and `signals` |
| `openLogSession({ origins: [{ resourceKey, resourceId, resourceData, reference, route }], … })` | `openSignalLogs({ signal, subject: { reference }, … })`, with the id of the logs signal that the plugin's catalog lists for the type |
| `tailBudget`, `sinceTime` | `tail`, `since` |
| `LogSessionOpenRequest['sourceVisual']` | `SignalLogRequest['sourceVisual']` |

`plugin`, `connection`, `selection`, `limit`, `follow`, `sinceSeconds`, `previous` and the `LogSession` that comes back are as they were, but for what the entry above names.

**Plugin changes.** Serve the logs as a signal, move each call as above, drop the old capability, and release. A plugin whose page imports `openLogSession` is refused until it is updated, as its build facts name it. One that only still declares `log` or `log.v2` runs, and its page under Plugins says that the capability is not used.

**First-party plugins.** `omniview-plugin-kubernetes`, in its own pull request.

### `host/kit@0`, `host/ui-runtime@2`: a connection is drawn by its identity; what drew it otherwise is deprecated

**What changes.** The host makes letters and a colour for every connection and keeps what a person chose for it (letters, a glyph, a picture, a colour). Its `identity` (`ConnectionV1.identity`, or `connectionIdentity({ plugin, key, name })` of `@omniviewdev/runtime/ui/v2`) stands for it, and `Avatar` and the parts that name a connection take it as `identity`. Deprecated: `connectionVisualKey`; and in the kit `avatarColorOf`, `AvatarShape`, `TabTooltipConnection`, and `Avatar` with `name`, `icon`, `image`, `color`, `shape` or `visual`. Nothing breaks: all of them still work. One thing looks different: an `Avatar` that is given no `shape` is a rounded square and no longer a circle.

**Why.** One connection had a different glyph and colour on each surface, and each plugin kept its own.

**What a person sees until a plugin moves.** The host's own surfaces (Home, the scope lane and its picker, the palette, the panel, settings, questions) draw the host's tile. The plugin's pages and its sidebar go on drawing what the plugin gives them, so the colour a person chose in the plugin and the host's colour may differ. Once a person chooses something in the host's editor, the plugin's pages follow that glyph, picture and colour, but not letters.

**What to use instead.**

| Before | Use |
|---|---|
| `<Avatar name={c.name} shape="square" icon="server" color={color} visual={connectionVisualKey(plugin, c.key)} />` | `identity={c.identity}` on the part that says the name, with a connection of `context.connections`; or `<Avatar identity={connectionIdentity({ plugin, key: c.key, name: c.name })} />` |
| `visual: connectionVisualKey(plugin, c.key), tone: avatarColorOf(c.name)` on a sidebar node | `identity: c.identity`, and `connected` for its dot |
| `<Avatar name={account.name} />` for a person or an account | `<Avatar person={account.name} />` |
| `connection={{ name, visual }}` of type `TabTooltipConnection` | an `IdentityRef` from `connectionIdentity` |
| A colour the plugin keeps itself | `connections.offerTone?.(key, tone)` once for each; drop the plugin's own on `{ ok: true }`. The colour stands under every visual rule, and a person's own choice stands over it |

**Plugin changes.** Replace each use as above. `connections.editIdentity?.(key)` opens the host's editor. No date is set for the removal of the deprecated ones: that is a break, and gets an entry of its own.

**First-party plugins.** `omniview-plugin-kubernetes`, in its own pull request.

### `host/kit@0`: `QuickFilters` is deprecated and goes with 0.40

**What changes.** `QuickFilters` (the strip and its `compact` button), the types `QuickFilter` and `QuickFiltersProps`, and the `quickFilters` prop of `DataView` are deprecated. Nothing breaks in 0.38 or 0.39: they still work. They are removed with 0.40; the date was 0.39 when 0.38.0 came out.

**Why.** A row of counted pills is no desktop control. The filter bar of the resource lists says the same in one lane, takes more than one value and more than one field, and keeps the table where it is.

**What to use instead.**

| What the strip did | Use |
|---|---|
| Narrowed a list or table by state or another field | `ListFilterInspector` (what the resource lists use: search, Filter, a docked panel) or `ListFilterBar`, in the `toolbar` slot of `DataView`. The field is `pinned`; its editor draws the counts |
| One choice among a few, beside other controls or in a section's heading | `Select` in a `WorkspaceToolbar`, or in the heading's `actions`; say the count in the option's label |
| Switched the view of the same data | `SegmentedControl` |

**Before.**

    <DataView
      quickFilters={{ label: 'State', total: rows.length, filters: [{ id: 'failed', label: 'Failed', count: failed }], selected, onSelect: setSelected }}
      toolbar={<WorkspaceToolbar label="Search jobs">{search}</WorkspaceToolbar>}
    />

**After.**

    <DataView
      toolbar={
        <WorkspaceToolbar label="Search and filter jobs">
          {search}
          <Select
            label="State"
            width="normal"
            value={selected ?? ''}
            options={[{ value: '', label: `All states (${rows.length})` }, { value: 'failed', label: `Failed (${failed})` }]}
            onValueChange={(id) => setSelected(id === '' ? null : id)}
          />
        </WorkspaceToolbar>
      }
    />

**Plugin changes.** Replace each use as above before 0.40, and release the plugin. From 0.40 a host refuses a plugin that imports `QuickFilters`, which its build facts name, until it is updated; one that only passes `quickFilters` to `DataView` still loads, and draws no strip.

**Published plugins (31 December 2026, read from the archives of the registry).** Kubernetes 0.22.0 imports `QuickFilters`. Proxmox 0.5.4 and 0.6.0 pass `quickFilters` to `DataView`. Kubernetes 0.23.0, Flux 0.5.0 and Ceph 0.4.0 use neither.

**First-party plugins.** `omniview-plugin-kubernetes`, `omniview-plugin-aws` and `omniview-plugin-karpenter`, each in its own pull request.

### `@omniviewdev/vite-plugin`: the `./eslint` and `./oxlint` exports (host v0.38.0)

**What broke.** `@omniviewdev/vite-plugin/eslint`, its `viewGuards()` and the `@omniviewdev/vite-plugin/oxlint` export are gone.

**Why.** The guards are part of the package's Oxlint config, which a plugin extends by file path; no second linter is needed. `oxlint.json` holds the rules that find bugs, and `oxlint-strict.json` beside it the host's house style, which a plugin may add.

**Before.**

    // eslint.config.mjs
    import { viewGuards } from '@omniviewdev/vite-plugin/eslint';
    export default [/* parser */, viewGuards({ files: ['src/**/*.{jsx,tsx}'] })];

**After.**

    // .oxlintrc.json
    {
      "extends": ["./node_modules/@omniviewdev/vite-plugin/oxlint.json"],
      "categories": { "correctness": "error" }
    }

**Plugin changes.** Take `@omniviewdev/vite-plugin` 0.38.0 or later, the first version with the full config. Install `oxlint` 1.98.0 or later and `oxlint-tsgolint` 7.1.2000 or later. Add the config above (`extends` takes a file path and does not merge `categories` or `ignorePatterns`) and run `oxlint src`. The config also holds type-aware TypeScript, React and import rules, so expect new findings: turn a rule off under `rules` until the code follows it. A rule named there replaces the published options, also as `warn` or `error`. Tests and stories are exempt from the React rules and the view guards, whatever `rules` says: turn one on for them under `overrides`. A disable comment names `plugin-view/<rule>` and starts with `oxlint-disable`; the React Compiler does not read it, so a component or hook that must not be compiled says `'use no memo'`. Remove `viewGuards` and any ESLint script that only ran it. To narrow the guards, turn `plugin-view/*` off under `rules` and on under `overrides`. A script that ran the guards with `--no-inline-config`, so that no comment could silence them, has no equivalent: review `oxlint-disable` comments that name a guard.

**Format rules.** `oxfmt.json` beside the two configs holds the host's Oxfmt rules. It replaces nothing, and using it is optional: see [Formatting a plugin](../../packages/README.md#formatting-a-plugin).

**First-party plugins.** `omniview-plugin-kubernetes` and `omniview-plugin-aws` import `viewGuards` on their default and `feature/ui-next` branches. Each moves in its own pull request, merged when this package is published. `omniview-plugin-github-actions` only holds a copy of a host workflow as test data.

### `host/ui-contribution@1`: a connection that waits for a login, and a start that is cancelled (host v0.38.0, in place)

**What broke.** While a start waits for a login, `ConnectionV1.busy` is not set. When a person takes a start back, `ConnectionsHostV1.connect` and `open` answer with `cancelled: true`.

**Why.** A page draws `busy` over `word`, which hid that the host waits for a login (`Logging in`). A start that a person took back is no error to tell them of.

**Before.**

    const connecting = connection.busy === 'connecting';
    const result = await connections.connect(key);
    if (!result.ok) showError(result.reason);

**After.**

    const connecting = connection.state === 'connecting';
    const result = await connections.connect(key);
    if (!result.ok && result.cancelled !== true) showError(result.reason);

**Plugin changes.** Read `state` where a page reads `busy` alone to tell that a connection starts. Show no error for a result that is `cancelled`. The type of `open`'s result does not name the member: test it with `'cancelled' in result && result.cancelled === true`. To offer Cancel, call `connections.cancel(key)` where it is there: a 0.37.0 host has none.

**First-party plugins.** AWS has to check `cancelled` where it opens a connection. Kubernetes and GitHub Actions already do, and Karpenter uses neither. On the Kustomize comparison page of Kubernetes, **Connect** stays enabled during a login; pressing it joins the start that runs.

### `@omniviewdev/vite-plugin`: `omniviewExternals`, and `@omniviewdev/providers` (host v0.38.0)

**What broke.** `omniviewExternals()`, its option `additionalShared`, the package's default export and its dev shims are gone. `@omniviewdev/providers` is gone.

**Why.** They built a page for the old window. `omniviewBundleV1()` builds the page the host loads, and serves it in development on the port the workspace leased, with its reload held while the host rebuilds.

**Before.**

    import { omniviewExternals } from '@omniviewdev/vite-plugin';
    export default defineConfig({ plugins: [react(), omniviewExternals()] });

**After.**

    import { omniviewBundleV1 } from '@omniviewdev/vite-plugin';
    export default defineConfig({ plugins: [react(), omniviewBundleV1()] });

**Plugin changes.** List `omniviewBundleV1()` after the other plugins, and take `omniviewExternals()` out where both are listed. A package that `additionalShared` named is compiled into the plugin's own bundle. Remove `@omniviewdev/providers`: the window holds the providers, and a page adds none.

**Development workspaces.** `omniview-dev` 0.37.0 cannot start a host checkout that has this change: `workspace up` answers `launch_failed: open …/packages/omniviewdev-providers/package.json: no such file or directory`. Use `omniview-dev` 0.38.0, or the one that `task dev:cli:build` makes in that checkout, before the host checkout moves past 0.37.0. A workspace that was moved first works again with the newer one.

**First-party plugins.** `omniview-plugin-containers` still uses `omniviewExternals()`, and moves with its page. Kubernetes, AWS, Karpenter, GitHub Actions and the SDK's template list `omniviewBundleV1()` alone.

### `@omniviewdev/runtime`: the entries of the old window (host v0.38.0)

**What broke.** The root entry, `/api`, `/models` and `/runtime` hold only what the host's own window imports. The hooks, contexts, router, activity cards, extension registry and clients of the old window are gone, with the peers `@omniviewdev/base-ui` and `react-router`. No contract surface changes: `/ui/v2`, `/ui/pages/v1`, `/ui/extensions/v2` and `/ui/testing` are as they were.

**Why.** The host refuses a bundle that imports the root entry since v0.37.0, so nothing could still use them.

| Before | After |
|---|---|
| `useResources`, `useResource`, `useSchemaFields`, `useEditorSchema` | `useBinding` of `/ui/v2`, with a `resources`, `object` or `schema` binding |
| `useResourceMutations`, `useExecuteAction` | `runAction`, or `callAction` for a quiet read |
| `usePluginRouter`, `Link` | the routes of `contributionV1`, `openResource`, and the kit's links |
| `usePluginData`, `useScopedSettings` | `pluginData`; `settings` of a page's context |
| `useMetricStream`, `useResourceMetrics` | `useSignalQuery`, `useTableSignalDemand` |
| `useLogSession` | `openSignalLogs` |
| `useConfirmationModal` | the kit's `ConfirmDialog`; for an action, the question that `runAction` asks |
| `useRightDrawer`, `useBottomDrawer` | the kit's `Sheet` |
| `useExec`, `useNativeExec` | none: a page has no call that opens a terminal |
| `showAppError`, the activity cards | `parseAppError`, and the page's own message |

**Plugin changes.** Remove `@omniviewdev/base-ui` and `react-router` where only the runtime asked for them, and import from `@omniviewdev/runtime/ui/v2`. A plugin whose page still runs on the old window stays on `@omniviewdev/runtime` 0.36 and Omniview 0.36.

**First-party plugins.** `omniview-plugin-containers` still imports the root entry: its page is one of the old window. Kubernetes, AWS, Karpenter and GitHub Actions import none of these entries.

### `host/ui-extensions@2`, `host/ui-runtime@2`, `host/extension-manifest@2`: the old author forms (host v0.37.0, in place)

**What broke.** The four builders, `targets`, `when` as a list, `useBinding({ of })` and `fill` on a menu action are gone. The majors stay: the owner approved the removal before the first stable release of these surfaces.

**Why.** One form says each thing, and the types of another plugin come from `plugin.yaml`.

| Before | After |
|---|---|
| `defineViewOffer`, `defineMenuOffer`, `defineItemOffer`, `defineCellOffer`, `defineOffer(point.protocol, …)` | `defineOffer(point, { … })` |
| `targets: [point]` | the first argument; an offer on two points is two offers |
| `targets: [{ point, when }]` | `defineOffer(point, { when })` |
| `when: [{ type }, { serves }]` | `when: { type, serves }` |
| `when: [{ field: 'kind', equals: 'Thing' }, { field: 'tags', includes: 'on' }]` | `when: { facts: { kind: 'Thing', tags: { includes: 'on' } } }` |
| `when: [{ label: 'tier' }]`, `[{ label: 'tier', equals: 'web' }]` | `when: { labels: { tier: { exists: true } } }`, `{ labels: { tier: 'web' } }` |
| `when: [{ linked: 'gadgets' }]`, `[{ linked, of }]` | `when: { linked: 'gadgets' }`, `{ linked: types({ owner, provider, type }) }` |
| `action: { kind: 'openView', point, offer: 'tools' }` to a view of your own | `opens: 'tools'` |
| `linked: { kinds: ['gadgets'] }` | `linked: ['gadgets']` |
| `linked: { of, kinds }`; a column's `value: { linked: { of, kind } }` | `linked: [kubernetes.nodes]`; `value: { linked: kubernetes.nodes }` |
| `useBinding({ of, source: 'object' })` | `usePageObject()` |
| `useBinding({ of, source: 'object', handle: row.handle })` | `useObject(row)` |
| `useBinding({ of, source: 'resources', type })` | `useObjects(kubernetes.nodes)` |
| `action: { kind: 'action', id, fill: { node: 'id' } }` | `action: { kind: 'action', id }`; the action declares `Accepts` and plans its changes ([actions](../actions/AUTHORING.md#act-on-what-a-person-chose-on-the-lent-connection)) |

**Plugin changes.** Raise the runtime, kit and vite plugin together. Run `omniview-requires` in the UI project and commit `ui/src/requires.gen.ts`, which names each type that `requires` of `plugin.yaml` asks for. Rewrite `ui/src/extension.ts` and the views by the table. A packed `extensions.v2.json` without `fill` means the same as before. An item that has `fill` is left out.

**First-party plugins.** Karpenter, AWS, GitHub Actions, the SDK's UI template and the four test contributors of Kubernetes.

### Packaging (K4): plugin archives (host v0.37.0 / SDK v0.66.0)

**What broke.** Nothing: no surface changes its major. A release archive is now made by `ov plugin pack`, which adds `contract.json`, what the plugin uses, at its root.

**Why.** Each archive then says what it needs, and one packager decides what an archive holds.

**Before.**

    # your own script: copy files into a folder, then tar it
    tar -C stage -czf dist/my-plugin-linux_amd64.tar.gz .

**After.**

    ov plugin pack --binaries build --version 1.2.3

**Plugin changes.** Take the SDK release that has `ov plugin`; build the binaries as `build/<os>_<arch>/plugin[.exe]` and the UI with `omniviewBundleV1()`; run `ov plugin pack`; remove your own tar steps. A host from before this entry installs such an archive, except a theme bundle, whose strict member rule refuses the file.

**First-party plugins.** Kubernetes, AWS and Vault move in their own changes.

### `sdk/tools@3` → removed (host v0.37.0 / SDK v0.59.0)

**What broke.** The tools lane is gone: the SDK's `pkg/v1/tools`, `proto/v1/tools`, the `omniview.sdk.tools.v3` service and the `tools` capability, and the host's tools controller. A manifest that lists `tools` is refused with `unknown capability "tools"`, and a process that announces it fails its start.

**Why.** An agent reaches a plugin's work through its connection and plugin actions, which the hub admits, asks about and records like a window's run; a second lane with its own catalog, deadlines and delegation had no first-party user.

**Before.**

    tools.RegisterPlugin(plugin, tools.Tool{Descriptor: action.Descriptor{ID: "status", Scope: action.ScopeConnection, ConnectionOwner: "owner"}, Handler: readStatus})
    capabilities: [resource, tools]

**After.**

    Config.ConnectionActions: action.Descriptor{ID: "status", Scope: action.ScopeConnection, ConnectionOwner: "owner", Description: "…", ParamsSchema: …, Presentation: action.Presentation{Agent: new(true)}}
    capabilities: [resource]

**Plugin changes.** Move each tool to `ConnectionActions` or `PluginActions` with `Presentation.Agent: true`, a params schema and a description; a tool with `ConnectionOwner` becomes a connection action with the same owner; drop `tools` from `capabilities`.

**First-party plugins.** None used it.

### `sdk/link@1` → `sdk/link@2` (host v0.37.0 / SDK v0.47.0)

**What broke.** `KindAWSLogsGroup` (`aws.logs.group`) is removed, and `aws.ec2.instance`, `aws.ebs.volume`, `aws.efs.filesystem`, `aws.efs.accesspoint` and `aws.vpc.id` refuse an identifier that is not in lower case; `KeyField` gains `When`, a `KeyCondition`, and the kinds of AWS read the forms that a body carries.

**Why.** A log group named by its name alone joined the groups of two accounts as one resource, `SG-0123abcd` is a name and joins no group, and a condition lets a field be read for the records it is about: a Service of type `LoadBalancer`, a volume of one driver.

**Before.**

    link.KeyField{Kind: link.KindAWSLogsGroup, Path: "LogGroupName"}
    link.KeyField{Kind: link.KindAWSVPCID, Path: `metadata.annotations.example\.test/security-groups`, Split: ",", Relationship: "uses"} // read for every Service, of any type

**After.**

    link.KeyField{Kind: link.KindAWSARN, Path: "LogGroupArn"}
    link.KeyField{
        Kind: link.KindAWSVPCID, Path: `metadata.annotations.example\.test/security-groups`, Split: ",", Relationship: "uses",
        When: &link.KeyCondition{Path: "spec.type", Values: []string{"LoadBalancer"}},
    }

**Plugin changes.** Rebuild on SDK `v0.47.0`. Hold and refer to a log group by its ARN, `arn:<partition>:logs:<region>:<account>:log-group:<name>`. Write AWS identifiers in lower case, or leave the field to count them as values its kind refuses. Declare `When` where a field is about one type of record. The condition travels with the key declarations, under `linkKeys`, and `WireVersion` is unchanged: a host built on an SDK before `v0.47.0` refuses a catalog that declares one, and a host from this change reads it in the scan of the body that reads the keys. A record that does not meet a condition gives no key of the field and counts nothing. See [`docs/links/MIGRATING.md`](../links/MIGRATING.md) and the SDK's [migration table](https://github.com/omniviewdev/plugin-sdk/blob/v0.47.0/docs/plugins/MIGRATING.md).

**First-party plugins.** `omniview-plugin-kubernetes` (links L3, PR 3) and `omniview-plugin-aws` (links L3, PRs 4 and 5) move on `v0.47.0` in the same release train: the first declares conditions, the second holds log groups by ARN.

### `sdk/resource@4` → `sdk/resource@5` (host v0.37.0 / SDK v0.45.0)

**What broke.** The relationship vocabulary of `DerivedLink.Relation`, `ResourceType.Links` and `RelationshipDescriptor.Type` is closed, `LinkRelationController` and `LinkRelationMember` are removed, `DerivedLink` carries a `Direction`, `RelationshipExtractor.Method` is an `ExtractorMethod`, and the resource wire moves from `4` to `5`.

**Why.** A relationship now has one meaning and one direction for every plugin, so the host reads a link without knowing which plugin wrote it.

**Before.**

    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: uid, Target: owner}
    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationMember, Target: member}

**After.**

    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: uid, Target: owner}
    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationMemberOf, Direction: resourcev2.EdgeIncoming, Target: member}

**Plugin changes.** Rebuild on SDK `v0.45.0`. Rename `LinkRelationController` to `LinkRelationOwns` and `LinkRelationMember` to `LinkRelationMemberOf`. Set `Direction` on every derived link: `EdgeIncoming` when the object that carries the link is the owned one or the member, `EdgeSymmetric` for `same_resource` alone. Use a relation of the closed vocabulary (a core type, or `<plugin>.<name>`) and set `Method` to `MethodFieldPath`, `MethodLabelSelector` or `MethodLabelSelectorObject`. The host takes a relation of a plugin's own only when its prefix is the ID of that plugin and every declaration of it names one direction; it records no edge of another and lists it among the relationships it does not record. A plugin on wire `4` and a host on wire `5` refuse each other's first call. The SDK's [migration table](https://github.com/omniviewdev/plugin-sdk/blob/v0.45.0/docs/plugins/MIGRATING.md) lists every change.

**First-party plugins.** All three move on `v0.45.0` in the same release train: `omniview-plugin-kubernetes` (PR 2k), `omniview-plugin-aws` (PR 2a) and `omniview-plugin-vault` (PR 2v). The last two declare no relationship and need only the new pin and a rebuild.
