import { describe, expect, it, vi } from 'vitest';
import { acme } from '../testing';
import { activateColumnLayouts } from './columnLayouts';
import type { PluginEntry } from './pluginStore';

// The moment a plugin's store of column choices starts: when the plugin's interface is up, and only then, once, in the plugin store's own notification.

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
  it('starts the stores of the plugins that are up now, and none of the ones that are not', () => {
    const activate = vi.fn();
    activateColumnLayouts(store([ready('one'), loading('two'), ready('three')]).plugins, { activate });
    expect(activate.mock.calls).toEqual([['one'], ['three']]);
  });

  it('starts the store of a plugin in the notification that says its interface is up: it is started when the publication returns', () => {
    const activate = vi.fn();
    const { plugins, publish } = store([loading('one')]);
    activateColumnLayouts(plugins, { activate });
    expect(activate).not.toHaveBeenCalled();
    publish([ready('one')]);
    expect(activate.mock.calls).toEqual([['one']]);
  });

  it('starts each store once, however many times the plugin store tells of the plugin', () => {
    const activate = vi.fn();
    const { plugins, publish } = store([ready('one')]);
    activateColumnLayouts(plugins, { activate });
    publish([ready('one'), loading('two')]);
    publish([loading('one'), loading('two')]);
    publish([ready('one'), ready('two')]);
    expect(activate.mock.calls).toEqual([['one'], ['two']]);
  });

  it('stops watching when it is told to stop', () => {
    const activate = vi.fn();
    const { plugins, publish, followers } = store([loading('one')]);
    const stop = activateColumnLayouts(plugins, { activate });
    expect(followers()).toBe(1);
    stop();
    expect(followers()).toBe(0);
    publish([ready('one')]);
    expect(activate).not.toHaveBeenCalled();
  });
});
