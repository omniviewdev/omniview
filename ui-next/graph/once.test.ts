import { existsSync, readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// Each piece of the graph's wiring in the new UI exists once. The test reads the source tree and the API reports and fails when a piece below is defined in another place than the one that owns it, or when a piece that was folded into another comes back.
// Each later step of the graph's consolidation adds its rows here (the opener, the link target and the reference, the follower).
//
// A name that a row looks for in order to prove it gone is written in two parts: this file is not what a search for the old name should find.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const SOURCE_DIRECTORIES = ['ui-next', 'packages/kit/src', 'packages/omniviewdev-runtime/src'] as const;
const SKIPPED = /(?:^|\/)(?:node_modules|dist|bindings)(?:\/|$)/;
const THIS_FILE = 'ui-next/graph/once.test.ts';

type Source = { readonly file: string; readonly text: string };

const sources: readonly Source[] = SOURCE_DIRECTORIES.flatMap((directory) =>
  readdirSync(path.join(root, directory), { recursive: true, encoding: 'utf8' })
    .map((entry) => `${directory}/${entry.split(path.sep).join('/')}`)
    .filter((file) => /\.tsx?$/.test(file) && !file.endsWith('.d.ts') && !SKIPPED.test(file) && file !== THIS_FILE)
    .map((file) => ({ file, text: readFileSync(path.join(root, file), 'utf8') })),
);

/** What the product ships: no test, no test support. */
const product = sources.filter(({ file }) => !/\.test\.tsx?$/.test(file) && !/(?:^|\/)testing(?:\.tsx?$|\/)/.test(file));

/** What the host ships: the product of the new UI's own tree, and not the runtime's. */
const hostProduct = product.filter(({ file }) => file.startsWith('ui-next/'));

/** The files whose text has a match of `pattern`, in order. */
const filesWith = (pattern: RegExp, among: readonly Source[] = sources): readonly string[] => among.filter(({ text }) => pattern.test(text)).map(({ file }) => file).sort();

const RUNTIME = 'packages/omniviewdev-runtime';
const report = (file: string): string => readFileSync(path.join(root, file), 'utf8');

/** The hub's model as the host reads it, and the contract of `ctx.history`, which says the same answers a second time under names of its own until `ctx.graph` replaces it. */
const MODEL = `${RUNTIME}/src/resource/v2/graph-history.ts`;
const CONTRACT = `${RUNTIME}/src/ui/history.ts`;

/** The reports of what a plugin imports from the kit (`@omniviewdev/kit`) and from the runtime (`ui/v2`, the contract of its older pages and the entry of its tests). */
const KIT_REPORT = 'packages/kit/api/kit.api.md';
const RUNTIME_REPORTS = [`${RUNTIME}/api/ui-v2.api.md`, `${RUNTIME}/api/pages-v1.api.md`, `${RUNTIME}/api/testing.api.md`] as const;

/**
 * The names a report declares as a type: a `type`, an `interface`, a `class` or an `enum`. A function or a constant is a value, and so is a component: a name that one entry gives to a component and the other to a type is two kinds of thing and no type
 * name that both export (the kit's `Count` is a component, the runtime's is the host's count of a source).
 */
const typesOf = (text: string): ReadonlySet<string> =>
  new Set(text.split('\n').flatMap((line) => /^export (?:declare )?(?:abstract )?(?:type|interface|class|enum) ([A-Za-z_$][\w$]*)/.exec(line)?.slice(1, 2) ?? []));

type Row = {
  readonly piece: string;
  /** What defines or builds the piece. */
  readonly pattern: RegExp;
  /** The files that may, and that all do. */
  readonly only: readonly string[];
  readonly among?: 'product' | 'host';
};

const ROWS: readonly Row[] = [
  { piece: 'the key of an address', pattern: /\bfunction addressKey\b/, only: [`${RUNTIME}/src/resource/v2/addressKey.ts`] },
  { piece: 'the address a key names', pattern: /\bfunction addressOfKey\b/, only: [`${RUNTIME}/src/resource/v2/addressKey.ts`] },
  { piece: 'the reads of the graph history, with the authority that is current', pattern: /\bfunction createGraphReads\b/, only: [`${RUNTIME}/src/resource/v2/graph-reads.ts`] },
  { piece: 'the reads of the graph history, as calls of the hub', pattern: /neighbourhood:\s*GraphQueryClient\.Neighbourhood\b/, only: [`${RUNTIME}/src/resource/v2/graph-reads.ts`] },
  // The Graph page and the window's history source: the window makes its reads where it makes the page and the source.
  { piece: 'the window making its reads of the graph history', pattern: /\bcreateGraphReads\(\)(?!:)/, only: ['ui-next/graph/body.ts', 'ui-next/graph/index.ts', 'ui-next/plugins/host/PluginHostScreen.tsx'], among: 'product' },
  { piece: 'the window\'s store of the recorded connections', pattern: /\bfunction recordedConnections\b/, only: ['ui-next/shell/settings/runtime.ts'] },
  // The model defines the store; the window makes it in one place.
  { piece: 'a store of the recorded connections being made', pattern: /\bcreateRecordedStore\(/, only: ['ui-next/shell/settings/model/recordedConnections.ts', 'ui-next/shell/settings/runtime.ts'], among: 'product' },
  { piece: 'the call that compacts the history', pattern: /GraphHistoryAdminClient\.Compact\(/, only: ['ui-next/shell/settings/view/compactionCost.ts'], among: 'product' },
  { piece: 'the host\'s compaction of the history', pattern: /\bhostCompact\s=/, only: ['ui-next/shell/settings/view/compactionCost.ts'], among: 'product' },
  { piece: 'the stand-in for the host\'s graph history and its signal', pattern: /\bfunction createGraphDouble\b/, only: ['ui-next/testing/graphDouble.ts'] },
  { piece: 'the stand-in for the host\'s graph arm, which the pages bind', pattern: /\bfunction bindingsDouble\b/, only: ['ui-next/testing/graphDouble.ts'] },
  // The window's follower of the host's signal: the handles that the window gives plugins (`ctx.history`) follow through it, and nothing else of the host does. The Graph page, the Settings history views and the mark of a page that is not live follow through a binding.
  { piece: 'the window making its follower of the host\'s signal', pattern: /\bgraphHistoryFollower\(\)/, only: ['ui-next/plugins/host/historyHost.ts'], among: 'host' },
  { piece: 'the host naming the follower of the host\'s signal', pattern: /\bGraphHistoryFollower\b/, only: ['ui-next/plugins/host/historyHost.ts'], among: 'host' },
  { piece: 'the opener of a resource', pattern: /\bexport function openResource\b/, only: [`${RUNTIME}/src/ui/openResource.ts`] },
  { piece: 'the reference to a resource', pattern: /\bexport function ResourceRef\b/, only: ['packages/kit/src/components/ResourceRef/ResourceRef.tsx'] },
  { piece: 'the target of a link', pattern: /\bexport type LinkTarget\b/, only: ['packages/kit/src/components/Link/Link.tsx'] },
  { piece: 'the resource variant of the target of a link', pattern: /\bexport type ResourceLinkTarget\b/, only: ['packages/kit/src/components/Link/Link.tsx'] },
  // The hub's model: plain types in one file, under the hub's names. The host reads them and never the contract's.
  { piece: 'the hub\'s resource', pattern: /\bexport type GraphResource\b/, only: [MODEL] },
  { piece: 'the hub\'s node', pattern: /\bexport type GraphNode\b/, only: [MODEL] },
  { piece: 'the hub\'s edge', pattern: /\bexport type GraphEdge\b/, only: [MODEL] },
  { piece: 'the hub\'s neighbourhood', pattern: /\bexport type GraphNeighbourhood\b/, only: [MODEL] },
  { piece: 'the hub\'s coverage', pattern: /\bexport type GraphCoverage\b/, only: [MODEL] },
  { piece: 'the hub\'s changes', pattern: /\bexport type GraphChanges\b/, only: [MODEL] },
  { piece: 'the hub\'s version of a resource', pattern: /\bexport type GraphVersion\b/, only: [MODEL] },
  // The envelope of the answer to a statement has one parser, which the Graph page imports.
  { piece: 'the reader of the envelope of a statement', pattern: /\bexport function readEnvelope\b/, only: [`${RUNTIME}/src/resource/v2/statement-envelope.ts`] },
];

/** The helpers the runtime exports for a window and a plugin to draw the graph with: the scene, the version rows and what a read made again does with what a page holds. */
const HELPERS: readonly string[] = [...report(`${RUNTIME}/src/graph/index.ts`).matchAll(/^export \{([^}]*)\} from/gm)].flatMap(([, names]) => (names ?? '').split(',').map((name) => name.trim()).filter((name) => name !== ''));

/** What was folded into another piece, as a name, and must not come back. */
const GONE: ReadonlyArray<{ readonly piece: string; readonly name: string }> = [
  { piece: 'the key of an address that had no version tag', name: 'resourceKey' + 'Of' },
  { piece: 'the key of an address that the page wrote itself', name: 'addressKey' + 'Of' },
  { piece: 'the key of an address that the deletion wrote itself', name: 'resourceDeleteAddress' + 'Key' },
  { piece: 'the stand-in for the window\'s follower of the host\'s signal', name: 'createFollower' + 'Double' },
  { piece: 'the stand-in for the host\'s graph history that the Graph page had', name: 'fake' + 'History' },
  { piece: 'the stand-in for the host\'s watches under the window\'s real follower', name: 'createFollower' + 'Host' },
  { piece: 'the follower of the host\'s signal that the Settings views were given', name: 'host' + 'Changes' },
  { piece: 'the page\'s naming of the connections that the links of its graph reach, which the host\'s watch of the graph does', name: 'linkedConnections' + 'Of' },
];

/** The files that may not exist: what each was is the row of the piece that replaced it. */
const ABSENT: ReadonlyArray<{ readonly piece: string; readonly file: string }> = [
  { piece: 'the Graph page\'s name for the decorator of the current authority', file: 'ui-next/graph/authority.ts' },
  { piece: 'the stand-in for the window\'s follower of the host\'s signal', file: 'ui-next/testing/followerDouble.ts' },
  { piece: 'the stand-in for the host\'s watches under the window\'s real follower', file: 'ui-next/testing/followerHost.ts' },
  { piece: 'the Graph page\'s own parser of the envelope of a statement', file: 'ui-next/graph/core/envelope.ts' },
  { piece: 'the page\'s naming of the connections that the links of its graph reach', file: 'ui-next/graph/core/linked.ts' },
];

describe('the graph\'s wiring in the new UI exists once', () => {
  it('reads the tree it is about', () => {
    expect(product.length).toBeGreaterThan(1000);
    expect(sources.length).toBeGreaterThan(product.length);
  });

  it.each(ROWS)('has $piece in the one place that owns it', ({ pattern, only, among }) => {
    expect(filesWith(pattern, among === 'host' ? hostProduct : among === 'product' ? product : sources)).toEqual([...only].sort());
  });

  it('has the scene, the version rows and the refresh helpers in the runtime and not in the Graph page', () => {
    expect(HELPERS.length).toBeGreaterThan(20);
    const again = sources
      .filter(({ file }) => file.startsWith('ui-next/graph/') && !/\.test\.tsx?$/.test(file))
      .flatMap(({ file, text }) => HELPERS.filter((name) => new RegExp(`\\b(?:function|const|let|class)\\s+${name}\\b`).test(text)).map((name) => `${name} in ${file}`));

    expect(again).toEqual([]);
  });

  // A test that replaces the runtime's `api` entry loads the double from inside its mock factory: a value the double imports from that entry waits for the factory, which waits for the double, and the file never ends.
  it('has a host double that imports no value of the runtime', () => {
    const double = sources.find(({ file }) => file === 'ui-next/testing/graphDouble.ts');

    expect(double).toBeDefined();
    expect([...(double?.text ?? '').matchAll(/^import (?!type\b)[^;]*?from '@omniviewdev\/runtime[^']*'/gm)].map(([line]) => line)).toEqual([]);
  });

  it.each(GONE)('has no $piece any more', ({ name }) => {
    expect(filesWith(new RegExp(`\\b${name}\\b`))).toEqual([]);
  });

  it.each(ABSENT)('has no file for $piece', ({ file }) => {
    expect(existsSync(path.join(root, file))).toBe(false);
  });

  it('has the opener of a resource in the runtime\'s API report only, and its reference and link target in the kit\'s only', () => {
    const plugin = report(`${RUNTIME}/api/ui-v2.api.md`);
    const kit = report('packages/kit/api/kit.api.md');
    const declared = (text: string, name: string): number => text.split('\n').filter((line) => new RegExp(`^export (?:function|type) ${name}\\b`).test(line)).length;

    expect([declared(plugin, 'openResource'), declared(kit, 'openResource')]).toEqual([1, 0]);
    expect([declared(plugin, 'ResourceRef'), declared(kit, 'ResourceRef')]).toEqual([0, 1]);
    expect([declared(plugin, 'LinkTarget'), declared(kit, 'LinkTarget')]).toEqual([0, 1]);
  });

  // A plugin imports from both entries, and a host file imports the kit's drawing types beside the runtime's reads: a name that both give to a type is a name that one file cannot take from both.
  it('has no type name that both the kit and the runtime export', () => {
    const kit = typesOf(report(KIT_REPORT));
    const runtime = RUNTIME_REPORTS.flatMap((file) => [...typesOf(report(file))]);

    expect(kit.size).toBeGreaterThan(300);
    expect(runtime.length).toBeGreaterThan(100);
    expect(runtime.filter((name) => kit.has(name)).sort()).toEqual([]);
  });

  it('names the nodes and connections of the canvas as the kit\'s own, and not as the hub\'s model does', () => {
    const kit = typesOf(report(KIT_REPORT));

    expect(['CanvasNode', 'CanvasEdge'].filter((name) => !kit.has(name))).toEqual([]);
    expect(['Graph' + 'Node', 'Graph' + 'Edge'].filter((name) => kit.has(name))).toEqual([]);
  });

  const declaredTypes = (file: string): readonly string[] => [...(sources.find((source) => source.file === file)?.text ?? '').matchAll(/^export type (\w+)/gm)].map(([, name]) => name ?? '');

  it('has each type of the hub\'s model declared once, and under no name of the contract of `ctx.history`', () => {
    const model = declaredTypes(MODEL);
    const contract = declaredTypes(CONTRACT).filter((name) => name.startsWith('GraphHistory'));

    expect(model.length).toBeGreaterThan(80);
    expect(contract.length).toBeGreaterThan(30);
    expect(new Set(model).size).toBe(model.length);
    expect(model.filter((name) => contract.includes(name))).toEqual([]);
  });

  // The Graph page, the Relationships section, the history views and the host's double read the model's names. The one file of the host that names the contract's is the test of the host's own handle for `ctx.history`.
  it('has the host read the hub\'s model by its names, and by the contract\'s only where it tests the contract', () => {
    const contract = declaredTypes(CONTRACT).filter((name) => name.startsWith('GraphHistory'));
    const host = sources.filter(({ file }) => file.startsWith('ui-next/'));

    expect(filesWith(new RegExp(`\\b(?:${contract.join('|')})\\b`), host)).toEqual(['ui-next/plugins/host/historyHost.test.ts']);
  });

  it('has no window import a class that the hub\'s model generates', () => {
    expect(filesWith(/from '[^']*bindings[^']*graphquery[^']*'/, product)).toEqual([]);
  });

  // The kit and the runtime give one name to two kinds of thing: `Count`, a component in the kit and the type of the host's count of a source in the runtime. It stays until the old UI goes: that tree reads the runtime's from the root entry (`ui/features/connectionState`),
  // and a rename moves its callers. Rename the runtime's then, and this test goes with the name.
  it('shares the name `Count` between the kit and the runtime, as a component and as a type, until the old UI goes', () => {
    const kit = report(KIT_REPORT);
    const runtime = RUNTIME_REPORTS.map(report).join('\n');

    expect(/^export function Count\b/m.test(kit)).toBe(true);
    expect(/^export interface Count\b/m.test(runtime)).toBe(true);
    expect(typesOf(kit).has('Count')).toBe(false);
    expect(typesOf(runtime).has('Count')).toBe(true);
  });

  it('has the key of an address once in the runtime\'s API report, and no other key function in the kit\'s or the runtime\'s', () => {
    const plugin = report(`${RUNTIME}/api/ui-v2.api.md`);
    const kit = report('packages/kit/api/kit.api.md');
    const functions = (text: string, name: string): number => text.split('\n').filter((line) => new RegExp(`^export function ${name}\\b`).test(line)).length;

    expect(functions(plugin, 'addressKey')).toBe(1);
    expect(functions(kit, 'addressKey')).toBe(0);
    for (const { name } of GONE.slice(0, 3)) {
      expect(functions(plugin, name) + functions(kit, name), name).toBe(0);
    }
  });
});
