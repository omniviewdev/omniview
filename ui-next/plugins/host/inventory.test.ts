import { describe, expect, it } from 'vitest';
import { describePlugins, pluginsWithoutPage, type InstalledPlugin } from './inventory';

// What the host's inventory (`PluginManager.ListPlugins`) says of each plugin, as the window reads it (PU2): which plugins have an interface to load, under what name, and which the host holds as failed. The phase is read and nothing else of
// the plugin's state: the inventory carries the text of its last error (`lastError`), which is the plugins page's to show, never the window's.

const plugin = (patch: Partial<InstalledPlugin> & { readonly id: string }): InstalledPlugin => ({ origin: 'external', enabled: true, phase: 'Running', metadata: { name: `Name of ${patch.id}` }, ...patch });

describe('describePlugins', () => {
  it('names each plugin by its manifest, else by its id', () => {
    expect(describePlugins([plugin({ id: 'acme' }), plugin({ id: 'bare', metadata: { name: '' } })])).toEqual([
      { id: 'acme', name: 'Name of acme' },
      { id: 'bare', name: 'bare' },
    ]);
  });

  it('says a plugin linked to its source tree is served by its dev server, and carries the generation its dev server\'s last edit gave it', () => {
    const linked = plugin({ id: 'acme', devMode: true, hasPage: true, extension: { generation: 'g1' } });

    expect(describePlugins([linked, plugin({ id: 'other', devMode: false })])).toEqual([
      { id: 'acme', name: 'Name of acme', generation: 'g1', dev: true },
      { id: 'other', name: 'Name of other' },
    ]);
  });

  it('says a plugin linked to its source tree whose dev server has not answered is pending: nothing is known of its page, so it is described and not loaded', () => {
    const waiting = plugin({ id: 'acme', devMode: true, hasPage: false });

    expect(describePlugins([waiting])).toEqual([{ id: 'acme', name: 'Name of acme', dev: true, pending: true }]);
  });

  it('says nothing of a page for a plugin that is not a link and has none, or that answered that it has none, and lists the second to be forgotten', () => {
    // An update that is not yet durable has no page and no source for a moment, and a route-less contributor that answered has a source and no page.
    const updating = plugin({ id: 'updating', hasPage: false });
    const answered = plugin({ id: 'contributor', devMode: true, hasPage: false, extension: { generation: 'g1', manifest: '{}' } });

    expect(describePlugins([updating, answered])).toEqual([]);
    expect(pluginsWithoutPage([updating, answered, plugin({ id: 'page', hasPage: true, extension: { generation: 'g2' } }), plugin({ id: 'bare' })])).toEqual(['contributor']);
  });

  it('leaves out what has no bundle to load here: the host\'s own frontends, and a plugin that was turned off', () => {
    expect(describePlugins([plugin({ id: 'built', origin: 'builtin' }), plugin({ id: 'off', enabled: false }), plugin({ id: 'acme' })]).map((described) => described.id)).toEqual(['acme']);
  });

  // A backend that works and has nothing to draw (its manifest lists `credential` and no `ui`) has no bundle: reading one was a load that failed, and the rail drew its mark with the badge "did not load".
  it('has no entry for a plugin whose manifest lists capabilities and not `ui`, whatever the host holds it as, and loads every plugin that lists `ui` or lists nothing', () => {
    const declared = (id: string, capabilities: readonly string[] | null | undefined, patch: Partial<InstalledPlugin> = {}) => plugin({ id, metadata: { name: `Name of ${id}`, ...(capabilities === undefined ? {} : { capabilities }) }, ...patch });
    const backend = (id: string, patch: Partial<InstalledPlugin> = {}) => declared(id, ['credential'], patch);

    expect(describePlugins([backend('backend'), backend('down', { phase: 'Failed' }), backend('old', { incompatible: { pluginProtocol: 9, accepted: { oldest: 1, newest: 2 } } })])).toEqual([]);
    expect(describePlugins([declared('page', ['ui', 'resource']), declared('unsaid', []), declared('unknown', null), declared('older', undefined)]).map((described) => described.id)).toEqual(['page', 'unsaid', 'unknown', 'older']);
  });

  // `PluginInfo.capabilities` is what the process detected (credential, exec, log.v2, metric, networker, resource, settings), and never `ui`: a plugin with a page and a backend lists `ui` in its manifest only.
  it('loads a plugin whose manifest lists `ui` with a backend, whatever its process detected, and still drops one whose manifest lists no `ui`', () => {
    const detected = ['credential', 'exec', 'log.v2', 'metric', 'networker', 'resource', 'settings'];
    const withPage = plugin({ id: 'acme', capabilities: detected, metadata: { name: 'Acme', capabilities: ['ui', ...detected] } });
    const backendOnly = plugin({ id: 'store', capabilities: ['credential'], metadata: { name: 'Store', capabilities: ['credential'] } });

    expect(describePlugins([withPage, backendOnly])).toEqual([{ id: 'acme', name: 'Acme' }]);
  });

  it.each(['Failed', 'BuildFailed'])('says the host holds a plugin as failed when its phase is %s', (phase) => {
    expect(describePlugins([plugin({ id: 'acme', phase })])).toEqual([{ id: 'acme', name: 'Name of acme', failed: true }]);
  });

  it.each(['Running', 'Starting', 'Recovering', 'Stopped', 'Installed', 'Degraded', ''])('says nothing of failure for a plugin in the phase %s: its interface is read and the host\'s events say the rest', (phase) => {
    expect(describePlugins([plugin({ id: 'acme', phase })])).toEqual([{ id: 'acme', name: 'Name of acme' }]);
  });

  it('says the host refused a plugin for the protocol it speaks, with the two numbers it decided on, and nothing of its text', () => {
    const refused = plugin({ id: 'acme', phase: 'Failed', incompatible: { pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } } });

    expect(describePlugins([refused])).toEqual([{ id: 'acme', name: 'Name of acme', failed: true, incompatible: { pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } } }]);
  });

  it('reads the numbers and nothing else of what the host sent as incompatible', () => {
    const refused = plugin({ id: 'acme', phase: 'Failed', incompatible: { pluginProtocol: 2, accepted: { oldest: 1, newest: 1, text: 'SECRET' }, error: 'incompatible API version with plugin: token=abc123' } });

    const described = describePlugins([refused]);

    expect(described[0]?.incompatible).toEqual({ pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } });
    expect(JSON.stringify(described)).not.toMatch(/SECRET|abc123|API version/);
  });

  it.each([
    ['nothing', undefined],
    ['null', null],
    ['text', 'protocol 2'],
    ['numbers that are text', { pluginProtocol: '2', accepted: { oldest: 1, newest: 1 } }],
    ['a range that is not one', { pluginProtocol: 2, accepted: { oldest: 2, newest: 1 } }],
  ])('says nothing of a refusal for an inventory entry whose incompatible is %s: the plugin is described as it would be without it', (_name, incompatible) => {
    expect(describePlugins([plugin({ id: 'acme', phase: 'Failed', incompatible })])).toEqual([{ id: 'acme', name: 'Name of acme', failed: true }]);
  });

  it('reads no text of the plugin\'s state into what it describes', () => {
    const listed: InstalledPlugin & { readonly lastError: string } = { ...plugin({ id: 'acme', phase: 'Failed' }), lastError: 'panic at /Users/me/.omniview/plugins/acme: token=abc123' };

    const described = describePlugins([listed]);

    expect(JSON.stringify(described)).not.toMatch(/abc123|Users|panic/);
  });
});
