import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import { restoreTabs, STATE_VERSION } from '../../../shell/core/tabs';
import {
  clip,
  createTabsStore,
  LIMITS,
  type Face,
  type Route,
  type ShellScopePicker,
} from '../../../shell';
import type { FrameV1, ScopeDimensionV1, ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../../testing';
import {
  ConnectionNames,
  connectionNameOf,
  DEFAULT_FACE_ICON,
  laneFor,
  laneNameOf,
  NAME_MAX,
  pathSaid,
  restoredFace,
  said,
  type ScopeControls,
} from '../../../shell/connections/connectionName';
import { createContributions, routeKey } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { connection, connectionStore } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import { Published } from '../context/published';

// The ONE place a route's connection key becomes something a person reads (C1g). A route carries a connection by a KEY (`kind-kind-57a082bd74`: the plugin's own id for it); the NAME a person knows it by is what the
// plugin's page says in its scope lane. The shell says the name and never the key, and says nothing where no name is known. These tests hold the naming module, the face the host makes from it, and every
// string the tab model derives from that face, against a key that is not a name.

const KEY = 'kind-kind-57a082bd74';
const NAME = 'kind-kind';
const OTHER_KEY = 'other-0123456789';
// Names longer than a scope's label (`LIMITS.scopeLabel`): a saved face holds such a name whole in its crumb and qualifier and clipped in its scope.
const LONG_OLD = 'North harbour, the long quay';
const LONG_NEW = 'South harbour, the short quay';

const face = (label: string, text: string, role?: 'connection'): ShellScopeFace => ({
  label,
  icon: 'server',
  text,
  ...(role === undefined ? {} : { role }),
});

describe('the face that says the connection', () => {
  it('is the one marked `role: connection`, whatever it is labelled: a plugin that labels it otherwise has its name', () => {
    expect(laneNameOf([face('Cluster', NAME, 'connection'), face('Zone', 'All zones')])).toBe(NAME);
    expect(laneNameOf([face('Zone', 'All zones'), face('Compte', NAME, 'connection')])).toBe(NAME);
  });

  it('is the one labelled Connection for a plugin written before the marker: the case of the label and the white space around it do not matter', () => {
    expect(laneNameOf([face('Connection', NAME)])).toBe(NAME);
    expect(laneNameOf([face('Zone', 'x'), face(' connection ', `  ${NAME} `)])).toBe(NAME);
  });

  it('is the marked one before a face labelled Connection, and its text is the answer even when it has none: the marker is the plugin saying which face it is', () => {
    expect(laneNameOf([face('Connection', 'wrong'), face('Cluster', NAME, 'connection')])).toBe(
      NAME,
    );
    expect(
      laneNameOf([face('Connection', 'wrong'), face('Cluster', '  ', 'connection')]),
    ).toBeNull();
  });

  it('is the first of its kind', () => {
    expect(laneNameOf([face('Connection', NAME), face('Connection', 'other')])).toBe(NAME);
    expect(laneNameOf([face('A', NAME, 'connection'), face('B', 'other', 'connection')])).toBe(
      NAME,
    );
  });

  it('is none when no face says one, and for a lane that is not what the contract says: what a plugin publishes is not trusted', () => {
    expect(laneNameOf(undefined)).toBeUndefined();
    expect(laneNameOf([])).toBeUndefined();
    expect(laneNameOf([face('Zone', 'All zones'), face('Region', 'eu-west-1')])).toBeUndefined();
    for (const lane of [
      'north',
      42,
      null,
      {},
      [
        null,
        3,
        'x',
        { label: 3, text: NAME },
        { label: 'Connection' },
        { label: 'Connection', text: 7 },
        { label: 'Connection', text: '  ' },
        { role: 'connection', text: 7 },
        { role: 'region', label: 'Connection' },
      ],
    ]) {
      expect(laneNameOf(lane), JSON.stringify(lane)).toBeUndefined();
    }
  });

  it("reads a marker that is not the contract's as no marker: only `connection` is one", () => {
    expect(
      laneNameOf([{ label: 'Cluster', icon: 'server', text: NAME, role: 'region' }]),
    ).toBeUndefined();
    expect(laneNameOf([{ label: 'Connection', icon: 'server', text: NAME, role: 'region' }])).toBe(
      NAME,
    );
  });
});

describe('the names a window has learned', () => {
  it('are kept for each plugin and each key, and the latest is the one', () => {
    const names = new ConnectionNames();
    expect(names.get('acme', KEY)).toBeUndefined();

    names.learn('acme', KEY, NAME);
    names.learn('beta', KEY, "beta's");
    expect(names.get('acme', KEY)).toBe(NAME);
    expect(names.get('beta', KEY)).toBe("beta's");
    expect(names.get('acme', OTHER_KEY)).toBeUndefined();

    names.learn('acme', KEY, 'renamed');
    expect(names.get('acme', KEY)).toBe('renamed');
  });

  it('are never an empty text', () => {
    const names = new ConnectionNames();
    names.learn('acme', KEY, NAME);
    names.learn('acme', KEY, '  ');
    expect(names.get('acme', KEY)).toBe(NAME);
  });
});

describe('hearing that a learned name changed', () => {
  it('tells a listener when a connection is named, and when its name is another, and not when it is learned again as it is', () => {
    const names = new ConnectionNames();
    let told = 0;
    names.subscribe(() => {
      told += 1;
    });
    names.learn('acme', KEY, NAME);
    expect(told).toBe(1);
    names.learn('acme', KEY, NAME);
    names.learn('acme', KEY, `  ${NAME}  `);
    expect(told).toBe(1);
    names.learn('acme', KEY, 'renamed');
    expect(told).toBe(2);
    expect(names.get('acme', KEY)).toBe('renamed');
  });

  it('tells it with the name already there to be read', () => {
    const names = new ConnectionNames();
    let heard: string | undefined;
    names.subscribe(() => {
      heard = names.get('acme', KEY);
    });
    names.learn('acme', KEY, NAME);
    expect(heard).toBe(NAME);
  });

  it('tells nobody of a name that is empty: an empty name is none', () => {
    const names = new ConnectionNames();
    let told = 0;
    names.subscribe(() => {
      told += 1;
    });
    names.learn('acme', KEY, '  ');
    expect(told).toBe(0);
  });

  it('is a subscription for each call: one that was taken off is not told, and the one made with the same function is, until it is taken off too', () => {
    const names = new ConnectionNames();
    let told = 0;
    const listener = (): void => {
      told += 1;
    };

    const first = names.subscribe(listener);
    const second = names.subscribe(listener);
    names.learn('acme', KEY, NAME);
    expect(told).toBe(2);
    first();
    names.learn('acme', KEY, 'renamed');
    expect(told).toBe(3);
    second();
    names.learn('acme', KEY, 'again');
    expect(told).toBe(3);
  });
});

describe("the names the host's list gives", () => {
  const listed = (...rows: ReadonlyArray<readonly [string, string, string]>) =>
    connectionStore(rows.map(([plugin, key, name]) => connection(plugin, key, name)));

  it("are what the list says for each plugin's connection now, and none for one it does not list: what the window learned is another thing, and stays", () => {
    const names = new ConnectionNames();
    const store = listed(['acme', KEY, 'North prod']);
    names.learn('acme', KEY, NAME);
    expect(names.listed('acme', KEY)).toBeUndefined();

    names.follow(store);

    expect(names.listed('acme', KEY)).toBe('North prod');
    expect(names.listed('beta', KEY)).toBeUndefined();
    expect(names.listed('acme', OTHER_KEY)).toBeUndefined();
    expect(names.get('acme', KEY)).toBe(NAME);
    store.set({ connections: [connection('acme', KEY, 'North')] });
    expect(names.listed('acme', KEY)).toBe('North');
  });

  it('tell a listener when the list gives a connection another name, names one, or drops one, and not when only its state changes', () => {
    const names = new ConnectionNames();
    const store = listed(['acme', KEY, NAME]);
    names.follow(store);
    const heard: Array<string | undefined> = [];
    names.onListed(() => {
      heard.push(names.listed('acme', KEY));
    });

    store.set({ connections: [connection('acme', KEY, NAME, 'connecting')] });
    expect(heard).toEqual([]);

    store.set({
      connections: [
        connection('acme', KEY, NAME, 'connecting'),
        connection('acme', OTHER_KEY, 'other'),
      ],
    });
    store.set({
      connections: [connection('acme', KEY, 'North prod'), connection('acme', OTHER_KEY, 'other')],
    });
    store.set({ connections: [connection('acme', OTHER_KEY, 'other')] });

    expect(heard).toEqual([NAME, 'North prod', undefined]);
  });

  it('are no longer followed once the list is let go', () => {
    const names = new ConnectionNames();
    const store = listed(['acme', KEY, NAME]);
    const stop = names.follow(store);
    let told = 0;
    names.onListed(() => {
      told += 1;
    });

    stop();
    store.set({ connections: [connection('acme', KEY, 'North prod')] });

    expect(told).toBe(0);
    expect(names.listed('acme', KEY)).toBeUndefined();
  });

  it('are none for a connection the host gave no name: the placeholder it is listed by says nothing of what a page calls it', () => {
    const names = new ConnectionNames();
    const store = connectionStore([
      { ...connection('acme', KEY, 'Unnamed connection'), unnamed: true },
    ]);
    names.follow(store);
    const heard: Array<string | undefined> = [];
    names.onListed(() => {
      heard.push(names.listed('acme', KEY));
    });
    expect(names.listed('acme', KEY)).toBeUndefined();

    store.set({ connections: [connection('acme', KEY, 'North prod')] });

    expect(heard).toEqual(['North prod']);
  });

  it('are told to a listener until it takes itself off', () => {
    const names = new ConnectionNames();
    const store = listed(['acme', KEY, NAME]);
    names.follow(store);
    const told = vi.fn();
    const off = names.onListed(told);

    store.set({ connections: [connection('acme', KEY, 'North prod')] });
    off();
    store.set({ connections: [connection('acme', KEY, 'North')] });

    expect(told).toHaveBeenCalledTimes(1);
  });
});

describe('connectionNameOf', () => {
  const learned = (): ConnectionNames => {
    const names = new ConnectionNames();
    names.learn('acme', KEY, 'learned');
    return names;
  };

  it("is the name the page's own lane says, whatever the window has learned", () => {
    expect(connectionNameOf([face('Cluster', NAME, 'connection')], learned(), 'acme', KEY)).toBe(
      NAME,
    );
  });

  it('is the name the window has learned for the connection when the lane says none of it', () => {
    expect(connectionNameOf(undefined, learned(), 'acme', KEY)).toBe('learned');
    expect(connectionNameOf([face('Zone', 'All zones')], learned(), 'acme', KEY)).toBe('learned');
  });

  it('is none when the lane says it has none, though the window learned one: a marked face with no text', () => {
    expect(
      connectionNameOf([face('Cluster', ' ', 'connection')], learned(), 'acme', KEY),
    ).toBeUndefined();
  });

  it("is the name the host gave when the lane says it has none: the lane's silence does not take the host's name back", () => {
    const names = learned();
    names.give('acme', KEY, 'North prod');

    expect(connectionNameOf([face('Cluster', ' ', 'connection')], names, 'acme', KEY)).toBe(
      'North prod',
    );
  });

  it('is none when nothing says it: no lane and no connection, or a connection the window has not learned the name of', () => {
    expect(connectionNameOf(undefined, learned(), 'acme', undefined)).toBeUndefined();
    expect(connectionNameOf(undefined, learned(), 'acme', OTHER_KEY)).toBeUndefined();
  });

  it("is the lane's name for a route that names no connection: a plugin that chose its first connection itself says which", () => {
    expect(connectionNameOf([face('Connection', NAME)], learned(), 'acme', undefined)).toBe(NAME);
  });
});

describe('the name the host gave a connection', () => {
  it('stays the name the window says the connection by when the list drops it, and no lane replaces it: a lane is the name only until the host has given one', () => {
    const names = new ConnectionNames();
    const store = connectionStore([connection('acme', KEY, 'North prod')]);
    names.follow(store);
    names.learn('acme', KEY, NAME);
    names.give('acme', KEY, 'North prod');
    store.set({ connections: [] });

    expect(names.listed('acme', KEY)).toBeUndefined();
    expect(names.named('acme', KEY)).toBe('North prod');
    names.learn('acme', KEY, NAME);
    expect(names.get('acme', KEY, NAME)).toBe('North prod');
    expect(connectionNameOf([face('Cluster', NAME, 'connection')], names, 'acme', KEY)).toBe(
      'North prod',
    );
  });

  it('is none for a connection the host never named: the lane says it, the latest is the one, and an empty text gives nothing', () => {
    const names = new ConnectionNames();
    names.learn('acme', KEY, 'one');
    names.give('acme', KEY, '  ');

    expect(names.get('acme', KEY, 'two')).toBe('two');
    expect(names.get('acme', KEY)).toBe('one');
    expect(names.named('acme', KEY)).toBeUndefined();
  });
});

describe('said', () => {
  it('puts the name where the LAST qualifier is the key, leaves the rest as they are, and leaves the key out when no name is known', () => {
    expect(said(['east', KEY], KEY, NAME)).toEqual(['east', NAME]);
    expect(said(['east', KEY], KEY, undefined)).toEqual(['east']);
    expect(said([KEY, 'east'], KEY, NAME)).toEqual([KEY, 'east']);
    expect(said(['east'], KEY, NAME)).toEqual(['east']);
    expect(said([KEY], undefined, undefined)).toEqual([KEY]);
  });
});

/** A face as a build before the names saved it: the key is the scope's label, a crumb and a facet. */
const keyed = (over: Partial<Face> = {}): Face =>
  Object.freeze({
    title: 'Widgets',
    icon: 'box',
    scope: Object.freeze({ id: KEY, label: KEY }),
    path: Object.freeze([
      Object.freeze({ label: 'Acme' }),
      Object.freeze({ label: KEY }),
      Object.freeze({ label: 'Widgets' }),
    ]),
    facets: Object.freeze([KEY]),
    pluginName: 'Acme',
    singleton: false,
    identity: 'key' as const,
    ...over,
  });

const at = (connection?: string): Route => ({
  plugin: 'acme',
  contribution: 'widgets',
  params: connection === undefined ? {} : { connection },
});

describe('a face a saved tab comes back with', () => {
  it("loses the key a build before the names saved in it: no label, no crumb and no facet that is the key, and the scope's id stays", () => {
    const restored = restoredFace(keyed(), at(KEY), new ConnectionNames());

    expect(restored.scope).toEqual({ id: KEY, label: '' });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', 'Widgets']);
    expect(restored.facets).toEqual([]);
    // The key is the scope's id and nowhere else: nothing the face holds apart from it says it.
    expect(JSON.stringify({ ...restored, scope: undefined })).not.toContain(KEY);
  });

  it('has a name that a page alone said of its connection only until the list is read without it, also where the plugin starts again', () => {
    const said = keyed({
      scope: Object.freeze({ id: KEY, label: 'north' }),
      facets: Object.freeze(['north']),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: 'north' }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      context: Object.freeze({
        plugin: Object.freeze({ id: 'acme', name: 'Acme' }),
        connection: Object.freeze({ id: KEY, name: '' }),
      }),
    });
    const names = new ConnectionNames();
    expect(restoredFace(said, at(KEY), names)).toEqual(said);
    expect(names.named('acme', KEY)).toBeUndefined();

    const store = connectionStore([connection('acme', 'north-1', 'north')]);
    names.follow(store);
    const restored = restoredFace(said, at(KEY), names);
    expect(restored.scope).toEqual({ id: KEY, label: '' });
    expect(JSON.stringify(restored)).not.toContain('north');
    expect(names.get('acme', KEY)).toBeUndefined();
  });

  it('learns and lets go of the whole of a long name that a page said, which the label of the scope holds clipped', () => {
    const long = 'arn:aws:eks:eu-west-1:123456789012:cluster/payments';
    const said = keyed({
      scope: Object.freeze({ id: KEY, label: clip(long, LIMITS.scopeLabel) }),
      facets: Object.freeze(['Widgets', long]),
      path: Object.freeze(['Acme', long, 'Widgets'].map((label) => Object.freeze({ label }))),
      context: Object.freeze({
        plugin: Object.freeze({ id: 'acme', name: 'Acme' }),
        connection: Object.freeze({ id: KEY, name: '' }),
      }),
    });
    const names = new ConnectionNames();
    expect(restoredFace(said, at(KEY), names)).toEqual(said);
    expect(names.get('acme', KEY)).toBe(long);

    names.follow(connectionStore([connection('acme', 'north-1', 'north')]));
    const restored = restoredFace(said, at(KEY), names);
    expect(restored.scope).toEqual({ id: KEY, label: '' });
    expect(restored.path.map(({ label }) => label)).toEqual(['Acme', 'Widgets']);
    expect(restored.facets).toEqual(['Widgets']);

    // An overview's path ends with its connection.
    const overview = { ...said, path: said.path.slice(0, 2) };
    expect(restoredFace(overview, at(KEY), names).path.map(({ label }) => label)).toEqual(['Acme']);
  });

  it("keeps a name that is the key: a profile is called by its key, and the tab's context says that it is the name", () => {
    for (const key of ['acme-production', 'acme-production-in-eu-west-one']) {
      const names = new ConnectionNames();
      const saved = keyed({
        scope: Object.freeze({ id: key, label: clip(key, LIMITS.scopeLabel) }),
        path: Object.freeze([
          Object.freeze({ label: 'Acme' }),
          Object.freeze({ label: key }),
          Object.freeze({ label: 'Widgets' }),
        ]),
        facets: Object.freeze([key]),
        context: { connection: { id: key, name: key } },
      });
      expect(restoredFace(saved, at(key), names)).toEqual(saved);
      expect(names.named('acme', key)).toBe(key);
    }
  });

  it('keeps the name a build with the names saved, and teaches the window it, so the tab keeps it when its plugin has loaded', () => {
    const names = new ConnectionNames();
    const saved = keyed({
      scope: Object.freeze({ id: KEY, label: NAME }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: NAME }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([NAME]),
    });

    expect(restoredFace(saved, at(KEY), names)).toBe(saved);
    expect(names.get('acme', KEY)).toBe(NAME);
    names.learn('acme', KEY, 'the name its source gave');
    expect(names.get('acme', KEY, 'the name its source gave')).toBe(NAME);
  });

  it('puts the name a window has learned where a crumb or a facet is the key', () => {
    const names = new ConnectionNames();
    names.learn('acme', KEY, NAME);
    const restored = restoredFace(keyed(), at(KEY), names);

    expect(restored.scope).toEqual({ id: KEY, label: NAME });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', NAME, 'Widgets']);
    expect(restored.facets).toEqual([NAME]);
  });

  it("says the name the host's list gives where the face holds another (a rename made while the tab was kept), in its scope, its crumb and its qualifier, and is the same face once it says it", () => {
    const names = new ConnectionNames();
    names.follow(connectionStore([connection('acme', KEY, 'North prod')]));
    const saved = keyed({
      scope: Object.freeze({ id: KEY, label: NAME }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: NAME }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([NAME]),
    });

    const restored = restoredFace(saved, at(KEY), names);

    expect(restored.scope).toEqual({ id: KEY, label: 'North prod' });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', 'North prod', 'Widgets']);
    expect(restored.facets).toEqual(['North prod']);
    expect(names.named('acme', KEY)).toBe('North prod');
    expect(restoredFace(restored, at(KEY), names)).toBe(restored);
  });

  it("says the name the host's list gives where the face says no connection (it was saved before the connection had one), keeping the scope's id, and is the same face once it says it", () => {
    const names = new ConnectionNames();
    const nameless = restoredFace(keyed(), at(KEY), names);
    expect(nameless.scope).toEqual({ id: KEY, label: '' });
    expect(restoredFace(nameless, at(KEY), names)).toBe(nameless);

    names.follow(connectionStore([connection('acme', KEY, 'North prod')]));
    const restored = restoredFace(nameless, at(KEY), names);

    expect(restored.scope).toEqual({ id: KEY, label: 'North prod' });
    expect(names.named('acme', KEY)).toBe('North prod');
    expect(restoredFace(restored, at(KEY), names)).toBe(restored);
  });

  it('says the name the list gives in the crumb and the qualifier that hold a long name whole while the scope holds it clipped, clips it in the scope as the tab model does, and leaves the other labels', () => {
    const names = new ConnectionNames();
    names.follow(connectionStore([connection('acme', KEY, LONG_NEW)]));
    const saved = keyed({
      scope: Object.freeze({ id: KEY, label: clip(LONG_OLD, LIMITS.scopeLabel) }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: LONG_OLD }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze(['eu-west-1', LONG_OLD]),
    });

    const restored = restoredFace(saved, at(KEY), names);

    expect(restored.scope).toEqual({ id: KEY, label: clip(LONG_NEW, LIMITS.scopeLabel) });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', LONG_NEW, 'Widgets']);
    expect(restored.facets).toEqual(['eu-west-1', LONG_NEW]);
    expect(restoredFace(restored, at(KEY), names)).toEqual(restored);
  });

  it('is the face as it was saved when the list gives the long name it already says, and clips in the scope the long name a window has learned where the face says the key', () => {
    const names = new ConnectionNames();
    names.follow(connectionStore([connection('acme', KEY, LONG_OLD)]));
    const saved = keyed({
      scope: Object.freeze({ id: KEY, label: clip(LONG_OLD, LIMITS.scopeLabel) }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: LONG_OLD }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([LONG_OLD]),
    });
    expect(restoredFace(saved, at(KEY), names)).toEqual(saved);

    const learned = new ConnectionNames();
    learned.learn('acme', KEY, LONG_OLD);
    const restored = restoredFace(keyed(), at(KEY), learned);
    expect(restored.scope).toEqual({ id: KEY, label: clip(LONG_OLD, LIMITS.scopeLabel) });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', LONG_OLD, 'Widgets']);
    expect(restored.facets).toEqual([LONG_OLD]);
  });

  it('says a name that is the clip of the long name the face holds whole in its crumb and qualifier, though its scope already holds that clip', () => {
    const clipped = clip(LONG_OLD, LIMITS.scopeLabel);
    const names = new ConnectionNames();
    names.follow(connectionStore([connection('acme', KEY, clipped)]));
    const saved = keyed({
      scope: Object.freeze({ id: KEY, label: clipped }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: LONG_OLD }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([LONG_OLD]),
    });

    const restored = restoredFace(saved, at(KEY), names);

    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', clipped, 'Widgets']);
    expect(restored.facets).toEqual([clipped]);
  });

  it('is the same face when the route names no connection or the face holds no key', () => {
    const plain = keyed({
      scope: undefined,
      path: Object.freeze([Object.freeze({ label: 'Acme' })]),
      facets: Object.freeze([]),
    });
    expect(restoredFace(plain, at(), new ConnectionNames())).toBe(plain);
    expect(restoredFace(plain, at(KEY), new ConnectionNames())).toBe(plain);
  });
});

