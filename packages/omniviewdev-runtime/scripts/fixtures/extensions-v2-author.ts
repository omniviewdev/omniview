// Type-check only. These local values exercise the SDK's declarations, not the packager's package-provenance checks.
import {
  defineOffer, definePlugin, definePoint, defineProtocol, hostPoints, types,
  menuOutlet, outlet, tabOutlet,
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
defineOffer(named, { label: 'Named', requests: ['serves', 'type'], when: { facts: { serves: 'a', type: 'b' }, serves: { provider: 'acme', type: 'widgets' } } });
const pods = types({ owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:/pods' });
const nodes = types({ provider: 'kubernetes', type: 'k8s:/nodes' });
const tool = defineOffer(sidebar, { label: 'Open tool' });
const inspected = defineOffer(tabs, { label: 'Inspect', requests: ['count'], when: { facts: { count: 0 } } });
// A tab and an overview section may read what the page's resource is linked to, and may be gated on it.
const related = defineOffer(neighbors, { label: 'Related', linked: { types: ['groups'], relationships: ['owns'], includeWeak: true }, when: { linked: 'groups' } });
const lent = defineOffer(neighbors, { label: 'Lent', linked: [pods] });
const unlinked = defineOffer(neighbors, { label: 'Static' });
const relatedCard = defineOffer(section, { label: 'Related usage', requests: ['used'], linked: ['groups'] });
const menuOpts = { label: 'Action', requests: ['kind', 'count'], when: { facts: { kind: '', count: 1 } } } as const;
const info = defineOffer(menu, { ...menuOpts, action: { kind: 'info' } });
const open = defineOffer(menu, { ...menuOpts, opens: 'open-tool' });
// A command runs contributor code when it is chosen; it may declare the confirmation that the host asks first, in words and not in code.
const run = defineOffer(menu, { ...menuOpts, action: { kind: 'command' } });
const wipe = defineOffer(menu, { ...menuOpts, action: { kind: 'command', confirm: { title: 'Wipe the cache', body: 'Everything it holds is lost.', verb: 'Wipe', destructive: true } } });
const backendAction = { kind: 'action', id: 'cache/restart' } as const satisfies MenuActionItemV1;
const restart = defineOffer(menu, { ...menuOpts, action: backendAction });
const usage = defineOffer(section, { label: 'Usage', requests: ['used', 'capacity'] });
const fact = defineOffer(privateSection, { label: 'Fact', requests: ['name'] });
const costItem = defineOffer(hostPoints.statusBar, {
  label: 'Cost', requests: ['plugin', 'connection'], when: { facts: { plugin: 'aws' } }, order: 20, action: { kind: 'info' },
});
const alertItem = defineOffer(hostPoints.topBar, { label: 'Alerts' });
const sweepItem = defineOffer(hostPoints.statusBar, {
  label: 'Sweep', requests: ['connection'], action: { kind: 'command', confirm: { title: 'Sweep the cache', body: 'Everything it holds is lost.', verb: 'Sweep', destructive: true } },
});
const purgeItem = defineOffer(hostPoints.topBar, { label: 'Purge', action: { kind: 'command' } });
const toolsItem = defineOffer(hostPoints.topBar, { label: 'Tools', requests: ['plugin'], opens: 'open-tool' });
const column = defineOffer(hostPoints.listColumn, { label: 'Pool', value: { linked: pods }, when: { type: [nodes], serves: nodes, labels: { pool: 'a', zone: { exists: true } } } });
const plugin = definePlugin({
  id: 'peer',
  offers: {
    'open-tool': tool, inspected, related, lent, unlinked, relatedCard, info, open, run, wipe, restart, usage, fact, 'cost-item': costItem, 'alert-item': alertItem,
    'sweep-item': sweepItem, 'purge-item': purgeItem, 'tools-item': toolsItem, column,
  },
});
// A test of a list is `includes`, one of a string or number is a value.
const gatedTab = defineOffer(labelled, { label: 'Gated tab', requests: ['tags'], when: { facts: { tags: { includes: 'on' } } } });
const gatedTool = defineOffer(capable, { label: 'Gated tool', requests: ['capabilities'], when: { facts: { capabilities: { includes: 'logs' } } } });
const gatedCard = defineOffer(taggedSection, { label: 'Gated card', requests: ['tags'], when: { facts: { tags: { includes: 'on' } } } });
const gatedAction = defineOffer(tagActions, { label: 'Gated action', requests: ['tags'], action: { kind: 'info' }, when: { facts: { tags: { includes: 'on' } } } });
const idle = defineOffer(section, { label: 'Idle', requests: ['used'], when: { facts: { used: 0 } } });
const gated = definePlugin({ id: 'gated', offers: { gatedTab, gatedTool, gatedCard, gatedAction, idle } });
const nodeCard = defineOffer(measuredSection, { label: 'Node', requests: ['name', 'node'], when: { facts: { node: 'n1' } } });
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
  Assert<Same<ViewProps<Peer['lent']>['linked'], LinkedV2>>,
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
  Assert<Same<Peer['cost-item']['protocol'], typeof hostPoints.statusBar.protocol>>,
  Assert<Same<OfferInput<Peer['sweep-item']>, { readonly connection?: string }>>,
  Assert<Same<ItemCommandV1<Peer['sweep-item']>, (input: { readonly connection?: string }, context: CommandContextV1) => Promise<CommandResultV1>>>,
  Assert<Same<Peer['sweep-item']['action']['kind'], 'command'>>,
  Assert<Same<Peer['tools-item']['opens'], 'open-tool'>>,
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
// @ts-expect-error A request cannot widen the facts the point supplies.
defineOffer(hostPoints.statusBar, { label: 'Item', requests: ['uid'] });
// @ts-expect-error A fact is requested once.
defineOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin', 'plugin'] });
// @ts-expect-error A condition can only test a fact the offer requests.
defineOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin'], when: { facts: { connection: 'west' } } });
// @ts-expect-error A string fact is compared with a value, never with includes.
defineOffer(hostPoints.statusBar, { label: 'Item', requests: ['plugin'], when: { facts: { plugin: { includes: 'aws' } } } });
// @ts-expect-error A list is tested with includes.
defineOffer(labelled, { label: 'Equal', requests: ['tags'], when: { facts: { tags: 'on' } } });
// @ts-expect-error The status bar takes the actions the catalogue lists for it, and a backend action is not one.
defineOffer(hostPoints.statusBar, { label: 'Item', action: { kind: 'action', id: 'cache/restart' } });
// @ts-expect-error The question of a command is declared whole.
defineOffer(hostPoints.statusBar, { label: 'Item', action: { kind: 'command', confirm: { title: 'Sweep' } } });
// @ts-expect-error Opening a view is `opens`, not an action.
defineOffer(menu, { ...menuOpts, action: { kind: 'openView', point: sidebar, offer: 'open-tool' } });
// @ts-expect-error A menu item opens or acts, never both.
defineOffer(menu, { ...menuOpts, action: { kind: 'info' }, opens: 'open-tool' });
// @ts-expect-error A menu item does one of the two.
defineOffer(menu, { ...menuOpts });
// @ts-expect-error An item opens a view of its own descriptor: this one names no offer of it.
definePlugin({ id: 'peer', offers: { 'tools-item': toolsItem } });
// @ts-expect-error What is opened is a view, not an item that says something.
definePlugin({ id: 'peer', offers: { open, 'open-tool': info } });
// @ts-expect-error The order hint is a number.
defineOffer(hostPoints.topBar, { label: 'Item', order: 'first' });
// @ts-expect-error Only a point of the host orders what a plugin offers.
defineOffer(tabs, { label: 'View', order: 1 });
// @ts-expect-error An offer names no target: the point is its binding.
defineOffer(hostPoints.topBar, { label: 'Item', targets: [hostPoints.statusBar] });
// @ts-expect-error A misspelled member.
defineOffer(tabs, { label: 'View', lnked: ['groups'] });
const misspelled = { label: 'View', request: ['kind'] } as const;
// @ts-expect-error A misspelled member, also through a const.
defineOffer(tabs, misspelled);
// @ts-expect-error A misspelled key of `when`.
defineOffer(tabs, { label: 'View', when: { fact: { kind: 'a' } } });
// @ts-expect-error A column says the types of its lists.
defineOffer(hostPoints.listColumn, { label: 'Pool', value: { label: 'pool' } });
// @ts-expect-error A column does nothing when pressed.
defineOffer(hostPoints.listColumn, { label: 'Pool', value: { label: 'pool' }, when: { type: nodes }, action: { kind: 'info' } });
// @ts-expect-error A label is tested with its value, or with exists: a boolean would read as "is true".
defineOffer(hostPoints.listColumn, { label: 'Pool', value: { label: 'pool' }, when: { type: nodes, labels: { pool: true } } });
// @ts-expect-error A point of a plugin is at no resource: it has no type to test.
defineOffer(tabs, { label: 'View', when: { type: nodes } });
// @ts-expect-error A menu reads no links.
defineOffer(menu, { ...menuOpts, action: { kind: 'info' }, linked: ['groups'] });
// @ts-expect-error A linked read names at least one type.
defineOffer(tabs, { label: 'View', linked: [] });
// @ts-expect-error A panel of a resource names the types of its pages.
defineOffer(hostPoints.resourcePanel, { label: 'Limits', size: 'small' });
// @ts-expect-error A panel says its size, and one that the host has.
defineOffer(hostPoints.resourcePanel, { label: 'Limits', size: 'huge', when: { type: nodes } });
const erasedPoint: PointRef = tabs;
// @ts-expect-error A widened point says no facts and no kind.
defineOffer(erasedPoint, { label: 'View' });
declare const either: typeof tabs | typeof menu;
// @ts-expect-error One of two points is none.
defineOffer(either, { label: 'View' });
// @ts-expect-error A backend action requires a nonempty ID.
defineOffer(menu, { ...menuOpts, action: { kind: 'action', id: '' } });
// @ts-expect-error A backend action cannot supply its own callback.
defineOffer(menu, { ...menuOpts, action: { ...backendAction, callback: () => undefined } });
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

// @ts-expect-error A command answers its outcome asynchronously and takes the host's context, which a plain feature does not.
export const syncCommand: typeof runCommand = (_input: OfferInput<Peer['run']>, _context: string) => ({ ok: true });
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

// Facts of types: an owner states them once, and an offer at a point of the host that is at a resource names the set, requests its fields and tests them.
const rowTypes = types({ provider: 'owner', type: 'rows' });
const rowFacts = defineProtocol('owner/row-facts@1', { kind: 'facts', types: rowTypes, fields: { phase: 'string', restarts: 'number', tags: 'list' } });
definePlugin({ id: 'owner', facts: [rowFacts] });
// @ts-expect-error A plugin states facts of its own alone.
definePlugin({ id: 'other', facts: [rowFacts] });
// @ts-expect-error A set of facts is not the protocol of a point.
definePoint('owner', 'rows', rowFacts, { placement: 'detail-tab', label: 'Rows' });
const rowTab = defineOffer(hostPoints.resourceTab, {
  label: 'Debug', facts: rowFacts, requests: ['name', 'phase', 'restarts'], when: { facts: { phase: 'Running' } },
});
const rowInput: OfferInput<typeof rowTab> = { name: 'a', phase: 'Running', restarts: 1 };
// @ts-expect-error A fact keeps its type.
const badInput: OfferInput<typeof rowTab> = { restarts: '1' };
// @ts-expect-error A fact that was not requested is not given.
const unasked: OfferInput<typeof rowTab> = { tags: [] };
defineOffer(hostPoints.resourceItem, { label: 'Item', facts: rowFacts, requests: ['tags'], when: { facts: { tags: { includes: 'a' } } }, action: { kind: 'info' } });
defineOffer(hostPoints.resourceSection, { label: 'Card', facts: rowFacts, requests: ['restarts'], when: { facts: { restarts: 0 } } });
// @ts-expect-error A key that neither the point nor the set has.
defineOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['bogus'] });
// @ts-expect-error A condition tests a requested field.
defineOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['name'], when: { facts: { phase: 'Running' } } });
// @ts-expect-error A number is not tested against text.
defineOffer(hostPoints.resourceTab, { label: 'Debug', facts: rowFacts, requests: ['restarts'], when: { facts: { restarts: '0' } } });
// @ts-expect-error Without the set, the field is not one of the point.
defineOffer(hostPoints.resourceTab, { label: 'Debug', requests: ['phase'] });
// @ts-expect-error A bar is at no reading of a resource.
defineOffer(hostPoints.statusBar, { label: 'Status', facts: rowFacts, requests: [] });
definePlugin({ id: 'other', offers: { rowTab } });
void [rowInput, badInput, unasked];
// Every object of an offer is closed: a member that the manifest has no place for would be left out without a word, and the offer would apply more widely than written.
const borrowed = types({ owner: 'acme', provider: 'acme', type: 'widgets:/cogs' });
const extraBorrowed = { owner: 'acme', provider: 'acme', type: 'widgets:/cogs', relationships: ['owns'] } as const;
// @ts-expect-error A label is its value or that it is there, never both.
defineOffer(hostPoints.resourceItem, { label: 'Open', action: { kind: 'info' }, when: { labels: { tier: { exists: true, equals: 'web' } } } });
// @ts-expect-error What a list includes is one member.
defineOffer(labelled, { label: 'Tab', requests: ['tags'], when: { facts: { tags: { includes: 'on', not: 'off' } } } });
// @ts-expect-error A condition names a type and nothing of how it is read.
defineOffer(hostPoints.resourceItem, { label: 'Open', action: { kind: 'info' }, when: { linked: extraBorrowed } });
// @ts-expect-error The types of `linked` are under `types`.
defineOffer(hostPoints.resourceSection, { label: 'Card', linked: { types: ['cogs'], kinds: ['pegs'] } });
// @ts-expect-error A type of the list is closed too.
defineOffer(hostPoints.resourceSection, { label: 'Card', linked: [extraBorrowed] });
// @ts-expect-error A column's value has one source and its name alone.
defineOffer(hostPoints.listColumn, { label: 'Pool', when: { type: borrowed }, value: { linked: extraBorrowed } });
// @ts-expect-error A selector is a provider and a type.
defineOffer(hostPoints.resourceTab, { label: 'Tab', when: { type: { provider: 'acme', type: 'widgets:/cogs', group: 'x' } } });
// @ts-expect-error A view at a sidebar is on no resource, so it reads no links.
defineOffer(sidebar, { label: 'Tools', linked: ['cogs'] });
// @ts-expect-error A panel of a connection is on no resource either.
defineOffer(hostPoints.connectionPanel, { label: 'K', size: 'small', when: { serves: borrowed }, linked: ['cogs'] });

