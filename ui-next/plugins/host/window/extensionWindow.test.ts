import { webcrypto } from 'node:crypto';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import { acme } from '../../testing';
import { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ExtensionWindow } from './extensionWindow';
import { describePlugins } from './inventory';
import type { EventSource } from '../../loader/lifecycle';
import { PluginStore } from '../../loader/pluginStore';

const source = {
  id: 'owner',
  phase: 'Running',
  enabled: true,
  origin: 'external',
  hasPage: false,
  metadata: { name: 'Owner' },
  extension: {
    generation: 'one',
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'owner',
      offers: [],
      bindings: [],
      points: [
        {
          id: 'usage',
          kind: 'section',
          protocol: 'owner/usage@1',
          fields: { used: 'number', capacity: 'number' },
          schema: { label: 'string', value: 'string' },
          placement: 'overview-section',
          label: 'Usage',
          contract: { package: 'owner-points', version: '1.0.0', export: 'usage' },
        },
      ],
    }),
  },
};

/** The owner with its page and a route-less peer that offers one gauge at the owner's `usage` point, at one native generation. */
function pair(generation = 'one') {
  const owner = { ...source, hasPage: true, extension: { ...source.extension, generation } };
  const peer = {
    ...source,
    id: 'peer',
    extension: {
      ...source.extension,
      generation,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'peer',
        points: [],
        offers: [
          {
            id: 'gauge',
            label: 'Usage',
            kind: 'section',
            protocol: 'owner/usage@1',
            fields: { used: 'number', capacity: 'number' },
            schema: { label: 'string', value: 'string' },
            requests: ['used'],
          },
        ],
        bindings: [{ offer: 'gauge', target: 'owner/usage' }],
      }),
    },
  };
  return [owner, peer];
}

