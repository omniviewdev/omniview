// The one pair of plugins that the extension tests use: an owner that publishes five points from a small npm contract package, and a route-less contributor that binds every kind of offer to them. The packager's own
// test (../extensions-v2.test.ts) builds it in a temporary directory, and the seam check (ui-next/plugins/fixture/build.mjs) builds the same sources into installed plugins for the real host, so that what the packager accepts
// is what the host is shown. Test-only: nothing here is published (`files` of the package) or imported by a product build.
//
// Only erasable TypeScript, and no import of the package's own source: Node runs this file as it is, and the caller hands in the plugin it builds with (`omniviewBundleV1`, from the source in the packager's test and
// from the built package in the seam).
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import ts from 'typescript';
import { build, type PluginOption } from 'vite';

export const OWNER = 'fixture-x-owner';
export const PEER = 'fixture-y-peer';
export const POINTS = '@fixture/owner-points';
export const SDK = '@omniviewdev/runtime/ui/extensions/v2';
/** The curated runtime entry that a view reads its own plugin's data through (A29): the host links it to a copy in which every plugin is the contributor. */
export const RUNTIME = '@omniviewdev/runtime/ui/v2';
/** The connection of the owner's process (`connections-process`, its north), which the owner's operator starts and which the contributor's own backend does not have. */
export const OWNER_CONNECTION = 'north-57a082bd74';

/**
 * How the owner's `legacy` point defines its fields. `original` is the first release of the contract. `widened` is a later minor of the same major that adds one field (`unit`): the protocol ID is the same and its
 * definition is not, so a contributor built against `original` is incompatible with the owner of `widened`, and the host refuses that one binding and no other.
 */
export type Legacy = 'original' | 'widened';

const require = createRequire(import.meta.url);
export const read = (file: string): string => readFileSync(file, 'utf8');
export const write = (file: string, text: string): void => {
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
};
export const json = (file: string, value: unknown): void => {
  write(file, JSON.stringify(value));
};
/** Where the packed packages of a base directory are installed: the directory every project made under it resolves them from. */
export const modulesOf = (base: string): string => path.join(base, 'node_modules');

/** Install the actual npm tarball, without network, install scripts, workspace links or tsconfig path aliases. */
function pack(base: string, root: string, name: string): void {
  const packed = JSON.parse(execFileSync('npm', ['pack', '--ignore-scripts', '--json', '--pack-destination', base], { cwd: root, encoding: 'utf8' }));
  const target = path.join(modulesOf(base), name);
  mkdirSync(target, { recursive: true });
  execFileSync('tar', ['-xzf', path.join(base, packed[0].filename), '-C', target, '--strip-components=1']);
}

const declarations = (legacy: Legacy) => `import { defineProtocol, definePoint, types } from '${SDK}';
const fields = { kind: 'string', manager: 'string', tags: 'list' } as const;
const workload = { fields, optional: ['manager', 'tags'] } as const;
export const ctx = definePoint('${OWNER}', 'actions', defineProtocol('${OWNER}/actions@1', { kind: 'menu', ...workload }), {
  label: 'Context actions', placement: 'context-menu' });
export const side = definePoint('${OWNER}', 'sidebar', defineProtocol('${OWNER}/sidebar@1', { kind: 'view', fields: { capabilities: 'list' }, optional: ['capabilities'] }), {
  label: 'Sidebar tools', placement: 'sidebar' });
export const tab = definePoint('${OWNER}', 'tabs', defineProtocol('${OWNER}/details@1', {kind: 'view', ...workload}), {
  label: 'Detail tabs', placement: 'detail-tab' });
export const cpu = definePoint('${OWNER}', 'cpu', defineProtocol('${OWNER}/cpu@1', { kind: 'section',
  fields: { used: 'number', capacity: 'number' }, schema: { label: 'string', value: 'string' } }), {label: 'CPU', placement: 'overview-section'});
export const legacy = definePoint('${OWNER}', 'legacy', defineProtocol('${OWNER}/legacy@1', { kind: 'section',
  fields: { used: 'number'${legacy === 'widened' ? ", unit: 'string'" : ''} }, schema: { label: 'string', value: 'string' } }), {
  label: 'Legacy', placement: 'overview-section' });
// A section whose fact zone the owner does not always know: it leaves it out for a thing whose zone is not known, and its contributors are given it only when it is there.
export const where = definePoint('${OWNER}', 'where', defineProtocol('${OWNER}/where@1', { kind: 'section',
  fields: { name: 'string', zone: 'string' }, optional: ['zone'], schema: { label: 'string', value: 'string' } }), {
  label: 'Where', placement: 'overview-section' });
// Facts of the owner's own types, which a contributor names and the owner publishes.
export const things = defineProtocol('${OWNER}/thing-facts@1', { kind: 'facts', types: types({ provider: '${OWNER}', type: 'things' }), fields: { phase: 'string', restarts: 'number' } });`;

