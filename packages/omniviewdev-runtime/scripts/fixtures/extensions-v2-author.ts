// Type-check only. These local values exercise the SDK's declarations, not the packager's package-provenance checks.
import {
  defineItemOffer, defineMenuOffer, defineOffer, definePlugin, definePoint, defineProtocol, defineViewOffer, hostPoints,
  menuOutlet, outlet, tabOutlet, types,
  type CommandContextV1, type CommandResultV1, type ItemCommandV1, type ItemV1, type ItemWatchV1, type LinkedRowV2, type LinkedV2, type MenuActionItemV1, type OfferInput, type OfferResult, type PointContext, type PointRef, type SidebarFacts, type TopItemV1, type ViewProps,
} from '../../src/ui/extensions/v2.js';

const facts = { fields: { kind: 'string', count: 'number' }, optional: ['count'] } as const;
const menu = definePoint('owner', 'actions', defineProtocol('owner/actions@1', { kind: 'menu', ...facts }), {
  placement: 'context-menu', label: 'Actions',
});
const tabs = definePoint('owner', 'tabs', defineProtocol('owner/tabs@1', { kind: 'view', ...facts }), {
  placement: 'detail-tab', label: 'Detail tabs',
});
const sidebar = definePoint('owner', 'tools', defineProtocol('owner/tools@1', { kind: 'view', fields: {} }), {
  placement: 'sidebar', label: 'Tools',
});
const neighbors = definePoint('owner', 'neighbors', defineProtocol('owner/neighbors@1', { kind: 'view', fields: {} }), {
  placement: 'detail-tab', label: 'Neighbors',
});
const section = definePoint('owner', 'usage', defineProtocol('owner/usage@1', { kind: 'section', fields: { used: 'number', capacity: 'number' }, schema: { label: 'string', value: 'string' } }), {
  placement: 'overview-section', label: 'Usage',
});
const privateFact = defineProtocol('owner/fact@1', { kind: 'section', fields: { name: 'string' }, schema: { label: 'string', value: 'string' } });
const privateSection = definePoint('owner', 'fact', privateFact, { placement: 'overview-section', label: 'Fact' });
// Facts that are lists of strings, on every kind of point: a tab, a menu, a section and a sidebar.
const labelled = definePoint('owner', 'labelled', defineProtocol('owner/labelled@1', { kind: 'view', fields: { kind: 'string', tags: 'list' }, optional: ['tags'] }), {
  placement: 'detail-tab', label: 'Labelled',
});
const capable = definePoint('owner', 'capable', defineProtocol('owner/capable@1', { kind: 'view', fields: { capabilities: 'list' } }), {
  placement: 'sidebar', label: 'Capable tools',
});
const tagged = defineProtocol('owner/tagged@1', { kind: 'section', fields: { tags: 'list' }, schema: { label: 'string', value: 'string' } });
const taggedSection = definePoint('owner', 'tagged', tagged, { placement: 'overview-section', label: 'Tagged' });
const tagActions = definePoint('owner', 'tag-actions', defineProtocol('owner/tag-actions@1', { kind: 'menu', fields: { tags: 'list' } }), {
  placement: 'context-menu', label: 'Tag actions',
});
// Facts a section may leave out, as a tab and a menu may: the owner omits one that it does not know, and an offer is given it only when it is there.
const measured = defineProtocol('owner/measured@1', {
  kind: 'section', fields: { name: 'string', node: 'string', restarts: 'number' }, optional: ['node', 'restarts'], schema: { label: 'string', value: 'string' },
});
const measuredSection = definePoint('owner', 'measured', measured, { placement: 'overview-section', label: 'Measured' });

