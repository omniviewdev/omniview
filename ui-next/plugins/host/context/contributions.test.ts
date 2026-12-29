import { describe, expect, it, vi } from 'vitest';
import { createTabsStore, type Description, type Route } from '../../../shell';
import { connectionArea, UNKNOWN_AREA } from '../../../shell/core/tabs';
import type { CustomPageV1, FrameV1, OverviewPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { unloadedFailure } from '../../loader/failure';
import { admitOrThrow } from '../../contract/admit';
import { acme } from '../../testing';
import { ConnectionNames, connectionNameOf } from '../../../shell/connections/connectionName';
import {
  askedPage,
  createContributions,
  describeDetail,
  inOnlyConnection,
  readsNoConnection,
  routeKey,
  samePage,
  type PluginChoice,
} from './contributions';
import { HOME_PAGE } from '../../../shell/hostPages';
import { type PluginSource } from '../../loader/pluginSource';
import { connection, connectionStore } from '../home/homeTesting';
import { HOME_ROUTE, registerHostPage } from '../../../shell/hostPages';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import type { PluginEntry } from '../../loader/pluginStore';
import { Published } from './published';

// What the tab model asks the host, answered from fake entries: no React, no plugin code runs.

/** A description without its context: what these tests compare whole is the page's face, and the context has tests of its own. */
const plain = (description: Description | undefined): Description | undefined =>
  description === undefined ? undefined : { ...description, context: undefined };

const ready = (
  id = 'acme',
  name = 'Acme plugin',
  patch: Parameters<typeof acme>[0] = {},
): PluginEntry => ({ id, name, phase: 'ready', contribution: acme(patch) });
const loading = (id = 'slow', name = 'Slow plugin'): PluginEntry => ({
  id,
  name,
  phase: 'loading',
});
const failed = (id = 'broken', name = 'Broken plugin'): PluginEntry => ({
  id,
  name,
  phase: 'failed',
  failure: { kind: 'missing', message: "The plugin's interface could not be read." },
});
const gone = (cause: 'crashed' | 'reloaded', id = 'gone', name = 'Gone plugin'): PluginEntry => ({
  id,
  name,
  phase: 'failed',
  failure: unloadedFailure(cause),
});

const route = (plugin: string, contribution: string, params: Route['params'] = {}): Route => ({
  plugin,
  contribution,
  params,
});
const from = (plugin: string, params: Route['params'] = {}) => ({
  from: route(plugin, 'widgets', params),
  source: 'test',
});
const nowhere = { from: undefined, source: 'test' };

describe('where a published frame says a part of its path leads', () => {
  it('is read of a schema page of the host alone: a page of a plugin cannot turn its path into a link', () => {
    const { contributions, frames } = world([ready()]);
    const list = route('other', 'theirs', { connection: 'north' });
    const own = route('acme', 'widgets', { connection: 'north' });
    const schema = route('acme', 'omniview.schema-object', {
      connection: 'north',
      type: 'cogs',
      id: 'one',
    });
    for (const at of [own, schema]) {
      frames.publish(routeKey(at), {
        tab: { title: 'One', icon: 'box' },
        path: ['Acme', 'Cogs', 'one'],
        list,
      } as FrameV1);
    }

    expect(contributions.describe(own)?.path).toEqual(['Acme', 'Cogs', 'one']);
    expect(contributions.describe(schema)?.path).toEqual([
      'Acme',
      { label: 'Cogs', route: list },
      'one',
    ]);
  });
});

/** Fake entries the test changes with `set`, which tells whoever listens. */
function world(initial: readonly PluginEntry[]) {
  let entries = initial;
  const listeners = new Set<() => void>();
  const plugins: PluginSource = {
    getSnapshot: () => entries,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const frames = new Published<FrameV1>();
  const names = new ConnectionNames();
  const contributions = createContributions({ plugins, frames, names });
  return {
    names,
    contributions,
    frames,
    listeners,
    set: (next: readonly PluginEntry[]) => {
      entries = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

describe('describe', () => {
  it('says nothing about a plugin the host does not have', () => {
    expect(world([ready()]).contributions.describe(route('nobody', 'widgets'))).toBeUndefined();
  });

  it("names a ready plugin's page from its definition, its glyph from the sidebar entry, and its path from the plugin and the title", () => {
    const { contributions } = world([ready()]);

    expect(plain(contributions.describe(route('acme', 'gadgets')))).toEqual({
      title: 'Gadgets',
      icon: 'box',
      pluginName: 'Acme',
      path: ['Acme', 'Gadgets'],
      scope: undefined,
      facets: [],
    });
  });

  it("says where a page belongs, as the host's registration holds it: the plugin and its icon, the connection by its NAME with its key and its visual, and no resource for a page that is about none", () => {
    const { contributions, names } = world([ready()]);
    const at = route('acme', 'gadgets', { connection: 'north-0123456789' });
    names.give('acme', 'north-0123456789', 'north');

    const { context } = contributions.describe(at) ?? {};
    expect(context?.plugin).toMatchObject({
      id: 'acme',
      name: 'Acme',
      icon: { glyph: expect.any(String) },
    });
    expect(context?.connection).toEqual({
      id: 'north-0123456789',
      name: 'north',
      visual: 'conn:acme/north-0123456789',
    });
    expect(context).not.toHaveProperty('resource');
    // A page read in no connection says none, and a plugin that is loading says its id and its name and no icon.
    expect(contributions.describe(route('acme', 'gadgets'))?.context).not.toHaveProperty(
      'connection',
    );
    const stand = world([loading()]).contributions.describe(
      route('slow', 'widgets', { connection: 'k' }),
    );
    expect(stand?.context).toEqual({
      plugin: { id: 'slow', name: 'Slow plugin' },
      connection: { id: 'k', name: '', visual: 'conn:slow/k' },
    });
  });

  it("puts a renamed connection in the context of its tab with no reload: the host's list is the name", () => {
    const { contributions, names } = world([ready()]);
    const at = route('acme', 'gadgets', { connection: 'north-0123456789' });
    names.give('acme', 'north-0123456789', 'north');
    expect(contributions.describe(at)?.context?.connection?.name).toBe('north');
    names.give('acme', 'north-0123456789', 'north (renamed)');
    expect(contributions.describe(at)?.context?.connection?.name).toBe('north (renamed)');
  });

  it("reads the scope from the connection the route names, by the name its page said: the key is the scope's id and is never drawn", () => {
    const { contributions, frames } = world([ready()]);
    const at = route('acme', 'widgets', { connection: 'north-0123456789' });
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
    });

    const description = contributions.describe(at);
    expect(description?.scope).toEqual({ id: 'north-0123456789', label: 'north' });
    expect(description?.facets).toEqual(['north']);
    expect(description?.path).toEqual(['Acme', 'north', 'Widgets']);
  });

  it('says no connection when no name is known, and never the key: a scope with an empty label and no crumb and no facet that is the key', () => {
    const description = world([ready()]).contributions.describe(
      route('acme', 'widgets', { connection: 'north-0123456789' }),
    );

    expect(description?.scope).toEqual({ id: 'north-0123456789', label: '' });
    expect(description?.facets).toEqual([]);
    expect(description?.path).toEqual(['Acme', 'Widgets']);
  });

  it('takes the name from the face a page marked as the connection, whatever it is labelled, and from the face labelled Connection of a plugin written before the marker', () => {
    const { contributions, frames } = world([ready()]);
    const marked = route('acme', 'widgets', { connection: 'a-0123456789' });
    const labelled = route('acme', 'gadgets', { connection: 'b-0123456789' });
    frames.publish(routeKey(marked), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Widgets'],
      scope: [
        { label: 'Zone', icon: 'server', text: 'all' },
        { label: 'Cluster', icon: 'server', text: 'alpha', role: 'connection' },
      ],
    });
    frames.publish(routeKey(labelled), {
      tab: { title: 'Gadgets', icon: 'box' },
      path: ['Gadgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'beta' }],
    });

    expect(contributions.describe(marked)?.scope).toEqual({ id: 'a-0123456789', label: 'alpha' });
    expect(contributions.describe(labelled)?.scope).toEqual({ id: 'b-0123456789', label: 'beta' });
  });

  it("takes the name the window learned for the connection when the route's own page has published nothing: a page of the same connection that was never drawn", () => {
    const { contributions, names } = world([ready()]);
    names.learn('acme', 'north-0123456789', 'north');

    expect(
      contributions.describe(route('acme', 'gadgets', { connection: 'north-0123456789' })),
    ).toMatchObject({
      scope: { id: 'north-0123456789', label: 'north' },
      path: ['Acme', 'north', 'Gadgets'],
      facets: ['north'],
    });
    expect(
      contributions.describe(route('acme', 'gadgets', { connection: 'other-0123456789' }))?.scope
        ?.label,
    ).toBe('');
  });

  it("says the name the host's list gives the connection in its tab, over the one a page said and the one the window learned, and keeps it when the list drops the connection, whatever the page on screen says of it", () => {
    const { contributions, frames, names } = world([ready()]);
    const key = 'north-0123456789';
    const never = route('acme', 'gadgets', { connection: key });
    const drawn = route('acme', 'widgets', { connection: key });
    const sourceSays = {
      tab: { title: 'Widgets', icon: 'box' as const },
      path: ['Acme', 'north', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server' as const, text: 'north' }],
    };
    frames.publish(routeKey(drawn), sourceSays);
    names.learn('acme', key, 'north');
    expect(contributions.describe(never)?.scope?.label).toBe('north');

    const store = connectionStore([connection('acme', key, 'North prod')]);
    names.follow(store);

    expect(contributions.describe(never)).toMatchObject({
      scope: { id: key, label: 'North prod' },
      path: ['Acme', 'North prod', 'Gadgets'],
      facets: ['North prod'],
    });
    expect(contributions.describe(drawn)?.scope).toEqual({ id: key, label: 'North prod' });
    expect(
      contributions.describe(route('acme', 'gadgets', { connection: 'other-0123456789' }))?.scope
        ?.label,
    ).toBe('');

    store.set({ connections: [] });
    frames.publish(routeKey(drawn), { ...sourceSays, tab: { title: 'Widgets', icon: 'server' } });
    expect(contributions.describe(never)?.scope?.label).toBe('North prod');
    expect(contributions.describe(drawn)?.scope).toEqual({ id: key, label: 'North prod' });
  });

  it('keeps the name a saved face held while the list has not read the connection, whatever the page on screen says: a restart before the list arrives', () => {
    const { contributions, frames, names } = world([ready()]);
    const key = 'north-0123456789';
    const drawn = route('acme', 'widgets', { connection: key });
    const saved = {
      title: 'Widgets',
      icon: 'box',
      scope: { id: key, label: 'North prod' },
      path: [{ label: 'Acme' }, { label: 'North prod' }, { label: 'Widgets' }],
      facets: ['North prod'],
      pluginName: 'Acme',
      singleton: false,
      identity: 'key' as const,
    };
    contributions.restoreFace?.(saved, drawn);
    frames.publish(routeKey(drawn), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
    });

    expect(contributions.describe(drawn)?.scope).toEqual({ id: key, label: 'North prod' });

    names.follow(connectionStore([connection('acme', key, 'North prod now')]));
    expect(contributions.describe(drawn)?.scope).toEqual({ id: key, label: 'North prod now' });
  });

  it("says the name the page's lane gives of a connection the host gave no name: the placeholder it is listed by is no name", () => {
    const { contributions, frames, names } = world([ready()]);
    const key = 'north-0123456789';
    const at = route('acme', 'widgets', { connection: key });
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
    });
    names.follow(
      connectionStore([{ ...connection('acme', key, 'Unnamed connection'), unnamed: true }]),
    );

    expect(contributions.describe(at)?.scope).toEqual({ id: key, label: 'north' });
  });

  it("keeps the name the host gave when the page's lane says it has none and the list drops the connection: a lane that says none puts out only a name that was learned", () => {
    const { contributions, frames, names } = world([ready()]);
    const key = 'north-0123456789';
    const at = route('acme', 'widgets', { connection: key });
    names.learn('acme', key, 'north');
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'Widgets'],
      scope: [{ label: 'Cluster', icon: 'server', text: ' ', role: 'connection' }],
    });
    expect(contributions.describe(at)?.scope).toEqual({ id: key, label: '' });

    const store = connectionStore([connection('acme', key, 'North prod')]);
    names.follow(store);
    expect(contributions.describe(at)?.scope).toEqual({ id: key, label: 'North prod' });

    store.set({ connections: [] });
    expect(contributions.describe(at)?.scope).toEqual({ id: key, label: 'North prod' });
  });

  it("says the name the host gives in the path a page published where the page named the connection as its lane does, and leaves a crumb of the plugin's own as it is", () => {
    const { contributions, frames, names } = world([ready()]);
    const key = 'north-0123456789';
    const at = route('acme', 'widgets', { connection: key });
    const lane = [{ label: 'Connection', icon: 'server' as const, text: 'north' }];
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north', 'Gadgets', 'north'],
      scope: lane,
    });
    names.follow(connectionStore([connection('acme', key, 'North prod')]));

    expect(contributions.describe(at)).toMatchObject({
      scope: { id: key, label: 'North prod' },
      path: ['Acme', 'North prod', 'Gadgets', 'north'],
    });

    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'Clusters', 'north'],
      scope: lane,
    });
    expect(contributions.describe(at)?.path).toEqual(['Acme', 'Clusters', 'north']);
  });

  it('puts the name where a path a page published has the key as a crumb, and leaves the crumb out when no name is known', () => {
    const { contributions, frames } = world([ready()]);
    const at = route('acme', 'widgets', { connection: 'north-0123456789' });
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north-0123456789', 'Widgets'],
    });
    expect(contributions.describe(at)?.path).toEqual(['Acme', 'Widgets']);

    frames.publish(routeKey(at), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'north-0123456789', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
    });
    expect(contributions.describe(at)?.path).toEqual(['Acme', 'north', 'Widgets']);
  });

  it('describes a page the plugin does not have as its home', () => {
    expect(world([ready()]).contributions.describe(route('acme', 'nothing'))?.title).toBe(
      'Widgets',
    );
    expect(world([ready()]).contributions.describe(route('acme', HOME_PAGE))?.title).toBe(
      'Widgets',
    );
  });

  it('takes the title, glyph and path a mounted page published over its own definition', () => {
    const { contributions, frames } = world([ready()]);
    const at = route('acme', 'widgets', { connection: 'north' });
    frames.publish(routeKey(at), {
      tab: { title: 'Widgets · north', icon: 'server' },
      path: ['Acme', 'north', 'Widgets'],
      scope: [{ label: 'Connection', icon: 'server', text: 'north' }],
    });

    expect(contributions.describe(at)).toMatchObject({
      title: 'Widgets · north',
      icon: 'server',
      path: ['Acme', 'north', 'Widgets'],
    });
    // Another route has published nothing.
    expect(contributions.describe(route('acme', 'widgets'))?.title).toBe('Widgets');
  });

  it('names a plugin that is loading by its name, with the generic glyph, as a stand-in: a tab that already has a face keeps it (S3a: a tab restored from a session)', () => {
    expect(world([loading()]).contributions.describe(route('slow', HOME_PAGE))).toMatchObject({
      title: 'Slow plugin',
      icon: 'box',
      pluginName: 'Slow plugin',
      path: ['Slow plugin'],
      provisional: true,
    });
  });

  it('names a plugin that failed by its name, with the error glyph, and means it: the tab says what happened', () => {
    const description = world([failed()]).contributions.describe(route('broken', HOME_PAGE));

    expect(description).toMatchObject({
      title: 'Broken plugin',
      icon: 'status-error',
      path: ['Broken plugin'],
    });
    expect(description).not.toHaveProperty('provisional');
  });

  it('names a plugin whose process crashed with the error glyph, and one that is reloading with the generic glyph: nothing failed in the second', () => {
    const { contributions } = world([
      gone('crashed', 'crashed', 'Crashed plugin'),
      gone('reloaded', 'reloading', 'Reloading plugin'),
    ]);

    expect(contributions.describe(route('crashed', HOME_PAGE))).toMatchObject({
      title: 'Crashed plugin',
      icon: 'status-error',
      path: ['Crashed plugin'],
    });
    expect(contributions.describe(route('reloading', HOME_PAGE))).toMatchObject({
      title: 'Reloading plugin',
      icon: 'box',
      path: ['Reloading plugin'],
    });
    expect(contributions.describe(route('crashed', HOME_PAGE))).not.toHaveProperty('provisional');
  });

  it('keeps the connection of a plugin that is not ready by its name when one is known, so its tab is told from a twin, and by nothing when none is: never by the key', () => {
    const { contributions, names } = world([loading()]);
    expect(
      contributions.describe(route('slow', HOME_PAGE, { connection: 'north-0123456789' })),
    ).toMatchObject({ scope: { id: 'north-0123456789', label: '' }, facets: [] });

    names.learn('slow', 'north-0123456789', 'north');
    expect(
      contributions.describe(route('slow', HOME_PAGE, { connection: 'north-0123456789' })),
    ).toMatchObject({ scope: { id: 'north-0123456789', label: 'north' }, facets: ['north'] });
  });

  it('describes a detail page by the name of its connection in its path and its facets, and by none without one: the key is only in the route a crumb opens', () => {
    const definition = {
      kind: 'Sprocket',
      tile: { icon: 'box' as const },
      identity: { name: 'name', facets: ['bay'] },
      list: { page: 'widgets', label: 'Widgets' },
      tabs: [{ id: 'overview', label: 'Overview' }],
    };
    const at = route('acme', 'sprocket', {
      name: 'a',
      bay: 'east',
      connection: 'north-0123456789',
    });
    const labels = (description: ReturnType<typeof describeDetail>): string[] =>
      (description.path ?? []).map((crumb) => (typeof crumb === 'string' ? crumb : crumb.label));
    const named = describeDetail('Acme', at, definition, 'north');
    const unnamed = describeDetail('Acme', at, definition, undefined);

    expect(labels(named)).toEqual(['Acme', 'north', 'Widgets', 'a']);
    expect(named.facets).toEqual(['east', 'north']);
    expect(named.scope).toEqual({ id: 'north-0123456789', label: 'north' });
    expect(labels(unnamed)).toEqual(['Acme', 'Widgets', 'a']);
    expect(unnamed.facets).toEqual(['east']);
    expect(unnamed.scope).toEqual({ id: 'north-0123456789', label: '' });
  });

  it('takes the key out of a face a saved tab comes back with, and teaches the window the name a saved face holds', () => {
    const { contributions, names } = world([loading()]);
    const at = route('slow', HOME_PAGE, { connection: 'north-0123456789' });
    const saved = {
      title: 'Slow plugin',
      icon: 'box',
      scope: { id: 'north-0123456789', label: 'north-0123456789' },
      path: [{ label: 'Slow plugin' }, { label: 'north-0123456789' }],
      facets: ['north-0123456789'],
      pluginName: 'Slow plugin',
      singleton: false,
      identity: 'key' as const,
    };

    const restored = contributions.restoreFace?.(saved, at);
    expect(restored?.scope).toEqual({ id: 'north-0123456789', label: '' });
    expect(restored?.facets).toEqual([]);

    const named = contributions.restoreFace?.(
      { ...saved, scope: { id: 'north-0123456789', label: 'north' } },
      at,
    );
    expect(named?.scope).toEqual({ id: 'north-0123456789', label: 'north' });
    expect(names.get('slow', 'north-0123456789')).toBe('north');
  });
});