/**
 * Packs `@fixture/owner-points` at `version` into `<base>/node_modules`, with the packed runtime and React that the projects of `base` resolve, as an owner publishes its contract and an author installs it. A contributor and an
 * owner built from different bases are built against different releases of it.
 */
export function packOwnerContract(base: string, version: string, legacy: Legacy): void {
  const modules = modulesOf(base);
  const runtime = path.resolve(import.meta.dirname, '../../../omniviewdev-runtime');
  pack(base, runtime, '@omniviewdev/runtime');
  // React is an existing external; the clean projects use its real declarations, not a fake JSX environment.
  for (const name of ['react', '@types/react']) {
    const target = path.join(modules, name);
    mkdirSync(path.dirname(target), { recursive: true });
    symlinkSync(path.dirname(require.resolve(`${name}/package.json`)), target, 'dir');
  }
  const publisher = path.join(base, 'contract-publisher');
  json(path.join(publisher, 'package.json'), { name: POINTS, version, type: 'module', files: ['dist'],
    peerDependencies: { '@omniviewdev/runtime': JSON.parse(read(path.join(runtime, 'package.json'))).version },
    exports: { '.': { types: './dist/index.d.ts', import: './dist/index.js' } } });
  write(path.join(publisher, 'src/points.ts'), declarations(legacy));
  write(path.join(publisher, 'src/index.ts'), `export { ctx as terminal, side as sidebar, tab as details, cpu, legacy, where, things } from './points.js';`);
  const program = ts.createProgram([path.join(publisher, 'src/index.ts')], { module: ts.ModuleKind.ESNext,
    rootDir: path.join(publisher, 'src'),
    moduleResolution: ts.ModuleResolutionKind.Bundler, target: ts.ScriptTarget.ES2022, declaration: true,
    strict: true, exactOptionalPropertyTypes: true, skipLibCheck: true, noEmitOnError: true, outDir: path.join(publisher, 'dist') });
  const diagnostics = ts.getPreEmitDiagnostics(program);
  assert.deepEqual(diagnostics.map(d => ts.flattenDiagnosticMessageText(d.messageText, '\n')), []);
  assert.equal(program.emit().emitSkipped, false);
  pack(base, publisher, POINTS);
  rmSync(publisher, { recursive: true });
}

