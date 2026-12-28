import { describe, expect, it } from 'vitest';
import {
  CONTEXT_LIMITS,
  connectionGroup,
  NO_CONTEXT,
  normaliseContext,
  sameContext,
} from './context';
import { faceOf, savedFace } from './face';
import { restoreTabs } from './persist';
import { boot, doneId, stackPage, tabOf } from './testing';
import type { Route, TabContext } from './types';

// Where a tab belongs: data from a plugin host's description or from a saved session, so it is bounded, one line each, closed and frozen. A member that is not valid costs the context that member and no more. What the model
// decides by it (the connection a tab is of, the short label) is held here too, and that it travels with the tab: saved, restored, adopted by another window and described again.

const keyOf = (value: unknown): string => (typeof value === 'string' ? value : '');
const ROUTE: Route = { plugin: 'acme', contribution: 'item', params: { name: 'worker' } };
const FULL: TabContext = {
  plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'orange' } },
  connection: { id: 'north-57a082bd74', name: 'north', visual: 'conn:acme/north-57a082bd74' },
  resource: { kind: 'Worker', name: 'orders-api' },
};

describe('normaliseContext', () => {
  it('keeps the three members it knows, trimmed, frozen and in one order, and nothing else', () => {
    const context = normaliseContext({
      resource: { name: ' orders-api ', kind: ' Worker ', extra: 1 },
      extra: 'leaks',
      connection: { visual: 'conn:acme/n', name: ' north ', id: ' n ' },
      plugin: { icon: { tone: 'blue', glyph: ' box ' }, name: ' Acme ', id: ' acme ' },
    });
    expect(context).toEqual({
      plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'blue' } },
      connection: { id: 'n', name: 'north', visual: 'conn:acme/n' },
      resource: { kind: 'Worker', name: 'orders-api' },
    });
    expect(Object.keys(context ?? {})).toEqual(['plugin', 'connection', 'resource']);
    expect(Object.keys(context?.plugin ?? {})).toEqual(['id', 'name', 'icon']);
    expect(
      Object.isFrozen(context) &&
        Object.isFrozen(context?.plugin) &&
        Object.isFrozen(context?.plugin?.icon) &&
        Object.isFrozen(context?.connection) &&
        Object.isFrozen(context?.resource),
    ).toBe(true);
  });

  it('is nothing for what is not an object and for a context that holds nothing', () => {
    for (const input of [
      undefined,
      null,
      'acme',
      4,
      [FULL],
      {},
      { plugin: 'acme' },
      { plugin: { name: 'Acme' } },
      { connection: { name: 'north' } },
      { resource: { kind: ' ', name: 3 } },
    ]) {
      expect(normaliseContext(input)).toBeUndefined();
    }
  });

  it('needs an id for a plugin and a connection, and a kind or a name for a resource', () => {
    expect(normaliseContext({ plugin: { id: 'acme' } })).toEqual({
      plugin: { id: 'acme', name: '' },
    });
    expect(normaliseContext({ connection: { id: 'n' } })).toEqual({
      connection: { id: 'n', name: '' },
    });
    expect(normaliseContext({ resource: { kind: 'Worker' } })).toEqual({
      resource: { kind: 'Worker', name: '' },
    });
    expect(normaliseContext({ resource: { name: 'orders-api' } })).toEqual({
      resource: { kind: '', name: 'orders-api' },
    });
  });

  it('drops a member that is not valid and keeps the others', () => {
    expect(
      normaliseContext({
        plugin: { id: 'a\nb', name: 'Acme' },
        connection: { id: 'n', name: 'north' },
      }),
    ).toEqual({ connection: { id: 'n', name: 'north' } });
    expect(
      normaliseContext({ plugin: { id: 'acme', icon: { glyph: 'a\nb', tone: 'blue' } } }),
    ).toEqual({ plugin: { id: 'acme', name: '' } });
    expect(
      normaliseContext({ plugin: { id: 'acme', icon: { glyph: 'box', tone: 'mauve' } } }),
    ).toEqual({ plugin: { id: 'acme', name: '', icon: { glyph: 'box' } } });
    expect(
      normaliseContext({ plugin: { id: 'acme', icon: { glyph: 'box', brand: 'postgresql' } } }),
    ).toEqual({ plugin: { id: 'acme', name: '', icon: { glyph: 'box', brand: 'postgresql' } } });
    expect(normaliseContext({ plugin: { id: 'acme', icon: { glyph: 'box', brand: 7 } } })).toEqual({
      plugin: { id: 'acme', name: '', icon: { glyph: 'box' } },
    });
    expect(
      normaliseContext({ connection: { id: 'n', name: 'no\u0000rth', visual: 'conn:a\nb' } }),
    ).toEqual({ connection: { id: 'n', name: '' } });
    expect(normaliseContext({ connection: { id: 'n', visual: 7 } })).toEqual({
      connection: { id: 'n', name: '' },
    });
  });

  it('cuts a name at its bound with an ellipsis, and drops an id that is over its own', () => {
    const name = normaliseContext({
      resource: { kind: 'k'.repeat(300), name: 'n'.repeat(CONTEXT_LIMITS.name) },
    })?.resource;
    expect(name?.name).toBe('n'.repeat(CONTEXT_LIMITS.name));
    expect(name?.kind).toHaveLength(CONTEXT_LIMITS.name);
    expect(name?.kind.endsWith('…')).toBe(true);
    // An id is held to 2 KiB of UTF-8, not 2,048 characters: wide characters are over it with far fewer.
    expect(
      normaliseContext({ connection: { id: 'x'.repeat(CONTEXT_LIMITS.id) } })?.connection?.id,
    ).toHaveLength(CONTEXT_LIMITS.id);
    expect(
      normaliseContext({ connection: { id: 'x'.repeat(CONTEXT_LIMITS.id + 1) } }),
    ).toBeUndefined();
    expect(
      normaliseContext({ connection: { id: '日'.repeat(682) } })?.connection?.id,
    ).toBeDefined();
    expect(normaliseContext({ connection: { id: '日'.repeat(683) } })).toBeUndefined();
  });

  it('is plain JSON: it survives a round trip through text unchanged, which is how a saved tab and a tab moved to another window carry it', () => {
    const context = normaliseContext(FULL);
    expect(normaliseContext(JSON.parse(JSON.stringify(context)))).toEqual(context);
    expect(JSON.parse(JSON.stringify(context))).toEqual(FULL);
  });
});