// The face of an overview page's tab (HM3): the page of a scope is named by its definition, the connection's NAME and the plugin, and nothing else, so it is the same before the page's hook has run (a tab restored in the
// background, never drawn) and after it (the frame the page published): the title is the page's, the glyph the sidebar entry's that opens it (else the tile's), the path the plugin and the connection.
describe('describe: an overview page', () => {
  const overview: OverviewPageV1 = {
    kind: 'overview',
    definition: {
      title: 'Overview',
      tile: { icon: 'server' },
      tabs: [{ id: 'overview', label: 'Overview' }],
    },
    usePage: () => ({
      source: {
        state: { kind: 'loading' },
        view: undefined,
        refreshing: false,
        refresh: async () => undefined,
      },
    }),
  };
  /** A plugin whose home is the overview, with a sidebar entry for it that wears another glyph than the page's tile. */
  const home = (): PluginEntry => {
    const base = acme();
    return ready('acme', 'Acme plugin', {
      pages: { overview, ...base.pages },
      home: 'overview',
      sidebar: {
        ...base.sidebar,
        nodes: [{ id: 'overview', label: 'Overview', icon: 'layers' }, ...base.sidebar.nodes],
      },
    });
  };

  const KEY = 'north-0123456789';

  it("names the tab from the definition and the connection's name alone, before its page has published anything: the title, the sidebar entry's glyph, the path, the scope and the qualifier", () => {
    const { contributions, names } = world([home()]);
    names.learn('acme', KEY, 'north');

    expect(plain(contributions.describe(route('acme', 'overview', { connection: KEY })))).toEqual({
      title: 'Overview',
      icon: 'layers',
      pluginName: 'Acme',
      path: ['Acme', 'north'],
      scope: { id: KEY, label: 'north' },
      facets: ['north'],
    });
  });

  it('says no connection when none is known: the plugin alone in the path, no qualifier, and the scope the key tells places apart by, with no label', () => {
    const { contributions } = world([home()]);

    expect(plain(contributions.describe(route('acme', 'overview', { connection: KEY })))).toEqual({
      title: 'Overview',
      icon: 'layers',
      pluginName: 'Acme',
      path: ['Acme'],
      scope: { id: KEY, label: '' },
      facets: [],
    });
    expect(plain(contributions.describe(route('acme', 'overview')))).toEqual({
      title: 'Overview',
      icon: 'layers',
      pluginName: 'Acme',
      path: ['Acme'],
      scope: undefined,
      facets: [],
    });
  });

  it("is the face the page publishes: the same title, glyph and path before and after the frame, and the name its lane says is the connection's", () => {
    const { contributions, frames } = world([home()]);
    const at = route('acme', 'overview', { connection: KEY });
    const frame: FrameV1 = {
      tab: { title: 'Overview', icon: 'layers' },
      path: ['Acme', 'north'],
      scope: [{ label: 'Zone', icon: 'layers', text: 'north', role: 'connection' }],
    };
    frames.publish(routeKey(at), frame);

    expect(plain(contributions.describe(at))).toEqual({
      title: 'Overview',
      icon: 'layers',
      pluginName: 'Acme',
      path: ['Acme', 'north'],
      scope: { id: KEY, label: 'north' },
      facets: ['north'],
    });
  });

  it("describes the plugin's home as the overview, and the route a sidebar entry or a connection opens at it: the same face", () => {
    const { contributions, names } = world([home()]);
    names.learn('acme', KEY, 'north');

    expect(contributions.describe(route('acme', HOME_PAGE, { connection: KEY }))).toEqual(
      contributions.describe(route('acme', 'overview', { connection: KEY })),
    );
  });
});

