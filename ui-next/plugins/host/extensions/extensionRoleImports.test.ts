import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { loadExtensionBody, loadExtensionFeature } from './extensionRoleLoader';

const native = vi.hoisted(() => vi.fn());
vi.mock('@omniviewdev/runtime/api', () => ({ PluginManager: { ReadExtensionAsset: native } }));

/** Every name a role module could ask for: the shared ones, and near neighbours that no role may have. */
const asked = [
  'react',
  'react/jsx-runtime',
  'react/compiler-runtime',
  'react/jsx-dev-runtime',
  '@omniviewdev/kit',
  '@omniviewdev/runtime/ui/v2',
  'react-dom',
  '@omniviewdev/runtime',
  '@omniviewdev/runtime/api',
  '@omniviewdev/runtime/ui/extensions/v2',
  'toString',
  '__proto__',
];

const protocols = {
  section: {
    kind: 'section',
    protocol: 'owner/data@1',
    fields: {},
    schema: { label: 'string', value: 'string' },
  },
  view: { kind: 'view', protocol: 'owner/view@1', fields: {} },
};
const points = [
  { ...protocols.section, id: 'facts', label: 'Facts', placement: 'overview-section' },
  { ...protocols.view, id: 'views', label: 'Views', placement: 'detail-tab' },
].map((point) => ({
  ...point,
  contract: { package: '@unit/points', version: '1.0.0', export: point.id },
}));
const offers = [
  { ...protocols.section, id: 'card', label: 'Card', requests: [] },
  { ...protocols.view, id: 'panel', label: 'Panel', requests: [] },
];
const bindings = [
  { offer: 'card', target: 'owner/facts' },
  { offer: 'panel', target: 'owner/views' },
];
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-one',
  ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 2, id: 'owner', points, offers: [], bindings: [] }),
};
const peer: ExtensionSource = {
  id: 'peer',
  generation: 'peer-one',
  ordinaryReady: false,
  manifest: JSON.stringify({ schemaVersion: 2, id: 'peer', points: [], offers, bindings }),
};

const exported = (role: 'views' | 'features'): string => (role === 'views' ? 'panel' : 'card');

/** A role module that imports `specifier` and hands what it is linked to to `__linked`. */
const moduleOf = (
  role: 'views' | 'features',
  dependencies: string,
): string => `System.register(${dependencies}, function (publish) {
    return { setters: [function (module) { globalThis.__linked(module); }], execute: function () { publish('${exported(role)}', function () { return null; }); } };
  });`;

/** Whether the host runs the role module `code`. */
async function runs(role: 'views' | 'features', code: string): Promise<boolean> {
  const name = exported(role);
  native.mockReturnValue(
    Object.assign(Promise.resolve(code), { cancel: vi.fn(async () => undefined) }),
  );
  const authority = new ExtensionAuthority();
  await authority.replaceSources([peer, owner]);
  const point = points[role === 'views' ? 1 : 0];
  const placement = authority.setPlacement(
    {},
    {
      owner: owner.id,
      point: `owner/${point.id}`,
      visible: true,
      ready: true,
      placement: point.placement as 'overview-section' | 'detail-tab',
      visit: {},
      connection: 'private',
      scopeKey: 'opaque',
      subject: 'object',
      context: {},
    },
  )!;
  const demand = authority.beginDemand(placement, authority.eligible(placement)[0])!;
  try {
    await (role === 'views'
      ? loadExtensionBody(authority, demand, 'detail-tab')
      : loadExtensionFeature(authority, demand, name, demand.signal));
    return true;
  } catch (error) {
    expect((error as Error).message).toBe('Extension unavailable');
    return false;
  } finally {
    authority.dispose();
  }
}

// The first load of a role imports the real kit and runtime, seconds on a loaded machine. The limit only stops a hang.
describe('what a contributor module may import', { timeout: 120_000 }, () => {
  const linkedModules: Array<Record<string, unknown>> = [];
  beforeEach(() => {
    native.mockReset();
    linkedModules.length = 0;
    vi.stubGlobal('__linked', (module: Record<string, unknown>) => linkedModules.push(module));
  });
  afterEach(() => vi.unstubAllGlobals());

  // What the module asked for when it registered is what it gets, whatever its code does to the array afterwards.
  it.each([
    ['views', '@omniviewdev/kit', "['@omniviewdev/runtime/ui/v2']", 'Text', 'useBinding'],
    [
      'views',
      '@omniviewdev/kit',
      "{ toString: function () { return '@omniviewdev/runtime/ui/v2'; } }",
      'Text',
      'useBinding',
    ],
    ['views', '@omniviewdev/kit', "'react/jsx-dev-runtime'", 'Text', 'jsxDEV'],
    ['features', '@omniviewdev/runtime/ui/v2', "'react'", 'useBinding', 'useState'],
  ] as const)(
    'links a %s module of %s to what it registered, though it then writes %s there',
    async (role, declared, written, has, lacks) => {
      const code = `var wanted = [${JSON.stringify(declared)}];\n${moduleOf(role, 'wanted')}\nwanted[0] = ${written};`;
      expect(await runs(role, code)).toBe(true);
      expect(linkedModules).toHaveLength(1);
      expect(linkedModules[0]).toHaveProperty(has);
      expect(linkedModules[0]).not.toHaveProperty(lacks);
    },
  );

  it.each(["[['react']]", "[{ toString: function () { return 'react'; } }]", '[, ]'])(
    'refuses a dependency that is not a string: %s',
    async (dependencies) => {
      expect(await runs('views', moduleOf('views', dependencies))).toBe(false);
    },
  );

  it.each([
    [
      'views',
      [
        'react',
        'react/jsx-runtime',
        'react/compiler-runtime',
        '@omniviewdev/kit',
        '@omniviewdev/runtime/ui/v2',
      ],
    ],
    ['features', ['@omniviewdev/runtime/ui/v2']],
  ] as const)('is the same list for %s', async (role, allowed) => {
    const linked: string[] = [];
    for (const specifier of asked) {
      if (await runs(role, moduleOf(role, JSON.stringify([specifier])))) {
        linked.push(specifier);
      }
    }

    expect(linked).toStrictEqual(allowed);
  });
});