describe('sameContext', () => {
  it('compares by member, so a face described again with the same context is the face it was', () => {
    expect(sameContext(normaliseContext(FULL), normaliseContext(FULL))).toBe(true);
    expect(sameContext(undefined, undefined)).toBe(true);
    expect(sameContext(NO_CONTEXT, undefined)).toBe(true);
  });

  it('tells a changed member from an unchanged one, whichever it is', () => {
    const changes: TabContext[] = [
      { ...FULL, plugin: { id: 'other', name: 'Acme' } },
      { ...FULL, plugin: { id: 'acme', name: 'Other' } },
      { ...FULL, plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'server', tone: 'orange' } } },
      { ...FULL, plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'teal' } } },
      {
        ...FULL,
        plugin: {
          id: 'acme',
          name: 'Acme',
          icon: { glyph: 'box', tone: 'orange', brand: 'postgresql' },
        },
      },
      { ...FULL, connection: { id: 'south', name: 'north', visual: 'conn:acme/north-57a082bd74' } },
      {
        ...FULL,
        connection: {
          id: 'north-57a082bd74',
          name: 'renamed',
          visual: 'conn:acme/north-57a082bd74',
        },
      },
      { ...FULL, connection: { id: 'north-57a082bd74', name: 'north' } },
      { ...FULL, resource: { kind: 'Other', name: 'orders-api' } },
      { ...FULL, resource: { kind: 'Worker', name: 'other' } },
      { plugin: FULL.plugin },
    ];
    for (const other of changes) {
      expect(sameContext(FULL, other)).toBe(false);
    }
  });
});