// The face the host makes from a route, and the strings the tab model makes of it: the surfaces of the shell (the strip's label, accessible name and tooltip, the status bar's path) read the face and nothing else.
describe('through the tab model, with a key that is not a name', () => {
  const entry = (): PluginEntry => ({
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme(),
  });
  const loading: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'loading' };

  function world(entries: readonly PluginEntry[], names = new ConnectionNames()) {
    const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
    const frames = new Published<FrameV1>();
    const contributions = createContributions({ plugins, frames, names });
    let counter = 0;
    const tabs = createTabsStore({
      contributions,
      newId: () => {
        counter += 1;
        return `t${String(counter)}`;
      },
    });
    const lane = (
      route: Route,
      name: string,
      path: readonly string[] = ['Acme', name, 'Widgets'],
    ): void => {
      frames.publish(routeKey(route), {
        tab: { title: 'Widgets', icon: 'box' },
        path,
        scope: [face('Connection', name)],
      });
    };

    return { tabs, frames, names, lane, contributions };
  }

  /** Every string the strip and the status bar draw of every tab, and the tab model's own record of them. */
  function drawn(w: ReturnType<typeof world>): string[] {
    const state = w.tabs.getSnapshot();
    const out: string[] = [];
    for (const id of state.order) {
      const identity = w.tabs.selectors.identity(state, id);
      if (identity !== undefined) {
        out.push(
          identity.title,
          identity.qualifier,
          identity.label,
          identity.name,
          identity.shortTitle,
          ...identity.place,
          ...identity.parts,
          ...identity.path.map((crumb) => crumb.label),
        );
      }
    }

    for (const item of w.tabs.selectors.strip(state)) {
      out.push(
        item.scope,
        item.identity.label,
        item.identity.name,
        ...item.identity.place,
        item.context.plugin?.name ?? '',
        item.context.connection?.name ?? '',
        item.context.resource?.name ?? '',
      );
    }

    return out;
  }

  const keysIn = (strings: readonly string[]): string[] =>
    strings.filter((text) => text.includes(KEY) || text.includes(OTHER_KEY));

  it('says the name of each tab in its label, its accessible name and its tooltip, and the key nowhere: two tabs of one page are told apart by their names', () => {
    const w = world([entry()]);
    const first = at(KEY);
    const second = at(OTHER_KEY);
    w.lane(first, NAME);
    w.lane(second, 'other', ['Acme', 'other', 'Widgets']);
    w.tabs.open({ route: first }, { how: 'new' });
    w.tabs.open({ route: second }, { how: 'new' });

    const strings = drawn(w);
    expect(keysIn(strings)).toEqual([]);
    expect(strings.join('\n')).toContain(NAME);
    expect(strings.join('\n')).toContain('other');
    const state = w.tabs.getSnapshot();
    expect(state.order.map((id) => w.tabs.selectors.identity(state, id)?.label)).toEqual([
      `Widgets · ${NAME}`,
      'Widgets · other',
    ]);
  });

  it('says no connection for a tab whose page has not published its lane: no name is known, and a tab then reads as a tab of no connection', () => {
    const w = world([entry()]);
    w.tabs.open({ route: at(KEY) }, { how: 'new' });
    w.tabs.open({ route: at(OTHER_KEY) }, { how: 'new' });

    expect(keysIn(drawn(w))).toEqual([]);
    const state = w.tabs.getSnapshot();
    expect(state.order.map((id) => w.tabs.selectors.identity(state, id)?.label)).toEqual([
      'Widgets',
      'Widgets',
    ]);
  });

  it('says the name at once when the page publishes it after the tab was opened, and a tab of the same connection that was never drawn has it from what the window learned', () => {
    const w = world([entry()]);
    w.tabs.open({ route: at(KEY) }, { how: 'new' });
    expect(keysIn(drawn(w))).toEqual([]);

    // What a mounted page does: it publishes its frame and the host remembers the name for the connection.
    w.lane(at(KEY), NAME);
    w.names.learn('acme', KEY, NAME);
    w.tabs.open(
      { route: { plugin: 'acme', contribution: 'gadgets', params: { connection: KEY } } },
      { how: 'background' },
    );

    const strings = drawn(w);
    expect(keysIn(strings)).toEqual([]);
    expect(strings.filter((text) => text.includes(NAME)).length).toBeGreaterThan(2);
    const state = w.tabs.getSnapshot();
    expect(state.order.map((id) => w.tabs.selectors.identity(state, id)?.place)).toEqual([
      ['Widgets'],
      ['Gadgets'],
    ]);
    expect(state.order.map((id) => state.tabs[id]?.face.scope?.label)).toEqual([NAME, NAME]);
    // What is kept of the connection itself says only a name that the host gave.
    expect(state.order.map((id) => state.tabs[id]?.face.context?.connection?.name)).toEqual([
      '',
      '',
    ]);
  });

  it('says nothing of the key while its plugin is loading, for a tab that was just opened at it', () => {
    const w = world([loading]);
    w.tabs.open({ route: at(KEY) }, { how: 'new' });

    expect(keysIn(drawn(w))).toEqual([]);
  });

  it("keeps the scope's id as the key: it is how two tabs of one place are one, and it is never drawn", () => {
    const w = world([entry()]);
    w.tabs.open({ route: at(KEY) }, { how: 'new' });
    const first = w.tabs.getSnapshot();
    const tab = first.tabs[first.order[0] ?? ''];

    expect(tab?.face.scope).toEqual({ id: KEY, label: '' });
    expect(tab?.location.key).toContain(KEY);
  });
});