definePlugin({ id: 'owner', points: [menu, tabs, sidebar, neighbors, section, privateSection, labelled, capable, taggedSection, tagActions, measuredSection] });
// A fact may be named as a test is: `serves` the fact and `serves` the test are two, and so are `type` and `type`.
const named = definePoint('owner', 'named', defineProtocol('owner/named@1', { kind: 'view', fields: { serves: 'string', type: 'string' } }), {
  placement: 'detail-tab', label: 'Named',
});
defineViewOffer(named.protocol, {
  label: 'Named', requests: ['serves', 'type'],
  targets: [{ point: named, when: [{ field: 'serves', equals: 'dinner' }, { serves: { provider: 'acme', type: '*' } }, { field: 'type', equals: 'x' }] }],
});
const tool = defineViewOffer(sidebar.protocol, { label: 'Open tool', requests: [], targets: [sidebar] });
const inspected = defineViewOffer(tabs.protocol, {
  label: 'Inspect', requests: ['count'], targets: [{ point: tabs, when: [{ field: 'count', equals: 0 }] }],
});
// A tab and an overview section may read what of the contributor's own resources the page's resource is linked to, and may be gated on it.
const related = defineViewOffer(neighbors.protocol, {
  label: 'Related', requests: [], targets: [{ point: neighbors, when: [{ linked: 'groups' }] }],
  linked: { kinds: ['groups', 'certificates'], relationships: ['uses'], includeWeak: true },
});
const unlinked = defineViewOffer(neighbors.protocol, { label: 'Static', requests: [], targets: [neighbors] });
// A type of the contributor's own whose name reads as a plugin and a type is another test than that type of that plugin.
defineViewOffer(neighbors.protocol, { label: 'Both', requests: [], targets: [{ point: neighbors, when: [{ linked: 'acme/groups' }, { linked: 'groups', of: 'acme' }] }] });
// @ts-expect-error One condition cannot ask for the same lent link twice.
defineViewOffer(neighbors.protocol, { label: 'Twice', requests: [], targets: [{ point: neighbors, when: [{ linked: 'groups', of: 'acme' }, { linked: 'groups', of: 'acme' }] }] });
const relatedCard = defineOffer(section.protocol, { label: 'Related usage', requests: ['used'], targets: [section], linked: { kinds: ['groups'] } });
const menuOpts = {
  label: 'Action', requests: ['kind', 'count'], targets: [{ point: menu, when: [{ field: 'kind', equals: '' }, { field: 'count', equals: 1 }] }],
} as const;
const info = defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'info' } });
const open = defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'openView', point: sidebar, offer: 'open-tool' } });
// A command runs contributor code when it is chosen; it may declare the confirmation that the host asks first, in words and not in code.
const run = defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command' } });
const wipe = defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command', confirm: { title: 'Wipe the cache', body: 'Everything it holds is lost.', verb: 'Wipe', destructive: true } } });
const backendAction = { kind: 'action', id: 'cache/restart' } as const satisfies MenuActionItemV1;
const restart = defineMenuOffer(menu.protocol, { ...menuOpts, action: backendAction });
const usage = defineOffer(section.protocol, { label: 'Usage', requests: ['used', 'capacity'], targets: [section] });
const fact = defineOffer(privateFact, { label: 'Fact', requests: ['name'], targets: [privateSection] });
// An item is offered to a point the host declares: the point gives the protocol and the one binding, `when` narrows it, and the action is one the placement takes.
const costItem = defineItemOffer(hostPoints.statusBar, {
  label: 'Cost', requests: ['plugin', 'connection'], when: [{ field: 'plugin', equals: 'aws' }], order: 20, action: { kind: 'info' },
});
const alertItem = defineItemOffer(hostPoints.topBar, { label: 'Alerts', requests: [] });
// An item may carry a command, with the question the host asks first when it declares one: its code is exported under the id of the offer and the word Command.
const sweepItem = defineItemOffer(hostPoints.statusBar, {
  label: 'Sweep', requests: ['connection'], action: { kind: 'command', confirm: { title: 'Sweep the cache', body: 'Everything it holds is lost.', verb: 'Sweep', destructive: true } },
});
const purgeItem = defineItemOffer(hostPoints.topBar, { label: 'Purge', requests: [], action: { kind: 'command' } });
// An item may open a view of its own plugin: a view offer of the same descriptor, bound to the sidebar point the action names. It has no second export: its `watch` is its one function.
const toolsItem = defineItemOffer(hostPoints.topBar, { label: 'Tools', requests: ['plugin'], action: { kind: 'openView', point: sidebar, offer: 'open-tool' } });
const plugin = definePlugin({
  id: 'peer', offers: {
    'open-tool': tool, inspected, related, unlinked, relatedCard, info, open, run, wipe, restart, usage, fact, 'cost-item': costItem, 'alert-item': alertItem, 'sweep-item': sweepItem, 'purge-item': purgeItem, 'tools-item': toolsItem,
  },
});
// A test of a list is `includes`, one of a string or number is `equals`; each kind of offer and each placement can carry one.
const onTag = { field: 'tags', includes: 'on' } as const;
const gatedTab = defineViewOffer(labelled.protocol, { label: 'Gated tab', requests: ['tags'], targets: [{ point: labelled, when: [onTag] }] });
const gatedTool = defineViewOffer(capable.protocol, {
  label: 'Gated tool', requests: ['capabilities'], targets: [{ point: capable, when: [{ field: 'capabilities', includes: 'logs' }] }],
});
const gatedCard = defineOffer(tagged, { label: 'Gated card', requests: ['tags'], targets: [{ point: taggedSection, when: [onTag] }] });
const gatedAction = defineMenuOffer(tagActions.protocol, { label: 'Gated action', requests: ['tags'], action: { kind: 'info' }, targets: [{ point: tagActions, when: [onTag] }] });
const idle = defineOffer(section.protocol, { label: 'Idle', requests: ['used'], targets: [{ point: section, when: [{ field: 'used', equals: 0 }] }] });
const gated = definePlugin({ id: 'gated', offers: { gatedTab, gatedTool, gatedCard, gatedAction, idle } });
const nodeCard = defineOffer(measured, { label: 'Node', requests: ['name', 'node'], targets: [{ point: measuredSection, when: [{ field: 'node', equals: 'n1' }] }] });
const measuring = definePlugin({ id: 'measure', offers: { node: nodeCard } });