describe('availability', () => {
  it('refuses a plugin the host does not have, with its reason', () => {
    expect(world([]).contributions.availability?.(route('nobody', 'x'))).toEqual({
      state: 'unavailable',
      reason: 'This plugin is not installed, or is turned off.',
    });
  });

  it('opens a ready plugin, and a plugin that is loading or failed to a page that says so', () => {
    const { contributions } = world([ready(), loading(), failed()]);

    expect(contributions.availability?.(route('acme', 'widgets'))).toEqual({ state: 'available' });
    expect(contributions.availability?.(route('slow', HOME_PAGE))).toEqual({
      state: 'degraded',
      reason: 'This plugin is loading.',
    });
    expect(contributions.availability?.(route('broken', HOME_PAGE))).toEqual({
      state: 'degraded',
      reason: 'This plugin did not load.',
    });
  });

  it("says why a plugin that stopped is degraded, in the host's words, not that it did not load", () => {
    const { contributions } = world([gone('crashed', 'crashed'), gone('reloaded', 'reloading')]);

    expect(contributions.availability?.(route('crashed', HOME_PAGE))).toEqual({
      state: 'degraded',
      reason: "The plugin process stopped unexpectedly, so its pages can't load data.",
    });
    expect(contributions.availability?.(route('reloading', HOME_PAGE))).toEqual({
      state: 'degraded',
      reason: 'The plugin is starting again. The page opens when it is ready.',
    });
  });
});