// No code in the shell may build a string a person reads from a route's connection parameter: it says the name (this module) or nothing. A file that reads the parameter at all is named here with what it
// reads it for, so a new reader is a decision of its author and a reviewer's, never an accident.
describe("the files that read a route's connection parameter", () => {
  const ROOT = path.resolve(__dirname, '../../..');
  /** The ways a file reads the parameter: the helper, a member (`params.connection`, `params?.connection`, `params['connection']`) and a destructuring of the parameters. */
  const READ =
    /\bconnectionOf\(|\bparams\??\.connection\b|\bparams\?*\[['"]connection['"]\]|\{[^{}]*\bconnection\b[^{}]*\}\s*=\s*[\w.?]*\bparams\b/;
  const SKIP =
    /(?:\.test\.tsx?|\.d\.ts)$|[\\/](?:probes|e2e|fixture|testing)[\\/]|[\\/]testing\.tsx?$/;

  const ALLOWED: Readonly<Record<string, string>> = {
    'graph/route.ts':
      "reads the connection the Graph page is about from its route and writes it back: the key is the plugin's id for it, sent to the graph history and compared with the window's list, and never drawn (the page says the connection's name, which the list gives)",
    'shell/connections/connectionName.ts':
      'the naming module: a saved face holds the key of its route, and the key is taken out of it here',
    'shell/core/tabs/area.ts':
      'says which connection a tab stays in, where the host does not: the key is compared, never displayed',
    'plugins/host/connections/actions.ts':
      "opens a tab's page in another connection and a plugin's first page in one: the route it makes carries the key the person chose, and a tab already in that connection is left alone",
    'plugins/host/connections/moves.tsx':
      'finds the pages of a connection that now reaches another system, and writes the key into the route a tab goes back to; the key is compared and carried, never drawn',
    'plugins/host/connections/reach.ts':
      'counts the tabs and the live sessions of the bottom panel that are in one connection, for the question a disconnect asks: the number is drawn, never the key',
    'plugins/host/context/connection.ts':
      "resolves the connection of the page on screen once: the key its route names, the key it is read in and the key the loaded list proves, for the window's record and its readers; the key is compared, never displayed",
    'plugins/host/context/contributions.ts':
      "makes a face from a route: the key is the scope's id and never a label; `complete` opens a page in the connection of the tab it is opened from; `inOnlyConnection` writes the only one into it",
    'plugins/host/connections/naming.ts':
      'writes the only connection of a plugin into the routes that name none; the key is compared, never displayed',
    'plugins/host/extensions/extensionMenuNavigation.ts':
      'checks that a terminal menu opens or selects the detail in the originating connection; the key is compared, never displayed',
    'plugins/host/PluginHost.tsx':
      "tells a page's hook the connection it is read in, opens a link, and carries the connection of the plugin a sidebar was last shown for",
    'plugins/host/together/host.ts':
      'ticks the connection of the page on screen in the list of several, and starts from the values chosen in it: the key is compared and carried, never drawn',
    'plugins/host/together/route.ts':
      'says which list of several connections a route is at: the parameter is only looked for, as a route with one is no such list',
    'plugins/host/palette/palette.ts':
      "opens a place in the connection it was last used in, and compares a chip's id with the key: what is drawn is the name",
    'plugins/host/panel/panel.ts': 'addresses a route a session of the bottom panel can open again',
    'plugins/host/pages/newTabRoute.ts':
      'says the place an empty tab stands in, which its page then names by the name of the connection',
    'plugins/host/pages/sidebarMount.ts':
      'checks an owner sidebar against the connected inventory; a view face shows the connection name if known, never the route key',
  };

  function sources(directory: string, out: string[] = []): string[] {
    for (const name of readdirSync(directory)) {
      const file = path.join(directory, name);
      if (statSync(file).isDirectory()) {
        if (name !== 'node_modules') {
          sources(file, out);
        }
      } else if (/\.tsx?$/.test(name) && !SKIP.test(file)) {
        out.push(file);
      }
    }

    return out;
  }

  const readers = sources(ROOT)
    .filter((file) => READ.test(readFileSync(file, 'utf8')))
    .map((file) => path.relative(ROOT, file).split(path.sep).join('/'))
    .sort();

  it("are the ones that open, address or make a face of a route, and no other: the shell's surfaces read the face", () => {
    expect(readers.filter((file) => ALLOWED[file] === undefined)).toEqual([]);
  });

  it('are all still readers: a file that stopped reading it leaves the list', () => {
    expect(Object.keys(ALLOWED).filter((file) => !readers.includes(file))).toEqual([]);
  });

  it('are found by a pattern that holds every way of reading it, and nothing else', () => {
    for (const line of [
      'connectionOf(route)',
      'route.params.connection',
      'route.params?.connection',
      "route.params['connection']",
      'route.params["connection"]',
      'const { connection } = route.params;',
      'const { name, connection: key } = params;',
    ]) {
      expect(READ.test(line), line).toBe(true);
    }

    for (const line of [
      'const connectionName = laneNameOf(lane);',
      'params.connectionTimeout',
      'const { connectionName } = props;',
      'route.connection',
    ]) {
      expect(READ.test(line), line).toBe(false);
    }
  });
});

describe("what a plugin's lane and a saved face can hold that is not a name (C1g)", () => {
  const ready: readonly PluginEntry[] = [
    { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
  ];
  const plugins: PluginSource = { getSnapshot: () => ready, subscribe: () => () => undefined };

  it('skips a face that is not valid, marked or not: it is not the connection, and a valid face after it is', () => {
    const invalid = { label: 7, icon: 'server', text: 'wrong', role: 'connection' };
    expect(laneNameOf([invalid])).toBeUndefined();
    expect(laneNameOf([invalid, face('Connection', NAME)])).toBe(NAME);
    expect(
      laneNameOf([
        { label: 'Cluster', icon: 'server', role: 'connection' },
        face('Connection', NAME),
      ]),
    ).toBe(NAME);
  });

  it('says there is NO name for a marked face with no text, which is not the lane saying nothing', () => {
    expect(laneNameOf([face('Cluster', '  ', 'connection')])).toBeNull();
    expect(laneNameOf([face('Zone', 'x')])).toBeUndefined();
  });

  it('does not put a name learned before in the place of a marked face that says it has none', () => {
    const names = new ConnectionNames();
    names.learn('acme', KEY, NAME);
    const frames = new Published<FrameV1>();
    const contributions = createContributions({ plugins, frames, names });
    const route = at(KEY);
    expect(contributions.describe(route)?.scope).toEqual({ id: KEY, label: NAME });

    frames.publish(routeKey(route), {
      tab: { title: 'Widgets', icon: 'box' },
      path: ['Acme', 'Widgets'],
      scope: [face('Cluster', ' ', 'connection')],
    });
    expect(contributions.describe(route)?.scope).toEqual({ id: KEY, label: '' });
  });

  it("keeps the first and the last crumb of a path when they equal the key: the plugin's own name and the page's own title are not the connection", () => {
    expect(pathSaid(['Widgets', 'Widgets', 'Widgets'], 'Widgets', 'north')).toEqual([
      'Widgets',
      'north',
      'Widgets',
    ]);
    expect(pathSaid(['Acme', KEY, 'Widgets'], KEY, undefined)).toEqual(['Acme', 'Widgets']);
    expect(pathSaid(['Acme', KEY], KEY, NAME)).toEqual(['Acme', KEY]);
    // A page that has no name yet says a word in its place.
    expect(pathSaid(['Acme', 'Loading…', 'Widgets'], KEY, NAME)).toEqual(['Acme', NAME, 'Widgets']);
    expect(pathSaid(['Acme', 'Loading…', 'Widgets'], KEY, undefined)).toEqual(['Acme', 'Widgets']);
    expect(pathSaid(['Acme', 'Widgets'], undefined, NAME)).toEqual(['Acme', 'Widgets']);
    const saved = keyed({
      path: Object.freeze([Object.freeze({ label: 'Acme' }), Object.freeze({ label: 'Widgets' })]),
    });
    expect(
      restoredFace(saved, at('Widgets'), new ConnectionNames()).path.map((crumb) => crumb.label),
    ).toEqual(['Acme', 'Widgets']);
  });

  it('puts the name where the second crumb is the name the page itself gave the connection, and in no other crumb: a resource or a list may be called like it', () => {
    expect(pathSaid(['Acme', 'north', 'Widgets'], KEY, 'North prod', 'north')).toEqual([
      'Acme',
      'North prod',
      'Widgets',
    ]);
    expect(pathSaid(['Acme', 'north', 'Gadgets', 'north'], KEY, 'North prod', 'north')).toEqual([
      'Acme',
      'North prod',
      'Gadgets',
      'north',
    ]);
    expect(pathSaid(['Acme', 'Clusters', 'north'], KEY, 'North prod', 'north')).toEqual([
      'Acme',
      'Clusters',
      'north',
    ]);
    expect(pathSaid(['Acme', 'north'], KEY, 'North prod', 'north')).toEqual(['Acme', 'north']);
    expect(pathSaid(['Acme', 'north', 'Widgets'], KEY, 'North prod')).toEqual([
      'Acme',
      'north',
      'Widgets',
    ]);
  });

  it('does not take a label clipped to fit for a name: a key longer than a label may be is the key still', () => {
    const long = 'production-eu-west-1-cluster-57a082bd74';
    const clipped = `${long.slice(0, 23).trimEnd()}…`;
    const names = new ConnectionNames();
    // The tab model clips the scope's label and nothing else of a face.
    const saved = keyed({
      scope: Object.freeze({ id: long, label: clipped }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: long }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([long]),
    });
    const restored = restoredFace(saved, at(long), names);

    expect(restored.scope).toEqual({ id: long, label: '' });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', 'Widgets']);
    expect(restored.facets).toEqual([]);
    expect(names.get('acme', long)).toBeUndefined();
  });

  it('keeps a name that begins like a short key: only the key clipped to a label is the key', () => {
    const names = new ConnectionNames();
    const saved = keyed({
      scope: Object.freeze({ id: 'production', label: 'prod…' }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: 'prod…' }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze(['prod…']),
    });
    const restored = restoredFace(saved, at('production'), names);

    expect(restored.scope).toEqual({ id: 'production', label: 'prod…' });
    expect(names.get('acme', 'production')).toBe('prod…');
    expect(restored).toBe(saved);
  });

  it('reads only where a build before the names put the connection: a list, a resource or a page called like the key is not the connection', () => {
    const key = 'Widgets';
    // A face of that build, as the tab model keeps it (equal qualifiers are taken once): the key is the scope's label, the crumb after the plugin's and the last qualifier.
    const saved = keyed({
      scope: Object.freeze({ id: key, label: key }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: key }),
        Object.freeze({ label: 'Widgets' }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze(['Widgets']),
    });
    const restored = restoredFace(saved, at(key), new ConnectionNames());

    expect(restored.scope).toEqual({ id: key, label: '' });
    expect(restored.path.map((crumb) => crumb.label)).toEqual(['Acme', 'Widgets', 'Widgets']);
    expect(restored.facets).toEqual([]);

    // A plugin's own path has no crumb for the connection: nothing in it is taken for one. A face with no scope has no key in it.
    const plain = keyed({
      scope: Object.freeze({ id: key, label: key }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: 'Workloads' }),
        Object.freeze({ label: 'Widgets' }),
      ]),
      facets: Object.freeze([]),
    });
    expect(
      restoredFace(plain, at(key), new ConnectionNames()).path.map((crumb) => crumb.label),
    ).toEqual(['Acme', 'Workloads', 'Widgets']);
    const bare = keyed({ scope: undefined });
    expect(restoredFace(bare, at(key), new ConnectionNames())).toBe(bare);
  });

  it('leaves a face of this build as it is, whatever it holds that is called like the key: a face with no name says no connection, and its list, page and resource are its own', () => {
    const key = 'Widgets';
    const saved = keyed({
      scope: Object.freeze({ id: key, label: '' }),
      path: Object.freeze([
        Object.freeze({ label: 'Acme' }),
        Object.freeze({ label: 'Widgets' }),
        Object.freeze({ label: 'alpha' }),
      ]),
      facets: Object.freeze(['Widgets']),
    });
    expect(restoredFace(saved, at(key), new ConnectionNames())).toBe(saved);
  });

  it('is given a face as the tab model keeps it: a saved session of this build whose list and resource are called like the key comes back as it was saved', () => {
    const loading: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'loading' }];
    const source: PluginSource = { getSnapshot: () => loading, subscribe: () => () => undefined };
    const contributions = createContributions({
      plugins: source,
      frames: new Published<FrameV1>(),
    });
    const route = { plugin: 'acme', contribution: 'widgets', params: { connection: 'Widgets' } };
    const saved = {
      id: 't1',
      route,
      key: 'acme:Widgets:widgets',
      face: {
        title: 'alpha · Item',
        icon: 'box',
        scope: { id: 'Widgets', label: '' },
        path: [{ label: 'Acme' }, { label: 'Widgets' }, { label: 'alpha' }],
        facets: ['Widgets', 'Widgets'],
        pluginName: 'Acme',
        singleton: false,
        identity: 'key',
      },
      pinned: false,
      history: { entries: [route], index: 0 },
    };
    const result = restoreTabs(
      { version: STATE_VERSION, active: 't1', tabs: [saved] },
      { contributions },
    );
    if (!result.ok) {
      throw new Error(`not restored: ${result.reason}`);
    }

    expect(result.state.tabs.t1?.face.path.map((crumb) => crumb.label)).toEqual([
      'Acme',
      'Widgets',
      'alpha',
    ]);
    expect(result.state.tabs.t1?.face.facets).toEqual(['Widgets']);
  });

  it('skips a face with no glyph, as it skips one with no text: the contract requires all three', () => {
    expect(
      laneNameOf([
        { label: 'Cluster', text: 'wrong', role: 'connection' },
        face('Connection', NAME),
      ]),
    ).toBe(NAME);
    expect(laneNameOf([{ label: 'Connection', icon: 7, text: 'wrong' }])).toBeUndefined();
  });

  it('tells a tab described before the tab whose page names the connection the name in the same pass: a background tab earlier in the strip', () => {
    const frames = new Published<FrameV1>();
    let counter = 0;
    const tabs = createTabsStore({
      contributions: createContributions({ plugins, frames }),
      newId: () => {
        counter += 1;
        return `t${String(counter)}`;
      },
    });
    const shown: Route = { plugin: 'acme', contribution: 'gadgets', params: { connection: KEY } };
    tabs.open({ route: at(KEY) }, { how: 'new' });
    tabs.open({ route: shown }, { how: 'new' });
    frames.publish(routeKey(shown), {
      tab: { title: 'Gadgets', icon: 'box' },
      path: ['Acme', NAME, 'Gadgets'],
      scope: [face('Cluster', NAME, 'connection')],
    });

    const state = tabs.getSnapshot();
    expect(state.order.map((id) => tabs.selectors.identity(state, id)?.name)).toEqual([
      `Widgets, ${NAME}`,
      `Gadgets, ${NAME}`,
    ]);
  });
});