describe('connectionGroup', () => {
  it('is the same for the tabs of one connection of one plugin, and none for a tab read in no connection', () => {
    expect(connectionGroup(FULL)).toBe(
      connectionGroup({
        plugin: FULL.plugin,
        connection: { id: 'north-57a082bd74', name: 'renamed' },
      }),
    );
    expect(connectionGroup({ plugin: FULL.plugin })).toBeUndefined();
    expect(connectionGroup({ connection: FULL.connection })).toBeUndefined();
    expect(connectionGroup(NO_CONTEXT)).toBeUndefined();
  });

  it('keeps one key of two plugins apart, and holds nothing of a window', () => {
    const a = connectionGroup({
      plugin: { id: 'acme', name: '' },
      connection: { id: 'n', name: '' },
    });
    const b = connectionGroup({
      plugin: { id: 'beta', name: '' },
      connection: { id: 'n', name: '' },
    });
    expect(a).not.toBe(b);
    // The pairs ["a","bc"] and ["ab","c"] are not one group, as a join with no separator would make them.
    expect(
      connectionGroup({ plugin: { id: 'a', name: '' }, connection: { id: 'bc', name: '' } }),
    ).not.toBe(
      connectionGroup({ plugin: { id: 'ab', name: '' }, connection: { id: 'c', name: '' } }),
    );
    expect(JSON.parse(a ?? '')).toEqual(['acme', 'n']);
  });
});

describe('a face with a mark', () => {
  it('takes it for an extension view, which the host describes, and for no page, which a plugin does', () => {
    const description = {
      title: 'worker',
      mark: { image: '/_/plugins/peer/icon?v=1' },
      note: 'From peer',
    };
    expect(
      faceOf(
        { kind: 'extension-view', plugin: 'acme', point: 'tools', offer: 'peer/manager' },
        description,
      ),
    ).toMatchObject({ mark: description.mark, note: 'From peer' });
    expect(faceOf(ROUTE, description)).not.toHaveProperty('mark');
    expect(faceOf(ROUTE, description)).not.toHaveProperty('note');
  });
});

describe('a face with a context', () => {
  it('carries what the host said the page belongs to, and none when it said nothing or said it badly', () => {
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box', context: FULL }).context).toEqual(FULL);
    expect(faceOf(ROUTE, { title: 'worker', icon: 'box' })).not.toHaveProperty('context');
    const hostile: unknown = { plugin: 3, connection: 'north' };
    expect(
      faceOf(ROUTE, { title: 'worker', icon: 'box', context: hostile as TabContext }),
    ).not.toHaveProperty('context');
  });

  it('is read back from a saved face, member by member, and a face saved before there was one reads back with none', () => {
    const saved: unknown = JSON.parse(
      JSON.stringify(faceOf(ROUTE, { title: 'worker', icon: 'box', context: FULL })),
    );
    expect(savedFace(saved, ROUTE).context).toEqual(FULL);
    const older: unknown = {
      title: 'worker',
      icon: 'box',
      path: [],
      facets: [],
      pluginName: '',
      singleton: false,
      identity: 'key',
    };
    expect(savedFace(older, ROUTE)).not.toHaveProperty('context');
  });
});

describe('the short label', () => {
  it('is the name of the resource the page is about, without its kind, and the title when the host names no resource', () => {
    const h = boot({ home: false });
    const service = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }));
    const list = h.open(stackPage('services', { connection: 'north' }), { how: 'new' });
    const { selectors } = h.store;
    expect(selectors.identity(h.state(), service)).toMatchObject({
      title: 'orders-api · Service',
      shortTitle: 'orders-api',
      label: 'orders-api · Service',
    });
    expect(selectors.identity(h.state(), list)).toMatchObject({
      title: 'Services',
      shortTitle: 'Services',
    });
  });
});