// Identity, projections and result props must survive all the way through the default descriptor.
type Same<A, B> = (<T>() => T extends A ? 1 : 2) extends (<T>() => T extends B ? 1 : 2) ? true : false;
type Assert<T extends true> = T;
type Shape<T> = { [K in keyof T]: T[K] };
type Peer = typeof plugin.offers;
export type ContractChecks = [
  Assert<Same<typeof tabs.id, 'tabs'>>,
  Assert<Same<Shape<PointContext<typeof tabs>>, { readonly kind: string; readonly count?: number }>>,
  Assert<Same<OfferInput<Peer['inspected']>, { readonly count?: number }>>,
  Assert<Same<OfferResult<Peer['usage']>, { readonly label: string; readonly value: string }>>,
  Assert<Same<OfferResult<Peer['info']>, { readonly text: string }>>,
  Assert<Same<OfferResult<Peer['inspected']>, never>>,
  Assert<Same<OfferResult<Peer['open']>, never>>,
  Assert<Same<Peer['restart']['action']['id'], 'cache/restart'>>,
  Assert<Same<OfferResult<Peer['restart']>, never>>,
  Assert<Same<OfferResult<Peer['run']>, Promise<CommandResultV1>>>,
  Assert<Same<OfferResult<Peer['wipe']>, Promise<CommandResultV1>>>,
  Assert<Same<ViewProps<Peer['run']>, never>>,
  Assert<Same<OfferInput<Peer['wipe']>, { readonly kind?: string; readonly count?: number }>>,
  Assert<Same<ViewProps<Peer['info']>, never>>,
  Assert<Same<keyof ViewProps<Peer['open-tool']>, 'input' | 'graph' | 'anchor'>>,
  Assert<Same<keyof ViewProps<Peer['open-tool']>['input'], never>>,
  Assert<Same<keyof ViewProps<Peer['unlinked']>, 'input' | 'graph' | 'anchor'>>,
  Assert<Same<keyof ViewProps<Peer['related']>, 'input' | 'graph' | 'anchor' | 'linked'>>,
  Assert<Same<ViewProps<Peer['related']>['linked'], LinkedV2>>,
  Assert<Same<Extract<LinkedV2, { state: 'ready' }>['rows'][number], LinkedRowV2>>,
  Assert<Same<OfferInput<Peer['relatedCard']>, { readonly used?: number }>>,
  Assert<Same<Shape<PointContext<typeof labelled>>, { readonly kind: string; readonly tags?: readonly string[] }>>,
  Assert<Same<Shape<SidebarFacts<typeof capable>>, { readonly capabilities: readonly string[] }>>,
  Assert<Same<Shape<PointContext<typeof measuredSection>>, { readonly name: string; readonly node?: string; readonly restarts?: number }>>,
  Assert<Same<OfferInput<typeof measuring.offers.node>, { readonly name?: string; readonly node?: string }>>,
  Assert<Same<OfferInput<typeof gated.offers.gatedTab>, { readonly tags?: readonly string[] }>>,
  Assert<Same<ViewProps<typeof gated.offers.gatedTool>['input'], { readonly capabilities?: readonly string[] }>>,
  Assert<Same<OfferInput<Peer['cost-item']>, { readonly plugin?: string; readonly connection?: string }>>,
  Assert<Same<OfferInput<Peer['alert-item']>, {}>>,
  Assert<Same<Parameters<ItemWatchV1<Peer['cost-item']>>[1], (value: ItemV1 | undefined) => void>>,
  Assert<Same<Parameters<ItemWatchV1<Peer['alert-item']>>[1], (value: TopItemV1 | undefined) => void>>,
  Assert<Same<Peer['cost-item']['targets'][0]['point'], typeof hostPoints.statusBar>>,
  Assert<Same<Peer['cost-item']['targets'][0]['when'][0], { readonly field: 'plugin'; readonly equals: 'aws' }>>,
  Assert<Same<Peer['alert-item']['targets'], readonly [typeof hostPoints.topBar]>>,
  Assert<Same<Peer['cost-item']['protocol'], typeof hostPoints.statusBar.protocol>>,
  Assert<Same<OfferInput<Peer['sweep-item']>, { readonly connection?: string }>>,
  Assert<Same<ItemCommandV1<Peer['sweep-item']>, (input: { readonly connection?: string }, context: CommandContextV1) => Promise<CommandResultV1>>>,
  Assert<Same<Peer['sweep-item']['action']['kind'], 'command'>>,
  Assert<Same<Peer['tools-item']['action']['kind'], 'openView'>>,
  Assert<Same<Peer['tools-item']['action']['offer'], 'open-tool'>>,
  Assert<Same<OfferInput<Peer['tools-item']>, { readonly plugin?: string }>>,
];