// The lane as the shell draws it (HM1): every face copied member by member, and the face that says the connection made a control by the picker the host makes of it.
describe('the lane the shell draws', () => {
  const picker = {
    title: 'Connections',
    placeholder: 'Search connections',
    empty: 'No connections',
    icon: 'server' as const,
    options: [],
    current: undefined,
    onChoose: () => undefined,
  };

  it('gives the picker to the marked face only, whatever its label, and to no other', () => {
    const lane = laneFor(
      [
        { label: 'Scope', icon: 'folder-tree', text: 'Everything' },
        { label: 'Where', icon: 'server', text: 'north', role: 'connection' },
      ],
      () => picker,
    );

    expect(lane?.map((face) => face.picker !== undefined)).toEqual([false, true]);
  });

  it("reads a plugin built before the marker by the face labelled Connection, and offers the maker that face's glyph and text", () => {
    const seen: Array<{ icon: string; text: string }> = [];
    const lane = laneFor([{ label: 'Connection', icon: 'server', text: 'north' }], (face) => {
      seen.push(face);
      return picker;
    });

    expect(lane?.[0]?.picker).toBe(picker);
    expect(seen[0]).toMatchObject({ icon: 'server', text: 'north' });
  });

  it("never hands on a plugin's own object: a member a plugin adds to a face (a picker of its own) is not drawn", () => {
    const smuggled = {
      label: 'Connection',
      icon: 'server',
      text: 'north',
      role: 'connection',
      picker: { ...picker, title: 'Mine' },
      extra: 1,
    } as unknown as ShellScopeFace;
    const lane = laneFor([smuggled], undefined);

    expect(lane).toEqual([
      { label: 'Connection', icon: 'server', text: 'north', role: 'connection' },
    ]);
  });

  it('leaves a face that is not valid out, makes no picker without a maker, and is none when the page published no lane', () => {
    expect(
      laneFor(
        [
          { label: 'x' } as unknown as ShellScopeFace,
          { label: 'Connection', icon: 'server', text: 'a', role: 'connection' },
        ],
        undefined,
      )?.length,
    ).toBe(1);
    expect(
      laneFor(
        [{ label: 'Connection', icon: 'server', text: 'a', role: 'connection' }],
        undefined,
      )?.[0]?.picker,
    ).toBeUndefined();
    expect(laneFor(undefined, () => picker)).toBeUndefined();
  });

  const NAMED = { visual: 'conn:acme/north', name: 'North prod' };

  it("says the name the host's list gives in the face that says the connection, and in no other face, and makes the picker from it: a lane that was published before a rename says the new name at once", () => {
    const seen: string[] = [];
    const lane = laneFor(
      [face('Zone', 'All zones'), face('Cluster', NAME, 'connection')],
      (made) => {
        seen.push(made.text);
        return picker;
      },
      { name: 'North prod', identity: NAMED },
    );
    expect(lane?.map((each) => each.identity)).toEqual([undefined, NAMED]);

    expect(lane?.map((each) => each.text)).toEqual(['All zones', 'North prod']);
    expect(seen).toEqual(['North prod']);
    expect(
      laneFor([face('Connection', NAME)], undefined, { name: 'North prod' })?.map(
        (each) => each.text,
      ),
    ).toEqual(['North prod']);
    expect(
      laneFor([face('Zone', 'All zones')], undefined, { name: 'North prod' })?.map(
        (each) => each.text,
      ),
    ).toEqual(['All zones']);
    expect(
      laneFor([face('Cluster', NAME, 'connection')], undefined, undefined)?.map(
        (each) => each.text,
      ),
    ).toEqual([NAME]);
  });
});