describe('complete', () => {
  it("reads no landing that a bundle's prototype grows after admission", () => {
    const above = {};
    const contribution = admitOrThrow({
      contributionV1: Object.assign(Object.create(above) as Record<string, unknown>, acme()),
    });
    let reads = 0;
    Object.defineProperty(above, 'landing', {
      get: () => {
        reads += 1;
        return 'gadgets';
      },
    });
    const { contributions } = world([
      { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution },
    ]);

    expect(contributions.complete?.(route('acme', HOME_PAGE), nowhere)).toEqual(
      route('acme', 'widgets'),
    );
    expect(reads).toBe(0);
  });

  it('returns the very route when there is nothing to fill in', () => {
    const at = route('acme', 'gadgets');
    expect(world([ready()]).contributions.complete?.(at, nowhere)).toBe(at);
  });

  it('turns the stand-in page, and a page the plugin does not have, into its home', () => {
    const { contributions } = world([ready()]);

    expect(contributions.complete?.(route('acme', HOME_PAGE), nowhere)).toEqual(
      route('acme', 'widgets'),
    );
    expect(contributions.complete?.(route('acme', 'nothing'), nowhere)).toEqual(
      route('acme', 'widgets'),
    );
  });

  it('keeps the stand-in while the plugin has not loaded, and for one that failed', () => {
    const { contributions } = world([loading(), failed()]);

    expect(contributions.complete?.(route('slow', HOME_PAGE), nowhere)).toEqual(
      route('slow', HOME_PAGE),
    );
    expect(contributions.complete?.(route('broken', HOME_PAGE), nowhere)).toEqual(
      route('broken', HOME_PAGE),
    );
  });

  it('keeps the page of a plugin that is not ready as it is named, since it cannot know the pages', () => {
    expect(world([loading()]).contributions.complete?.(route('slow', 'items'), nowhere)).toEqual(
      route('slow', 'items'),
    );
  });

  it('opens a page in the connection of the tab it is opened from, in the same plugin', () => {
    const { contributions } = world([ready()]);

    expect(
      contributions.complete?.(route('acme', 'gadgets'), from('acme', { connection: 'north' })),
    ).toEqual(route('acme', 'gadgets', { connection: 'north' }));
  });

  it("does not take a connection from another plugin's tab, and never overrides the one the route names", () => {
    const { contributions } = world([ready(), ready('other', 'Other plugin')]);

    expect(
      contributions.complete?.(route('acme', 'gadgets'), from('other', { connection: 'north' })),
    ).toEqual(route('acme', 'gadgets'));
    expect(
      contributions.complete?.(
        route('acme', 'gadgets', { connection: 'south' }),
        from('acme', { connection: 'north' }),
      ),
    ).toEqual(route('acme', 'gadgets', { connection: 'south' }));
  });

  it('fills in the connection and the home together', () => {
    expect(
      world([ready()]).contributions.complete?.(
        route('acme', HOME_PAGE),
        from('acme', { connection: 'north' }),
      ),
    ).toEqual(route('acme', 'widgets', { connection: 'north' }));
  });

  // The Graph page is read with a plugin and a connection together, or with neither: the palette opens it with no parameters, and the connection of the Graph tab it is opened from must not be carried to it alone.
  it('opens a host page as its route says, without the connection of the host tab it is opened from', () => {
    registerHostPage({ id: 'scoped', title: 'Scoped', icon: 'box', Page: () => null });
    const { contributions } = world([ready()]);
    const opened = route(HOST_PLUGIN, 'scoped');

    expect(
      contributions.complete?.(opened, {
        from: route(HOST_PLUGIN, 'scoped', { plugin: 'acme', connection: 'north' }),
        source: 'palette',
      }),
    ).toBe(opened);
  });
});

describe('home', () => {
  it("is a plugin's own first page when given its id: the contribution's home when ready, the stand-in otherwise", () => {
    const { contributions } = world([ready(), loading(), failed()]);

    expect(contributions.home?.('acme')).toEqual({ plugin: 'acme', contribution: 'widgets' });
    expect(contributions.home?.('slow')).toEqual({ plugin: 'slow', contribution: HOME_PAGE });
    expect(contributions.home?.('broken')).toEqual({ plugin: 'broken', contribution: HOME_PAGE });
    expect(contributions.home?.('nobody')).toBeUndefined();
  });

  it('is none for the window: it opens no page of its own, whatever the plugins are doing (decision A17, S3a)', () => {
    expect(
      world([failed('a-broken'), ready('b-acme'), ready('c-acme')]).contributions.home?.(),
    ).toBeUndefined();
    expect(world([failed('a-broken'), failed('b-broken')]).contributions.home?.()).toBeUndefined();
    expect(world([loading('a-slow'), ready('b-acme')]).contributions.home?.()).toBeUndefined();
    expect(world([]).contributions.home?.()).toBeUndefined();
  });
});