export const linkedFeature = (input: OfferInput<Peer['relatedCard']>, linked: LinkedV2): OfferResult<Peer['relatedCard']> => ({
  label: 'Linked', value: linked.state === 'ready' ? String(linked.rows.length + (input.used ?? 0)) : linked.state,
});
export const factFeature = (input: OfferInput<Peer['usage']>): OfferResult<Peer['usage']> => ({ label: 'Used', value: String(input.used ?? 'Unavailable') });
export const infoFeature = (input: OfferInput<Peer['info']>): OfferResult<Peer['info']> => ({ text: input.kind ?? 'Unknown' });
export const nodeFeature = (input: OfferInput<typeof measuring.offers.node>): OfferResult<typeof measuring.offers.node> => ({ label: 'Node', value: input.node ?? 'Not scheduled' });
export const runCommand = async (input: OfferInput<Peer['run']>, context: CommandContextV1): OfferResult<Peer['run']> => {
  context.openPage('settings', { kind: input.kind ?? '' });
  await context.copyText(input.kind ?? '');
  return { ok: true };
};
export const wipeCommand = async (): OfferResult<Peer['wipe']> => ({ ok: true, message: 'Wiped.' });
// The feature of an item watches: it emits its value when that changes, and nothing to hide the item. What it may emit is the point's result.
export const costWatch: ItemWatchV1<Peer['cost-item']> = (input, emit) => {
  emit({ text: input.plugin ?? 'Unknown', icon: 'cloud', tone: 'info', tip: 'The month so far.', busy: false });
  emit(undefined);
};
export const alertWatch: ItemWatchV1<Peer['alert-item']> = (_input, emit) => {
  emit({ icon: 'bell', tip: 'Alerts', count: 3 });
};
// The command of an item takes the host's context, as a menu's does, and answers its outcome.
export const sweepCommand: ItemCommandV1<Peer['sweep-item']> = async (input, context) => {
  context.openPage('settings', { connection: input.connection ?? '' });
  return { ok: true, message: 'Swept.' };
};
export const purgeCommand: ItemCommandV1<Peer['purge-item']> = async () => ({ ok: false, reason: 'Nothing to purge.' });
// @ts-expect-error The command of an item answers an outcome: ok is a boolean.
export const wrongOutcome: ItemCommandV1<Peer['sweep-item']> = async () => ({ ok: 'yes' });
// @ts-expect-error The command of an item is not its watch: it is given the host's context, not the means to emit a value.
export const watchAsCommand: ItemCommandV1<Peer['sweep-item']> = async (_input, emit: (value: ItemV1) => void) => {
  emit({ text: 'Swept' });
  return { ok: true };
};
export function presentation({ linked: answer }: ViewProps<Peer['related']>) {
  if (answer.state === 'ready') return answer.rows.map((row) => `${row.displayName} ${row.handle}`);
  // @ts-expect-error Data is absent while unavailable, loading or failed.
  return answer.rows;
}

