import { describe, expect, it } from 'vitest';
import type { PanelStore, TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { SESSION_VERSION } from '../../../shell/session/document';
import { reachOf } from './reach';

// What a disconnect reaches (KL4), counted from the window's own tabs: a tab counts when its page is read in the connection, whichever plugin draws the page.

const page = (plugin: string, connection: string | undefined, contribution = 'items'): TabRoute => ({ plugin, contribution, params: connection === undefined ? {} : { connection } });

/** The Graph page is the host's: its route names the plugin and the connection it reads in parameters of its own. */
const graph = (params: Readonly<Record<string, string>>): TabRoute => ({ plugin: 'host', contribution: 'graph', params });

function reachFor(routes: readonly TabRoute[], windows?: Parameters<typeof reachOf>[2]) {
  const tabs = { getSnapshot: () => ({ tabs: Object.fromEntries(routes.map((route, index) => [`t${String(index)}`, { location: { route }, flags: {} }])) }) } as unknown as TabsStore;
  const panel = { getSnapshot: () => ({ sessions: {} }) } as unknown as PanelStore;
  return reachOf(tabs, panel, windows);
}

describe('the tabs a disconnect reaches', () => {
  it('counts the pages of the connection of the plugin, and the Graph page that reads it, and no tab that is read in another connection, in a connection of another plugin with the same key, or in none', () => {
    const reach = reachFor([
      page('acme', 'north'),
      page('acme', 'north', 'jobs'),
      { kind: 'extension-view', plugin: 'acme', point: 'sidebar', offer: 'notes', connection: 'north' },
      graph({ plugin: 'acme', connection: 'north' }),
      graph({ plugin: 'acme', connection: 'north', view: 'history' }),
      page('acme', 'south'),
      page('globex', 'north'),
      graph({ plugin: 'globex', connection: 'north' }),
      page('acme', undefined, 'landing'),
      graph({}),
      graph({ plugin: 'acme' }),
      { plugin: 'host', contribution: 'plugins', params: {} },
    ]);

    expect(reach('acme', 'north')).toMatchObject({ tabs: 5 });
    expect(reach('acme', 'south')).toMatchObject({ tabs: 1 });
    expect(reach('globex', 'north')).toMatchObject({ tabs: 2 });
    expect(reach('acme', 'west')).toMatchObject({ tabs: 0 });
  });
});

describe('the tabs with unsaved changes a disconnect reaches', () => {
  it('counts this window\'s by their mark and another window\'s by the routes it keeps', async () => {
    const routes = [page('acme', 'north'), page('acme', 'north', 'jobs'), page('acme', 'south')];
    const tabs = { getSnapshot: () => ({ tabs: Object.fromEntries(routes.map((route, index) => [`t${String(index)}`, { location: { route }, flags: { unsaved: index !== 1 } }])) }) } as unknown as TabsStore;
    const panel = { getSnapshot: () => ({ sessions: {} }) } as unknown as PanelStore;
    const windows = { name: async () => 'main', states: async () => ({ main: { unsaved: JSON.stringify([page('acme', 'north')]) }, other: { unsaved: JSON.stringify([page('acme', 'north'), page('acme', 'south')]) } }) };

    await expect(reachOf(tabs, panel, windows)('acme', 'north')).resolves.toMatchObject({ unsaved: 2 });
  });
});

describe('the tabs of the other windows', () => {
  /** The session a window saved: its tabs by the routes they are at. */
  const saved = (tabs: readonly unknown[]) => ({ session: JSON.stringify({ version: SESSION_VERSION, tabs: { version: 1, active: null, tabs }, panel: {} }) });
  const at = (...routes: readonly TabRoute[]) => saved(routes.map((route) => ({ route })));
  const windows = (states: () => Promise<Readonly<Record<string, Readonly<Record<string, string>>>>>) => ({ name: async () => Promise.resolve('main'), states });

  it('are counted with the tabs of this window, which its own saved session does not add to', async () => {
    const reach = reachFor([page('acme', 'north')], windows(async () => Promise.resolve({
      main: at(page('acme', 'north')),
      second: at(page('acme', 'north'), page('acme', 'south'), page('globex', 'north')),
      third: at(graph({ plugin: 'acme', connection: 'north' })),
    })));

    await expect(reach('acme', 'north')).resolves.toEqual({ tabs: 3, sessions: 0 });
  });

  it('leave out what of a saved session cannot be read, and are not counted when the windows cannot say', async () => {
    const broken = reachFor([page('acme', 'north')], windows(async () => Promise.resolve({
      a: {}, b: { session: '{' }, c: saved([null, {}, { route: null }, { route: { plugin: 'acme' } }, { route: page('acme', 'north') }]),
    })));
    const refused = reachFor([page('acme', 'north')], windows(async () => Promise.reject(new Error('no windows'))));

    await expect(broken('acme', 'north')).resolves.toEqual({ tabs: 2, sessions: 0 });
    await expect(refused('acme', 'north')).resolves.toEqual({ tabs: 1, sessions: 0 });
  });
});

describe('what else a disconnect ends', () => {
  const panel = (...tools: readonly string[]) => ({
    getSnapshot: () => ({ sessions: Object.fromEntries(tools.map((tool, index) => [`s${String(index)}`, { tool, plugin: 'acme', state: 'running', route: page('acme', 'north') }])) }),
  }) as unknown as PanelStore;
  const none = { getSnapshot: () => ({ tabs: {} }) } as unknown as TabsStore;

  it('is the host\'s word for the terminals and forwards of every window, and the terminals of this one are not counted a second time', async () => {
    const reach = reachOf(none, panel('terminal', 'logs'), undefined, async () => Promise.resolve('2 terminals'));

    await expect(reach('acme', 'north')).resolves.toEqual({ tabs: 0, sessions: 1, also: '2 terminals' });
  });

  it('is what this window holds when the host cannot say', async () => {
    const reach = reachOf(none, panel('terminal', 'logs'), undefined, async () => Promise.reject(new Error('no host')));

    await expect(reach('acme', 'north')).resolves.toEqual({ tabs: 0, sessions: 2 });
  });
});

