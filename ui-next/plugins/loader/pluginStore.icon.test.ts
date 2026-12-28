import { describe, expect, it } from 'vitest';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import { acme } from '../testing';
import { describePlugins } from '../host/window/inventory';
import { PluginStore } from './pluginStore';

// The icon of a plugin as the window holds it: read from the host's inventory, kept on the plugin's entry in every phase, and changed when the host says another with nothing else changed.

const ICON = '/_/plugins/alpha/icon?v=0123';

const storeOf = () =>
  new PluginStore({
    importBundle: async () => ({ [CONTRIBUTION_EXPORT_V1]: acme() }),
    clearBundle: () => undefined,
    log: () => undefined,
  });

describe('what the window reads of the icon the host serves', () => {
  const listed = (iconUrl?: string) => ({
    id: 'alpha',
    origin: 'external',
    enabled: true,
    phase: 'Running',
    metadata: { name: 'Alpha' },
    ...(iconUrl === undefined ? {} : { iconUrl }),
  });

  it('is on the descriptor of a plugin that has one, and absent for one that has none or whose address is empty', () => {
    expect(describePlugins([listed(ICON)])[0]).toMatchObject({ id: 'alpha', iconUrl: ICON });
    expect(describePlugins([listed()])[0]).not.toHaveProperty('iconUrl');
    expect(describePlugins([listed('')])[0]).not.toHaveProperty('iconUrl');
  });

  it('says the glyph of the category the manifest declares, and none for a category the host has no glyph for', () => {
    const categorised = (category?: string) => ({
      ...listed(),
      metadata: { name: 'Alpha', ...(category === undefined ? {} : { category }) },
    });
    expect(describePlugins([categorised('Database')])[0]).toMatchObject({
      id: 'alpha',
      categoryGlyph: 'database',
    });
    for (const category of ['networking', '', undefined]) {
      expect(describePlugins([categorised(category)])[0], String(category)).not.toHaveProperty(
        'categoryGlyph',
      );
    }
  });

  it("says the brand the manifest's icon names, where the kit has a mark for it: SiPostgresql is the PostgreSQL mark", () => {
    const named = (icon?: string) => ({
      ...listed(),
      metadata: { name: 'Alpha', ...(icon === undefined ? {} : { icon }) },
    });
    expect(describePlugins([named('SiPostgresql')])[0]).toMatchObject({
      id: 'alpha',
      brand: 'postgresql',
    });
    for (const icon of ['SiTerraform', 'LuBox', '', undefined]) {
      expect(describePlugins([named(icon)])[0], String(icon)).not.toHaveProperty('brand');
    }
  });

  it('is read for a plugin the host holds as failed, which is the plugin that must still be found by its mark', () => {
    expect(describePlugins([{ ...listed(ICON), phase: 'Failed' }])[0]).toMatchObject({
      failed: true,
      iconUrl: ICON,
    });
  });
});

describe('the entry of a plugin keeps its icon', () => {
  it('in every phase: loading, ready, and gone', async () => {
    const store = storeOf();
    const loading = store.load({ id: 'alpha', name: 'Alpha', iconUrl: ICON });
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'loading', iconUrl: ICON });
    await loading;
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'ready', iconUrl: ICON });

    store.unload('alpha', 'crashed');
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'failed', iconUrl: ICON });
  });

  it('and one that never loaded: the host holds it as failed', async () => {
    const store = storeOf();
    await store.load({ id: 'alpha', name: 'Alpha', iconUrl: ICON, failed: true });

    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'failed', iconUrl: ICON });
  });

  it('says the icon the host says now when nothing else about the plugin changed, without loading it again', async () => {
    let loads = 0;
    const store = new PluginStore({
      importBundle: async () => {
        loads += 1;
        return { [CONTRIBUTION_EXPORT_V1]: acme() };
      },
      clearBundle: () => undefined,
      log: () => undefined,
    });
    await store.load({ id: 'alpha', name: 'Alpha', iconUrl: ICON });
    const before = store.getSnapshot();

    await store.load({ id: 'alpha', name: 'Alpha', iconUrl: ICON });
    expect(store.getSnapshot()).toBe(before);

    await store.load({ id: 'alpha', name: 'Alpha', iconUrl: '/_/plugins/alpha/icon?v=4567' });
    expect(store.getSnapshot()[0]).toMatchObject({
      phase: 'ready',
      iconUrl: '/_/plugins/alpha/icon?v=4567',
    });

    await store.load({ id: 'alpha', name: 'Alpha' });
    expect(store.getSnapshot()[0]?.iconUrl).toBeUndefined();
    expect(loads).toBe(1);
  });
});

describe('the entry of a plugin keeps its brand', () => {
  it('in every phase, and says the brand the host says now when nothing else about the plugin changed, without loading it again', async () => {
    let loads = 0;
    const store = new PluginStore({
      importBundle: async () => {
        loads += 1;
        return { [CONTRIBUTION_EXPORT_V1]: acme() };
      },
      clearBundle: () => undefined,
      log: () => undefined,
    });
    await store.load({ id: 'alpha', name: 'Alpha' });
    expect(store.getSnapshot()[0]).not.toHaveProperty('brand');

    await store.load({ id: 'alpha', name: 'Alpha', brand: 'postgresql' });
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'ready', brand: 'postgresql' });
    expect(loads).toBe(1);

    store.unload('alpha', 'crashed');
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'failed', brand: 'postgresql' });
  });
});

describe('the entry of a plugin keeps the glyph of its category', () => {
  it('in every phase, and says the glyph the host says now without loading it again', async () => {
    let loads = 0;
    const store = new PluginStore({
      importBundle: async () => {
        loads += 1;
        return { [CONTRIBUTION_EXPORT_V1]: acme() };
      },
      clearBundle: () => undefined,
      log: () => undefined,
    });
    await store.load({ id: 'alpha', name: 'Alpha' });
    expect(store.getSnapshot()[0]).not.toHaveProperty('categoryGlyph');

    await store.load({ id: 'alpha', name: 'Alpha', categoryGlyph: 'database' });
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'ready', categoryGlyph: 'database' });
    expect(loads).toBe(1);

    store.unload('alpha', 'crashed');
    expect(store.getSnapshot()[0]).toMatchObject({ phase: 'failed', categoryGlyph: 'database' });
  });
});