describe('subscribe', () => {
  it('tells the model when the plugins change and when a page publishes a frame', () => {
    const { contributions, set, frames } = world([ready()]);
    const listener = vi.fn();
    contributions.subscribe?.(listener);

    set([ready(), loading()]);
    expect(listener).toHaveBeenCalledTimes(1);
    frames.publish('k', { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme'] });
    expect(listener).toHaveBeenCalledTimes(2);
    frames.publish('k', { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme'] });
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('stops both listening when it is stopped', () => {
    const { contributions, set, frames, listeners } = world([ready()]);
    const listener = vi.fn();
    const stop = contributions.subscribe?.(listener);
    expect(listeners.size).toBe(1);

    stop?.();
    set([loading()]);
    frames.publish('k', { tab: { title: 'Gadgets', icon: 'box' }, path: [] });

    expect(listener).not.toHaveBeenCalled();
    expect(listeners.size).toBe(0);
  });
});

// A route that names no connection would be read in the plugin's first one, an arbitrary one when there are two or more: the window completes it from what it knows (HM1).
describe("complete, with what the window knows of the plugin's connections", () => {
  const choose = (
    keys: readonly string[],
    last?: string,
    state: PluginChoice['state'] = 'ready',
  ) => {
    const plugins: PluginSource = {
      getSnapshot: () => [ready()],
      subscribe: () => () => undefined,
    };
    return createContributions({
      plugins,
      frames: new Published<FrameV1>(),
      choice: (plugin) => (plugin === 'acme' ? { state, keys, last } : undefined),
    });
  };

  const at = route('acme', 'gadgets');

  it('opens a page in the connection the plugin was last used in', () => {
    expect(choose(['north', 'south'], 'south').complete?.(at, nowhere)).toEqual(
      route('acme', 'gadgets', { connection: 'south' }),
    );
  });

  it('writes the only connection of the plugin into a route that names none, also of a tab that comes back, and not into one that is open (`nameTabs` does)', () => {
    const named = { ...at, params: { ...at.params, connection: 'north' } };
    expect(choose(['north']).complete?.(at, nowhere)).toEqual(named);
    expect(choose(['north'], 'north').complete?.(at, nowhere)).toEqual(named);
    expect(choose(['north']).restore?.(at)).toEqual(named);
    expect(choose(['north']).complete?.(at, { from: undefined, source: 'refresh' })).toBe(at);
  });

  it('opens Home, not the plugin, when there are two or more and none was used: the plugin would take its first', () => {
    expect(choose(['north', 'south']).complete?.(at, nowhere)).toEqual(HOME_ROUTE);
    expect(choose(['north', 'south']).complete?.(route('acme', HOME_PAGE), nowhere)).toEqual(
      HOME_ROUTE,
    );
  });

  it('does not let a last-used connection that is gone choose: it is as if none was used', () => {
    expect(choose(['north', 'south'], 'gone').complete?.(at, nowhere)).toEqual(HOME_ROUTE);
    expect(choose(['north'], 'gone').complete?.(at, nowhere)).toEqual({
      ...at,
      params: { ...at.params, connection: 'north' },
    });
  });

  it("leaves alone a route that names a connection, and one opened from a tab of the plugin, which takes that tab's", () => {
    const named = route('acme', 'gadgets', { connection: 'east' });
    expect(choose(['north', 'south'], 'south').complete?.(named, nowhere)).toBe(named);
    expect(
      choose(['north', 'south'], 'south').complete?.(at, from('acme', { connection: 'north' })),
    ).toEqual(route('acme', 'gadgets', { connection: 'north' }));
  });

  it('leaves a tab that is only described again as it is: it was opened before, and keeps the route it has', () => {
    expect(choose(['north', 'south']).complete?.(at, { from: undefined, source: 'refresh' })).toBe(
      at,
    );
  });

  it('says nothing for a plugin the window has read no connection of, or has no connection data for', () => {
    expect(choose([]).complete?.(at, nowhere)).toBe(at);
    expect(world([ready()]).contributions.complete?.(at, nowhere)).toBe(at);
    expect(choose(['north', 'south']).complete?.(route('other', 'gadgets'), nowhere)).toEqual(
      route('other', 'gadgets'),
    );
  });

  // The list of connections is not known (HM2; CodeRabbit on #676): nothing can be chosen, and the plugin is never opened on the first connection it would take.
  describe.each([['unread' as const], ['failed' as const]])('while the list is %s', (state) => {
    it('opens Home, not the plugin, whatever the plugin would have taken', () => {
      expect(choose([], undefined, state).complete?.(at, nowhere)).toEqual(HOME_ROUTE);
      expect(choose(['north', 'south'], 'south', state).complete?.(at, nowhere)).toEqual(
        HOME_ROUTE,
      );
      expect(
        choose(['north'], undefined, state).complete?.(route('acme', HOME_PAGE), nowhere),
      ).toEqual(HOME_ROUTE);
    });

    it('leaves alone a route that names a connection, one opened from a tab of the plugin, and a tab that is only described again', () => {
      const named = route('acme', 'gadgets', { connection: 'east' });

      expect(choose([], undefined, state).complete?.(named, nowhere)).toBe(named);
      expect(
        choose([], undefined, state).complete?.(at, from('acme', { connection: 'north' })),
      ).toEqual(route('acme', 'gadgets', { connection: 'north' }));
      expect(
        choose([], undefined, state).complete?.(at, { from: undefined, source: 'refresh' }),
      ).toBe(at);
    });

    it('says nothing for a plugin the window has no data for: only a plugin whose connections are listed is held back', () => {
      expect(choose([], undefined, state).complete?.(route('other', 'gadgets'), nowhere)).toEqual(
        route('other', 'gadgets'),
      );
    });
  });
});

// A route that names no connection is given the plugin's only one, and nothing is guessed.
describe('inOnlyConnection', () => {
  const entry: PluginEntry = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() };
  const unnamed = route('acme', 'widgets');
  const listed = (
    keys: readonly string[],
    state: PluginChoice['state'] = 'ready',
  ): PluginChoice => ({ state, keys, last: undefined });

  it('writes the only connection of a list that was read', () => {
    expect(inOnlyConnection(unnamed, entry, listed(['north']))).toEqual(
      route('acme', 'widgets', { connection: 'north' }),
    );
  });

  it('is the very same route when it names one, when nothing says which one it would be, and for a plugin that is not ready', () => {
    const named = route('acme', 'widgets', { connection: 'east' });
    expect(inOnlyConnection(named, entry, listed(['north']))).toBe(named);
    for (const choice of [
      listed(['north', 'south']),
      listed([]),
      listed(['north'], 'unread'),
      listed(['north'], 'failed'),
      undefined,
    ]) {
      expect(inOnlyConnection(unnamed, entry, choice)).toBe(unnamed);
    }

    expect(
      inOnlyConnection(unnamed, { id: 'acme', name: 'Acme', phase: 'loading' }, listed(['north'])),
    ).toBe(unnamed);
    expect(inOnlyConnection(unnamed, undefined, listed(['north']))).toBe(unnamed);
  });
});

// A plugin that declares a `landing` (KL2): a custom page read in no connection, which the window opens when the plugin is opened and no connection is named, in place of Home, the connection the plugin was last used in or the one it would
// take first (`complete`, and the plugin's `home` for every place that opens a plugin: the rail, Home's row, `+`, the palette). A plugin with no landing is completed as it was: every test above is that.
describe('a plugin with a landing', () => {
  const Body = (): null => null;
  const landing: CustomPageV1 = {
    kind: 'custom',
    scope: 'plugin',
    title: 'Acme home',
    icon: 'house',
    Body,
  };
  const settings: CustomPageV1 = {
    kind: 'custom',
    scope: 'connection',
    title: 'Settings',
    icon: 'settings-2',
    Body,
  };
  const KEY = 'north-0123456789';
  const withLanding = (): PluginEntry =>
    ready('acme', 'Acme plugin', {
      pages: { ...acme().pages, landing, settings },
      landing: 'landing',
    });

  const choose = (
    keys: readonly string[],
    last?: string,
    state: PluginChoice['state'] = 'ready',
  ) => {
    const plugins: PluginSource = {
      getSnapshot: () => [withLanding()],
      subscribe: () => () => undefined,
    };
    return createContributions({
      plugins,
      frames: new Published<FrameV1>(),
      choice: (plugin) => (plugin === 'acme' ? { state, keys, last } : undefined),
    });
  };

  it('is read in no connection when it is a custom page of scope plugin, and in one for any other page', () => {
    expect(readsNoConnection(landing)).toBe(true);
    expect(readsNoConnection(settings)).toBe(false);
    expect(readsNoConnection(acme().pages.widgets)).toBe(false);
    expect(readsNoConnection(undefined)).toBe(false);
  });

  it("is the plugin's own first page for every place that opens a plugin: the landing when it is ready, and the stand-in while it is not", () => {
    const { contributions } = world([withLanding(), loading()]);

    expect(contributions.home?.('acme')).toEqual({ plugin: 'acme', contribution: 'landing' });
    expect(contributions.home?.('slow')).toEqual({ plugin: 'slow', contribution: HOME_PAGE });
  });

  it('is named by its title and glyph and by the plugin, with no scope and no qualifier: the path is the plugin and the page, and the plugin alone when the page is called as the plugin is', () => {
    const { contributions } = world([
      withLanding(),
      ready('same', 'Acme', {
        pages: { ...acme().pages, landing: { ...landing, title: 'acme' } },
        landing: 'landing',
      }),
    ]);

    expect(plain(contributions.describe(route('acme', 'landing')))).toEqual({
      title: 'Acme home',
      icon: 'house',
      pluginName: 'Acme',
      path: ['Acme', 'Acme home'],
      scope: undefined,
      facets: [],
    });
    expect(contributions.describe(route('same', 'landing'))?.path).toEqual(['Acme']);
  });

  it("names a custom page of a connection as every page of a connection is named: by the connection's name in its path, its scope and its qualifier, and by no connection when none is known: never by the key", () => {
    const { contributions, names } = world([withLanding()]);
    const at = route('acme', 'settings', { connection: KEY });
    expect(plain(contributions.describe(at))).toEqual({
      title: 'Settings',
      icon: 'settings-2',
      pluginName: 'Acme',
      path: ['Acme', 'Settings'],
      scope: { id: KEY, label: '' },
      facets: [],
    });

    names.learn('acme', KEY, 'north');
    expect(plain(contributions.describe(at))).toEqual({
      title: 'Settings',
      icon: 'settings-2',
      pluginName: 'Acme',
      path: ['Acme', 'north', 'Settings'],
      scope: { id: KEY, label: 'north' },
      facets: ['north'],
    });
  });

  describe.each([
    ['no connection', [] as readonly string[], undefined, 'ready' as const],
    ['one connection', ['north'], undefined, 'ready' as const],
    ['two connections and none used', ['north', 'south'], undefined, 'ready' as const],
    ['two connections and one used last', ['north', 'south'], 'south', 'ready' as const],
    ['a list that is not read yet', ['north'], undefined, 'unread' as const],
    ['a list whose read failed', ['north', 'south'], 'south', 'failed' as const],
  ])('with %s', (_name, keys, last, state) => {
    it('completes a route that names no connection to the landing, whichever page it names: never Home, the last connection or the first', () => {
      const contributions = choose(keys, last, state);
      const to = route('acme', 'landing');

      expect(contributions.complete?.(route('acme', HOME_PAGE), nowhere)).toEqual(to);
      expect(contributions.complete?.(route('acme', 'nothing'), nowhere)).toEqual(to);
      expect(contributions.complete?.(route('acme', 'widgets'), nowhere)).toEqual(to);
      expect(contributions.complete?.(route('acme', 'gadgets', { name: 'a' }), nowhere)).toEqual(
        to,
      );
      expect(contributions.complete?.(route('acme', 'settings'), nowhere)).toEqual(to);
    });

    it("leaves the landing as it is, and keeps a route that names a connection in it: the plugin's home when no page is named", () => {
      const contributions = choose(keys, last, state);
      const at = route('acme', 'landing');
      const named = route('acme', 'gadgets', { connection: 'east' });

      expect(contributions.complete?.(at, nowhere)).toBe(at);
      expect(contributions.complete?.(named, nowhere)).toBe(named);
      expect(
        contributions.complete?.(route('acme', HOME_PAGE, { connection: 'east' }), nowhere),
      ).toEqual(route('acme', 'widgets', { connection: 'east' }));
    });
  });

  it('opens a page in the connection of the tab it is opened from, as it always did: that is a connection chosen, not one the window chose', () => {
    const contributions = choose(['north', 'south']);

    expect(
      contributions.complete?.(route('acme', 'gadgets'), from('acme', { connection: 'north' })),
    ).toEqual(route('acme', 'gadgets', { connection: 'north' }));
    expect(
      contributions.complete?.(route('acme', HOME_PAGE), from('acme', { connection: 'north' })),
    ).toEqual(route('acme', 'widgets', { connection: 'north' }));
  });

  it('gives a page that is read in no connection none: the one the tab it is opened from is in is not carried to it, and the one a link or an entry names is dropped, so the page is one place whoever opens it', () => {
    const contributions = choose(['north', 'south'], 'south');

    expect(
      contributions.complete?.(route('acme', 'landing'), from('acme', { connection: 'north' })),
    ).toEqual(route('acme', 'landing'));
    expect(
      contributions.complete?.(route('acme', 'landing', { connection: 'north' }), nowhere),
    ).toEqual(route('acme', 'landing'));
    expect(
      contributions.complete?.(
        route('acme', 'landing', { connection: 'north', tab: 'a' }),
        nowhere,
      ),
    ).toEqual(route('acme', 'landing', { tab: 'a' }));
  });

  it('leaves a tab that is only described again where it is, but for a tab that named no page: it was opened before and keeps its route, and the stand-in of a plugin that was not ready becomes the landing', () => {
    const contributions = choose(['north', 'south']);
    const at = route('acme', 'gadgets');
    const refreshed = { from: undefined, source: 'refresh' };

    expect(contributions.complete?.(at, refreshed)).toBe(at);
    expect(contributions.complete?.(route('acme', HOME_PAGE), refreshed)).toEqual(
      route('acme', 'landing'),
    );
    expect(
      contributions.complete?.(route('acme', HOME_PAGE, { connection: 'north' }), refreshed),
    ).toEqual(route('acme', 'widgets', { connection: 'north' }));
  });

  it("keeps the stand-in while the plugin is not ready, and completes nothing for a plugin that has no landing: the rule is the plugin's own", () => {
    const plugins: PluginSource = {
      getSnapshot: () => [loading(), ready()],
      subscribe: () => () => undefined,
    };
    const { complete } = createContributions({
      plugins,
      frames: new Published<FrameV1>(),
      choice: () => ({ state: 'ready', keys: ['north', 'south'], last: undefined }),
    });

    expect(complete?.(route('slow', HOME_PAGE), nowhere)).toEqual(route('slow', HOME_PAGE));
    expect(complete?.(route('acme', HOME_PAGE), nowhere)).toEqual(HOME_ROUTE);
  });
});

describe('a custom page of one object that is read in no connection', () => {
  it('names the tab and the path by the object, leads back to its list, and says no connection, whatever the route carries', () => {
    const everywhere = {
      kind: 'custom',
      scope: 'plugin',
      icon: 'package',
      Body: (): null => null,
    } as const;
    const part: CustomPageV1 = {
      ...everywhere,
      title: 'Part',
      definition: {
        kind: 'Part',
        tile: { icon: 'package', tone: 'blue' },
        identity: { name: 'name', facets: ['source'] },
        list: { page: 'parts', label: 'Parts' },
      },
    };
    const { contributions } = world([
      ready('acme', 'Acme plugin', {
        pages: { ...acme().pages, parts: { ...everywhere, title: 'Parts' }, part },
      }),
    ]);

    const read: ReadonlyArray<Record<string, string>> = [{}, { connection: 'north' }];
    for (const connection of read) {
      expect(
        contributions.describe(
          route('acme', 'part', { name: 'bolt', source: 'shelf', ...connection }),
        ),
      ).toMatchObject({
        title: 'bolt \u00B7 Part',
        path: ['Acme', { label: 'Parts', route: { contribution: 'parts', params: {} } }, 'bolt'],
        scope: undefined,
        facets: ['shelf'],
      });
    }
  });
});

describe('a custom page about a connection of its plugin', () => {
  const Body = (): null => null;
  const about: CustomPageV1 = {
    kind: 'custom',
    scope: 'plugin',
    title: 'Connection settings',
    icon: 'settings-2',
    subject: 'id',
    Body,
  };
  const NORTH = 'north-0123456789';
  const SOUTH = 'south-9876543210';
  const withPage = (page: CustomPageV1 = about): PluginEntry =>
    ready('acme', 'Acme plugin', { pages: { ...acme().pages, about: page } });
  const at = (key: string) => route('acme', 'about', { id: key });

  it("tells two tabs apart by the name the host's list gives each connection (the key is said nowhere), follows a rename with no call of the page, and keeps no old name on a tab moved to a connection the host does not hold", () => {
    const { contributions, names } = world([withPage()]);
    const store = connectionStore([
      connection('acme', NORTH, 'North prod'),
      connection('acme', SOUTH, 'south'),
    ]);
    names.follow(store);
    const tabs = createTabsStore({ contributions });
    const open = (key: string) => {
      const opened = tabs.open({ route: at(key) }, { how: 'new', source: 'test' });
      expect(opened.status).toBe('done');
      return 'id' in opened ? opened.id : '';
    };

    const [first, second] = [open(NORTH), open(SOUTH)];
    const nameOf = (id: string) => tabs.selectors.identity(tabs.getSnapshot(), id)?.name;

    expect([nameOf(first), nameOf(second)]).toEqual([
      'Connection settings, North prod',
      'Connection settings, south',
    ]);
    expect(contributions.describe(at(NORTH))).toMatchObject({
      path: ['Acme', 'North prod', 'Connection settings'],
      scope: undefined,
    });
    expect(JSON.stringify(contributions.describe(at(NORTH)))).not.toContain(NORTH);
    store.set({
      connections: [connection('acme', NORTH, 'Payments'), connection('acme', SOUTH, 'south')],
    });
    expect(nameOf(first)).toBe('Connection settings, Payments');
    expect(nameOf(open('gone-0123456789'))).not.toContain('Payments');
    // Another connection's settings are another tab: a page cannot take its own there.
    expect(tabs.replace(first, at(SOUTH)).status).toBe('refused');
  });

  it('is a stand-in, which a tab that has a face keeps, while the host holds no such connection of this plugin (a list not read; a key only another plugin lists), and none for a page with no usable subject', () => {
    const { contributions, names } = world([
      withPage(),
      ready('other', 'Other plugin', { pages: { ...acme().pages, about } }),
    ]);

    expect(contributions.describe(at(NORTH))).toMatchObject({
      provisional: true,
      path: ['Acme', 'Connection settings'],
      facets: [],
      scope: undefined,
    });
    names.follow(
      connectionStore([
        connection('other', NORTH, 'Their north'),
        connection('acme', SOUTH, 'south'),
      ]),
    );
    expect(contributions.describe(at(NORTH))).toMatchObject({ provisional: true, facets: [] });
    expect(contributions.describe(at(SOUTH))).not.toHaveProperty('provisional');
    expect(contributions.describe(route('other', 'about', { id: NORTH }))).toMatchObject({
      facets: ['Their north'],
    });
    for (const subject of [undefined, 'toString', 'other']) {
      expect(
        world([withPage({ ...about, subject })]).contributions.describe(at(NORTH)),
        String(subject),
      ).not.toHaveProperty('provisional');
    }
  });

  it('does not read a page of a connection that way: its route names the connection, and `subject` is for the page that is read in none', () => {
    const { contributions, names } = world([withPage({ ...about, scope: 'connection' })]);
    names.follow(connectionStore([connection('acme', NORTH, 'North prod')]));

    const described = contributions.describe(
      route('acme', 'about', { connection: NORTH, id: 'gone-0123456789' }),
    );
    expect(described).toMatchObject({
      scope: { id: NORTH, label: 'North prod' },
      facets: ['North prod'],
    });
    expect(described).not.toHaveProperty('provisional');
  });
});

// What a custom page asks for with `context.openPage` (LH1): a page of its own plugin, in the connection it is read in. Plugin data, never trusted to its type.
describe('askedPage', () => {
  const { pages } = acme();

  it('is a page of the plugin with the parameters that are text, in the connection the page is read in, and in none for a page read in none', () => {
    expect(
      askedPage(pages, 'acme', 'north-1', { page: 'widgets', params: { sort: 'name', empty: '' } }),
    ).toEqual({
      route: {
        plugin: 'acme',
        contribution: 'widgets',
        params: { sort: 'name', connection: 'north-1' },
      },
    });
    expect(askedPage(pages, 'acme', undefined, { page: 'widgets', params: null })).toEqual({
      route: { plugin: 'acme', contribution: 'widgets', params: {} },
    });
  });

  it('is a schema page of the plugin, as a link to it is', () => {
    const params = { type: 'acme:gears', id: 'one', 'scope.region': '=north' };
    expect(askedPage(pages, 'acme', 'north-1', { page: 'omniview.schema-object', params })).toEqual(
      {
        route: {
          plugin: 'acme',
          contribution: 'omniview.schema-object',
          params: { ...params, connection: 'north-1' },
        },
      },
    );
    expect(askedPage(pages, 'acme', 'north-1', { page: 'omniview.other' })).toEqual({
      problem: 'the plugin has no page "omniview.other"',
    });
  });

  it('is a problem, never a route, for a target that names no page of this plugin and for a parameter that is not text or names the connection: the call is ignored', () => {
    for (const [target, problem] of [
      [undefined, 'the target is not an object with a page'],
      [{ params: {} }, 'the target names no page'],
      [{ page: 'toString' }, 'the plugin has no page "toString"'],
      [{ page: 'nowhere' }, 'the plugin has no page "nowhere"'],
      [{ page: 'widgets', params: { sort: 3 } }, 'the parameter "sort" is not text'],
      [
        { page: 'widgets', params: { connection: 'south-2' } },
        'the parameters hold "connection", which is not a parameter: it is the connection the page is read in, and a call never changes it',
      ],
    ] as const) {
      expect(askedPage(pages, 'acme', 'north-1', target), JSON.stringify(target)).toEqual({
        problem,
      });
    }
  });

  it("holds the parameters to the bounds of a contributed command's openPage: sixteen, and a name or a value of 1,024 characters at most", () => {
    const sixteen = Object.fromEntries(
      Array.from({ length: 16 }, (_, at) => [`p${String(at)}`, 'x'.repeat(1024)]),
    );

    expect(
      askedPage(pages, 'acme', undefined, { page: 'widgets', params: sixteen }),
    ).toHaveProperty('route');
    expect(
      askedPage(pages, 'acme', undefined, { page: 'widgets', params: { ...sixteen, extra: 'x' } }),
    ).toEqual({ problem: 'the parameters are more than 16' });
    expect(
      askedPage(pages, 'acme', undefined, { page: 'widgets', params: { topic: 'x'.repeat(1025) } }),
    ).toEqual({ problem: 'the parameter "topic" is longer than 1024 characters' });
    expect(
      askedPage(pages, 'acme', undefined, { page: 'widgets', params: { ['n'.repeat(1025)]: 'x' } }),
    ).toEqual({ problem: `the parameter "${'n'.repeat(64)}" is longer than 1024 characters` });
  });
});

describe("what a page's lane teaches the window of a connection's name", () => {
  const lane = (text: string): FrameV1 => ({
    tab: { title: 'Page', icon: 'box' },
    path: [],
    scope: [{ label: 'Connection', icon: 'layers', text, role: 'connection' }],
  });
  const at = (contribution: string): Route =>
    route('acme', contribution, { connection: 'north-1' });

  it('is learned from no page of a connection that the list does not have: what its lane says is a word of the plugin for it', () => {
    const { contributions, frames, names } = world([ready()]);
    contributions.subscribe?.(() => undefined);
    const store = connectionStore([connection('acme', 'south', 'South')]);
    names.follow(store);
    frames.publish(routeKey(at('widgets')), lane('Choose connection'));
    expect(names.get('acme', 'north-1')).toBeUndefined();
    store.set({
      connections: [{ ...connection('acme', 'north-1', 'Unnamed connection'), unnamed: true }],
    });
    frames.publish(routeKey(at('widgets')), lane('north'));
    expect(names.get('acme', 'north-1')).toBe('north');
  });

  it('is the name of a connection while the list is not read: of the tab, of its other pages, and in what is said without a page', () => {
    const { contributions, frames, names } = world([ready()]);
    contributions.subscribe?.(() => undefined);
    const store = connectionStore([connection('acme', 'south', 'South')]);
    store.set({ read: new Set() });
    names.follow(store);
    frames.publish(routeKey(at('widgets')), lane('north'));
    expect(contributions.describe(at('widgets'))?.scope).toEqual({ id: 'north-1', label: 'north' });
    expect(contributions.describe(at('gadgets'))?.scope).toEqual({ id: 'north-1', label: 'north' });
    expect(names.get('acme', 'north-1')).toBe('north');

    // A word in its place takes the name from nothing.
    for (const word of ['Loading…', 'None', 'Choose connection']) {
      frames.publish(routeKey(at('widgets')), lane(word));
      expect(contributions.describe(at('widgets'))?.scope?.label).toBe('north');
    }

    // Once the list is read without it, a page may have said the name of another: it is dropped, and is not back while the plugin starts again.
    store.set({ read: new Set(['acme']) });
    expect(names.get('acme', 'north-1')).toBeUndefined();
    frames.publish(routeKey(at('gadgets')), lane('South'));
    expect(contributions.describe(at('gadgets'))?.scope?.label).toBe('');
    store.set({ read: new Set() });
    expect(names.get('acme', 'north-1')).toBeUndefined();
  });

  it('is no name of the tab either, so that it is not saved with it and given to the connection when the tab comes back', () => {
    const { contributions, frames, names } = world([ready()]);
    names.follow(connectionStore([connection('acme', 'south', 'South')]));
    frames.publish(routeKey(at('widgets')), lane('Choose connection'));
    const face = contributions.describe(at('widgets'));
    expect(face?.scope).toEqual({ id: 'north-1', label: '' });
    expect(face?.facets ?? []).toEqual([]);
    expect(
      connectionNameOf(lane('Choose connection').scope, names, 'acme', 'north-1'),
    ).toBeUndefined();
  });

  it('is learned from the page that published, and a name another page says later is not put back by a frame that changed nothing since', () => {
    const { contributions, frames, names } = world([ready()]);
    contributions.subscribe?.(() => undefined);

    // The page of `gadgets` published first, then `widgets` did, then `gadgets` says the connection is called another name: the latest publication is the name.
    frames.publish(routeKey(at('gadgets')), lane('before'));
    frames.publish(routeKey(at('widgets')), lane('before'));
    frames.publish(routeKey(at('gadgets')), lane('after'));
    expect(names.get('acme', 'north-1')).toBe('after');

    // A frame leaving the table is not a publication: it teaches nothing, and the frames that stayed do not say their names again.
    frames.publish(routeKey(route('acme', 'elsewhere')), {
      tab: { title: 'Elsewhere', icon: 'box' },
      path: [],
    });
    frames.drop((key) => key !== routeKey(route('acme', 'elsewhere')));
    expect(names.get('acme', 'north-1')).toBe('after');
  });

  it('is not said again by the tabs the model describes again after a publication or a drop: the older page, later in the strip, does not win', () => {
    const { contributions, frames, names } = world([ready()]);
    const tabs = createTabsStore({ contributions });
    tabs.open({ route: at('gadgets') }, { how: 'new' });
    tabs.open({ route: at('widgets') }, { how: 'new' });

    frames.publish(routeKey(at('widgets')), lane('before'));
    frames.publish(routeKey(at('gadgets')), lane('after'));
    expect(names.get('acme', 'north-1')).toBe('after');

    frames.publish(routeKey(route('acme', 'elsewhere')), {
      tab: { title: 'Elsewhere', icon: 'box' },
      path: [],
    });
    frames.drop((key) => key !== routeKey(route('acme', 'elsewhere')));
    expect(names.get('acme', 'north-1')).toBe('after');
  });
});

describe('whether two routes are one page, with other filters at most', () => {
  const custom = (patch: Partial<CustomPageV1>): CustomPageV1 =>
    Object.assign<CustomPageV1, Partial<CustomPageV1>>(
      { kind: 'custom', scope: 'connection', title: 'T', icon: 'box', Body: () => null },
      patch,
    );
  const { pages } = acme();
  const plugins: PluginSource = {
    getSnapshot: () => [
      ready('acme', 'Acme plugin', {
        pages: {
          ...pages,
          all: custom({ scope: 'plugin', layout: 'pane' }),
          unsaid: custom({ scope: 'plugin', layout: 'frame' }),
          about: custom({ scope: 'plugin', subject: 'id' }),
          several: custom({ layout: 'pane', pageParams: ['kind'] }),
          object: custom({
            definition: {
              kind: 'Cog',
              tile: { icon: 'box', tone: 'blue' },
              identity: { name: 'name', facets: ['group'] },
            },
          }),
        },
      }),
      loading(),
    ],
    subscribe: () => () => undefined,
  };
  const north = { connection: 'north' };
  it.each([
    ['a list and a filter of it', ['widgets', north], ['widgets', { ...north, state: 'a' }], true],
    ['a list in two connections', ['widgets', north], ['widgets', { connection: 'south' }], false],
    ['two pages', ['widgets', north], ['all', {}], false],
    ['a page of no connection', ['all', { q: 'a' }], ['all', { q: 'b' }], true],
    [
      'a page that is no list and does not say what it is about',
      ['unsaid', { a: '1' }],
      ['unsaid', { a: '2' }],
      false,
    ],
    [
      'two lists of a page that has several',
      ['several', { ...north, kind: 'a' }],
      ['several', { ...north, kind: 'b' }],
      false,
    ],
    [
      'the first list of a page that has several, which its address need not name, and another',
      ['several', north],
      ['several', { ...north, kind: 'b' }],
      false,
    ],
    [
      'one of its lists and a filter of it',
      ['several', { ...north, kind: 'a' }],
      ['several', { ...north, kind: 'a', q: 'x' }],
      true,
    ],
    ['two connections that a page is about', ['about', { id: 'a' }], ['about', { id: 'b' }], false],
    ['one of them', ['about', { id: 'a' }], ['about', { id: 'a', tab: 'x' }], true],
    [
      'two objects',
      ['object', { ...north, name: 'a', group: 'g' }],
      ['object', { ...north, name: 'a', group: 'h' }],
      false,
    ],
    [
      'two parts of an object',
      ['object', { ...north, name: 'a', tab: 'x' }],
      ['object', { ...north, name: 'a', tab: 'y' }],
      true,
    ],
    [
      'two objects of a schema page with one name in two bays',
      ['omniview.schema-object', { ...north, type: 'cogs', id: 'a', 'scope.bay': '=shop' }],
      ['omniview.schema-object', { ...north, type: 'cogs', id: 'a', 'scope.bay': '=pay' }],
      false,
    ],
    [
      'an object of a schema page that has one dimension more',
      ['omniview.schema-object', { ...north, type: 'cogs', id: 'a' }],
      ['omniview.schema-object', { ...north, type: 'cogs', id: 'a', 'scope.bay': '=pay' }],
      false,
    ],
    [
      'two parts of an object of a schema page',
      ['omniview.schema-object', { ...north, type: 'cogs', id: 'a', 'scope.bay': '=pay' }],
      [
        'omniview.schema-object',
        { ...north, type: 'cogs', id: 'a', 'scope.bay': '=pay', tab: 'yaml' },
      ],
      true,
    ],
    [
      'two types of a schema page',
      ['omniview.schema-object', { ...north, type: 'cogs' }],
      ['omniview.schema-object', { ...north, type: 'pins' }],
      false,
    ],
  ] as const)('%s', (_, [a, had], [b, has], same) => {
    expect(samePage(plugins, route('acme', a, had), route('acme', b, has))).toBe(same);
  });

  it('says so of no page of the host, and of none whose plugin has not loaded', () => {
    expect(samePage(plugins, HOME_ROUTE, { ...HOME_ROUTE, params: { q: 'a' } })).toBe(false);
    expect(samePage(plugins, route('slow', 'list'), route('slow', 'list', { q: 'a' }))).toBe(false);
  });
});

describe('the area of a page: what a tab stays in', () => {
  const page = (over: Partial<CustomPageV1>): CustomPageV1 => ({
    kind: 'custom',
    title: 'Page',
    icon: 'box',
    scope: 'plugin',
    Body: () => null,
    ...over,
  });
  const pages = { ...acme().pages, landing: page({}), settings: page({ subject: 'id' }) };
  const { contributions } = world([
    ready('acme', 'Acme', { pages, landing: 'landing' }),
    ready('other', 'Other'),
    loading(),
  ]);
  const { area } = contributions;
  const north = { connection: 'north' };
  const view = {
    kind: 'extension-view',
    plugin: 'acme',
    point: 'tools',
    offer: 'other/releases',
  } as const;

  it('is one connection for its pages, a view of another plugin in it, its graph and the page of its settings', () => {
    const own = area?.(route('acme', 'widgets', north));
    expect(own).toBe(connectionArea('acme', 'north'));
    expect(area?.({ ...view, ...north })).toBe(own);
    expect(area?.(route(HOST_PLUGIN, 'graph', { plugin: 'acme', ...north }))).toBe(own);
    expect(area?.(route('acme', 'settings', { id: 'north' }))).toBe(own);
    expect(area?.(route('acme', 'omniview.schema-list', { type: 'cogs', ...north }))).toBe(own);
  });

  it('is told apart for a connection of the same key in another plugin, and for another connection', () => {
    const areas = [
      area?.(route('acme', 'widgets', north)),
      area?.(route('acme', 'widgets', { connection: 'south' })),
      area?.(route('other', 'widgets', north)),
      area?.(route('acme', 'landing')),
      area?.(view),
      area?.(route(HOST_PLUGIN, 'home')),
    ];
    expect(areas[3]).toBe(areas[4]);
    expect(new Set(areas).size).toBe(5);
    expect(areas).not.toContain(undefined);
  });

  it('is none for a page that waits for a choice, and is not known for one of a plugin that has not loaded', () => {
    expect(area?.(route('acme', 'widgets'))).toBeUndefined();
    expect(area?.(route(HOST_PLUGIN, 'graph'))).toBeUndefined();
    expect(area?.(route('slow', 'landing'))).toBe(UNKNOWN_AREA);
    expect(area?.(route('slow', 'landing', north))).toBe(connectionArea('slow', 'north'));
  });

  it('is left with no page in a connection, and leads Home from any other', () => {
    const { afterLast } = contributions;
    expect(afterLast?.(route('acme', 'widgets', north))).toBeUndefined();
    expect(afterLast?.(route('acme', 'settings', { id: 'north' }))).toBeUndefined();
    expect(afterLast?.(route('acme', 'landing'))).toEqual(HOME_ROUTE);
    expect(afterLast?.(HOME_ROUTE)).toEqual(HOME_ROUTE);
  });

  it('is known by the name of its connection, never by the key, and by the name of its app', () => {
    const known = world([ready('acme', 'Acme', { pages, landing: 'landing' })]);
    const say = (at: Route) => known.contributions.describeArea?.(at);
    expect(say(route('acme', 'widgets', north))?.name).toBe('this connection');
    known.names.give('acme', 'north', 'prod-eu');
    expect(say(route('acme', 'widgets', north))).toEqual({
      name: 'prod-eu',
      connection: { visual: 'conn:acme/north', name: 'prod-eu' },
    });
    expect(say(route('acme', 'landing'))).toMatchObject({ name: 'Acme', plugin: { id: 'acme' } });
    expect(say(HOME_ROUTE)?.name).toBe('Home');
  });

  it('is the home of the window for its own pages', () => {
    expect(area?.(route(HOST_PLUGIN, 'settings'))).toBe(area?.(HOME_ROUTE));
  });
});
