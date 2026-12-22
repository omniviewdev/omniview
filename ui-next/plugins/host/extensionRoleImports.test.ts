import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { loadExtensionBody, loadExtensionFeature } from './extensionRoleLoader';

const native = vi.hoisted(() => vi.fn());
vi.mock('@omniviewdev/runtime/api', () => ({ PluginManager: { ReadExtensionAsset: native } }));

/** Every name a role module could ask for: the shared ones, and near neighbours that no role may have. */
const asked = [
  'react', 'react/jsx-runtime', 'react/compiler-runtime', 'react/jsx-dev-runtime', '@omniviewdev/kit', '@omniviewdev/runtime/ui/v2',
  'react-dom', '@omniviewdev/runtime', '@omniviewdev/runtime/api', '@omniviewdev/runtime/ui/extensions/v1', 'toString', '__proto__',
];

const protocols = {
  section: { kind: 'section', protocol: 'owner/data@1', fields: {}, schema: { label: 'string', value: 'string' } },
  view: { kind: 'view', protocol: 'owner/view@1', fields: {} },
};
const points = [
  { ...protocols.section, id: 'facts', label: 'Facts', placement: 'overview-section' },
  { ...protocols.view, id: 'views', label: 'Views', placement: 'detail-tab' },
].map((point) => ({ ...point, contract: { package: '@unit/points', version: '1.0.0', export: point.id } }));
const offers = [
  { ...protocols.section, id: 'card', label: 'Card', requests: [] },
  { ...protocols.view, id: 'panel', label: 'Panel', requests: [] },
];
const bindings = [{ offer: 'card', target: 'owner/facts' }, { offer: 'panel', target: 'owner/views' }];
const owner: ExtensionSource = { id: 'owner', generation: 'owner-one', ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'owner', points, offers: [], bindings: [] }) };
const peer: ExtensionSource = { id: 'peer', generation: 'peer-one', ordinaryReady: false,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'peer', points: [], offers, bindings }) };

/** Whether the host runs a role module that imports `specifier`. */
async function links(role: 'views' | 'features', specifier: string): Promise<boolean> {
  const name = role === 'views' ? 'panel' : 'card';
  const code = `System.register([${JSON.stringify(specifier)}], function (publish) {
    return { setters: [function () {}], execute: function () { publish('${name}', function () { return null; }); } };
  });`;
  native.mockReturnValue(Object.assign(Promise.resolve(code), { cancel: vi.fn(async () => undefined) }));
  const authority = new ExtensionAuthority();
  await authority.replaceSources([peer, owner]);
  const point = points[role === 'views' ? 1 : 0];
  const placement = authority.setPlacement({}, { owner: owner.id, point: `owner/${point.id}`, visible: true, ready: true,
    placement: point.placement as 'overview-section' | 'detail-tab', visit: {}, connection: 'private', scopeKey: 'opaque', subject: 'object', context: {} })!;
  const demand = authority.beginDemand(placement, authority.eligible(placement)[0])!;
  try {
    await (role === 'views' ? loadExtensionBody(authority, demand, 'detail-tab') : loadExtensionFeature(authority, demand, name, demand.signal));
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
  beforeEach(() => native.mockReset());

  it.each([
    ['views', ['react', 'react/jsx-runtime', 'react/compiler-runtime', '@omniviewdev/kit', '@omniviewdev/runtime/ui/v2']],
    ['features', ['@omniviewdev/runtime/ui/v2']],
  ] as const)('is the same list for %s', async (role, allowed) => {
    const linked: string[] = [];
    for (const specifier of asked) {
      if (await links(role, specifier)) {
        linked.push(specifier);
      }
    }

    expect(linked).toStrictEqual(allowed);
  });
});