// The faces of a lane that are the control of a scope dimension (SC1): a face names a dimension, and when the window says it is one its plugin declared, the host writes the face's text from what is chosen and gives it the picker of the dimension's values (what the window makes of a name: `ScopeControls`).
// A face that names no dimension the window makes a control of is text, as the plugin wrote it.
describe('the faces that are the control of a scope dimension (SC1)', () => {
  const zones: ScopeDimensionV1 = {
    dimension: 'zone',
    label: 'Zones',
    icon: 'layers',
    words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
  };
  const tiers: ScopeDimensionV1 = {
    dimension: 'tier',
    label: 'Tiers',
    icon: 'layers',
    words: { all: 'All tiers', other: 'tiers', search: 'Search tiers', empty: 'No tiers' },
    select: 'one',
  };
  const picker: ShellScopePicker = {
    title: 'Zones',
    placeholder: 'Search zones',
    empty: 'No zones',
    icon: 'layers',
    options: [],
    current: undefined,
    onChoose: () => undefined,
  };
  const connectionPicker: ShellScopePicker = { ...picker, title: 'Connections' };
  /** What the window makes of the dimensions its plugin declared: the face of a zone says `north` and opens `picker`, the face of a tier says `gold`; a name that is none of them is made nothing of. `asked` lists the names it was asked for. */
  const scoped =
    (asked: string[] = [], declared: readonly ScopeDimensionV1[] = [zones]): ScopeControls =>
    (name) => {
      asked.push(name);
      const found = declared.find((each) => each.dimension === name);
      return found === undefined
        ? undefined
        : {
            text: found.dimension === 'zone' ? 'north' : 'gold',
            picker: found.dimension === 'zone' ? picker : { ...picker, title: 'Tiers' },
          };
    };

  const zoneFace = (patch: Record<string, unknown> = {}): ShellScopeFace => ({
    label: 'Zones',
    icon: 'layers',
    text: 'All zones',
    dimension: 'zone',
    cue: 'Does not filter Nodes',
    ...patch,
  });

  it('makes the face of a declared dimension a control: its text is the one the window made, its dimension and its cue are kept, and its picker is the one made for it', () => {
    const lane = laneFor(
      [face('Cluster', NAME, 'connection'), zoneFace()],
      () => connectionPicker,
      undefined,
      scoped(),
    );

    expect(lane?.[1]).toEqual({
      label: 'Zones',
      icon: 'layers',
      text: 'north',
      dimension: 'zone',
      cue: 'Does not filter Nodes',
      picker,
    });
    // The connection face keeps its own picker, as it always had.
    expect(lane?.[0]).toEqual({
      label: 'Cluster',
      icon: 'server',
      text: NAME,
      role: 'connection',
      picker: connectionPicker,
    });
  });

  it('makes a control of each declared dimension a face names, each with the text and the picker made for it, in the order of the faces', () => {
    const asked: string[] = [];
    const lane = laneFor(
      [zoneFace({ label: 'Tiers', dimension: 'tier', cue: undefined }), zoneFace()],
      undefined,
      undefined,
      scoped(asked, [zones, tiers]),
    );

    expect(
      lane?.map((each) => [each.label, each.dimension, each.text, each.picker?.title]),
    ).toEqual([
      ['Tiers', 'tier', 'gold', 'Tiers'],
      ['Zones', 'zone', 'north', 'Zones'],
    ]);
    expect(asked).toEqual(['tier', 'zone']);
  });

  it('leaves a face that names a dimension the plugin did not declare as the plugin wrote it, text: no control, no dimension, no cue', () => {
    const lane = laneFor(
      [
        zoneFace({ dimension: 'band' }),
        zoneFace({ dimension: 'Zone' }),
        zoneFace({ dimension: 7 }),
        zoneFace({ dimension: undefined }),
        zoneFace({ dimension: '' }),
      ],
      undefined,
      undefined,
      scoped(),
    );

    for (const each of lane ?? []) {
      expect(each).toEqual({ label: 'Zones', icon: 'layers', text: 'All zones' });
      expect(Object.keys(each)).toEqual(['label', 'icon', 'text']);
    }

    expect(lane).toHaveLength(5);
  });

  it('draws the default glyph for a face whose glyph the kit does not have, as the rail does for an entry: a plain face and the control of a dimension, so that no face can make the kit throw where the lane draws it', () => {
    const lane = laneFor(
      [
        { label: 'Cluster', icon: 'nowhere', text: 'north' } as unknown as ShellScopeFace,
        zoneFace({ icon: 'nowhere' }),
        zoneFace({ icon: 'layers' }),
      ],
      undefined,
      undefined,
      scoped(),
    );

    expect(lane?.map((each) => each.icon)).toEqual([
      DEFAULT_FACE_ICON,
      DEFAULT_FACE_ICON,
      'layers',
    ]);
    expect(lane?.[1]).toMatchObject({ dimension: 'zone', label: 'Zones' });
  });

  it('asks the window for the name of a dimension and for nothing else: a face that names none, or names what is no text, is no question', () => {
    const asked: string[] = [];
    laneFor(
      [
        zoneFace({ dimension: 7 }),
        zoneFace({ dimension: undefined }),
        zoneFace({ dimension: null }),
        zoneFace({ dimension: 'zone' }),
      ],
      undefined,
      undefined,
      scoped(asked),
    );

    expect(asked).toEqual(['zone']);
  });

  it('leaves a face that names a dimension as the plugin wrote it when the window makes none: a route that names no connection, a window with no scope, a plugin that declares none', () => {
    const lane = laneFor([zoneFace()], undefined, undefined, undefined);

    expect(lane).toEqual([{ label: 'Zones', icon: 'layers', text: 'All zones' }]);
    expect(Object.keys(lane?.[0] ?? {})).toEqual(['label', 'icon', 'text']);
    expect(laneFor([zoneFace()], undefined, undefined, scoped([], []))).toEqual([
      { label: 'Zones', icon: 'layers', text: 'All zones' },
    ]);
  });

  it('never gives the connection face a dimension, though a plugin writes one on it: it is the connection, and keeps its picker exactly', () => {
    const asked: string[] = [];
    const lane = laneFor(
      [
        {
          label: 'Cluster',
          icon: 'server',
          text: NAME,
          role: 'connection',
          dimension: 'zone',
          cue: 'Not a cue',
        } as unknown as ShellScopeFace,
        face('Connection', 'other'),
      ],
      (shown) => ({ ...connectionPicker, title: shown.text }),
      undefined,
      scoped(asked),
    );

    expect(lane?.[0]).toEqual({
      label: 'Cluster',
      icon: 'server',
      text: NAME,
      role: 'connection',
      picker: { ...connectionPicker, title: NAME },
    });
    expect(Object.keys(lane?.[0] ?? {})).toEqual(['label', 'icon', 'text', 'role', 'picker']);
    expect(asked).toEqual([]);
  });

  it('bounds the cue: trimmed and clipped to 40 characters as the shell clips; a cue that is no text or says nothing is none', () => {
    const cueOf = (cue: unknown) =>
      laneFor([zoneFace({ cue })], undefined, undefined, scoped())?.[0]?.cue;

    expect(cueOf('  Does not filter Nodes  ')).toBe('Does not filter Nodes');
    expect(cueOf('c'.repeat(100))).toBe(clip('c'.repeat(100), 40));
    expect(cueOf('c'.repeat(100))).toHaveLength(40);
    expect(cueOf('c'.repeat(40))).toBe('c'.repeat(40));
    for (const cue of ['', '   ', 7, null, undefined, {}, ['x']]) {
      const made = laneFor([zoneFace({ cue })], undefined, undefined, scoped())?.[0];
      expect(made?.dimension, JSON.stringify(cue)).toBe('zone');
      expect(made !== undefined && 'cue' in made, JSON.stringify(cue)).toBe(false);
    }
  });

  it("clips the text the window made as it clips every face's text, and never hands on a member the plugin added: the picker and the text are the host's", () => {
    const huge: ScopeControls = () => ({ text: 'n'.repeat(1_000), picker });
    const smuggled = zoneFace({
      picker: { ...picker, title: 'Mine' },
      extra: 1,
      onClick: () => undefined,
    });
    const lane = laneFor([smuggled], undefined, undefined, huge);

    expect(lane?.[0]?.text).toBe(`${'n'.repeat(NAME_MAX - 1)}…`);
    expect(lane?.[0]?.picker).toBe(picker);
    expect(Object.keys(lane?.[0] ?? {}).sort()).toEqual([
      'cue',
      'dimension',
      'icon',
      'label',
      'picker',
      'text',
    ]);
  });

  it("keeps the label of the face, which is the face's key in the lane: what the face says does not change it", () => {
    const labels = (text: string) =>
      laneFor([zoneFace()], undefined, undefined, () => ({ text, picker }))?.map(
        (each) => each.label,
      );

    expect(labels('north')).toEqual(['Zones']);
    expect(labels('All zones')).toEqual(['Zones']);
    expect(labels('3 zones')).toEqual(['Zones']);
  });
});