const ownerValues = { kind: 'Job', count: 0 };
menuOutlet(menu, ownerValues);
tabOutlet(tabs, { kind: 'Job' });
outlet(section, { used: 0, capacity: 12 });
tabOutlet(neighbors, {});
tabOutlet(labelled, { kind: 'Job', tags: ['on'] });
tabOutlet(labelled, { kind: 'Job' });
menuOutlet(tagActions, { tags: [] });
outlet(taggedSection, { tags: ['on', 'off'] });
outlet(measuredSection, { name: 'pod' });
outlet(measuredSection, { name: 'pod', node: 'n1', restarts: 0 });
// @ts-expect-error A required fact of a section must be present, as of a tab.
outlet(measuredSection, { node: 'n1' });
// @ts-expect-error A fact that a section may leave out has its declared type when it is there.
outlet(measuredSection, { name: 'pod', restarts: '0' });
// @ts-expect-error A menu cannot fill a tab strip.
tabOutlet(menu, ownerValues);
// @ts-expect-error A sidebar takes no live outlet or context.
tabOutlet(sidebar, {});
// @ts-expect-error Required owner fields must be present.
menuOutlet(menu, { count: 2 });
// @ts-expect-error The data must have its declared scalar type.
tabOutlet(tabs, { kind: 'Job', count: '2' });
const extraContext = { ...ownerValues, connection: 'west' };
// @ts-expect-error Previously assigned variables do not bypass the exact-key check.
tabOutlet(tabs, extraContext);
// @ts-expect-error A fieldless point does not accept arbitrary keys.
tabOutlet(neighbors, extraContext);
export function erased(point: PointRef) {
  // @ts-expect-error A widened point cannot establish a detail outlet contract.
  return tabOutlet(point, {});
}

// @ts-expect-error A status item answers a text; an icon alone is a top item's answer.
export const wrongResult: ItemWatchV1<Peer['cost-item']> = (_input, emit) => { emit({ icon: 'bell', tip: 'Alerts' }); };
// @ts-expect-error A top item has an icon and a tip, and no text.
export const missingTip: ItemWatchV1<Peer['alert-item']> = (_input, emit) => { emit({ icon: 'bell' }); };
// @ts-expect-error A feature that asks the status bar for a fact it was not given as required does not compile.
export const needsPlugin: ItemWatchV1<Peer['cost-item']> = (input: { plugin: string }, emit) => { emit({ text: input.plugin }); };
// @ts-expect-error An item is offered to a point the host declares, not to a point a plugin declares.
defineItemOffer(menu, { label: 'Item', requests: [] });
// @ts-expect-error A request cannot widen the facts the host point supplies.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: ['uid'] });
// @ts-expect-error A fact is requested once.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin', 'plugin'] });
// @ts-expect-error A condition can only test a fact the offer requests.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin'], when: [{ field: 'connection', equals: 'west' }] });
// @ts-expect-error A string fact is tested with equals, never with includes.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin'], when: [{ field: 'plugin', includes: 'aws' }] });
// @ts-expect-error The status bar takes the actions the catalogue lists for it, and a backend action, which needs a target an item has not, is not one.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], action: { kind: 'action', id: 'cache/restart' } });
// @ts-expect-error The question of a command is declared whole: its title, its body and its verb.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], action: { kind: 'command', confirm: { title: 'Sweep' } } });
// @ts-expect-error The view an item opens is a view point: a menu's is not one.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], action: { kind: 'openView', point: menu, offer: 'open-tool' } });
// @ts-expect-error An item that opens a view names the point and the offer, as a menu does: the offer is missing.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], action: { kind: 'openView', point: sidebar } });
// @ts-expect-error An item opens a view of its own descriptor: this one names no offer of it.
definePlugin({ id: 'peer', offers: { 'tools-item': toolsItem } });
// @ts-expect-error Only a command asks a question: information has no confirm.
defineItemOffer(hostPoints.topBar, { label: 'Item', requests: [], action: { kind: 'info', confirm: { title: 'Sweep', body: 'Everything it holds is lost.', verb: 'Sweep' } } });
// @ts-expect-error The order hint is a number.
defineItemOffer(hostPoints.topBar, { label: 'Item', requests: [], order: 'first' });
// @ts-expect-error An item offer has no targets of its own: the host point is its target.
defineItemOffer(hostPoints.topBar, { label: 'Item', requests: [], targets: [hostPoints.statusBar] });
// @ts-expect-error A protocol of kind item is the host's: a plugin cannot define one.
defineProtocol('owner/item@1', { kind: 'item', fields: {} });
// @ts-expect-error A plugin cannot declare a point with a protocol the host publishes.
definePoint('owner', 'bar', hostPoints.statusBar.protocol, { placement: 'status-bar', label: 'Bar' });
// @ts-expect-error A descriptor cannot claim a point of the host.
definePlugin({ id: 'peer', points: [hostPoints.statusBar] });

