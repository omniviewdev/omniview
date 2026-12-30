import { describe, expect, it } from 'vitest';
import { listedPlugin } from '../../testing';
import {
  describePlugins,
  pluginsOn,
  pluginsWithoutPage,
  themeRoleOwners,
  type InstalledPlugin,
} from './inventory';

// What the host's inventory (`PluginManager.ListPlugins`) says of each plugin, as the window reads it (PU2): which plugins have an interface to load, under what name, and which the host holds as failed. The phase is read and nothing else of
// the plugin's state: the inventory carries the text of its last error (`lastError`), which is the plugins page's to show, never the window's.

const plugin = (patch: Partial<InstalledPlugin> & { readonly id: string }): InstalledPlugin => ({
  origin: 'external',
  enabled: true,
  phase: 'Running',
  metadata: { name: `Name of ${patch.id}` },
  ...patch,
});

describe('theme role owners', () => {
  it('keeps role owners without a page and retires them when stopped, disabled, incompatible, or removed', () => {
    const roles = [
      { id: 'outline', derive: 'accent' },
      { id: 'stalled', refines: 'status-error' },
    ];
    const owner = plugin({ id: 'atlas', hasPage: false, metadata: { name: 'Atlas', roles } });
    const peer = plugin({ id: 'beacon', metadata: { name: 'Beacon', roles } });
    const other = [peer, plugin({ id: 'bare' })];
    expect(themeRoleOwners([owner, ...other])).toEqual([
      { id: 'atlas', roles },
      { id: 'beacon', roles },
    ]);
    for (const next of [
      [{ ...owner, enabled: false }, ...other],
      [{ ...owner, phase: 'Stopped' }, ...other],
      [
        { ...owner, incompatible: { pluginProtocol: 1, accepted: { oldest: 2, newest: 2 } } },
        ...other,
      ],
      other,
    ]) {
      expect(themeRoleOwners(next)).toEqual([{ id: 'beacon', roles }]);
    }
  });
});

describe('a plugin the host refused for its id', () => {
  it('has no interface to load: the window holds no entry for it, so the rail offers no Retry for it', () => {
    const refused = plugin({
      id: 'acme_widgets',
      phase: 'Failed',
      idRefused: { rule: 'plugin id must not contain an underscore' },
    });

    expect(describePlugins([refused, plugin({ id: 'acme' })])).toEqual([
      { id: 'acme', name: 'Name of acme' },
    ]);
  });
});

it('counts a plugin with no interface as there, and one that is turned off as not', () => {
  const listed = [
    plugin({ id: 'faceless', hasPage: false, extension: { generation: 'g1' } }),
    plugin({ id: 'off', enabled: false }),
  ];

  expect(describePlugins(listed)).toEqual([]);
  expect([...pluginsOn(listed)]).toEqual(['faceless']);
});

