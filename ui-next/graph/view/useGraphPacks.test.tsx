import { typeVisualKey, type VisualReader, type VisualStyle } from '@omniviewdev/runtime/ui/v2';
import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useGraphPacks } from './useGraphPacks';

const widgets = typeVisualKey('acme', 'widgets');
const gadgets = typeVisualKey('acme', 'gadgets');
const hints = (form: 'card' | 'dot') => ({
  types: [{ target: { provider: 'acme', type: 'widgets' }, form }],
});

/** The window's store as the runtime documents it: one object per style until the key's visual changes, and a listener told after it did. */
function store() {
  const styles = new Map<string, VisualStyle>();
  const listeners = new Map<string, Set<() => void>>();
  const source: VisualReader = {
    get: (key) => styles.get(key),
    subscribe: (key, listener) => {
      const held = listeners.get(key) ?? new Set();
      held.add(listener);
      listeners.set(key, held);
      return () => {
        held.delete(listener);
      };
    },
  };
  return {
    source,
    styles,
    set: (key: string, style: VisualStyle) => {
      styles.set(key, style);
      act(() => {
        for (const listener of listeners.get(key) ?? []) {
          listener();
        }
      });
    },
    listening: (key: string) => listeners.get(key)?.size ?? 0,
  };
}

describe('the packs a drawing follows', () => {
  it('gives the same object until the hints of one of the types change, and the hints it was given the drawing from, not what the store holds now', () => {
    const held = store();
    const keys = [gadgets, widgets];
    const { result } = renderHook(() => useGraphPacks(keys, held.source));
    const first = result.current;
    expect(first.get(widgets)).toBeUndefined();

    const graph = hints('dot');
    held.set(widgets, { id: 1, graph });
    const second = result.current;
    expect(second).not.toBe(first);
    expect(second.get(widgets)?.graph).toBe(graph);
    // What an earlier drawing was made from is not changed under it.
    expect(first.get(widgets)).toBeUndefined();

    // The same hints in another style (the store interns them as one object): nothing to draw again.
    held.set(widgets, { id: 1, icon: 'box', graph });
    expect(result.current).toBe(second);
    // A type that the drawing has no resource of is not its business.
    held.set('type:acme/others', { id: 2, graph: hints('card') });
    expect(result.current).toBe(second);
    held.set(widgets, { id: 3, graph: hints('card') });
    expect(result.current).not.toBe(second);
  });

  it('follows the keys it is given, and lets go of the store when the drawing does', () => {
    const held = store();
    const { result, rerender, unmount } = renderHook(
      ({ keys }) => useGraphPacks(keys, held.source),
      { initialProps: { keys: [widgets] } },
    );
    expect(held.listening(widgets)).toBe(1);
    expect(held.listening(gadgets)).toBe(0);
    rerender({ keys: [gadgets] });
    expect(held.listening(widgets)).toBe(0);
    expect(held.listening(gadgets)).toBe(1);
    held.set(gadgets, { id: 4, graph: hints('dot') });
    expect(result.current.get(gadgets)?.id).toBe(4);
    unmount();
    expect(held.listening(gadgets)).toBe(0);
  });
});
