import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import { acme, listedPlugin, startedOn } from '../testing';
import { describePlugins, type InstalledPlugin } from './window/inventory';
import { PluginHost } from './PluginHost';
import { MAX_CONCURRENT_LOADS, PluginStore } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';
// Parts the window reads for later, which no test here waits for. Read first, so that the file does not end in the middle of one.
import './pages/Held';
import './schemaPages/list';

// The rail over the inventory the real host sends: `PluginManager.ListPlugins` entries (`listedPlugin`), read by `describePlugins` and loaded by the real store. The manifest's list (`metadata.capabilities`) says which plugins have an interface; the entry's
// top-level `capabilities` is what the process detected, and never holds `ui`. A plugin with an interface that runs must be on the rail, a backend with nothing to draw must not be, and an interface that failed to load keeps its entry and its badge.

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

async function mount(inventory: readonly InstalledPlugin[]) {
  const imported: string[] = [];
  const store = new PluginStore(
    {
      importBundle: async (id) => {
        imported.push(id);
        if (id === 'broken') {
          throw new Error('the bundle is not there');
        }

        return {
          [CONTRIBUTION_EXPORT_V1]: acme({ plugin: { name: `Name of ${id}`, accent: 'blue' } }),
        };
      },
      clearBundle: () => undefined,
      log: () => undefined,
    },
    MAX_CONCURRENT_LOADS,
    async () => true,
  );
  await Promise.all(describePlugins(inventory).map(async (descriptor) => store.load(descriptor)));
  render(
    <PluginHost
      plugins={store}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      panel={createPanelStore()}
      session={startedOn(store.getSnapshot())}
    />,
  );
  return { imported };
}

const rail = () =>
  within(screen.getByRole('group', { name: 'Plugins' }))
    .getAllByRole('button')
    .map((button) => button.getAttribute('aria-label'));

describe('the rail over the inventory the real host sends', () => {
  it('has the entry of a plugin whose manifest lists `ui` after its backend started, none for a backend with nothing to draw, and the badge of an interface that did not load', async () => {
    const { imported } = await mount([
      listedPlugin('pager', ['ui', 'resource', 'credential']),
      listedPlugin('backend', ['credential']),
      listedPlugin('broken', ['ui', 'resource']),
    ]);

    expect(rail()).toEqual(['Name of pager', 'Name of broken, did not load']);
    expect(imported.sort()).toEqual(['broken', 'pager']);
  });

  it('has the entry of a plugin whose manifest lists `ui` before its backend started, and none for a backend that has not started either', async () => {
    await mount([
      listedPlugin('pager', ['ui', 'resource'], { phase: 'Starting' }),
      listedPlugin('backend', ['credential'], { phase: 'Starting' }),
    ]);

    expect(rail()).toEqual(['Name of pager']);
  });

  it("draws the PostgreSQL plugin by the PostgreSQL mark, whose manifest names SiPostgresql and whose interface declares no glyph of its own, and not by the host's box", async () => {
    await mount([
      listedPlugin('postgresql', ['ui', 'resource'], {
        metadata: {
          name: 'Name of postgresql',
          icon: 'SiPostgresql',
          capabilities: ['ui', 'resource'],
        },
      }),
      listedPlugin('plain', ['ui', 'resource']),
    ]);

    const button = (name: string) =>
      within(screen.getByRole('group', { name: 'Plugins' })).getByRole('button', { name });
    expect(
      button('Name of postgresql').querySelector('[data-ov-brand="postgresql"]'),
    ).not.toBeNull();
    expect(button('Name of postgresql').querySelector('svg')).toBeNull();
    expect(button('Name of plain').querySelector('[data-ov-brand]')).toBeNull();
  });
});