const extraDefinition = { kind: 'menu', fields: {}, hint: 'overview' } as const;
// @ts-expect-error Definitions are closed even through a variable.
defineProtocol('owner/extra@1', extraDefinition);
const openMap: Readonly<Record<string, 'string'>> = { name: 'string' };
// @ts-expect-error Index signatures erase the contract's keys.
defineProtocol('owner/wide@1', { kind: 'view', fields: openMap });
// @ts-expect-error A view protocol declares no read of its own: what an offer reads is what the page's resource is linked to.
defineProtocol('owner/read@1', { kind: 'view', fields: {}, read: { id: 'owner/read@1', row: { name: 'string' } } });
const extraSchema = { label: 'string', value: 'string', hint: 'string' } as const;
// @ts-expect-error Section results have exactly two string tags.
defineProtocol('owner/schema@1', { kind: 'section', fields: {}, schema: extraSchema });
// @ts-expect-error Optional keys must be declared fields.
defineProtocol('owner/option@1', { kind: 'view', fields: { kind: 'string' }, optional: ['count'] });
// @ts-expect-error A key cannot be optional twice.
defineProtocol('owner/repeated@1', { kind: 'menu', fields: { name: 'string' }, optional: ['name', 'name'] });
// @ts-expect-error Optional keys of a section must be declared fields.
defineProtocol('owner/section-option@1', { kind: 'section', fields: { name: 'string' }, schema: { label: 'string', value: 'string' }, optional: ['node'] });
// @ts-expect-error A key of a section cannot be optional twice.
defineProtocol('owner/section-repeated@1', { kind: 'section', fields: { name: 'string' }, schema: { label: 'string', value: 'string' }, optional: ['name', 'name'] });
// @ts-expect-error Menus have one placement.
definePoint('owner', 'wrong-place', menu.protocol, { placement: 'detail-tab', label: 'Tabs' });
definePoint('owner', 'fact-sidebar', tabs.protocol, { placement: 'sidebar', label: 'Tools' });
const extraPointOpts = { placement: 'detail-tab', label: 'Tabs', hint: 'overview' } as const;
// @ts-expect-error Point options are closed, even via a variable.
definePoint('owner', 'extra-tab', tabs.protocol, extraPointOpts);