describe('window admission', () => {
  it('holds a plugin on its way from the start of an install until the list read after its end is admitted', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const handlers = new Map<string, (event: { data: unknown }) => void>();
    let connect!: (connected: boolean) => void;
    const stop = bridge.listen(
      {
        On: (name: string, handler: (event: { data: unknown }) => void) => {
          handlers.set(name, handler);
          return vi.fn();
        },
      },
      vi.fn(),
      (fn) => {
        connect = fn;
        fn(true);
        return vi.fn();
      },
    );
    try {
      const [owner, peer] = pair();
      await bridge.inventory(async () => [owner, peer]);
      handlers.get('plugin/install_started')!({ data: { id: 'peer' } });
      // The host has unloaded it and lists it no more.
      await bridge.inventory(async () => [owner]);
      expect(authority.standing('peer')).toBe('starting');
      handlers.get('plugin/install_finished')!({ data: { id: 'peer' } });
      expect(authority.standing('peer')).toBe('starting');
      await bridge.inventory(async () => pair('two'));
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('ready');
      });
      // One that the list no longer has once the install has ended is gone.
      handlers.get('plugin/install_started')!({ data: { id: 'peer' } });
      handlers.get('plugin/inventory_changed')!({ data: { pluginID: 'peer' } });
      await bridge.inventory(async () => [pair('two')[0]]);
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('off');
      });

      // A connection that was lost may have taken the word of an install's end with it: the list read after it is the word.
      await bridge.inventory(async () => pair('two'));
      handlers.get('plugin/install_started')!({ data: { id: 'peer' } });
      connect(false);
      connect(true);
      await bridge.inventory(async () => [pair('two')[0]]);
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('off');
      });

      // The registry's `update_complete` follows `install_finished`: the load already admitted stays, and its views are not mounted twice.
      await bridge.inventory(async () => pair('three'));
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('ready');
      });
      const retired = vi.spyOn(authority, 'retireSource');
      handlers.get('plugin/update_complete')!({ data: { id: 'peer' } });
      expect(retired).not.toHaveBeenCalled();
    } finally {
      stop();
    }
  });

  it('holds a crashed plugin on its way through the host\u2019s tries, and one linked over an install until the link has ended', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const handlers = new Map<string, Array<(event: { data: unknown }) => void>>();
    const emit = (name: string, data: unknown) => {
      for (const handler of handlers.get(name) ?? []) {
        handler({ data });
      }
    };

    const stop = bridge.listen(
      {
        On: (name: string, handler: (event: { data: unknown }) => void) => {
          handlers.set(name, [...(handlers.get(name) ?? []), handler]);
          return vi.fn();
        },
      },
      vi.fn(),
      (fn) => {
        fn(true);
        return vi.fn();
      },
    );
    try {
      const [owner, peer] = pair();
      const failed = {
        ...peer,
        phase: 'Failed',
        metadata: { ...peer.metadata, capabilities: ['ui'] },
      };
      await bridge.inventory(async () => [owner, peer]);
      emit('plugin/state_change', { pluginID: 'peer', to: 'Recovering' });
      // Between two tries the host lists it as failed.
      await bridge.inventory(async () => [owner, failed]);
      expect([authority.standing('peer'), authority.restarting('peer')]).toEqual([
        'starting',
        true,
      ]);
      // The host gives up: what the list says is then the word.
      emit('plugin/crash_recovery_failed', { pluginID: 'peer' });
      await bridge.inventory(async () => [owner, failed]);
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('failed');
      });
      expect(authority.restarting('peer')).toBe(false);

      // A reload that took the recovery's place says neither of its two words: that it runs ends it, so a later failure says it failed.
      emit('plugin/state_change', { pluginID: 'peer', to: 'Recovering' });
      emit('plugin/state_change', { pluginID: 'peer', to: 'Running' });
      await bridge.inventory(async () => [owner, peer]);
      await vi.waitFor(() => {
        expect(authority.restarting('peer')).toBe(false);
      });
      await bridge.inventory(async () => [owner, failed]);
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('failed');
      });

      emit('plugin/dev_install_start', { id: 'peer' });
      await bridge.inventory(async () => [owner]);
      expect([authority.standing('peer'), authority.restarting('peer')]).toEqual([
        'starting',
        false,
      ]);
      emit('plugin/dev_install_complete', { id: 'peer' });
      await bridge.inventory(async () => [owner]);
      await vi.waitFor(() => {
        expect(authority.standing('peer')).toBe('off');
      });
    } finally {
      stop();
    }
  });

  it('refuses a row whose extension failed to read with the host’s sentence, publishes nothing for one that has no manifest, and keeps its page', async () => {
    const authority = new ExtensionAuthority();
    const replace = vi.spyOn(authority, 'replaceSources');
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner, peer] = pair();
      const broken = { ...owner, extension: { generation: 'one', error: 'manifest unreadable' } };
      const bare = { ...peer, extension: { generation: 'one' } };
      const both = {
        ...peer,
        id: 'both',
        extension: { ...peer.extension, error: 'manifest unreadable' },
      };
      const rows = await bridge.inventory(async () => [broken, bare, both]);
      expect(describePlugins(rows)).toEqual([{ id: 'owner', generation: 'one', name: 'Owner' }]);
      expect(replace).toHaveBeenCalledWith([
        {
          id: 'owner',
          generation: 'one',
          manifest: '',
          ordinaryReady: false,
          name: 'Owner',
          error: 'manifest unreadable',
        },
        {
          id: 'both',
          generation: 'one',
          manifest: peer.extension.manifest,
          ordinaryReady: false,
          name: 'Owner',
          error: 'manifest unreadable',
        },
      ]);
      expect([...authority.catalogue().refusedSources]).toEqual([
        ['both', 'manifest unreadable'],
        ['owner', 'manifest unreadable'],
      ]);
      expect(authority.declaredPoint('owner/usage')).toBeUndefined();
    } finally {
      stop();
    }
  });

  it('says of a plugin that runs and publishes nothing that there is nothing to wait for, and of one on its way that it is starting', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner, peer] = pair();
      const silent = { ...peer, id: 'silent', extension: { generation: 'one' } };
      const none = { ...peer, id: 'none', extension: undefined };
      const starting = { ...peer, id: 'starting', phase: 'Starting' };
      await bridge.inventory(async () => [owner, silent, none, starting]);
      expect(['silent', 'none', 'starting', 'absent'].map((id) => authority.standing(id))).toEqual([
        undefined,
        undefined,
        'starting',
        'off',
      ]);
    } finally {
      stop();
    }
  });

  it('gives the authority the name and the version a plugin reports, and its id when it reports no name', async () => {
    const authority = new ExtensionAuthority();
    const replace = vi.spyOn(authority, 'replaceSources');
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner, peer] = pair();
      const requires = { connections: [{ plugin: 'owner', resource_types: ['nodes'] }] };
      await bridge.inventory(async () => [
        { ...owner, metadata: { name: 'Owner', version: '1.2.0' } },
        { ...peer, metadata: { name: '', requires } },
      ]);
      expect(replace.mock.calls[0][0].map(({ id, name, version }) => [id, name, version])).toEqual([
        ['owner', 'Owner', '1.2.0'],
        ['peer', 'peer', undefined],
      ]);
      // What a plugin asks other plugins for goes with it: its menu items are held to it.
      expect(replace.mock.calls[0][0].map((source) => source.requires)).toEqual([
        undefined,
        requires,
      ]);
    } finally {
      stop();
    }
  });

  it('tells the authority whether a plugin has a process from what its process says it serves (the top-level `capabilities`, never the manifest list): any capability, none when it says nothing', async () => {
    const authority = new ExtensionAuthority();
    const replace = vi.spyOn(authority, 'replaceSources');
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner, peer] = pair();
      const rows = [
        { ...owner, capabilities: ['resource', 'settings'] },
        { ...peer, id: 'serving', capabilities: ['settings'] },
        { ...peer, id: 'empty', capabilities: [] },
        { ...peer, id: 'null', capabilities: null },
        { ...peer, id: 'silent' },
      ];
      await bridge.inventory(async () => rows);
      expect(replace.mock.calls[0][0].map(({ id, backend }) => [id, backend])).toEqual([
        ['owner', true],
        ['serving', true],
        ['empty', false],
        ['null', undefined],
        ['silent', undefined],
      ]);
    } finally {
      stop();
    }
  });

  it('tells the authority which installed plugins that could publish extensions are not running and why, in the host\u2019s words, and nothing of one that runs, the product\u2019s own or one with no interface', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner] = pair();
      // A plugin that does not run has no detected capabilities (`null`): what says it has an interface is its manifest.
      const idle = (id: string, more: Record<string, unknown>) => ({
        ...owner,
        id,
        extension: undefined,
        hasPage: false,
        capabilities: null,
        metadata: { name: id.toUpperCase(), version: '1.0.0', capabilities: ['ui', 'resource'] },
        ...more,
      });
      await bridge.inventory(async () => [
        {
          ...owner,
          capabilities: ['resource', 'settings'],
          metadata: { name: 'Owner', capabilities: ['ui', 'resource'] },
        },
        idle('off', { enabled: false }),
        idle('old', { incompatible: { sdk: 2 } }),
        idle('failed', { phase: 'Failed' }),
        idle('stopped', { phase: 'Stopped' }),
        idle('nameless', { phase: 'Stopped', metadata: { name: '', capabilities: ['ui'] } }),
        idle('product', { phase: 'Stopped', origin: 'builtin' }),
        idle('backend', {
          phase: 'Stopped',
          metadata: { name: 'BACKEND', version: '1.0.0', capabilities: ['resource'] },
        }),
        idle('unsaid', {
          phase: 'Stopped',
          metadata: { name: 'UNSAID', version: '1.0.0', capabilities: null },
        }),
      ]);
      expect(
        Object.fromEntries(
          authority.catalogue().notRunning.map(({ id, name, sentence }) => [id, [name, sentence]]),
        ),
      ).toEqual({
        off: ['OFF', 'Turned off, so nothing of its extensions is read. Turn it on to read them.'],
        old: ['OLD', 'Incompatible with this version of Omniview, so it does not run.'],
        failed: ['FAILED', 'Failed to start, so nothing of its extensions is read.'],
        stopped: ['STOPPED', 'Not running, so nothing of its extensions is read.'],
        nameless: ['nameless', 'Not running, so nothing of its extensions is read.'],
      });
      await bridge.inventory(async () => [
        {
          ...owner,
          capabilities: ['resource', 'settings'],
          metadata: { name: 'Owner', capabilities: ['ui', 'resource'] },
        },
      ]);
      expect(authority.catalogue().notRunning).toEqual([]);
    } finally {
      stop();
    }
  });

  it('tells the authority which plugins run and are not read when the host was started with every extension off, only of those that could publish extensions, and does not say them as not running', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner] = pair();
      const running = (id: string, more: Record<string, unknown>) => ({
        ...owner,
        id,
        extension: undefined,
        hasPage: false,
        capabilities: ['resource', 'settings'],
        metadata: { name: id.toUpperCase(), version: '1.0.0', capabilities: ['ui', 'resource'] },
        extensionsOff: true,
        ...more,
      });
      await bridge.inventory(async () => [
        running('active', {}),
        running('plain', {
          metadata: { name: 'PLAIN', version: '1.0.0', capabilities: ['resource'] },
        }),
        running('stopped', { phase: 'Stopped' }),
        running('product', { origin: 'builtin' }),
      ]);
      expect(authority.startupOverride()).toBe(true);
      expect(authority.absence('active')).toBe(
        'Started with every extension off for this run, so nothing of its extensions is read.',
      );
      expect(authority.absence('stopped')).toBe(
        'Not running, so nothing of its extensions is read.',
      );
      expect(['plain', 'product'].map((id) => authority.absence(id))).toEqual([
        undefined,
        undefined,
      ]);
      expect(authority.catalogue().notRunning.map(({ id }) => id)).toEqual(['stopped']);
      await bridge.inventory(async () => [{ ...running('active', {}), extensionsOff: false }]);
      expect(authority.absence('active')).toBeUndefined();
    } finally {
      stop();
    }
  });

  it('forgets the plugins it listed as not running or not read when a read of the inventory fails, which leaves the window with no extensions at all', async () => {
    const authority = new ExtensionAuthority();
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const [owner] = pair();
      const plugin = (id: string, more: Record<string, unknown>) => ({
        ...owner,
        id,
        extension: undefined,
        hasPage: false,
        capabilities: ['resource', 'settings'],
        metadata: { name: id, capabilities: ['ui', 'resource'] },
        extensionsOff: false,
        ...more,
      });
      await bridge.inventory(async () => [
        plugin('stopped', { phase: 'Stopped' }),
        plugin('active', { extensionsOff: true }),
      ]);
      expect(
        [authority.absence('stopped'), authority.absence('active')].every(
          (sentence) => sentence !== undefined,
        ),
      ).toBe(true);
      await expect(
        bridge.inventory(async () => {
          throw new Error('the host did not answer');
        }),
      ).rejects.toThrow('the host did not answer');
      expect(authority.catalogue().notRunning).toEqual([]);
      expect([authority.absence('stopped'), authority.absence('active')]).toEqual([
        undefined,
        undefined,
      ]);
    } finally {
      stop();
    }
  });

  it('makes a route-less peer eligible only after its owner page is ready, and never imports the peer', async () => {
    const authority = new ExtensionAuthority();
    const imports: string[] = [];
    const pages = new PluginStore({
      importBundle: async (id) => {
        imports.push(id);
        return { [CONTRIBUTION_EXPORT_V1]: acme() };
      },
      clearBundle: vi.fn(),
      log: vi.fn(),
    });
    const bridge = new ExtensionWindow(authority, pages);
    const stop = bridge.listen({ On: () => vi.fn() }, vi.fn(), (fn) => {
      fn(true);
      return vi.fn();
    });
    try {
      const rows = await bridge.inventory(async () => pair());
      await vi.waitFor(() => {
        expect(authority.declaredPoint('owner/usage')).toBeTruthy();
      });
      expect(authority.point('owner/usage')).toHaveLength(0);
      for (const page of describePlugins(rows)) {
        await pages.load(page);
      }

      expect(imports).toEqual(['owner']);
      await vi.waitFor(() => {
        expect(authority.point('owner/usage')).toHaveLength(1);
      });
    } finally {
      stop();
    }
  });

  it('withdraws every contribution when the events transport is lost, admits no read that finishes while it is down, and admits again from a fresh read on reconnect', async () => {
    const authority = new ExtensionAuthority();
    const replace = vi.spyOn(authority, 'replaceSources');
    const pages = new PluginStore({
      importBundle: async () => ({ [CONTRIBUTION_EXPORT_V1]: acme() }),
      clearBundle: vi.fn(),
      log: vi.fn(),
    });
    const bridge = new ExtensionWindow(authority, pages);
    const refresh = vi.fn();
    let transport!: (connected: boolean) => void;
    const stop = bridge.listen({ On: () => vi.fn() }, refresh, (fn) => {
      transport = fn;
      fn(true);
      return vi.fn();
    });
    const admit = async (generation: string) => {
      for (const page of describePlugins(await bridge.inventory(async () => pair(generation)))) {
        await pages.load(page);
      }

      await vi.waitFor(() => {
        expect(authority.point('owner/usage')).toHaveLength(1);
      });
      return authority.point('owner/usage')[0];
    };

    try {
      const binding = await admit('one');
      const outlet = {
        owner: 'owner',
        point: 'owner/usage',
        placement: 'overview-section' as const,
        visible: true,
        ready: true,
        visit: {},
        subject: 'item',
        scopeKey: 'first',
        context: { used: 1, capacity: 2 },
      };
      const placement = authority.setPlacement({}, outlet)!;
      const demand = authority.beginDemand(placement, binding)!;
      expect(authority.current(demand)).toBe(true);

      const gate = Promise.withResolvers<void>();
      const inFlight = bridge.inventory(async () => {
        await gate.promise;
        return pair();
      }); // A read the socket outlives.
      replace.mockClear();
      transport(false);
      expect(authority.declaredPoint('owner/usage')).toBeUndefined();
      expect(authority.point('owner/usage')).toEqual([]);
      expect(demand.signal.aborted).toBe(true);
      expect(authority.current(demand)).toBe(false);
      expect(authority.beginDemand(placement, binding)).toBeUndefined();
      expect(authority.setPlacement({}, outlet)).toBeUndefined();

      // A read that finishes while the transport is down still lists the plugins, and neither it nor one started while down reaches the authority.
      gate.resolve();
      await expect(inFlight).resolves.toHaveLength(2);
      await expect(bridge.inventory(async () => pair())).resolves.toHaveLength(2);
      expect(replace).not.toHaveBeenCalled();

      refresh.mockClear();
      transport(true);
      await vi.waitFor(() => {
        expect(refresh).toHaveBeenCalledOnce();
      });
      const again = await admit('two');
      expect(again).not.toBe(binding);
      expect(again.ownerGeneration).toBe('two');
      expect(authority.beginDemand(placement, again)).toBeUndefined(); // The closed placement never revives.
      expect(authority.current(demand)).toBe(false);
    } finally {
      stop();
    }
  });

  it('shares discovery with pages, never loads a route-less owner, and fences inventory spanning an unload', async () => {
    const authority = new ExtensionAuthority();
    const replace = vi.spyOn(authority, 'replaceSources');
    const bridge = new ExtensionWindow(authority, new PluginStore());
    const handlers = new Map<string, Parameters<EventSource['On']>[1]>();
    const stop = bridge.listen(
      {
        On: (name, cb) => {
          handlers.set(name, cb);
          return () => {
            handlers.delete(name);
          };
        },
      },
      vi.fn(),
      (notify) => {
        notify(true);
        return vi.fn();
      },
    );
    try {
      expect(describePlugins(await bridge.inventory(async () => [source]))).toEqual([]);
      await vi.waitFor(() => {
        expect(authority.declaredPoint('owner/usage')).toBeTruthy();
      });
      const pending = Promise.withResolvers<Array<typeof source>>();
      const read = bridge.inventory(async () => pending.promise);
      handlers.get('plugin/unloaded')?.({ data: { pluginID: 'owner', cause: 'crashed' } });
      expect(authority.declaredPoint('owner/usage')).toBeFalsy();
      pending.resolve([source]);
      await expect(read).rejects.toThrow('Plugin inventory changed during read');
      expect(replace).toHaveBeenCalledTimes(1); // Only the first read reached the authority; the fenced one never did.
    } finally {
      stop();
    }

    expect(handlers.size).toBe(0);
  });
});