/** The ten most common things of the plugins, in the author's form: they pack to what means the same as `ten-things.golden.json`, the output of the builders before this form. */
export const tenThings = `import { definePlugin, defineOffer, hostPoints, types } from '${SDK}';
import { details, sidebar } from '${POINTS}';

const nodes = types({ owner: '${OWNER}', provider: '${OWNER}', type: 'widgets:/nodes' });
const nodeClaims = types({ owner: '${OWNER}', provider: '${OWNER}', type: 'widgets:acme.io/claims' });
const nodePools = types({ owner: '${OWNER}', provider: '${OWNER}', type: 'widgets:acme.io/pools' });
const karpenter = types({ provider: '${OWNER}', type: 'widgets:acme.io/*' });
const made = { type: nodes, labels: { 'acme.io/pool': { exists: true } } } as const;

const colPool = defineOffer(hostPoints.listColumn, { label: 'NodePool', value: { label: 'acme.io/pool' }, when: { type: nodes, serves: karpenter }, order: 40 });
const colClaim = defineOffer(hostPoints.listColumn, { label: 'NodeClaim', value: { linked: nodeClaims }, when: { type: nodes, serves: karpenter }, width: 'wide' });
const capacity = defineOffer(hostPoints.resourceTab, { label: 'Capacity', when: { type: nodePools }, linked: [nodeClaims, nodes] });
const nodeCard = defineOffer(hostPoints.resourceSection, { label: 'Node origin', when: made, linked: [nodeClaims, nodePools] });
const limits = defineOffer(hostPoints.resourcePanel, { label: 'Limits', size: 'small', when: { type: nodePools } });
const copyName = defineOffer(hostPoints.resourceItem, { label: 'Copy name', requests: ['type', 'name', 'scope'], when: { type: karpenter }, action: { kind: 'command' } });
const nodeOn = defineOffer(hostPoints.resourceItem, { label: 'Protect', order: 49, when: made, action: { kind: 'action', id: 'node-on', fill: { name: 'id', uid: 'incarnation' } } });
const openBuild = defineOffer(hostPoints.resourceItem, { label: 'Open build', when: { linked: 'image' }, action: { kind: 'openLinked' } });
const about = defineOffer(sidebar, { label: 'Karpenter', when: { serves: karpenter } });
const atTab = defineOffer(details, { label: 'AWS', when: { linked: 'gadgets' }, linked: ['cogs', 'gadgets'] });
const openAbout = defineOffer(hostPoints.resourceItem, { label: 'Open Karpenter', opens: 'about' });
const failed = defineOffer(details, { label: 'Failed', requests: ['kind', 'tags'], when: { facts: { kind: 'Thing', tags: { includes: 'on' } } } });

export default definePlugin({ id: '${PEER}', offers: { colPool, colClaim, capacity, nodeCard, limits, copyName, nodeOn, openBuild, about, atTab, openAbout, failed } });
`;