// N2 of the review of HM3b: a connection NAME of 1,000,000 characters stalled WebKit for more than 45 s in the heading of the overview (the tab clipped it at `LIMITS.scopeLabel`, the heading did not). A name is clipped ONCE, where it comes in, so that no surface of the
// window (a heading, a path, a tab, a Home row, a picker option) can draw an unclipped one: here the lane a page publishes and the names a window learns. The host's own list is held in `words.test.ts` and `store.test.ts`.
describe('a name too long to read (N2)', () => {
  const HUGE = 'n'.repeat(1_000_000);
  const CLIPPED = `${'n'.repeat(NAME_MAX - 1)}…`;

  it('is clipped where the lane says it, with an ellipsis, whichever way the lane marks the face: nothing made from the name can be longer', () => {
    expect(laneNameOf([face('Zone', HUGE, 'connection')])).toBe(CLIPPED);
    expect(laneNameOf([face('Connection', HUGE)])).toBe(CLIPPED);
    expect(
      connectionNameOf([face('Zone', HUGE, 'connection')], new ConnectionNames(), 'acme', KEY),
    ).toBe(CLIPPED);
  });

  it('is clipped where a window learns it, and what it gives back is the clipped one', () => {
    const names = new ConnectionNames();

    names.learn('acme', KEY, HUGE);

    expect(names.get('acme', KEY)).toBe(CLIPPED);
    expect(connectionNameOf(undefined, names, 'acme', KEY)).toBe(CLIPPED);
  });

  it('is clipped in the face the shell draws, and the picker is made from the clipped text: the name and the face say one thing', () => {
    const seen: string[] = [];
    const lane = laneFor([face('Zone', HUGE, 'connection'), face('Region', HUGE)], (made) => {
      seen.push(made.text);
      return undefined;
    });

    expect(lane?.map((each) => each.text)).toEqual([CLIPPED, CLIPPED]);
    expect(seen).toEqual([CLIPPED]);
  });

  it('does not touch a name a person could have given a connection: up to NAME_MAX characters are kept whole, and the white space round a name is trimmed as it was', () => {
    for (const length of [1, 24, 25, 110, NAME_MAX]) {
      const name = `a${'b'.repeat(length - 1)}`;
      expect(laneNameOf([face('Zone', `  ${name} `, 'connection')]), String(length)).toBe(name);
      const names = new ConnectionNames();
      names.learn('acme', KEY, name);
      expect(names.get('acme', KEY), String(length)).toBe(name);
      expect(
        laneFor([face('Zone', name, 'connection')], undefined)?.[0]?.text,
        String(length),
      ).toBe(name);
    }
  });

  it('clips the first name that is too long and no other: one more than NAME_MAX is clipped, to NAME_MAX', () => {
    const over = 'c'.repeat(NAME_MAX + 1);

    expect(laneNameOf([face('Zone', over, 'connection')])).toBe(`${'c'.repeat(NAME_MAX - 1)}…`);
    expect(laneNameOf([face('Zone', over, 'connection')])?.length).toBe(NAME_MAX);
  });

  it('is the same name however it is read: a name that was clipped is not clipped again', () => {
    const once = laneNameOf([face('Zone', HUGE, 'connection')]);
    const names = new ConnectionNames();
    names.learn('acme', KEY, once ?? '');

    expect(names.get('acme', KEY)).toBe(once);
    expect(laneNameOf([face('Zone', once ?? '', 'connection')])).toBe(once);
  });

  it('tells a listener once for a name of a million characters learned twice: what is compared, stored and told is the clipped name', () => {
    const names = new ConnectionNames();
    let told = 0;
    names.subscribe(() => {
      told += 1;
    });

    names.learn('acme', KEY, HUGE);
    names.learn('acme', KEY, HUGE);
    names.learn('acme', KEY, `  ${HUGE}  `);

    expect(told).toBe(1);
    expect(names.get('acme', KEY)).toBe(CLIPPED);

    // Another name is another name, and is told; so is a long one that clips to something else.
    names.learn('acme', KEY, `x${HUGE}`);
    expect(told).toBe(2);
    names.learn('acme', KEY, `x${HUGE}`);
    expect(told).toBe(2);
  });
});
