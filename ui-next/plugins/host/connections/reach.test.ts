import { describe, expect, it } from 'vitest';
import type { PanelStore, TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { reachOf } from './reach';

// What a disconnect reaches (KL4), counted from the window's own tabs: a tab counts when its page is read in the connection, whichever plugin draws the page.

const page = (plugin: string, connection: string | undefined, contribution = 'items'): TabRoute => ({ plugin, contribution, params: connection === undefined ? {} : { connection } });

/** The Graph page is the host's: its route names the plugin and the connection it reads in parameters of its own. */
const graph = (params: Readonly<Record<string, string>>): TabRoute => ({ plugin: 'host', contribution: 'graph', params });

function reachFor(routes: readonly TabRoute[]) {
  const tabs = { getSnapshot: () => ({ tabs: Object.fromEntries(routes.map((route, index) => [`t${String(index)}`, { location: { route } }])) }) } as unknown as TabsStore;
  const panel = { getSnapshot: () => ({ sessions: {} }) } as unknown as PanelStore;
  return reachOf(tabs, panel);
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

    expect(reach('acme', 'north').tabs).toBe(5);
    expect(reach('acme', 'south').tabs).toBe(1);
    expect(reach('globex', 'north').tabs).toBe(2);
    expect(reach('acme', 'west').tabs).toBe(0);
  });
});