export const peerDescriptor = `import { definePlugin, defineOffer, hostPoints, types } from '${SDK}';
import { cpu, details, legacy, terminal as menu, sidebar, where } from '${POINTS}';
const opts = {requests:['kind','manager'], when:{facts:{kind:'Thing', manager:'tools'}}} as const;
const note = defineOffer(menu, {...opts, label:'Describe', action:{kind:'info'}});
const show = defineOffer(menu, {...opts, label:'Open', opens:'tools-view'});
const showEdges = defineOffer(menu, {requests:['manager'], when:{facts:{manager:'other'}}, label:'Show edges', opens:'detail'});
const fact = defineOffer(cpu, {label:'Used', requests:['used','capacity']});
const stale = defineOffer(legacy, {label:'Stale', requests:['used']});
const zone = defineOffer(where, {label:'Zone', requests:['name','zone']});
const tools = defineOffer(sidebar, {label:'Tools'});
const detail = defineOffer(details, {label:'Edges', requests:['kind'], linked:['widgets']});
const broken = defineOffer(details, {label:'Broken'});
const gatedTab = defineOffer(details, {label:'Gated', requests:['tags'], when:{facts:{tags:{includes:'on'}}}});
// The owner's tab point shows three offers of one contributor at a time: Broken, Edges and Gated come before this one wherever it applies, so it is never shown (until one of them is turned off).
const spare = defineOffer(details, {label:'Spare', requests:['tags'], when:{facts:{tags:{includes:'on'}}}});
const gatedTool = defineOffer(sidebar, {label:'Gated tools', requests:['capabilities'], when:{facts:{capabilities:{includes:'tier=one'}}}});
const loadedTool = defineOffer(sidebar, {label:'Loaded tools', requests:['capabilities'], when:{facts:{capabilities:{includes:'loaded'}}}});
// Three commands, for what the owner calls a Task: none of its other menu items is (their facts say Thing), so these are all a Task's menu holds. One succeeds, which a check can hold for as long as it likes and which reads its own backend, one fails, and one asks first, as a command with no way back does.
const task = {requests:['kind','manager'], when:{facts:{kind:'Task'}}} as const;
const probe = defineOffer(menu, {...task, label:'Probe backend', action:{kind:'command'}});
const refuse = defineOffer(menu, {...task, label:'Refuse', action:{kind:'command'}});
const purge = defineOffer(menu, {...task, label:'Purge cache', action:{kind:'command', confirm:{title:'Purge the cache', body:'Everything the peer cached is lost.', verb:'Purge', destructive:true}}});
// An item for each point the host declares: the status bar's applies wherever the window is, shows information when it is chosen and comes before the others; the top bar's asks for the plugin of the tab, has the order of an offer that gives none and opens the owner's Tools view in the sidebar when it is pressed.
const pulse = defineOffer(hostPoints.statusBar, {label:'Peer pulse', requests:['plugin'], order:10, action:{kind:'info'}});
const alerts = defineOffer(hostPoints.topBar, {label:'Peer alerts', requests:['plugin'], opens:'tools-view'});
// An item that does something when it is pressed: the status bar's second item of this contributor asks for the connection of the tab, and asks first. Its command is a second export, beside its watch, under its id and the word Command.
const sweep = defineOffer(hostPoints.statusBar, {label:'Peer sweep', requests:['connection'], order:20, action:{kind:'command', confirm:{title:'Sweep the cache', body:'Everything the peer swept is lost.', verb:'Sweep', destructive:true}}});
// A tab at a point of the HOST's own, on the page of an object the owner's process serves.
const itemTab = defineOffer(hostPoints.resourceTab, {label:'Peer item', requests:['name'], when:{type: types({provider:'${OWNER}', type:'fixture::v1::Item'})}});
export default definePlugin({id:'${PEER}', offers:{note,show,'show-edges':showEdges,fact,stale,zone,'tools-view':tools,detail,broken,'gated-tab':gatedTab,'gated-tool':gatedTool,'loaded-tool':loadedTool,probe,refuse,purge,spare,pulse,alerts,sweep,'item-tab':itemTab}});`;
export const features = `import type plugin from './extension.js';
import type {CommandContextV1, ItemCommandV1, ItemWatchV1, OfferInput, OfferResult} from '${SDK}';
import { listConnections } from '${RUNTIME}';
import { build, format } from './private.js';
Reflect.set(globalThis, '__packagerEvaluated', true);
type Offers = typeof plugin.offers;
export function note(input: OfferInput<Offers['note']>): OfferResult<Offers['note']> { return {text:\`\${input.manager ?? 'N/A'} (\${build})\`}; }
export function fact(input: OfferInput<Offers['fact']>, signal: AbortSignal) { return {label:'Used',value:\`\${format(input.used)} (\${build})\`}; }
export function stale(input: OfferInput<Offers['stale']>) { return {label:'Legacy',value:format(input.used)}; }
// The zone is a fact the owner may not know: the card says so when the key is not there, which it tells from an empty zone, so that a fact that is not known is never a fact that is empty.
export function zone(input: OfferInput<Offers['zone']>): OfferResult<Offers['zone']> { return {label:'Zone',value:\`\${Object.hasOwn(input, 'zone') ? String(input.zone) : 'not known'} (\${build})\`}; }
// A check holds this command for as long as it likes: it runs while the promise the check puts in \`__commandGate\` is pending (with none it goes on at once). Each run says that it began (\`__commandSeen\`) and that it ended, however it ended (\`__commandEnded\`): a check that lets a held run go
// waits for its end, and reads what the host did with it after, instead of waiting for a time.
export async function probe(input: OfferInput<Offers['probe']>, _context: CommandContextV1): OfferResult<Offers['probe']> {
  const run = Number(Reflect.get(globalThis, '__commandSeen') ?? 0) + 1;
  Reflect.set(globalThis, '__commandSeen', run); // The code has been given the facts: a check waits for this before it moves the page or the facts.
  try {
    await Reflect.get(globalThis, '__commandGate');
    const own = await listConnections({}); // Let go after its contributor was withdrawn it asks all the same, and its own copy of the runtime refuses: nothing of it reaches the wire, which is what a check reads.
    return {ok: true, message: \`Probed \${input.manager ?? 'nothing'} (\${build}) #\${String(run)}: its own backend serves \${own.map(each => each.name).join(', ')}\`};
  } finally {
    Reflect.set(globalThis, '__commandEnded', run);
  }
}
export async function refuse(_input: OfferInput<Offers['refuse']>): OfferResult<Offers['refuse']> { return {ok: false, reason: 'The fixture refuses on purpose.'}; }
export async function purge(input: OfferInput<Offers['purge']>): OfferResult<Offers['purge']> {
  Reflect.set(globalThis, '__purgeSeen', Number(Reflect.get(globalThis, '__purgeSeen') ?? 0) + 1); // A check reads that a command whose question was not confirmed never began.
  const own = await listConnections({});
  return {ok: true, message: \`Purged \${input.manager ?? 'nothing'}: \${String(own.length)} connection stays with its own backend\`};
}
// An item watches: it says its value when it has one and stops when it is told to, and the host draws the answer, so the answers are the data of the bars and nothing else.
export const pulse: ItemWatchV1<Offers['pulse']> = (input, emit) => { emit({text: \`Peer \${input.plugin ?? 'none'} (\${build})\`, tip: 'The conformance pair', tone: 'info'}); };
export const alerts: ItemWatchV1<Offers['alerts']> = (_input, emit) => { emit({icon: 'bell', tip: 'Peer alerts', count: 2}); };
export const sweep: ItemWatchV1<Offers['sweep']> = (input, emit) => { emit({text: \`Sweep \${input.connection ?? 'none'}\`, icon: 'trash', tip: 'The conformance pair'}); };
export const sweepCommand: ItemCommandV1<Offers['sweep']> = async (input) => ({ok: true, message: \`Swept \${input.connection ?? 'nothing'} (\${build})\`});`;
export const views = `import type {ViewProps} from '${SDK}';
import type plugin from './extension.js';
import { useConnectionReadiness, useConnections } from '${RUNTIME}';
import { useEffect, useState } from 'react';
import { build } from './private.js';
type Offers = typeof plugin.offers;
type Named = {id: string; name: string};
function Tools(_props: ViewProps<Offers['tools-view']>) {
  const [title] = useState('Tools');
  // What a check reads of this view's life (\`__toolLife\`): each mount and unmount of each build, and a timer that beats only while its view is mounted.
  useEffect(() => {
    const life: {events: string[]; beats: Record<string, number>} = Reflect.get(globalThis, '__toolLife') ?? {events: [], beats: {}};
    Reflect.set(globalThis, '__toolLife', life);
    life.events.push('mount ' + build);
    const beat = setInterval(() => { life.beats[build] = (life.beats[build] ?? 0) + 1; }, 50);
    return () => { clearInterval(beat); life.events.push('unmount ' + build); };
  }, []);
  return <h2>{title} ({build})</h2>;
}
function Listing({label, items}: {label: string; items: string[]}) { return <><h3>{label}</h3><ul aria-label={label}>{items.map(each => <li key={each}>{each}</li>)}</ul></>; }
// What its own backend lists, read as its code asks for it (no plugin named) and again naming the owner, which the host answers as the contributor all the same.
function Own({asked}: {asked: string}) {
  const {connections} = useConnections(asked === '' ? {} : {plugin: asked});
  const rows: Named[] = connections.data ?? [];
  return <Listing label={asked === '' ? 'Its own connections' : 'Connections asked for as ' + asked} items={rows.map(each => each.name)} />;
}
// The owner's connection, asked of the owner's plugin: its own backend is the one asked, and it has no such connection.
function Ready() {
  const {phase} = useConnectionReadiness({pluginID: '${OWNER}', connectionID: '${OWNER_CONNECTION}'});
  return <Listing label="The owner's connection, asked for as the owner" items={[phase]} />;
}
function Detail({input,linked}: ViewProps<Offers['detail']>) { return <div><p>{input.kind} {linked.state} ({build})</p><Own asked="" /><Own asked="${OWNER}" /><Ready /></div>; }
function ItemTab({input}: ViewProps<Offers['item-tab']>) { return <p>Item {input.name} ({build})</p>; }
function Broken(_props: ViewProps<Offers['broken']>): never { throw new Error('This view fails on purpose'); }
function GatedTab({input}: ViewProps<Offers['gated-tab']>) { return <p>Tagged {(input.tags ?? []).join(' ')}</p>; }
function Spare({input}: ViewProps<Offers['spare']>) { return <p>Spare {(input.tags ?? []).join(' ')}</p>; }
function GatedTool({input}: ViewProps<Offers['gated-tool']>) { return <h2>Gated tools ({(input.capabilities ?? []).join(' ')})</h2>; }
function LoadedTool({input}: ViewProps<Offers['loaded-tool']>) { return <h2>Loaded tools ({(input.capabilities ?? []).join(' ')})</h2>; }
export { Tools as 'tools-view', Detail as detail, Broken as broken };
export { ItemTab as 'item-tab' };
export { GatedTab as 'gated-tab', GatedTool as 'gated-tool', LoadedTool as 'loaded-tool', Spare as spare };`;
export const owner = `import { definePlugin } from '${SDK}'; import { cpu, details as detail, terminal, sidebar, legacy, where } from '${POINTS}';
export default definePlugin({id:'${OWNER}', points:[cpu, detail, terminal, sidebar, legacy, where]});`;

