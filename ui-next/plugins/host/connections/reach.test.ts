import { describe, expect, it } from 'vitest';
import type { PanelStore, TabsStore } from '../../../shell';
import { SESSION_VERSION } from '../../../shell/session/document';
import type { TabRoute } from '../../../shell/core/tabs';
import { reachOf } from './reach';

// What a disconnect reaches (KL4), counted from the window's own tabs: a tab counts when its page is read in the connection, whichever plugin draws the page.

const page = (plugin: string, connection: string | undefined, contribution = 'items'): TabRoute => ({ plugin, contribution, params: connection === undefined ? {} : { connection } });

/** The Graph page is the host's: its route names the plugin and the connection it reads in parameters of its own. */
const graph = (params: Readonly<Record<string, string>>): TabRoute => ({ plugin: 'host', contribution: 'graph', params });

function reachFor(routes: readonly TabRoute[], others?: () => Promise<readonly string[]>) {
  const tabs = { getSnapshot: () => ({ tabs: Object.fromEntries(routes.map((route, index) => [`t${String(index)}`, { location: { route } }])) }) } as unknown as TabsStore;
  const panel = { getSnapshot: () => ({ sessions: {} }) } as unknown as PanelStore;
  return reachOf(tabs, panel, others);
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

describe('the tabs of the other windows', () => {
  /** The session a window saved, as `backend/window` holds it: its tabs by the routes they are at. */
  const saved = (...routes: readonly TabRoute[]) => JSON.stringify({ version: SESSION_VERSION, tabs: { version: 1, active: null, tabs: routes.map((route, index) => ({ id: `t${String(index)}`, route })) }, panel: {} });

  it('are counted with the tabs of this window, and no other tab of theirs', async () => {
    const reach = reachFor([page('acme', 'north')], async () => [saved(page('acme', 'north'), page('acme', 'south')), saved(graph({ plugin: 'acme', connection: 'north' })), saved()]);

    await expect(reach('acme', 'north')).resolves.toEqual({ tabs: 3, sessions: 0 });
  });

  it('are left out of the count when a window saved nothing that can be read, or the windows cannot be asked, and the rest is still counted', async () => {
    const unreadable = reachFor([page('acme', 'north')], async () => ['', '{', JSON.stringify({ version: SESSION_VERSION, tabs: { tabs: [null, { route: null }, { route: { plugin: 'acme' } }] }, panel: {} }), saved(page('acme', 'north'))]);
    const refused = reachFor([page('acme', 'north')], async () => Promise.reject(new Error('no windows')));

    await expect(unreadable('acme', 'north')).resolves.toEqual({ tabs: 2, sessions: 0 });
    await expect(refused('acme', 'north')).resolves.toEqual({ tabs: 1, sessions: 0 });
  });
});