describe('every tab of a strip', () => {
  it('has a context object, and the one the host described it with when it said one', () => {
    const h = boot();
    const service = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }), {
      how: 'new',
    });
    h.open({ route: { plugin: 'cloud', contribution: 'instances' } }, { how: 'new' });
    for (const item of h.store.selectors.strip(h.state())) {
      expect(typeof item.context).toBe('object');
    }

    const item = h.store.selectors.stripItem(h.state(), service);
    expect(item?.context).toEqual({
      plugin: { id: 'stack', name: 'Stack', icon: { glyph: 'layers', tone: 'blue' } },
      connection: { id: 'north', name: 'north (north)', visual: 'conn:stack/north' },
      resource: { kind: 'Service', name: 'orders-api' },
    });
    // A page of the host's own, which the host says nothing of, and a page of a plugin that says none, share the one empty object.
    const empty = h.store.selectors
      .strip(h.state())
      .filter((one) => one.id !== service)
      .map((one) => one.context);
    expect(empty.length).toBeGreaterThan(1);
    expect(new Set(empty).size).toBe(1);
    expect(empty[0]).toBe(NO_CONTEXT);
  });

  it('keeps the strip item the same object while its context says the same, however many times the page is described again', () => {
    const h = boot({ home: false });
    const service = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }));
    h.open(stackPage('services', { connection: 'north' }), { how: 'new' });
    const before = h.store.selectors.stripItem(h.state(), service);
    h.world.changed();
    h.world.changed();
    expect(h.store.selectors.stripItem(h.state(), service)).toBe(before);
  });

  it('renders again the tab whose context changed, and no other: a connection renamed is a new context for its own tabs only', () => {
    const h = boot({ home: false });
    const names: Record<string, string> = { north: 'north', south: 'south' };
    h.world.install({
      id: 'stack',
      name: 'Stack',
      describe: (route) => ({
        title: 'orders-api · Service',
        icon: 'box',
        pluginName: 'Stack',
        path: ['Stack', 'Services'],
        context: {
          plugin: { id: 'stack', name: 'Stack' },
          connection: {
            id: keyOf(route.params.connection),
            name: names[keyOf(route.params.connection)] ?? '',
          },
        },
      }),
    });
    const mine = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }));
    const other = h.open(stackPage('service', { connection: 'south', name: 'billing' }), {
      how: 'new',
    });
    const before = [
      h.store.selectors.stripItem(h.state(), mine),
      h.store.selectors.stripItem(h.state(), other),
    ];
    names.north = 'renamed';
    h.world.changed();
    const after = [
      h.store.selectors.stripItem(h.state(), mine),
      h.store.selectors.stripItem(h.state(), other),
    ];
    expect(after[0]).not.toBe(before[0]);
    expect(after[0]?.context.connection?.name).toBe('renamed');
    expect(after[1]).toBe(before[1]);
  });
});

describe('a tab with a context, saved and moved', () => {
  it('is saved with it and comes back with it, before its plugin has said anything', () => {
    const h = boot({ home: false });
    const service = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }));
    const saved: unknown = JSON.parse(JSON.stringify(h.store.serialise()));
    // A window that starts again with the plugin not loaded: the plugin says nothing, so the tab keeps the face it was saved with.
    const world = boot({ home: false });
    world.world.uninstall('stack');
    const restored = restoreTabs(saved, { contributions: world.world.contributions });
    expect(restored.ok).toBe(true);
    if (restored.ok) {
      expect(restored.state.tabs[service]?.face.context).toEqual(tabOf(h, service).face.context);
    }
  });

  it('is taken by another window with the tab, which then describes it again from what it knows', () => {
    const h = boot({ home: false });
    const service = h.open(stackPage('service', { connection: 'north', name: 'orders-api' }));
    const sent: unknown = JSON.parse(
      JSON.stringify(h.store.serialise().tabs.find((tab) => tab.id === service)),
    );
    const other = boot({ home: false });
    other.world.uninstall('stack');
    const adopted = doneId(other.store.adopt(sent));
    // The other window has no plugin to ask: the tab arrives with the context it left with.
    expect(other.store.selectors.stripItem(other.state(), adopted)?.context).toEqual(
      tabOf(h, service).face.context,
    );
  });
});
