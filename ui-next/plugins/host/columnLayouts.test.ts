import { describe, expect, it, vi } from 'vitest';
import { HOST_OWNER } from '../../page/columnLayout';
import { acme } from '../testing';
import { activateColumnLayouts, productionColumnLayouts } from './columnLayouts';
import type { PluginEntry } from './pluginStore';
import { COLUMNS_SLOT } from './windowColumnLayout';

// The moment a plugin's store of column choices starts: when the plugin's interface is up, and only then, once, in the plugin store's own notification. The host's own store (the tables no plugin owns) starts with the window.

const ready = (id: string): PluginEntry => ({ id, name: id, phase: 'ready', contribution: acme() });
const loading = (id: string): PluginEntry => ({ id, name: id, phase: 'loading' });

function store(initial: readonly PluginEntry[]) {
  let entries = initial;
  const listeners = new Set<() => void>();
  return {
    plugins: {
      getSnapshot: () => entries,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
    publish: (next: readonly PluginEntry[]) => {
      entries = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
    followers: () => listeners.size,
  };
}

describe('activateColumnLayouts', () => {
  it('starts the host\'s own store with the window, before any plugin has come up, and once', () => {
    const activate = vi.fn();
    const { plugins, publish } = store([]);
    activateColumnLayouts(plugins, { activate });
    expect(activate.mock.calls).toEqual([[HOST_OWNER]]);
    publish([loading('one')]);
    expect(activate.mock.calls).toEqual([[HOST_OWNER]]);
  });

  it('starts the stores of the plugins that are up now, and none of the ones that are not', () => {
    const activate = vi.fn();
    activateColumnLayouts(store([ready('one'), loading('two'), ready('three')]).plugins, { activate });
    expect(activate.mock.calls).toEqual([[HOST_OWNER], ['one'], ['three']]);
  });

  it('starts the store of a plugin in the notification that says its interface is up: it is started when the publication returns', () => {
    const activate = vi.fn();
    const { plugins, publish } = store([loading('one')]);
    activateColumnLayouts(plugins, { activate });
    expect(activate.mock.calls).toEqual([[HOST_OWNER]]);
    publish([ready('one')]);
    expect(activate.mock.calls).toEqual([[HOST_OWNER], ['one']]);
  });

  it('starts each store once, however many times the plugin store tells of the plugin', () => {
    const activate = vi.fn();
    const { plugins, publish } = store([ready('one')]);
    activateColumnLayouts(plugins, { activate });
    publish([ready('one'), loading('two')]);
    publish([loading('one'), loading('two')]);
    publish([ready('one'), ready('two')]);
    expect(activate.mock.calls).toEqual([[HOST_OWNER], ['one'], ['two']]);
  });

  it('stops watching when it is told to stop', () => {
    const activate = vi.fn();
    const { plugins, publish, followers } = store([loading('one')]);
    const stop = activateColumnLayouts(plugins, { activate });
    expect(followers()).toBe(1);
    stop();
    expect(followers()).toBe(0);
    publish([ready('one')]);
    expect(activate.mock.calls).toEqual([[HOST_OWNER]]);
  });
});

describe('productionColumnLayouts', () => {
  it('keeps the host\'s own choices in the main window\'s saved state, not in the saved data of a plugin', async () => {
    const GetState = vi.fn(async (_name: string) => ({ [COLUMNS_SLOT]: JSON.stringify({ version: 1, lists: { 'host:problems': { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] } } }) }));
    const SaveState = vi.fn(async (_name: string, _slot: string, _json: string) => undefined);
    const layouts = productionColumnLayouts({ GetState, SaveState });
    const host = layouts.of(HOST_OWNER);

    layouts.activate(HOST_OWNER);
    await vi.waitFor(() => {
      expect(host.snapshot('host:problems').writable).toBe(true);
    });

    expect(GetState).toHaveBeenCalledWith('main');
    expect(host.snapshot('host:problems').layout).toEqual({ order: ['condition', 'target'], hidden: ['target'] });
    layouts.dispose();
  });
});
