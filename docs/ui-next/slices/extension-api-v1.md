# UI extension points v1: author guide

On `main` (#805, then the EX track, #844 to #869: [`status/EX.md`](../status/EX.md)); not released. This is the guide for the plugin author, whether you publish a place (an **owner**) or add to one (a **contributor**). What the host does with your declarations, the limits it enforces and the security model are in the [host reference](extension-runtime-v1.md); running a plugin in the development workspace is in [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext). Nothing here is written for the shipped shell (`ui/`), whose extension registry is a different system.

## What you can build

| The person sees | The owner supplies | The contributor supplies | Choosing it |
|---|---|---|---|
| A card in an Overview | A `section` point in an Overview | A scalar feature: `{ label, value }` | A visible, eligible card asks once for its pair. |
| A tab on a detail page | A `view` point on the page's tab strip (`detail-tab`) | A Body, drawn with the kit | Mounts the Body inside the page. An offer that declares `linked` is given its own resources that the page's resource is linked to. |
| A menu item in a page header (detail, overview, list), a list row, a custom page's menu or a terminal session's menu | A `menu` point | An item: information, `opens` (a view), `openLinked` or a command | Shows information, opens a contributed view or a linked resource, or runs the contributor's code: the host asks first only when the offer declares `confirm`, and otherwise runs the command as chosen. |
| A view in the owner's sidebar tree | A `view` point on the owner's sidebar (`sidebar`) | A Body | Pushes one owner-hosted location in the same tab; Back returns to where the person was. |

A **point** is a place an owner publishes. An **outlet** places it in a live view, with the **facts** the owner publishes for it. A contributor's **offer** is one piece of content; a **binding** targets one point with it. A **protocol** fixes the kind, the facts and the result, and its major version is its meaning.

**The install is the permission (A28).** There is no approval step, grant, pin or signature for an extension: an installed, enabled, running plugin's declared points and offers are active, from the registry, from a file or from the development workspace alike. The owner's declaration is the control, and a person can turn any extension off ([Debugging](#debugging)).

| Change | Who releases |
|---|---|
| Another item, tab or view at a published point | The contributor only. |
| A new place, fact or read for a surface the host already has an outlet for | The owner publishes it once; later contributors reuse it. |
| A new kind of place, or a native operation | The host; a point ID alone does not create one. |

## Who writes what

| Role | File | Imports |
|---|---|---|
| Owner's contract publisher | A small npm package, packed on its own | Value builders from `@omniviewdev/runtime/ui/extensions/v2`; the points are its named root exports. |
| Owner's page author | The owner's `ui/src/entry.ts` and page hooks | The points; the pure outlet builders `outlet`, `tabOutlet`, `menuOutlet`; `extensionRootOf`, `pluginData` (the owner's own saved data) and `callAction` (one action of the owner's backend, run once) from `@omniviewdev/runtime/ui/v2`, **in owner code only**. |
| Owner's descriptor | `ui/src/extension.ts` | `definePlugin({ id, points })` with the points imported from the package root. |
| Contributor's descriptor | `ui/src/extension.ts` | The points from the owner's package root, exact version; the `define*` offer builders. No owner page or backend import. |
| Features | `ui/src/features.ts` | Types only from the SDK; `@omniviewdev/runtime/ui/v2` and nothing else of the runtime. |
| Views | `ui/src/views.tsx` | React and `@omniviewdev/kit` (the host's instances); `@omniviewdev/runtime/ui/v2` for the contributor's own data. |
| Build | `ui/vite.config.ts` | `omniviewBundleV1()` from `@omniviewdev/vite-plugin`. |

`@omniviewdev/runtime/ui/extensions/v2` is a pure library subpath: bundle it, do not expect a shared singleton. The ordinary page contract (`contributionV1`, `assets/entry.js`) is described in [`n19-plugin-seam.md`](n19-plugin-seam.md) and is unchanged. A plugin with no page, only extension offers, is **route-less**: it needs no home, rail entry or `entry.js`.

## A worked example

The conformance pair that the host's tests build with the real packager (`packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts`, `ui-next/plugins/fixture/src/entry-extension-owner.tsx`): the owner `fixture-x-owner`, which publishes points through the contract package `@fixture/owner-points`, and the route-less contributor `fixture-y-peer`. The excerpts are trimmed; names are the fixture's.

**1. The owner publishes the places** (the contract package, `src/points.ts`, re-exported from its root as `terminal`, `details` and `cpu`). Facts are strings, numbers or lists of strings; `optional` names the ones the owner may not know.

```ts
import { defineProtocol, definePoint } from '@omniviewdev/runtime/ui/extensions/v2';

const fields = { kind: 'string', manager: 'string', tags: 'list' } as const;
const workload = { fields, optional: ['manager', 'tags'] } as const;

export const ctx = definePoint('fixture-x-owner', 'actions',
  defineProtocol('fixture-x-owner/actions@1', { kind: 'menu', ...workload }),
  { label: 'Context actions', placement: 'context-menu' });

export const tab = definePoint('fixture-x-owner', 'tabs',
  defineProtocol('fixture-x-owner/details@1', { kind: 'view', ...workload }),
  { label: 'Detail tabs', placement: 'detail-tab' });

export const cpu = definePoint('fixture-x-owner', 'cpu',
  defineProtocol('fixture-x-owner/cpu@1', { kind: 'section', fields: { used: 'number', capacity: 'number' }, schema: { label: 'string', value: 'string' } }),
  { label: 'CPU', placement: 'overview-section' });
```

The owner's own `ui/src/extension.ts` lists them: `definePlugin({ id: 'fixture-x-owner', points: [cpu, details, terminal] })`, the points imported by name from `@fixture/owner-points`.

**2. The owner places them in its pages.** A list gives every row a menu point, says where each row's own page is, and what to call the row; the detail page gives its facts to a tab strip, a header menu and the Overview.

```ts
// list page definition
rowOutlet: (row) => menuOutlet(terminal, { kind: 'Thing', manager: row.manager, tags: row.tags }),
rowDetail: ({ name, uid }) => ({ page: 'thing', params: { name }, key: uid }),
rowLabel: (row) => row.name,

// detail page definition                       // detail page view (ready only)
tabPoints: ['tabs'],                            extensionScopeKey: uid,
                                                tabOutlet: tabOutlet(details, facts),
                                                headerMenuOutlet: menuOutlet(terminal, facts),
                                                tabs: { overview: { kind: 'overview', sections: [...],
                                                  outlets: [outlet(cpu, { used, capacity: 10 })] } },
```

**3. The contributor declares offers** (`fixture-y-peer`, `ui/src/extension.ts`). One builder, `defineOffer(point, options)`: what an offer is comes from the point. `requests` is the most it will be given (left out: nothing), `when` which facts must hold (left out: everywhere).

```ts
import { definePlugin, defineOffer } from '@omniviewdev/runtime/ui/extensions/v2';
import { cpu, details, terminal as menu } from '@fixture/owner-points';

const tools = { requests: ['kind', 'manager'], when: { facts: { kind: 'Thing', manager: 'tools' } } } as const;
const note = defineOffer(menu, { ...tools, label: 'Describe', action: { kind: 'info' } });
const showEdges = defineOffer(menu, { label: 'Show edges', requests: ['manager'], when: { facts: { manager: 'other' } }, opens: 'detail' });
const fact = defineOffer(cpu, { label: 'Used', requests: ['used', 'capacity'] });
const detail = defineOffer(details, { label: 'Edges', requests: ['kind'], linked: ['items'] });
const purge = defineOffer(menu, { label: 'Purge cache', requests: ['kind', 'manager'], when: { facts: { kind: 'Task' } },
  action: { kind: 'command', confirm: { title: 'Purge the cache', body: 'Everything the peer cached is lost.', verb: 'Purge', destructive: true } } });

export default definePlugin({ id: 'fixture-y-peer', offers: { note, 'show-edges': showEdges, fact, detail, purge } });
```

**4. The contributor implements the content.** A function per scalar offer or command in `features.ts`, a component per view in `views.tsx`, each exported under its offer key. The facts arrive as `input`; a command reads its own plugin's backend through the runtime copy bound to it.

```ts
// ui/src/features.ts
import type plugin from './extension.js';
import type { OfferInput, OfferResult } from '@omniviewdev/runtime/ui/extensions/v2';
import { listConnections } from '@omniviewdev/runtime/ui/v2';
type Offers = typeof plugin.offers;

export function note(input: OfferInput<Offers['note']>): OfferResult<Offers['note']> { return { text: input.manager ?? 'N/A' }; }
export function fact(input: OfferInput<Offers['fact']>) { return { label: 'Used', value: String(input.used ?? 'N/A') }; }
export async function purge(input: OfferInput<Offers['purge']>): OfferResult<Offers['purge']> {
  const own = await listConnections({});
  return { ok: true, message: `Purged ${input.manager ?? 'nothing'}: ${String(own.length)} connection stays with its own backend` };
}
```

```tsx
// ui/src/views.tsx
import type { ViewProps } from '@omniviewdev/runtime/ui/extensions/v2';
import type plugin from './extension.js';
type Offers = typeof plugin.offers;

function Detail({ input, linked }: ViewProps<Offers['detail']>) {
  if (linked.state !== 'ready') return <p>{input.kind} {linked.state}</p>;
  // `partial`: something that could hold a link is not listed yet, so the rows may not be all of them, and none is not "none".
  return <div><p>{input.kind}{linked.coverage.partial && ' (not all is listed yet)'}</p><ul>{linked.rows.map(row => <li key={row.handle}>{row.name}</li>)}</ul></div>;
}
export { Detail as detail };
```

**5. The build writes the manifest** (`assets/extensions.v2.json`) beside `extensions.js` (exports `note`, `fact`, `purge`) and `views.js` (exports `detail`). Two of its bindings, as the packager's own test asserts them:

```json
{ "offer": "note",  "target": "fixture-x-owner/actions", "when": [{ "field": "kind", "equals": "Thing" }, { "field": "manager", "equals": "tools" }] }
{ "offer": "purge", "target": "fixture-x-owner/actions", "when": [{ "field": "kind", "equals": "Task" }] }
```

**6. What the person sees.** The Overview of a thing has a card `Used`. Its tab strip has `Edges` after the owner's tabs, mounted when selected. The ⋯ menu of a thing whose manager is `tools` has `Describe` after the owner's items and a separator; choosing it shows a notice from `fixture-y-peer`. A task's menu holds `Purge cache`: the host asks first in its own dialog (`From fixture-y-peer · <task name>`, the verb in the danger tone, focus on Cancel), runs the function once, and tells what it returned as a notice. `Show edges` on a row whose manager is `other` opens that row's page, selects `Edges` and, with Back, returns to the list.

**7. Run it.** `OMNIVIEW_UI=next task dev SERVER=true` in the workspace's host checkout, with `omniviewBundleV1()` in the plugin's `vite.config.ts` ([Build, install and develop](#build-install-and-develop)). Open the Extensions page to see every state ([Debugging](#debugging)).

## Kinds, facts and conditions

| `kind` | `placement` | An offer supplies | Notes |
|---|---|---|---|
| `section` | `overview-section` | A feature returning `{ label, value }` | |
| `menu` | `context-menu` | An action (`info`, `openLinked` or `command`), or `opens` | |
| `view` | `detail-tab` or `sidebar` | A Body | Only a `detail-tab` view or an `overview-section` offer may declare `linked`. |
| `item` | `status-bar` or `top-bar`, the points the host declares (`hostPoints.statusBar`, `hostPoints.topBar`) | A feature that watches and emits `ItemV1` (status bar) or `TopItemV1` (top bar); its action is `info` or `command` (a command is a second export, `<id>Command`: see [A command on an item](#a-command-on-an-item)), or it `opens` a view (see [A view from an item](#a-view-from-an-item)) | Only the host declares these points, and the protocol of each is published by the placement catalogue: an offer names it and defines nothing, and a plugin declares no point and no protocol under `host`. |
| `view`, `menu`, `section` | `resource-tab`, `resource-item`, `resource-section`, the host's points of a resource (`hostPoints.resourceTab`, `.resourceItem`, `.resourceSection`) | A Body, an action, or a feature returning `{ label, value }` | See [The host's points of a resource](#the-hosts-points-of-a-resource). |
| `view` | `resource-panel`, `connection-panel`, the host's points for a panel (`hostPoints.resourcePanel`, `.connectionPanel`) | A Body in a frame of the host's | See [Panels](#panels). |
| `cell` | `list-column`, the host's point of a list (`hostPoints.listColumn`) | Data alone: no code of yours | See [Columns on another plugin's lists](#columns-on-another-plugins-lists). Not drawn yet. |

### Facts of a type

An owner states facts of types of its own once, and any offer at a point of the host that is at a resource (tab, item, card, panel) may name the set, request its fields and test them. The owner writes nothing for each page or row, and no outlet: the host reads the values from what it holds of the object.

```ts
// The owner, in its contract package
export const podFacts = defineProtocol('kubernetes/pod-facts@1', {
  kind: 'facts',
  types: types({ provider: 'kubernetes', type: 'k8s:/pods' }),
  fields: { phase: 'string', restarts: 'number' },
});
definePlugin({ id: 'kubernetes', facts: [podFacts] });

// A contributor
const logs = defineOffer(hostPoints.resourceTab, {
  label: 'Logs', facts: podFacts,
  requests: ['name', 'phase'],
  when: { facts: { phase: 'Running' } },
});
```

- **A field is a fact that the owner's catalog declares** for the type (`ResourceType.Facts`): a string, a list of strings or a number. Flags and maps are not told. A name of a fact of the host's points (`id`, `name`, `type` and the others) or `labels` is refused when it is built.
- **The set says where the offer is:** on the resources of its types, of the plugin that publishes it (a set about another plugin's types is never matched). The offer writes no `type` test. It counts as one of no four: a condition keeps its four tests.
- **A fact is requested like any other** (`requests`), and `when.facts` tests a requested field, as at an owner's point. Every one is optional: an object may have none.
- **Not read yet is not "no".** A page has no points until the host has said what it holds of the object, so an offer that tests a fact comes with the others and nothing moves to make room for it later. A chosen tab keeps its place while the host has yet to answer of a fact or a label that it asks, as after an update of its plugin. While the host has nothing current to say, what is drawn stays as it was last read. A row's menu says "Reading…" until the host has answered of the row. An object that the host has read and that has no such fact, or one of another kind, does not match.
- **Only what the owner publishes is told.** An offer carries the fields it requests, of the set it names, and its types. It fits where those fields are in the owner's set with the same kinds, and those types are among the set's: a field that was added to the set and that the offer does not request is nothing it needs of an older owner. So an owner adds fields and types under the same id, and every offer built before stands. An offer whose set the owner does not publish is listed as waiting. One that asks what the set does not have, or names another major, is refused with a sentence. To remove a field, a type or to change a kind, publish a new major.
- **A change of a requested value draws the offer again.** A view is mounted anew, so what a person scrolled or typed in it is lost, and a card's feature runs again. Test and request facts that hold still (`phase`), and request a count that moves (`restarts`) only where the offer shows it.
- **A command can be refused because a fact moved.** The host holds every value a command is sent against its own reading, and a menu keeps the values it was opened with. A command requests facts that hold still, or none. The build warns of both.
- **A set must say what the catalog says.** A field whose name or kind the type does not declare, or a type that the catalog does not have, never matches. In a plugin in development the window's console says so, and the Extensions page counts the connections that serve a set's types.
- **A fact is not masked.** The values of fields that are marked write-only are withheld from records, not from facts: an owner that copies such a value into a fact publishes it. Any plugin reads any published set, and nothing asks the person; the Plugins page names the sets a plugin shares and reads.
- **No fact of a sensitive type or of one hidden from agents is told**, whatever the owner publishes.
- An older Omniview leaves out the offers that name a set, and the rest of the plugin loads.

### Panels

A panel on the page of a resource, or on the Overview of a connection, of a plugin that need not be yours. On the page of a resource it is a closed heading after the cards, above Relationships: a person opens it, and it stays open on every resource of that type. Closed, no code of yours runs and you are told nothing. A panel of a connection stands on a page of kind `overview`, as closed headings after the page's own content. A connection whose first page is of kind `custom` has no place for one, and the Extensions page says "No overview page". Such a panel is told the plugin and the connection and no object: it reads types with `useObjects`, and `usePageObject` is refused.

```ts
const pools = types({ provider: 'kubernetes', type: 'k8s:karpenter.sh/nodepools' });
const karpenter = types({ provider: 'kubernetes', type: 'k8s:karpenter.sh/*' });

const limits = defineOffer(hostPoints.resourcePanel, { label: 'Limits', size: 'small', when: { type: pools } });
const fleet = defineOffer(hostPoints.connectionPanel, { label: 'Karpenter', size: 'medium', when: { serves: karpenter }, opens: 'about' });
```

- `label` is the heading, 1 to 24 UTF-16 units. `size` is the height of the body: `small`, `medium` or `large`, 5, 10 or 15 rows. Longer content scrolls inside.
- A panel of a resource names the types of its pages in `when.type`, as a column does. A panel of a connection names no resource, and its `when` says which connections it is on (`serves`, or the facts `plugin` and `connection`).
- `opens` is the id of a view offer of your own: the heading offers it, in the same connection. It is a view at a sidebar (where it is bound to more than one, the one of the page's plugin), or, for a panel of a resource, the tab you add to that page with `hostPoints.resourceTab`, which the heading switches to.
- `order` places the panel among the others, as at every host point.

Draw the body with the kit's `PanelBody`, which keeps the frame's height through loading, not shared, not known, failed and your content:

```tsx
import { PanelBody } from '@omniviewdev/kit';
import { linkedRead, readField, usePageObject } from '@omniviewdev/runtime/ui/v2';
import type { PanelProps } from '@omniviewdev/runtime/ui/extensions/v2';

export function limits({ input }: PanelProps<Offers['limits']>) {
  const pool = usePageObject();
  return <PanelBody read={pool} select={record => readField(record, ['spec', 'limits'], limitsOf)} empty="No limits">{limits => <Meters limits={limits} />}</PanelBody>;
}
```

- `readField(record, path, map?)` answers the value, `absent`, or `notKnown` where it was held back, cut or not read whole. `linkedRead(linked, type)` makes the rows of one linked type a read for `PanelBody`.
- A row that the page's plugin lends carries `target`: `<Link to={row.target}>` opens it, and names no connection.
- `PanelProps` is `ViewProps` with `refreshes`, the count of the person's Refresh, for what is read once.
- The body is as high as its `size` says and scrolls inside. Do not set a height of your own.
- A panel that draws nothing after 5 s is shown as not known; one that fails or does not load says your plugin's name and offers Retry.

### Columns on another plugin's lists

A column on the list of a type that need not be yours. **Omniview does not draw them yet:** the manifest is taken, and the Extensions page lists each offer as waiting.

```ts
const when = { type: types({ owner: 'acme', provider: 'acme', type: 'widgets:/cogs' }) } as const;
const claims = types({ owner: 'acme', provider: 'acme', type: 'widgets:acme.io/claims' });
const pool = defineOffer(hostPoints.listColumn, { label: 'Pool', value: { label: 'acme.io/pool' }, when });
const claim = defineOffer(hostPoints.listColumn, { label: 'Claim', width: 'wide', when, value: { linked: claims } });
```

An offer names where its value comes from. It has no export, is handed no facts, and no module of yours is loaded for it. A value that only your own backend could work out is not offered.

| Value | What it is | Rules |
|---|---|---|
| `{ label }` | A label of the row's own resource | A label key: no space. |
| `{ linked: type }` | The names of what the row is linked to | One type, not a pattern: of your own plugin as its text, or of the plugin whose lists the column is on as `types({ owner, provider, type })`: then every `type` selector names that plugin, and `requires` in `plugin.yaml` asks `get` for it (the build refuses the offer otherwise). It counts among the 64 types your plugin reads links of. |

`label` is the header, 1 to 24 UTF-16 units, with no control or format character. `when` must test the `type`; it may also test `labels` of the row and what the connection `serves`, up to four tests in all, and nothing of what a row is linked to. `width` is `narrow` (88 px), `normal` (144) or `wide` (200), `normal` where there is none; `align: 'end'` and `order` (0 to 100) are the rest. A person ticks a column before it shows. One plugin has at most 8 columns on a type, and a list shows at most 24. **The offer's id is what a person's saved columns keep:** an offer under another id is another column.

### The host's points of a resource

A tab on the page of a resource, an item in its ⋯ menu and in a row's menu, and a card in its Overview, on every page of a type, also where the type's owner declares no point. An offer names the point and nothing of a plugin:

```ts
const tab = defineOffer(hostPoints.resourceTab, {
  label: 'Versions', requests: ['type', 'id'],
  when: { type: types({ provider: 'acme', type: 'widgets:/cogs' }) },
});
```

A tab of another plugin says "From <your plugin's name>" in its tip and to a screen reader, as a card says the name on itself. A row's menu that opens before the host has answered of the row shows one disabled "Reading…" row, which your items take the place of when the answer comes. The menu keeps its edge at what opened it: opened downward your items come below the row's own, opened upward above them, so nothing a person is about to press moves. When the host has not answered in 10 seconds the row goes, and a later answer adds nothing to that menu. The host takes at most 64 `label` tests of one resource, shared among the plugins that ask: an item whose test is past them is left out.

The tab and the menu items are on the detail pages and list rows of every plugin, and on the host's own list and page of a type that no plugin wrote a page for, for any contributor, also one that owns no type. The host's page shows no value of a sensitive type, nor of a type whose plugin cannot read one object by its ID. Where the type has an action or a Delete, or a plugin offers something at these points, the page reads the object's identity and no part of its body, and a contributor is told what the host reads of that identity: opening the page of a sensitive object so makes the plugin read that object, which its cluster can log in an audit log.

A card is in the Overview of the same pages, after everything of the page's own: the owner's sections and cards, the host's sections and Relationships. It is a label and a value, as at an owner's `overview-section` point, so a card that was offered there works here with its target and conditions changed: its feature returns `{ label, value }`, reads `linked` as its second argument, and fails or takes too long on its own card alone. The card says its plugin's name. The page's Refresh asks every contributed card again, one at an owner's outlet too, so a feature must be safe to run again. A page shows at most 6, and 2 of one plugin, taken by `order` and then by plugin id. A card that comes to apply while the page is open is added after those on screen, whatever its `order`, and a card on screen is not replaced while it applies: on a full page the late one waits until there is room. The name on a card is the one the plugin is installed by. Two cards are asked at a time, of two plugins where two wait, and each has its 5 s from when it is asked. A page of a connection, which names no resource, has none.

A page or a row has these points when it gives a `record` (`DetailPageViewV1.record`, `ListPageViewV1.record`) of the connection it is read in, with an incarnation; it needs no `extensionScopeKey` and no outlet. The record names the object and nothing else is taken from it: every fact is the host's own reading of the object at that address, so a record the host holds nothing of has no points until it does. The record is read from a source the window holds: what no source holds any more, also after a read was refused, has no points. A page keeps its points, and the chosen tab, while it has nothing current to give: `record()` answers nothing while the page takes in a change of its object, and a page may leave `record` out while it reads again. They go at once when the page says there is nothing to read (denied, not found, failed), shows another object, or the host no longer holds it. A list's row is asked about when a person shows intent (the pointer resting on the row, or the focus in it), so a menu opened before the answer has the host's items the next time. An item that stops applying while its menu is open stays in its place, disabled; a menu that also holds actions of the owner closes when those change. A row's menu has the host's points after the owner's actions. A menu item that opens the tab selects it on the page, or opens the row's own page (`rowDetail`) with it selected. A command's question names the resource by the host's name for it, and the host tests `type` and `label` again before it asks. An item of the status bar or the top bar cannot open a tab of a resource: the build refuses it.

The facts are `plugin`, `connection`, `resourceType` and `resourceKey` (as in the bars), `provider` and `type` (the resource's own, plain: what a selector names), `id`, `name`, `scope` (a list of `<dimension>=<value>`) and `version`. All but `plugin` and `connection` are optional, and no fact is added to them but those of a [set of facts](#facts-of-a-type) that the offer names. An offer may give an `order` (0 to 100, 50 where there is none); a tab and a card may declare `linked`. A menu item that opens a view names one of its own plugin's by its id (`opens: 'tools'`): a tab, bound to `hostPoints.resourceTab`, or a sidebar page, bound to a sidebar point. A sidebar page opens as [a view from an item](#a-view-from-an-item) does, so the menu item is there only where the window has that sidebar mounted, in the connection of the resource. Each point counts its own limits: 4 tabs, 12 items and 6 cards on a page, and 3, 3 and 2 of one plugin.

**Facts.** A protocol declares `fields` with the tags `'string'`, `'number'` and `'list'` (a list of strings). A fact is a string, a finite number or a list of at most 64 strings of at most 256 UTF-16 units: no resources, nested objects, `null`, functions or credentials. A contributor is handed *owner-declared ∩ offer-requested*, copied into a frozen snapshot; a key outside that set is absent, not `undefined`. `0`, `''` and `[]` are real values. The type of what the owner hands is exact (`PointContext<typeof point>`); what the contributor is handed is a subset (`OfferInput<typeof offer>`).

**Three states, never confused.** `optional` names fields the owner may not know, for a section as for a tab and a menu. A fact is *known* (in the context), *unknown* (the key is absent: nothing is copied, so `Object.hasOwn(input, 'zone')` tells it from an empty string, and a card that draws a value for what is not known says so itself) or *wrong* (present and not of its declared type or bounds: no fact, never coerced). A condition on an unknown fact does not hold. A card or item that requests a **required** fact the owner did not give is listed and never handed to your code: the card says "Information unavailable." Omit an unknown optional fact, not the whole outlet.

The same three states apply to a sidebar point's facts, which the owner's hook `useOutletContext` answers: an object is known; `undefined` is *not known yet* (the host keeps what it last knew, lists no entry that has a condition before the first object, and shows a restored view as loading, not unavailable); a hook that throws or suspends, or none, is *no facts* (every condition fails; an entry with none is listed). Unknown is never true.

**Conditions.** `when` says where an offer applies: one object `{ type?, serves?, linked?, labels?, facts? }`, left out for every page of the point. A `when` that several offers share is declared with `as const` (as is every value written apart from the offer that takes it): without it the compiler reads `'Thing'` as any string and `exists: true` as any boolean, and the build refuses. Every member must hold, at most 4 tests in all (each label and each fact is one). `facts: { kind: 'Thing', tags: { includes: 'on' } }`: each named field declared by the point and requested by the offer (a test of the resource or the connection, below, names no field). A string or number fact is written as its value (a finite number, or a string of at most 256 units). A list fact is written as `{ includes: '…' }`: one string of at most 256 units that the list holds as a member, exactly. The one form on the other kind of field is refused at build, with the offer and the field named. No regex, label selector, disjunction or callback (a list of selectors is the one "any of"). A non-match is **no item**, not a disabled one: nothing reveals that a condition would have matched. Only this binding is affected; conditions are checked again on selection.

**Tests of the resource and the connection.** Beside facts and links, a condition may test what its outlet is at. They need no `requests`, hand the offer nothing, and count among the four tests.

| `when` | Holds when | At which points |
| --- | --- | --- |
| `type: selector or list` | the resource of the point is of a type that matches | the host's points that name a resource: the status bar, the top bar and the three points of a resource. Never a point a plugin declares |
| `labels: { key: value }`, `labels: { key: { exists: true } }` | the resource has the label with the value, or has the label. A boolean is refused | the same |
| `serves: selector or list` | the connection the point is read in has a type that matches | every point read in a connection, those that plugins declare too |
| `linked: type` | the resource of the point is linked to one of the type | a point of a resource |

A selector is `{ provider, type }`: one provider, with no wildcard, and a type that is exact, `<prefix>/*` (every type that begins with the prefix and a slash) or `*`, compared byte for byte. A list is 1 to 16 selectors of one provider and holds where one does; `types(selector)` names a selector once for several offers, and `owner` in it names the plugin that lends the type. The packager and both decoders refuse a test where it can never hold, such as `type` at a point a plugin declares, whoever declares it and whatever its placement: the rule is asked of the point a binding names. An owner whose own page should be tested by type has the host's point on the same page. The manifest writes the tests as a list and the selectors as lists.

`type` and `serves` have three answers: yes, no and not known. A saved sidebar view opens as loading while its connection, its catalog or the owner's facts are on their way; then as itself, or as "`<connection>` does not serve this." A view on screen whose connection stops serving what it asks says so, and comes back by itself when the connection serves it again, as when a custom resource definition is removed and installed again. One whose connection is closed says "`<connection>` is not connected." and connects nothing. Where the connection's catalog could not be read, or was read and does not say whether the type is there, it says "Couldn't read what `<connection>` serves." and Retry reads it again. The slot overlay says of a place that draws none of its offers "Waiting to hear what `<connection>` serves" while the catalog a `serves` test there needs is on its way, "Couldn't read what `<connection>` serves." where it came without an answer or the read failed, "Not known yet" while a `label` of the resource is not known, and "Does not apply here" otherwise: a test of every offer bound there says no. An offer that another test already rules out does not make the place wait. A sidebar entry that tests only `serves` does not wait for the owner's facts hook. `type` is not known where the page has no resource. `serves` is not known while the connection is not connected or its catalog is not read, and where no listed type matches and a selector of the catalog's `unread` overlaps the test. An offer whose answer is not known is not drawn; one that is already drawn stays until there is an answer. A connection that ends, or starts again, takes its answers with it. The catalog is read once for each connection that a drawn point or the menus of a page on screen ask about, again when the host tells a new catalog revision, and never for a connection that is not open. For a connection that nothing else reads, the host reads the catalog again when the plugin publishes facts of the connection, which it does when its catalog changes.

A `labels` test works at the host's points only, as `type` does: a menu, a tab, a section and any other point a plugin declares refuse it (on a list of Nodes, use a fact the owner publishes, such as `labelKeys`). A label has the same three answers, and is asked only of a resource the window shows while its connection is connected. It is yes where the resource has the label (with that value, where one is written) and the host may record it: a label whose key or value names a credential, and every label of a sensitive type, is no, also with `{ exists: true }`. It is not known while the host holds nothing of the resource: the host opens no source for it. The window is given yes or no, never a value or a list of labels, and is told when an answer changes.

**A later version.** A host never refuses an installed plugin for what it does not know. A manifest made for a later Omniview loads as far as this one understands it: a point, offer or binding with an unknown member, word or test is left out, with what depends on it, and the Extensions page lists its place as "Needs a newer Omniview". So a new test is not there on an older host, and the rest of your plugin is. Omniview 0.37 is the first release that reads `extensions.v2.json`. What a later version may add is in [the contract](../../contract/extensions.md).

**Compatibility.** The SDK path `/v2` and the manifest's `schemaVersion: 2` are the contract generation; the protocol major (`id@1`) is the meaning. Input keys, optionality, result shapes, units and kind are immutable for a major: change one by publishing a new major and a new point if both must coexist. A contributor built against another definition of the same protocol ID than the owner now declares is refused for that one binding and no other, with a sentence that names both sides.

## Owners: placing points

Publish points as in step 1, keep each point's inferred `const` type in the package's `.d.ts` (a `: PointRef` annotation erases what a consumer needs), and list them in `definePlugin({ id, points })`. A compiler step records `{ package, version, export }` for each point from the actual named root export; that locator is for developers and is never a runtime import or authority.

An outlet is placed with the pure builders, which return exactly `{ point, context }` and check the context against the point's fields (an extra key from a variable is a type error):

| Surface | Where you put it | Notes |
|---|---|---|
| Detail tab strip | `DetailView.tabOutlet = tabOutlet(point, facts)` | One strip per detail page. Owner tabs stay first. Needs `DetailView.extensionScopeKey`. |
| Detail or overview header ⋯ | `DetailView.headerMenuOutlet = menuOutlet(point, facts)` | Contributed items follow the owner's behind a separator and cannot reorder or remove them. The ⋯ is drawn for them alone when the owner has none of its own. A plugin built before this member loads and gets no header menu from `DetailTabContent.menuOutlet`, which the host no longer reads. |
| List header ⋯ | `ListPageViewV1.headerMenuOutlet` | Keep the same object while the facts do not change. Needs the list's connection connected. |
| List row | `ListPageDefinition.rowOutlet(row)`, with `rowMenu(row)` for the page's own items | One menu for the table: the host asks when a row's menu opens, from the row in memory, and again while it is open when the rows change. The scope key is `getRowKey(row)`. A row with no point and no items is no trigger. |
| Row's own page | `ListPageDefinition.rowDetail(row)` = `{ page, params?, key? }`; `DetailPageDefinition.tabPoints` | See [A tab on a row](#a-tab-on-a-row). |
| What a command is chosen for | `ListPageDefinition.rowLabel(row)`; a header's own heading or title; `CustomPageContextV1.extensions.menu`'s fourth argument `about` | See [Commands](#commands). |
| Overview section | `DetailTabContent.outlets` on the `kind: 'overview'` arm, `outlet(point, facts)` | Of a detail page and of an overview page. The first four are read; a repeated point is ignored (a console line). Not more than four cards in all. |
| Custom page's menu | `context.extensions.menu(outlet, scopeKey, own, about?)` | Call it **inside** the definition of a kit `useMenu`, or a `PageHeader`'s `extendMenu.items`, and nowhere else. Answers `own` with what contributors offer after a separator, or `own` itself when nothing is offered. Pass `[]` for the items to add alone. The landing is a custom page. |
| Sidebar | `contributionV1.sidebar.outlet` (the local ID of one `view`/`sidebar` point) and `useOutletContext(context)` | Lists the owner's eligible entries after its nodes, and each other plugin's in a tree of its own under the owner's: give a page a short label of its own, since the tree already says your plugin's name. A tab of such a page is titled "<label> · <plugin>". A view that moves within itself names its tab with `useViewTitle` of `ui/v2`: an object by reference, or the words of a place. A view keeps parameters in its tab's address and opens your other views with them ([A view with parameters](#a-view-with-parameters)). Not the landing or the connection picker. |
| Terminal session | `contributionV1.panel.sessions.terminal.useMenuOutlet(origin)`, and `ctx.panel.terminal.open({ record, route, params, title })` to start a session with a verified origin | Return `{ extensionScopeKey, extensionRoot, outlet }` or `undefined`, for the session and surface asked about (`'session-tab'` or `'terminal-body'`: two distinct points if you offer both). A local shell, an ended or detached session and a restored one with no verified origin get the native menu only. `title` is optional and names the session's tab: give the place the shell is in (`orders-api/app`), so that shells of one resource in two places are not twins (`orders-api`, `orders-api (2)`). The host's text gate cleans it and cuts it at 200 characters; absent, or nothing once cleaned, the tab is named by the resource's id. It is no selector and no part of `route`, `params` or the origin. |

Rules for every outlet: place object-scoped mounts only from a ready record that matches the route's object, connection and incarnation; never from loading, denied, not-found, failed, retained or wrong-connection data. `extensionScopeKey` is a nonempty opaque string of at most 256 UTF-16 units, stable for one object and new when it is replaced; it is no route, permission or prop, and the host never says it to a person. A related read needs `DetailView.extensionRoot = extensionRootOf(record)`, from the live record the native collection issued (a clone, a retained record or a matching string is not a witness); without it the Body mounts and is told `unavailable`. The root is not passed to a contributor and is not saved in a route.

**What a menu offers where.** Information and commands are offered on every surface, and an item of the status bar or the top bar carries information or a command too, run by a press on the item. An item that opens a view is offered only where there is somewhere to open it: a **sidebar** view on a page read in a connection (a list's rows and header, a custom page of scope `connection`); a **tab** where the page has its strip (a detail page's header) or on a list row whose list says where the row's page is. A landing, read in no connection, has no sidebar: information and commands only. A known-ineligible destination is not offered. An item of a bar that opens a view has only the sidebar, and where the window has none to open it in, the item shows its value as a mark that is no button ([A view from an item](#a-view-from-an-item)).

### A tab on a row

A list says where each row's own page is with `rowDetail`: build the row's link target and this value with **one** function so the two cannot disagree. `params` name the object as the page's `identity` does and nothing else, and the page opens in the connection the list is read in: a parameter naming a connection, or one the page would drop, is your error. `key` is the key the detail page gives its object (`DetailView.extensionScopeKey`); absent, it is `getRowKey(row)`, so a list keyed by a read whose page names objects by a uid of its own states it. The row's menu then offers the items that open a tab of that page, and choosing one opens the page in the tab the menu was opened in (a push: Back returns to the list, even where another tab shows that page) and selects the contributor's tab once the page is ready and settled. A page that states `tabPoints` is offered only tabs of those points. Where the page does not show the tab (it names another key, does not place the tab for the object, or the object was not found) the person gets one notice from the contributor, "That view is not available for <object>.", and the console says once which keys differ. A list with no `rowDetail` offers a row no tab item; nor does a card of a custom page. `rowDetail` answers the same for as long as the row has its key.

## Contributors: offers

| Builder | Takes | Returns |
|---|---|---|
| `defineOffer(point, options)` | A point, the host's (`hostPoints`) or a plugin's | One offer. What it may say depends on the point's kind: `label` and `requests` for all, `when` and `order` for all; `linked` for a view or a section; `action` or `opens` for a menu item or a bar's item; `size` and `opens` for a panel; `value`, `width` and `align` for a column. |
| `definePlugin({ id, offers })` | Offers keyed by **local offer ID** | The default export of `ui/src/extension.ts`. |

One offer is for one point, not a union of points. An offer that is on two points is two offers.

`defineOffer` returns data, preserving literal types: what you wrote, with the point. A `when` can test only a requested field. At one point the eligible offers come after the owner's own entries, ordered by ascending qualified offer ID (`<plugin>/<offer>`, ASCII byte order), never by label, install order or time, except that at a place the person may arrange (the detail tab) the offers they ordered come first and the offers they hid are not shown, and take no place of a cap. An offer for an owner that is not installed waits (state `Waiting`); it is not a request to install it.

**Information** (`info`): a function `(input, signal) => { text }` named for the offer key. It runs only when the item is chosen; opening and arrowing a menu run nothing. The host aborts obsolete work and discards a late result **and** a late failure. A feature must be read-only: cancellation does not undo side effects.

**`opens`** has no handler, URL, page or parameter. It names a view offer of the **same contributor** (`opens: 'tools'`); the manifest writes it as the action `openView`. The host rechecks both bindings and derives the destination from the owner: no origin, wrong object, incompatible point or withdrawn binding means no navigation, never a guess or a fall back to either plugin's home.

**Views.** A Body is a synchronous function component taking `ViewProps<O>`: `input`, `graph` (`ctx.graph` for your plugin), on the page of a resource `anchor`, and `linked` only if the offer declares it. `graph.linked({ target: anchor, types })` answers what a key links to that resource of your plugin's own resources, read as your offer's `when: { linked }` is: of now, by keys, without recorded facts, ten at most. It is the only read offered from `anchor`, and it stops when the page's visit ends. It is drawn as a component under a local boundary and is **never called** to find a label. It receives no `CustomPageContextV1` or connection handle (its own parameters and views are [hooks](#a-view-with-parameters)), and not the owner's `LinkProvider` (an `href` resolved under it could disclose the owner's connection); local controls are fine, navigating as the host is not. Use the host's React and kit: no portals into the owner's chrome, global styles or listeners, Wails, network, raw runtime APIs or externally actionable links. Name components freely and export them under the offer keys (`export { Detail as detail }`; a legal ID that is not a JS identifier is `export { Body as 'deployment-status' }`).

**Linked resources.** A view or a section offer may declare `linked`: a list of types, or `{ types, relationships?, includeWeak? }`. A type written as text is one of your own plugin's. The host joins the keys of the page's resource with your resources and answers each offer on its own: `linked` (a view's prop, a section's second argument) is `{ state: 'unavailable' | 'loading' | 'failed' | 'not-recorded' }` or `{ state: 'ready', rows, coverage, truncated }`. A row carries the `handle` that opens the resource and no address (`useObject(row)` reads the whole object of either ([Reading what the page's plugin lends you](#reading-what-the-pages-plugin-lends-you))); `relationship` and `sense` say how it is linked. The links are those that keys make. Where the page is of your own plugin, the relationships that your plugin declares between its types are among them too, as for a lent type (below). An empty `ready` with `coverage.partial` is not "none": something that could hold a link is not listed yet. A row that you were shown stays while its type is not listed again, and leaves once it is and the row is not in the answer. A condition of `when` may be `{ linked: kind }`, which holds unless the host says there is no such link; it holds on a detail page only. At most 64 types and 32 selections over a plugin's offers and conditions. The rows of an offer are the first ten over all its `kinds` together, so a kind with many can push another out (`truncated` says that there are more): where you need to see each kind, ask one kind per offer.

**Types of the page's plugin.** With `types({ owner, provider, type })`, a view or a section offer reads what the page's resource is linked to among the types of the plugin whose page it is on, though your plugin owns none of them, and need own no type and no connection at all. A condition names them the same way: `when: { linked: cogs }`. All types of one list are your own, or all of one plugin's; another plugin's type written as text is refused.

```ts
const cogs = types({ owner: 'acme', provider: 'acme', type: 'acme:/cogs' });
const claim = defineOffer(facts, { label: 'Claim', when: { linked: cogs }, linked: [cogs] });
// features.ts: (input, linked) => linked.state === 'ready' && linked.rows[0] ? { label: 'Claim', value: linked.rows[0].name } : …
```

Your manifest requires those types of that plugin with `get` (`requires.connections`, `optional` if the rest of your plugin does without them), and it exports them. A type that is not exported, one that is sensitive or hidden from agents, one you did not ask for, and `of` another plugin than the page's are all answered the same: the type is in `linked.notLent`, with no row and no count, and a condition on it does not hold. The other types still answer. You are given the relationship, the type, the name and a handle: no field of the object, no label, no address and no name of the connection (`connectionLabel` is empty). The person's own access bounds it: a resource they cannot read is no row. The links are one hop, in the connection of the page alone: those that keys make, and the relationships that the page's plugin declares between its types, held by either end. A declared one is a reference that names its target (a field, a label's value, a derived link): a selector match is no row. Its row has no `via`, and a pair that a key and a declaration both join is one row, the declared one. With recording off for that connection the declared relationships are read from the connection as it is now, as the Relationships section reads them. While a type that could be linked is still being listed, or the host does not yet know what the types declare or may lend, the answer is `partial` and a condition holds: it is not "none". `partial` also means that resource history is off, where `coverage.historyOff` says so: the links that keys make are then not followed, asking again does not bring them, and where no declared relationship links the page's resource the state is `not-recorded`. A "none" means nothing that Omniview reads: the relation of a derived link to a type that the history does not follow is none, as in the Relationships section.

**Opening a row.** A view opens a resource that the page's resource is linked to, one of yours or a lent one, with the kit's `Link`, naming the row by its handle: `<Link to={{ linked: row.handle }}>{row.displayName}</Link>`. It is a real link: the host gives a row of your own the address of the resource's page (a lent row's link has no address), and a person's press (a click, Enter, a middle click) opens it as a link to the resource would, in the tab the modifiers choose; a script's press (`anchor.click()`) opens nothing. Only the rows that view was given in `linked` open; a link to another handle is its text, and one whose resource no page shows has a mark that says so. A view has no `openResource`, and a section, which the host draws, has no link. Only `Link` takes a handle: the kit's rows and cells (`ListRows`, `IdentityCell` and the like) refuse one by type, so put a `Link` in the title. For example, the AWS tab on a Kubernetes Ingress page declares `linked: { kinds: ['vpc::v1::SecurityGroup', 'acm::v1::Certificate', 'elbv2::v1::LoadBalancer'] }` and draws each row as `<Link to={{ linked: row.handle }}>{row.displayName}</Link>`.

### Commands

A `command` item is the one contribution that does something other than read, so the host frames it. The manifest says whether to ask first; the host asks in its own dialog **before any code of yours is read**, runs your function with the facts of the point, and tells the person what came of it as a notice in your plugin's name, wherever they are by then.

```ts
const purge = defineOffer(menu, { /* label, requests, when */
  action: { kind: 'command', confirm: { title: 'Purge the cache', body: 'Everything the peer cached is lost.', verb: 'Purge', destructive: true } } });
// features.ts: (input: OfferInput<O>, context: CommandContextV1) => Promise<{ ok: true, message?: string } | { ok: false, reason: string }>
```

| | Rule |
|---|---|
| Asking | Only when the offer declares `confirm: { title, body, verb, destructive? }`: at most 120, 1,024 and 32 UTF-16 units, none blank; `destructive` only `true`. A `confirm` on `info` or `openView` is refused. The dialog is the host's: your words, the item's label, `From <plugin>` and what the command was chosen for, each through the host's text gate (one line, no escapes). `destructive` draws the verb in the danger tone with the focus on Cancel. Cancel, Close and Escape run nothing and say nothing. |
| What it was chosen for | A **name**, never a key. A row: `rowLabel(row)`. A header: the page's heading (the object's name where the page has one, else its kind word; an overview page, its connection's name where known) or a list's title. A custom page's menu: the `about` the owner gave, else the page's title. A terminal: its title. A row with no name, or an `about` that is nothing once cleaned, leaves the subject out. A key is an identity (a uid, the hash of a read) and is never said. |
| Input | `OfferInput<O>`, frozen: the facts the point declares and you requested; a row's for a row. Nothing of the owner. |
| Context | `{ signal, openPage(page, params?, connection?), copyText(text) }`, frozen. `openPage` opens a page of **your own** plugin in a new tab that does not take the focus (at most 16 parameters of at most 1,024 characters; **eight pages for a run**, the ninth throws; "<Plugin> has no page <page>." when you have none, as a route-less contributor does not). `copyText` puts at most 64 KiB on the clipboard **once for a run**; the platform may refuse it long after the choice (WebKit wants a recent gesture) and it then throws. A command can replace the person's clipboard, so the host says so first in the notice ("Copied N characters to the clipboard."), whatever you answer. |
| Result | `{ ok: true, message? }` or `{ ok: false, reason }`; each text at most 512 units, through the text gate, `reason` nonblank, no other member, getter or symbol. `ok: true` is an information notice (the message, else "<label> finished."). `ok: false`, a throw (its own `message`, one line) and an answer that is no outcome are error notices and a failure of `<plugin>/<offer>` in Problems. The notice is titled with the item and its subject, so two results with the same words are two notices. |
| Time | 60 s; then `signal` aborts and the person is told "It did not finish within 60 s." |
| One at a time | While it runs the item is offered disabled ("Running…") in every menu, wherever the person goes; the same item for another subject runs beside it. |
| Before it starts | From the choice to the moment your code is given the facts, the choice must still stand: your plugin neither withdrawn nor replaced, the offer on, the facts as asked, the page, tab and connection on screen. Otherwise nothing runs and nothing is said. |
| After it starts | None of that matters. Switching tabs, leaving the page, closing the menu or a change of the facts (your command may flip the fact that gates its own offer) leave it running, and the result is told wherever the person is. **Four things stop it**: your plugin's load ending, the offer being turned off, the window losing its connection to the host, and the 60 s deadline. The first three are silent (`signal` aborts, `openPage` and `copyText` throw, nothing is told). |
| Your backend | Only through the bound runtime copy ([Reading your own plugin's data](#reading-your-own-plugins-data)). It is fenced per **load**, not per run: after the deadline, a turned-off offer or a lost connection a call your code still makes is refused only once your load is withdrawn. A command that wants to stop must watch `signal`. Cancellation is not a rollback. |

### Opening what is linked

A menu offer with `action: { kind: 'openLinked' }` has no export: the host draws it. It names the type to open in `when: { linked: 'certificates' }`, a type of your plugin that the resource must be linked to. In the menu of a resource's page and of its row in a list, your plugin has one row, **Open linked**, with a submenu: the links are read when it opens, and it lists up to five linked resources of yours as `Open <name>`, then how many more, which leads to the resource's Relationships; or it says that nothing is linked, or that the links could not be read. The offer's `label` is not drawn, and the offer takes one of your places in the menu even when nothing turns out to be linked. The links are read when the submenu opens, for the resource the row is then, and are not read again when an entry is chosen: it opens that resource. Your code is told nothing: not that the menu opened, not the resource, not the choice. It is not offered where the host does not know which resource a menu is of.

### A command on an item

An item of the status bar or the top bar may carry a command too (`action: { kind: 'command', confirm? }`), and then everything above holds: the question, the context, the outcome, the notice, the 60 s. An item already exports its `watch` under its id, so the command is a **second export**, under the id and the word `Command`:

```ts
// extension.ts
const sweep = defineOffer(hostPoints.statusBar, { label: 'Sweep', requests: ['connection'],
  action: { kind: 'command', confirm: { title: 'Sweep the cache', body: 'Everything the plugin cached is lost.', verb: 'Sweep', destructive: true } } });
// features.ts
export const sweep: ItemWatchV1<Offers['sweep']> = (input, emit) => { emit({ text: 'Cache', icon: 'trash' }); };
export const sweepCommand: ItemCommandV1<Offers['sweep']> = async (input, context) => ({ ok: true, message: 'Swept.' });
```

| | Rule |
|---|---|
| When it runs | For a press on the item, and for nothing else: not for a chord, the palette, a timer or the item's own `watch`, and the host offers it no chord. Its code is read when the press asks for it; it is in the module the `watch` was read from. |
| What it was chosen for | The bar and, when the offer asked for the `connection` fact and the tab on screen has one, that connection. The host's question says so. It authorises nothing. |
| One at a time | While it runs the item shows its busy mark and a press does nothing, whatever tab the person is in. |
| The name | `<id>Command` is the export of the item's command, so no other offer may have that id: the build and the window refuse a manifest where one does, naming both offers. |

### A view from an item

An item of the status bar or the top bar may open a view of your plugin when it is pressed (`opens: 'tools'`), named as a menu item names one: the id of a view offer of your own plugin, bound to a sidebar point. It has no second export: the item's `watch` is its one function, and the view's code is in the `views` module like any view's.

```ts
// extension.ts
const tools = defineOffer(sidebar, { label: 'Tools' });
const alerts = defineOffer(hostPoints.topBar, { label: 'Alerts', requests: ['plugin'], opens: 'tools' });
export default definePlugin({ id: 'my-plugin', offers: { tools, alerts } });
```

| | Rule |
|---|---|
| Where it opens | In the sidebar the window has mounted now, which is the sidebar of the plugin on screen, for the connection of the tab on screen. The point is another plugin's (the item's target is the host's), so the build and the window check what a menu's check does, minus the owner: the view is an offer of your own plugin, at the point it is bound to. |
| Where it does not | A `detail-tab` point, a sidebar that is not the one mounted, or a tab with no connection where the sidebar is read in one: the item is a mark that shows its value and its tip, never a button that does nothing, and a press on it is nothing. The window asks again whenever the page on screen or its connection changes. |
| When its code is read | The view's code is read by the window when the person arrives at the view, as for any sidebar view, and never for an item that is only drawn. The item's `watch` is read after the first paint like any item's. |
| What a press checks | Like every choice, the press takes a lease of its own at the item's point with the facts as they are then, and the item must still apply to them. Nothing of yours runs for a press. |

## Reading your own plugin's data

A view or feature that imports `@omniviewdev/runtime/ui/v2` is not linked to the entry the owners' pages share. The host links one frozen copy for each load of the contributor in a window, in which:

- but for [what the page's plugin lends you](#reading-what-the-pages-plugin-lends-you), every hook that takes a plugin ID (`useConnections`, `useConnectionReadiness`, `useConnectionMetadata`, `useResourceTypes`, `useResolvedResourceTarget`, `useResources`), the `ownerPluginID` of the metric hooks (`useMetricCatalog`, `useMetricObservation`, `useTableMetricObservation`: the measurements of your own resources), the `request.plugin` of `openLogSession`, the plugin of every subject of `useSignalCatalog`, `useSignalQuery` and `useSignalEvents`, the `ownerPluginID` of `useTableSignalDemand` and the `plugin` of `openSignalLogs` is **your plugin**, whatever you pass or leave out; naming the owner or any other reads your own backend all the same. Reads use the window's query cache, in the partition of your plugin ID;
- `listConnections({ plugin? })` is `useConnections` for code that is not a component (a command): asked once, as your plugin;
- the pure helpers (`isCancelledError`, `jsonToValue`, `parseAppError`, `valueToJSON`) and a frozen `ErrorTypes` are passed through;
- `extensionRootOf`, `pluginData` (an owner's own saved data), `callAction` and `runAction` (running an action of the backend), `openResource` (a view opens a row with `Link`, above) and `telemetry` are absent, and a build that imports any of them is refused by name (a type-only import goes through). The host tells every window and session `plugin/data/changed` (`{ pluginID, key }`) after any plugin's write, so code in a window can see THAT a plugin wrote a key, and when, and never the value. The owner's connection ID is a fact only when its point publishes it;
- a plugin with no backend (the capability `ui` alone) has nothing to read: the call fails with "It has no backend, so it has no data to read.", which the host attributes to your offer;
- when your load is withdrawn (reload, update, uninstall, the window going) the copy answers "Its load was withdrawn, so it can read nothing more.", so does every function a hook handed you (`connect`, `retry`, `refresh`, `refetch`), and a log session you opened and the signal reads of your views are closed. A view that merely unmounts keeps no hook running; close a session you opened in the effect that opened it;
- the host counts your calls per load (how many, how many were refused or failed, the latest by name and time) for the Extensions page. A failure a hook hands you as state (`error`, `phase: 'error'`) is yours to show and is not counted.

## Reading what the page's plugin lends you

In a contributed view, three hooks read objects of the page's plugin, though your plugin serves none of them and has no connection. A tab is on the page of a resource and reads all three; a view of the sidebar is on a connection and has no resource of its own, so `usePageObject` is refused there (`UNSUPPORTED`):

```yaml
# plugin.yaml: what you ask of the page's plugin. An operation of one grant never reaches a type of another.
requires:
  connections:
    - plugin: acme
      optional: true
      grants:
        - { operations: [catalog, get, enumerate], resource_types: ['acme:/cogs'] }
        - { operations: [catalog, get], resource_types: ['acme:/pegs'] }
```

```ts
import { useObject, useObjects, usePageObject } from '@omniviewdev/runtime/ui/v2';
import { acme } from './requires.gen.js';

// The page's own resource.
const own = usePageObject();
// The whole object of a row: of `linked`, or one that `useObjects` listed. With no row nothing is read, and the state is `idle`.
const claim = useObject(row);
// The objects of one type, in the connection of the page.
const cogs = useObjects(acme.cogs, { fields: ['/metadata/name'], updates: 'none' });
```

- **`requires.gen.ts`** is written from `requires` of your `plugin.yaml`: one constant for each plugin you ask of, with each exact type under its last part (`acme.cogs`; where two have one last part, those with a group take it, `acme.pods_metrics_k8s_io`), and the types that `useObjects` takes. The dev server writes it, and `omniview-requires` (in your UI project) writes it where no dev server has run. Commit it. A build refuses one that says something else than `plugin.yaml`. A group (`acme:shop.io/*`) gives no constant: name an exact type of it with `types()`, or as a literal `as const`. A group itself is never read.
- Your manifest requires the type of that plugin (`requires.connections`) with `get` for an object and `enumerate` for a list, and that plugin exports it. No connection, plugin or address is named: they are the page's. The host's Go side holds the type, the operation, the two plugins and the person, not which page the window is on. A list with no `scope` is all of the connection, also where the person chose fewer in the owner's sidebar.
- The three hooks take what `useBinding` takes of the records it delivers (`fields`, `noBody`, `facts`, `displayName`, `conceal`), and answer what it answers.
- You are given a copy. What the owner's schema marks write-only is `[withheld]`, so is a text that is itself a copy of an object where the schema marks any place. What the owner's own page would cover (a value whose name, shape or place says that it may be secret, a serialized object kept as text) is `null`, and the record's `covered` names it by its JSON pointer: do not read such a `null` as absent, and a record with more such values than the host lists has an empty body and partial coverage. A record has no display name, no facts and no visuals, and the plugin's own sentences of a failure or a limit are replaced by the host's. A type that is sensitive or hidden from agents is never lent, even where the owner exports it. With the Kubernetes plugin that is so for ConfigMaps as well as for Secrets.
- The read is of the person: what they may not read, you may not. It joins the source that the owner's own views read, so it costs the owner's plugin nothing more, and it follows the object as they do. A plugin holds at most 16 lent views in a window.
- Each read has one state. **A value that is not `ready` says nothing about the object: do not draw it as off or as none.**

| State | `state.phase` | `state.error.reason` |
|---|---|---|
| Loading | `loading`, `idle` | |
| Ready | `ready` | |
| Not shared with your plugin: not required, not exported, sensitive, or of another plugin than the page's | `denied` | `not_lent` |
| The owner is not running | `unavailable` | `not_running` |
| The person has no access | `denied` | |
| The object is gone, or another has its address | `not-found`, `replaced` | |
| Failed | `failed`, `unavailable` | |

- When the lending ends while the view is open (a plugin is stopped or updated, the requirement or the export is gone, the type became sensitive), what was told is forgotten and the state says why. `refresh` asks again.
- A section offer (a card) is a function, not a component, and cannot read this way: it has the facts of its point and `linked`. `useBinding` reads your own plugin alone.

### Testing a view

`createViewDouble` of `@omniviewdev/runtime/ui/testing` draws a view with what you say it reads, and is as strict as the host with what a view is told: a record holds only the `fields` that were asked for, no display name or facts, and `null` where a value is covered; a list of another plugin's type is refused; and a read you did not describe throws with the type or the row in it.

```tsx
import { render } from '@testing-library/react';
import { createViewDouble } from '@omniviewdev/runtime/ui/testing';

const view = createViewDouble({ object: node, objects: [[acme.cogs, [cog]]], rows: [[cogRow, cog]], linked: [cogRow] });
// The double gives the view its `graph`, `linked` and `refreshes`.
const screen = render(view.draw(Node, { input: {} }));
view.answer({ object: { state: 'stale', data: node, asOf: '2026-12-27T06:00:00Z' } });   // the mounted tree draws again
view.reads;                                                // ['object', 'objects acme:/cogs', 'row "…" (acme:/cogs)']
```

An object is written as its owner writes it (`{ metadata: { name: 'a' } }`) or as a record. A read is in a state: `'loading'`, `'denied'`, `'not-found'`, `'unavailable'`, `'failed'`, or `{ state, data, reason, asOf, coverage, truncated, covered }` (`{ state: 'denied', reason: 'not_lent' }` is "not shared"; with no reason it is "no access"). The plugin of the page is the owner of the first type in `objects`, or `page`.

## Build, install and develop

`omniviewBundleV1()` compiles `ui/src/extension.ts` and its roles; with no descriptor, a project builds as an ordinary page. List it last in `plugins`. The project's `tsconfig.json` must include `src/extension.ts` and set `strict`, `strictNullChecks`, `strictFunctionTypes`, `noImplicitAny`, `exactOptionalPropertyTypes` and a checked emit (`noEmit` or `noEmitOnError`); the build refuses otherwise, and says which file to write when a contract package is not pinned in `package.json`. It reads the descriptor and the emitted export names, **never executing** descriptors, owner packages, features or Bodies; owner contracts are read from the locked package's `exports` and types, as named root imports (private paths, deep imports, fabricated locators, non-literal declarations and version ranges are refused).

| Asset | When | Contract |
|---|---|---|
| `assets/extensions.v2.json` | The plugin declares extensions | Closed UTF-8 JSON, at most 256 KiB, never hand-edited. |
| `assets/extensions.js` | A section, `info` or `command` offer | One anonymous self-contained `System.register`; exports the named functions. At most 1 MiB. Imports only `@omniviewdev/runtime/ui/v2`. |
| `assets/views.js` | A view offer | One anonymous `System.register`; exports the named components. At most 1 MiB. Imports only `react`, `react/jsx-runtime`, `react/compiler-runtime`, `@omniviewdev/kit` and `@omniviewdev/runtime/ui/v2`. |
| `assets/entry.js` | An ordinary page exists | The existing page ABI; a route-less plugin needs none. |

No dynamic import, worker, CSS injection, external asset, second React or `react-dom`. Local pure code is bundled. Optional assets are written atomically and a previously declared one that is no longer declared is removed. A refusal names the specifier or the field (for example `Extension manifest condition on "tags" of offer "gated": expected includes, not equals, for a list field`) and happens again at install, with the same closed decoder. The wire grammar and its bounds are in the [host reference](extension-runtime-v1.md#the-manifest-and-what-the-host-admits).

**Dev mode.** In the development workspace a linked plugin serves its own page and its extension files from its Vite dev server: no archive, no install, no flag. Run, in the workspace's host checkout, the one command

```sh
OMNIVIEW_UI=next task dev SERVER=true
```

with `omniviewBundleV1()` in the plugin's `ui/vite.config.ts` (a version of `@omniviewdev/vite-plugin` that ships it). An edit mints a new generation and the page and contributions are swapped in place (about 0.2 to 0.8 s, no Fast Refresh); a mounted contributed view that an edit replaced says "View unavailable" until Retry or a new visit mounts the new generation, as an update of an installed plugin does. A failed build is shown in the window for a plugin with a page. The workspace section [A linked plugin in the new UI](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext) is the reference for the supervisor, the vendored tarball rules and what stops a start; the archive runtime (`--plugin-runtime archive`) installs what it builds and publishes it as any install does.

## Debugging

Answer "why is my contribution not showing" in the app, in this order.

1. **Extensions page** (palette: Extensions). Lists the points of every running plugin by owner, with the extensions at each in host order, each in a state and two lines: what is wrong and what to do about it; for an active one with a condition, "Shows when …". For a plugin linked to its source tree, it also says when no open connection serves a type that a condition names (`In none of 2 open connections: acme:cogs/cog`), which is how a misspelled type shows; the tip lists every type, with "not known" where a catalog could not be read. The details are its times (a slow step says so), a failure's stage and time, its backend calls and the generation it came from, and what a menu item does (shows information, opens a view, or runs a command that asks first). A search and state filters; a switch per extension. It says only a running plugin's extensions are listed and lists installed plugins that are not running, with the reason.
2. **Slot overlay** (palette: Show extension slots, `Mod+Shift+E`). Numbers every place a plugin may extend the window with a badge and keeps a legend (`Extension slots · N`) that says who fills each place, and with which condition, or that it is empty. Hover a row and its place lights.
3. **Problems** (the bottom panel) lists each refusal, failure and slow step as `<plugin>/<offer>` at `<owner>/<point>`, with the message of a thrown `Error` (one line of at most 200 characters; any other thrown value is called a non-Error value).
4. **Plugins page**: each plugin's card says what it declares and what it adds, and why it cannot say (not running, or its manifest was refused).

| State | Meaning |
|---|---|
| Active | Declared, compatible, on. It shows where its condition holds; active is not "showing". |
| Waiting | It binds to a point no running plugin declares yet. |
| Refused | The manifest did not decode, changed under one generation, or the native read failed; or the offer was built for another definition of the protocol than the owner's. |
| Failed | A step threw, timed out or answered what is not valid; the sentence names the stage. |
| Off | A person turned it off. |
| Over the limit | No place can show it, or as many offers of its contributor as the limit come before it and apply wherever it does. It names them. |

**Switches.** Settings → Extensions has `Plugin extensions` (all on or off) and the Extensions page switches one offer (`<plugin>/<offer>`, saved in the setting `disabled`); both apply at once, with no reload and no prompt. Starting with `OMNIVIEW_DISABLE_UI_EXTENSIONS=1` publishes no source at all, whatever the setting says, and the Plugins page card says so. A turned-off offer leaves its places, withdrawing a mounted tab or a menu that listed it, and does not select a tab again when it is turned on.

## A view with parameters

A view that you add to a sidebar has an address, and can keep parameters in it, as a custom page keeps them in `context.route.params`. Offer one view for each entry you want in the sidebar, and link from any of your views to another with its parameters.

```tsx
import { Link } from '@omniviewdev/kit';
import { useViewParams } from '@omniviewdev/runtime/ui/v2';

// In any view of yours on a page of the connection: `page` is the id of your offer.
<Link to={{ page: 'map', params: { item: name } }}>Show on the map</Link>

// The view of the offer `map`.
const readItem = (kept: unknown) => (typeof kept === 'object' && kept !== null && 'item' in kept && typeof kept.item === 'string' ? kept.item : undefined);

export function Map() {
  const [item, setParams] = useViewParams(readItem);
  return <Chart chosen={item} onChoose={(next) => setParams({ item: next })} />;
}
```

| | Rule |
|---|---|
| What is kept | Short texts by name: at most 16, name and value at most 1,024 characters each, no control character, the whole address at most 8 KiB, and never `connection`. A call that does not fit is ignored whole, with a console line: nothing is cut. A saved tab or a link that does not fit opens the view without parameters. |
| Where | In the tab's address: Back and Forward, a restart, Duplicate tab, a move to another window and a copied link (the tab's menu, Copy link, in a browser: nothing can open an address in the app's own window) bring them back. A link your view draws has no address of its own: you are not told the connection. A connection switch and an uninstall of your plugin drop them. An app that predates parameters keeps the tab and opens the view without them. |
| Reading | `parse` is handed `unknown`: what is there was written by an older build of yours, or by whoever typed the link. Answer `undefined` for what you cannot read; a plugin in development is told. |
| Writing | `setParams(next, options)` takes the whole set. `history` is `replace` (the default) or `push`, a step that Back leaves; `push` takes a person's press and replaces without one. The view stays drawn and keeps its state, its typed text and the title it gave its tab. `setParams` is another function after the tab or the window was hidden. |
| Opening | A `Link` to `{ page, params }`, or `useOpenPage()(target, { newTab })` for a button or a menu item. Only your own views, of the sidebar of the connection, as the sidebar offers them now; else the window says the view is not available. Each takes a person's press. The host asks your grants anew for the view it opens. |
| Surfaces | Parameters are a sidebar view's alone. A tab of a page or a panel has none, and can link to your sidebar views. |
| Safety | **Parameters only choose what is shown.** Never run, confirm or prefill an action from them. **Put no password, token or other secret in them**: they are saved to disk and are in every copied link. |

Two tabs of one view differ by their parameters alone, and the person sees two tabs of one name: give each a title of its own with `useViewTitle`.

A test draws such a view with [`createViewDouble`](#testing-a-view): `params` is what the address holds, `view.params` what the view has written there, and `view.opened` what it asked to open. The double drops empty values and checks none of the limits above: a write that the app ignores whole still shows in `view.params`.

A host that predates this has no `useViewParams` and no `useOpenPage`: test for them.

## What a contributor can never get

The owner's route, connection object, credentials, `ContextV1`, page context, the page's `setParams`, `LinkProvider`, backend or runtime copy, or its native root witness and scope key. Another plugin's backend: its own, only. Terminal bytes, keystrokes, scrollback, selection, argv, environment, working directory, session IDs or reattach keys, and exec, kill and paste callbacks. A route, URL, page of another plugin or arbitrary parameters to navigate there (your own views of the sidebar are [the exception](#a-view-with-parameters)), a shell command, a React node or `onClick` for a menu item. The ability to reorder, hide or remove the owner's own items. Any fact the owner did not declare, the offer did not request or the condition did not admit. A denied neighbour, its count or its name. A way to install a dependency, claim the `host` identity or invoke a peer.

This narrows what is handed over; it does not isolate. A contributor is trusted code in the host's realm ([security model](extension-runtime-v1.md#security-model)).

## Limits you will meet

A contributor shows at most three of its offers at one place (eight in a sidebar group) and only the first 32 of its bindings at a point are looked at; the Extensions page says `Over the limit` and names the offers before it. Declarations, labels, facts, results and a command's words are bounded and an over-bound manifest is refused whole, never truncated. A slow or silent contributor is cancelled at 5 s and a command at 60 s. The numbers are in the [bounds table](extension-runtime-v1.md#bounds).
