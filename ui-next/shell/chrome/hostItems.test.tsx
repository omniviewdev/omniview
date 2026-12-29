import { render } from '@testing-library/react';
import { useEffect } from 'react';
import { describe, expect, it, vi } from 'vitest';
import {
  ChromeItemsProvider,
  useChromeItems,
  useHostBarItem,
  type HostBarSpec,
  type HostItemStore,
} from './hostItems';

const STATUS: HostBarSpec = {
  id: 'host/profile',
  point: 'status-bar',
  label: 'Profiling',
  face: { text: '2', icon: 'activity', tone: 'healthy' },
};
const TOP: HostBarSpec = {
  id: 'host/search-tip',
  point: 'top-bar',
  label: 'Tips',
  face: { icon: 'bell', tip: 'Tips' },
};

function Item({ spec }: { readonly spec: HostBarSpec | undefined }) {
  useHostBarItem(spec);
  return null;
}

function Probe({ into }: { readonly into: (store: HostItemStore | undefined) => void }) {
  const store = useChromeItems();
  useEffect(() => {
    into(store);
  }, [store, into]);
  return null;
}

function mount(spec: HostBarSpec | undefined) {
  let store: HostItemStore | undefined;
  const into = (found: HostItemStore | undefined) => {
    store = found;
  };

  const tree = (given: HostBarSpec | undefined) => (
    <ChromeItemsProvider>
      <Probe into={into} />
      <Item spec={given} />
    </ChromeItemsProvider>
  );
  const view = render(tree(spec));
  return {
    store: () => store!,
    rerender: (next: HostBarSpec | undefined) => {
      view.rerender(tree(next));
    },
    unmount: view.unmount,
  };
}

describe('a host item', () => {
  it('is typed as the result of its placement: a face the bar cannot draw does not compile', () => {
    const specs: readonly HostBarSpec[] = [
      // @ts-expect-error a glyph the kit does not have
      { id: 'host/x', point: 'status-bar', label: 'x', face: { text: 'a', icon: 'not-a-glyph' } },
      // @ts-expect-error a tone that is neither a visual tone nor a role
      { id: 'host/x', point: 'status-bar', label: 'x', face: { text: 'a', tone: 'danger' } },
      // @ts-expect-error a top bar item has a tip
      { id: 'host/x', point: 'top-bar', label: 'x', face: { icon: 'bell' } },
      // @ts-expect-error a top bar item has no text
      { id: 'host/x', point: 'top-bar', label: 'x', face: { icon: 'bell', tip: 'x', text: 'a' } },
      // @ts-expect-error an id of the host's own
      { id: 'peer/x', point: 'status-bar', label: 'x', face: { text: 'a' } },
    ];
    expect(specs).toHaveLength(5);
  });

  it('is added while the component that says it is mounted, in the bar it names, and removed when it unmounts', () => {
    const { store, unmount } = mount(STATUS);
    expect(store().items('status-bar')).toEqual([STATUS]);
    expect(store().items('top-bar')).toEqual([]);
    unmount();
    expect(store().items('status-bar')).toEqual([]);
  });

  it('is none for `undefined`, and goes when it becomes `undefined`', () => {
    const { store, rerender } = mount(undefined);
    expect(store().items('status-bar')).toEqual([]);
    rerender(STATUS);
    expect(store().items('status-bar')).toEqual([STATUS]);
    rerender(undefined);
    expect(store().items('status-bar')).toEqual([]);
  });

  it('moves to the bar it names now, and another id is another item', () => {
    const { store, rerender } = mount(STATUS);
    rerender(TOP);
    expect(store().items('status-bar')).toEqual([]);
    expect(store().items('top-bar')).toEqual([TOP]);
  });

  it('changes what the bar holds only when what it says changes: a face that is the same again, made anew by a render, is nothing', () => {
    const { store, rerender } = mount(STATUS);
    const told = vi.fn();
    store().subscribe(told);
    const list = store().items('status-bar');
    rerender({ ...STATUS, face: { icon: 'activity', text: '2', tone: 'healthy' } });
    expect(told).not.toHaveBeenCalled();
    expect(store().items('status-bar')).toBe(list);
    rerender({ ...STATUS, face: { text: '3', icon: 'activity', tone: 'healthy' } });
    expect(told).toHaveBeenCalledTimes(1);
    expect(store().items('status-bar')).not.toBe(list);
    expect(store().items('status-bar')).toMatchObject([{ face: { text: '3' } }]);
    rerender({
      ...STATUS,
      label: 'Profiler',
      face: { text: '3', icon: 'activity', tone: 'healthy' },
    });
    expect(told).toHaveBeenCalledTimes(2);
    rerender({
      ...STATUS,
      label: 'Profiler',
      order: 0,
      face: { text: '3', icon: 'activity', tone: 'healthy' },
    });
    expect(told).toHaveBeenCalledTimes(3);
  });

  it('keeps the list of a bar when another bar changes, and takes a press that is the same function or the same content as the same', () => {
    const run = vi.fn();
    const content = <span>panel</span>;
    const { store, rerender } = mount({ ...STATUS, press: { kind: 'press', run } });
    const top = store().items('top-bar');
    const told = vi.fn();
    store().subscribe(told);
    rerender({ ...STATUS, press: { kind: 'press', run } });
    expect(told).not.toHaveBeenCalled();
    rerender({ ...STATUS, press: { kind: 'press', run: vi.fn() } });
    expect(told).toHaveBeenCalledTimes(1);
    rerender({ ...STATUS, press: { kind: 'popover', content } });
    rerender({ ...STATUS, press: { kind: 'popover', content } });
    expect(told).toHaveBeenCalledTimes(2);
    // How wide the panel is, is part of what the press says.
    rerender({ ...STATUS, press: { kind: 'popover', content, width: 'wide' } });
    rerender({ ...STATUS, press: { kind: 'popover', content, width: 'wide' } });
    expect(told).toHaveBeenCalledTimes(3);
    rerender({ ...STATUS });
    expect(told).toHaveBeenCalledTimes(4);
    expect(store().items('top-bar')).toBe(top);
  });

  it('stands nowhere where there is no provider: a window with none has no host item, and nothing throws', () => {
    expect(() => render(<Item spec={STATUS} />)).not.toThrow();
  });
});