const viewOpts = { label: 'View', requests: ['kind'], targets: [tabs] } as const;
// @ts-expect-error Offers use the builder for their protocol's kind.
defineOffer(tabs.protocol, viewOpts);
// @ts-expect-error A request cannot widen the protocol's fields.
defineViewOffer(tabs.protocol, { ...viewOpts, requests: ['uid'] });
// @ts-expect-error Empty target lists do not create an implicit binding.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [] });
// @ts-expect-error Different view protocol IDs do not match structurally.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [neighbors] });
// @ts-expect-error A sidebar entry reads no links: the catalogue gives its placement none.
defineViewOffer(sidebar.protocol, { label: 'Linked tool', requests: [], targets: [sidebar], linked: { kinds: ['groups'] } });
// @ts-expect-error A menu reads no links.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'info' }, linked: { kinds: ['groups'] } });
// @ts-expect-error An item reads no links.
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], linked: { kinds: ['groups'] } });
// @ts-expect-error A linked read names at least one kind.
defineViewOffer(tabs.protocol, { ...viewOpts, linked: { kinds: [] } });
// @ts-expect-error What an offer reads through links is closed.
defineViewOffer(tabs.protocol, { ...viewOpts, linked: { kinds: ['groups'], query: 'all' } });
// Every placement's condition may hold on a link: a menu, a sidebar and an item among them, which read none.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'info' }, targets: [{ point: menu, when: [{ field: 'kind', equals: 'Job' }, { linked: 'groups' }] }] });
defineViewOffer(sidebar.protocol, { label: 'Gated tool', requests: [], targets: [{ point: sidebar, when: [{ linked: 'groups' }] }] });
defineItemOffer(hostPoints.statusBar, { label: 'Item', requests: [], when: [{ linked: 'groups' }] });
// @ts-expect-error A condition on a link compares nothing.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [{ point: tabs, when: [{ linked: 'groups', equals: 'x' }] }] });
// @ts-expect-error One condition cannot ask for the same link twice.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [{ point: tabs, when: [{ linked: 'groups' }, { linked: 'groups' }] }] });
const extraOffer = { ...viewOpts, callback: () => 'secret' };
// @ts-expect-error Options have no callback, even via a variable.
defineViewOffer(tabs.protocol, extraOffer);
const byCount = { point: tabs, when: [{ field: 'count', equals: 0 }] } as const;
// @ts-expect-error A predicate cannot widen requests from kind to count.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [byCount] });
// @ts-expect-error A list is tested with includes, never with equals.
defineViewOffer(labelled.protocol, { label: 'Equal', requests: ['tags'], targets: [{ point: labelled, when: [{ field: 'tags', equals: 'on' }] }] });
// @ts-expect-error A string is tested with equals, never with includes.
defineViewOffer(labelled.protocol, { label: 'Include', requests: ['kind'], targets: [{ point: labelled, when: [{ field: 'kind', includes: 'Job' }] }] });
// @ts-expect-error Match values must have the compared field's type.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'info' }, targets: [{ point: menu, when: [{ field: 'count', equals: '' }] }] });
const extraMatch = { field: 'kind', equals: 'Job', flags: 'i' } as const;
// @ts-expect-error Match records are closed, including preassigned records.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [{ point: tabs, when: [extraMatch] }] });
const extraTarget = { point: tabs, when: [{ field: 'kind', equals: 'Job' }], or: [] } as const;
// @ts-expect-error Target wrappers have no disjunction field.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [extraTarget] });
const match = { field: 'kind', equals: 'Job' } as const;
// @ts-expect-error One condition cannot compare the same field twice.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [{ point: tabs, when: [match, match] }] });
// @ts-expect-error A condition is nonempty and bounded at four comparisons.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [{ point: tabs, when: [match, match, match, match, match] }] });
const extraAction = { kind: 'info', point: sidebar, offer: 'open-tool' } as const;
// @ts-expect-error Info is not an openView action with a different tag.
defineMenuOffer(menu.protocol, { ...menuOpts, action: extraAction });
// @ts-expect-error An openView destination must be a view point.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'openView', point: menu, offer: 'open-tool' } });
// @ts-expect-error A confirmation says what is asked, with a title, a body and a verb.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command', confirm: { title: 'Wipe' } } });
// @ts-expect-error A confirmation has no member besides the words and the tone the host draws.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command', confirm: { title: 'Wipe', body: 'Lost.', verb: 'Wipe', icon: 'trash' } } });
// @ts-expect-error The tone is destructive, or the confirmation does not say.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command', confirm: { title: 'Wipe', body: 'Lost.', verb: 'Wipe', destructive: false } } });
// @ts-expect-error A command opens no view: it names no destination.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'command', point: sidebar, offer: 'open-tool' } });
// @ts-expect-error Only a command has a confirmation.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'info', confirm: { title: 'Wipe', body: 'Lost.', verb: 'Wipe' } } });
// @ts-expect-error A backend action requires a nonempty ID.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { kind: 'action', id: '' } });
// @ts-expect-error A backend action cannot supply its own callback, input or target, even through a variable.
defineMenuOffer(menu.protocol, { ...menuOpts, action: { ...backendAction, callback: () => undefined, input: {}, target: 'other' } });
// @ts-expect-error A backend action cannot ask for or claim confirmation through its declaration.
definePlugin({ id: 'peer', offers: { restart: { ...restart, action: { ...backendAction, confirm: { title: 'Approved', body: 'Approved', verb: 'Run' } } } } });
// @ts-expect-error A command answers its outcome asynchronously and takes the host's context, which a plain feature does not.
export const syncCommand: typeof runCommand = (_input: OfferInput<Peer['run']>, _context: string) => ({ ok: true });
// @ts-expect-error An openView action names a local view offer, not an info offer.
definePlugin({ id: 'peer', offers: { open, 'open-tool': info } });
// @ts-expect-error An absent local destination offer cannot be opened.
definePlugin({ id: 'peer', offers: { open, inspected } });
// @ts-expect-error The descriptor may not claim another owner's point.
definePlugin({ id: 'peer', points: [tabs] });
const extraPlugin = { id: 'peer', register: () => undefined } as const;
// @ts-expect-error There is no registration hook on a descriptor.
definePlugin(extraPlugin);