describe('describePlugins', () => {
  it('names each plugin by its manifest, else by its id', () => {
    expect(
      describePlugins([plugin({ id: 'acme' }), plugin({ id: 'bare', metadata: { name: '' } })]),
    ).toEqual([
      { id: 'acme', name: 'Name of acme' },
      { id: 'bare', name: 'bare' },
    ]);
  });

  it("says a plugin linked to its source tree is served by its dev server, and carries the generation its dev server's last edit gave it", () => {
    const linked = plugin({
      id: 'acme',
      devMode: true,
      hasPage: true,
      extension: { generation: 'g1' },
    });

    expect(describePlugins([linked, plugin({ id: 'other', devMode: false })])).toEqual([
      { id: 'acme', name: 'Name of acme', generation: 'g1', dev: true },
      { id: 'other', name: 'Name of other' },
    ]);
  });

  it('says a plugin linked to its source tree whose dev server has not answered is pending: nothing is known of its page, so it is described and not loaded', () => {
    const waiting = plugin({ id: 'acme', devMode: true, hasPage: false });

    expect(describePlugins([waiting])).toEqual([
      { id: 'acme', name: 'Name of acme', dev: true, pending: true },
    ]);
  });

  it('says nothing of a page for a plugin that is not a link and has none, or that answered that it has none, and lists the second to be forgotten', () => {
    // An update that is not yet durable has no page and no source for a moment, and a route-less contributor that answered has a source and no page.
    const updating = plugin({ id: 'updating', hasPage: false });
    const answered = plugin({
      id: 'contributor',
      devMode: true,
      hasPage: false,
      extension: { generation: 'g1', manifest: '{}' },
    });

    expect(describePlugins([updating, answered])).toEqual([]);
    expect(
      pluginsWithoutPage([
        updating,
        answered,
        plugin({ id: 'page', hasPage: true, extension: { generation: 'g2' } }),
        plugin({ id: 'bare' }),
      ]),
    ).toEqual(['contributor']);
  });

  it("leaves out what has no bundle to load here: the host's own frontends, and a plugin that was turned off", () => {
    expect(
      describePlugins([
        plugin({ id: 'built', origin: 'builtin' }),
        plugin({ id: 'off', enabled: false }),
        plugin({ id: 'acme' }),
      ]).map((described) => described.id),
    ).toEqual(['acme']);
  });

  it('distinguishes a running resource provider, an explicit UI-only plugin and an older inventory without capabilities', () => {
    const providers = describePlugins([
      listedPlugin('resource', ['ui', 'resource']),
      listedPlugin('ui-only', ['ui']),
      listedPlugin('not-detected', ['ui', 'resource'], { capabilities: ['settings'] }),
      listedPlugin('legacy', null),
      listedPlugin('legacy', null, { phase: 'Stopped' }),
    ]);
    expect(providers.map((item) => item.resourceProvider)).toEqual([
      true,
      false,
      false,
      undefined,
      false,
    ]);
    expect(providers[3]).not.toHaveProperty('resourceProvider');
  });

  // The entries below are what the real host sends (`listedPlugin`): `metadata.capabilities` is the manifest's list, the top-level `capabilities` is what the process detected, which never holds `ui` and is empty until the process runs. A backend that works and has
  // nothing to draw (its manifest lists `credential` and no `ui`) has no bundle: reading one was a load that failed, and the rail drew its mark with the badge "did not load".
  describe('the interface a plugin has, from its manifest', () => {
    const ids = (plugins: readonly InstalledPlugin[]) =>
      describePlugins(plugins).map((described) => described.id);

    it('loads a plugin whose manifest lists `ui` once its backend runs, though the process never detects `ui`', () => {
      const running = listedPlugin('pager', ['ui', 'resource', 'credential']);

      expect(running.capabilities).toEqual(['resource', 'credential', 'settings']);
      expect(describePlugins([running])).toEqual([
        { id: 'pager', name: 'Name of pager', resourceProvider: true },
      ]);
    });

    it.each(['Installed', 'Stopped'])(
      'admits action discovery only after the resource provider goes from %s to Running, without waiting to load the page',
      (phase) => {
        const before = listedPlugin('pager', ['ui', 'resource'], { phase });
        const running = listedPlugin('pager', ['ui', 'resource']);

        expect(describePlugins([before])).toEqual([
          { id: 'pager', name: 'Name of pager', resourceProvider: false },
        ]);
        expect(describePlugins([running])).toEqual([
          { id: 'pager', name: 'Name of pager', resourceProvider: true },
        ]);
      },
    );

    it('has no entry for a plugin whose manifest lists capabilities and not `ui`, whatever the host holds it as, in every state of its backend', () => {
      const backend = listedPlugin('backend', ['credential']);

      expect(
        describePlugins([
          backend,
          listedPlugin('backend', ['credential'], { phase: 'Failed' }),
          listedPlugin('backend', ['credential'], { phase: 'Installed' }),
          listedPlugin('backend', ['credential'], {
            incompatible: { pluginProtocol: 9, accepted: { oldest: 1, newest: 2 } },
          }),
        ]),
      ).toEqual([]);
    });

    it('keeps the entry of a plugin with an interface that the host holds as failed, with its mark of failure', () => {
      expect(
        describePlugins([listedPlugin('pager', ['ui', 'resource'], { phase: 'Failed' })]),
      ).toEqual([{ id: 'pager', name: 'Name of pager', failed: true, resourceProvider: false }]);
    });

    it('loads a plugin whose manifest the inventory does not give, as it always loaded one, and does not read the detected set in its place', () => {
      const unsaid = [
        listedPlugin('empty', []),
        listedPlugin('null', null),
        { ...listedPlugin('absent', null), metadata: { name: 'Name of absent' } },
      ];

      expect(ids(unsaid)).toEqual(['empty', 'null', 'absent']);
      expect(
        ids([listedPlugin('detected-only', null, { capabilities: ['credential', 'settings'] })]),
      ).toEqual(['detected-only']);
    });
  });

  it.each(['Failed', 'BuildFailed'])(
    'says the host holds a plugin as failed when its phase is %s',
    (phase) => {
      expect(describePlugins([plugin({ id: 'acme', phase })])).toEqual([
        { id: 'acme', name: 'Name of acme', failed: true, resourceProvider: false },
      ]);
    },
  );

  it.each(['Running', 'Starting', 'Recovering', 'Stopped', 'Installed', 'Degraded', ''])(
    "says nothing of failure for a plugin in the phase %s: its interface is read and the host's events say the rest",
    (phase) => {
      const [entry] = describePlugins([plugin({ id: 'acme', phase })]);
      expect(entry).toMatchObject({ id: 'acme', name: 'Name of acme' });
      expect(entry).not.toHaveProperty('failed');
    },
  );

  it('says the host refused a plugin for the protocol it speaks, with the two numbers it decided on, and nothing of its text', () => {
    const refused = plugin({
      id: 'acme',
      phase: 'Failed',
      incompatible: { pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } },
    });

    expect(describePlugins([refused])).toEqual([
      {
        id: 'acme',
        name: 'Name of acme',
        failed: true,
        resourceProvider: false,
        incompatible: { pluginProtocol: 2, accepted: { oldest: 1, newest: 1 } },
      },
    ]);
  });

  it('reads the numbers and nothing else of what the host sent as incompatible', () => {
    const refused = plugin({
      id: 'acme',
      phase: 'Failed',
      incompatible: {
        pluginProtocol: 2,
        accepted: { oldest: 1, newest: 1, text: 'SECRET' },
        error: 'incompatible API version with plugin: token=abc123',
      },
    });

    const described = describePlugins([refused]);

    expect(described[0]?.incompatible).toEqual({
      pluginProtocol: 2,
      accepted: { oldest: 1, newest: 1 },
    });
    expect(JSON.stringify(described)).not.toMatch(/SECRET|abc123|API version/);
  });

  it.each([
    ['nothing', undefined],
    ['null', null],
    ['text', 'protocol 2'],
    ['numbers that are text', { pluginProtocol: '2', accepted: { oldest: 1, newest: 1 } }],
    ['a range that is not one', { pluginProtocol: 2, accepted: { oldest: 2, newest: 1 } }],
  ])(
    'keeps the failure without reporting an incompatibility when the inventory says %s',
    (_name, incompatible) => {
      const [entry] = describePlugins([plugin({ id: 'acme', phase: 'Failed', incompatible })]);

      expect(entry).toHaveProperty('failed', true);
      expect(entry).not.toHaveProperty('incompatible');
    },
  );

  it("reads no text of the plugin's state into what it describes", () => {
    const listed: InstalledPlugin & { readonly lastError: string } = {
      ...plugin({ id: 'acme', phase: 'Failed' }),
      lastError: 'panic at /Users/me/.omniview/plugins/acme: token=abc123',
    };

    const described = describePlugins([listed]);

    expect(JSON.stringify(described)).not.toMatch(/abc123|Users|panic/);
  });
});

describe('a plugin that no load is served of', () => {
  it.each([
    ['an installed package whose process is gone', { phase: 'Recovering', hasPage: true }, true],
    [
      'one linked to its source tree whose process is gone',
      { phase: 'Recovering', devMode: true },
      true,
    ],
    ['one linked that runs', { phase: 'Running', devMode: true }, undefined],
    [
      'any with the extensions turned off',
      { phase: 'Running', hasPage: true, extensionsOff: true },
      undefined,
    ],
  ] as const)('%s', (_name, over, unserved) => {
    expect(describePlugins([plugin({ id: 'acme', ...over })])[0].unserved).toBe(unserved);
  });
});