/** A buildable ui project of the plugin `installed`, with the contract and the runtime that `packOwnerContract` installed under `base`. */
function project(base: string, installed: string, descriptor: string): string {
  const modules = modulesOf(base);
  const root = path.join(mkdtempSync(path.join(base, 'installed ')), 'ui');
  write(path.join(root, '../plugin.yaml'), `id: ${installed}\nname: Fixture\n`);
  json(path.join(root, 'package.json'), { private: true, type: 'module', dependencies: {
    [POINTS]: JSON.parse(read(path.join(modules, POINTS, 'package.json'))).version,
    '@omniviewdev/runtime': JSON.parse(read(path.join(modules, '@omniviewdev/runtime/package.json'))).version,
  } });
  json(path.join(root, 'tsconfig.json'), { compilerOptions: { strict: true, exactOptionalPropertyTypes: true, noEmit: true,
    skipLibCheck: true, target: 'ES2022', module: 'ESNext', moduleResolution: 'Bundler', jsx: 'react-jsx', types: [] }, include: ['src'] });
  write(path.join(root, 'src/extension.ts'), descriptor);
  return root;
}

export const ownerProject = (base: string): string => project(base, OWNER, owner);

/** The contributor, route-less. `built` is what its modules say of the build they come from (`private.ts`): a second build of the same sources whose modules differ in that one word. */
export function peerProject(base: string, built = 'one'): string {
  const root = project(base, PEER, peerDescriptor);
  write(path.join(root, 'src/features.ts'), features);
  write(path.join(root, 'src/private.ts'), `export const build = '${built}';\nexport function format(value: number | undefined) { return String(value ?? 'N/A'); }`);
  write(path.join(root, 'src/views.tsx'), views);
  return root;
}

/** Builds the project into `package-output/assets` with the packager's own Vite plugin, as an author's `vite build` does. */
export function compile(root: string, extensions: () => PluginOption) {
  return build({ root, configFile: false, publicDir: false, logLevel: 'silent', plugins: [extensions()],
    build: { emptyOutDir: false, outDir: 'package-output', minify: false, reportCompressedSize: false, rollupOptions: {
      input: path.join(root, 'src/entry.ts'), preserveEntrySignatures: 'exports-only', output: { format: 'system', entryFileNames: 'assets/entry.js' } } } });
}