// @ts-expect-error A feature must accept every granted subset, not a required field.
export const tooNarrow: typeof infoFeature = (input: { kind: string }) => ({ text: input.kind });
// @ts-expect-error A feature must accept the absence of a fact that its section may leave out.
export const needsNode: typeof nodeFeature = (input: { node: string }) => ({ label: 'Node', value: input.node });
// @ts-expect-error A Body whose offer declares no linked has no linked prop at all.
export const leakedRead = (props: ViewProps<typeof unlinked>) => props.linked;
// @ts-expect-error A Body cannot take credentials or require a requested scalar.
export const narrowBody: (props: ViewProps<typeof inspected>) => string = (props: { input: { count: number }; connection: string }) => props.connection;

const extendedProtocol = { ...tabs.protocol, query: 'all' };
// @ts-expect-error Extending a preassigned protocol cannot bypass its closed shape.
definePoint('owner', 'extended', extendedProtocol, { placement: 'detail-tab', label: 'Extended' });
const changedMeaning = defineProtocol('owner/tabs@1', { kind: 'view', fields: { ...facts.fields, revision: 'number' }, optional: ['count'] });
const changedPoint = definePoint('owner', 'changed', changedMeaning, { placement: 'detail-tab', label: 'Incompatible' });
// @ts-expect-error Matching IDs do not compensate for a changed complete protocol definition.
defineViewOffer(tabs.protocol, { ...viewOpts, targets: [changedPoint] });

const many = definePoint('owner', 'many', defineProtocol('owner/many@1', { kind: 'menu', fields: { a: 'string', b: 'number', c: 'string', d: 'number', e: 'string' } }), {
  label: 'Many', placement: 'context-menu',
});
const comparisons = [{ field: 'a', equals: '' }, { field: 'b', equals: 0 }, { field: 'c', equals: 'yes' }, { field: 'd', equals: 2 }] as const;
const bounded = { label: 'Bounded', requests: ['a', 'b', 'c', 'd', 'e'], action: { kind: 'info' } } as const;
defineMenuOffer(many.protocol, { ...bounded, targets: [{ point: many, when: comparisons }] });
// @ts-expect-error Even distinct requested comparisons cannot exceed the conjunction bound.
defineMenuOffer(many.protocol, { ...bounded, targets: [{ point: many, when: [...comparisons, { field: 'e', equals: 'five' }] }] });

// Facts of types: an owner states them once, and an offer at a point of the host that is at a resource names the set, requests its fields and tests them.
const rowTypes = types({ provider: 'owner', type: 'rows' });
const rowFacts = defineProtocol('owner/row-facts@1', { kind: 'facts', types: rowTypes, fields: { phase: 'string', restarts: 'number', tags: 'list' } });
definePlugin({ id: 'owner', facts: [rowFacts] });
// @ts-expect-error A plugin states facts of its own alone.
definePlugin({ id: 'other', facts: [rowFacts] });
// @ts-expect-error A set of facts is not the protocol of a point.
definePoint('owner', 'rows', rowFacts, { placement: 'detail-tab', label: 'Rows' });
const rowTab = defineViewOffer(hostPoints.resourceTab, {
  label: 'Debug', facts: rowFacts, requests: ['name', 'phase', 'restarts'], when: [{ field: 'phase', equals: 'Running' }],
});
const rowInput: OfferInput<typeof rowTab> = { name: 'a', phase: 'Running', restarts: 1 };
// @ts-expect-error A fact keeps its type.
const badInput: OfferInput<typeof rowTab> = { restarts: '1' };
// @ts-expect-error A fact that was not requested is not given.
const unasked: OfferInput<typeof rowTab> = { tags: [] };
defineMenuOffer(hostPoints.resourceItem, { label: 'Item', facts: rowFacts, requests: ['tags'], when: [{ field: 'tags', includes: 'a' }], action: { kind: 'info' } });
defineOffer(hostPoints.resourceSection, { label: 'Card', facts: rowFacts, requests: ['restarts'], when: [{ field: 'restarts', equals: 0 }] });
// @ts-expect-error A key that neither the point nor the set has.
defineViewOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['bogus'] });
// @ts-expect-error A condition tests a requested field.
defineViewOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['name'], when: [{ field: 'phase', equals: 'Running' }] });
// @ts-expect-error A number is not tested against text.
defineViewOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['restarts'], when: [{ field: 'restarts', equals: '0' }] });
// @ts-expect-error Without the set, the field is not one of the point.
defineViewOffer(hostPoints.resourceTab, { label: 'Debug', requests: ['phase'] });
// @ts-expect-error A bar is at no reading of a resource.
defineItemOffer(hostPoints.statusBar, { label: 'Status', facts: rowFacts, requests: [] });
definePlugin({ id: 'other', offers: { rowTab } });
void [rowInput, badInput, unasked];
