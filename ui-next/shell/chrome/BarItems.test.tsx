// @vitest-environment jsdom
import { MenuHost } from '@omniviewdev/kit';
import { act, render, screen } from '@testing-library/react';
import { useRef } from 'react';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import { StatusItems } from './kinds';
import { ITEM_GAP } from './overflow';
import { standInSeat } from './testing';
import type { ChromeBar, ChromeEntry } from './types';

const FIRST: ChromeEntry = {
  id: 'one',
  label: 'First',
  face: { text: 'First' },
  failed: false,
  press: 'none',
};

function Bar({ bar }: { readonly bar: ChromeBar }) {
  const region = useRef<HTMLDivElement>(null);
  return (
    <div ref={region} data-testid="region">
      <StatusItems bar={bar} region={region} yields={region} />
    </div>
  );
}

it('has its menu once there is something to arrange, also when that comes after the bar was drawn', () => {
  const listeners = new Set<() => void>();
  let ids: readonly string[] = [];
  const bar: ChromeBar = {
    ...standInSeat('none', '').bar,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    ids: () => ids,
    entry: () => FIRST,
    arrangeable: () => ids.length > 0,
  };
  render(
    <MenuHost>
      <Bar bar={bar} />
    </MenuHost>,
  );
  const region = screen.getByTestId('region');
  expect(region).not.toHaveAttribute('data-ov-menu-label');

  act(() => {
    ids = ['one'];
    for (const listener of listeners) {
      listener();
    }
  });

  expect(region).toHaveAttribute('data-ov-menu-label');
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** The width of the status bar of the next test: what the path and the items' group share. */
let total = 0;
/** What the group holds, as wide as the test says each part is. */
function held(group: Element): number {
  const items = group.querySelectorAll('[data-shell-part="barItem"]').length;
  const more = group.querySelector('[data-bar-more]') === null ? 0 : 1;
  return items * 100 + more * 40 + Math.max(0, items + more - 1) * ITEM_GAP;
}

function widthOf(element: Element): number {
  if (element.matches('[data-shell-part="barItem"]')) {
    return 100;
  }

  if (element.matches('[data-bar-more]')) {
    return 40;
  }

  return element.matches('[data-shell-part="barGroup"]')
    ? held(element)
    : total - held(element.parentElement!);
}

const depth = (node: Node | null): number => (node === null ? 0 : 1 + depth(node.parentNode));

const deeperThan = (floor: number, elements: readonly Element[]): Element[] =>
  elements.filter((element) => depth(element) > floor);

/** The watched boxes whose size is another than the one that was told of. */
const changedIn = (watched: ReadonlyMap<Element, number | undefined>): Element[] =>
  [...watched].filter(([element, was]) => widthOf(element) !== was).map(([element]) => element);

/**
 * What an engine does with its observers in one frame (Resize Observer, "processing model"): it tells the boxes whose size changed, then only those deeper in the tree than the shallowest it told, and so on. The answer is what changed and could not be
 * told: where there is any, the engine writes "ResizeObserver loop completed with undelivered notifications" as a page error.
 */
function engine() {
  const watched = new Map<Element, number | undefined>();
  let tell: ResizeObserverCallback | undefined;
  vi.stubGlobal('ResizeObserver', function stub(callback: ResizeObserverCallback) {
    tell = callback;
    return {
      observe: (element: Element) => {
        if (!watched.has(element)) {
          watched.set(element, undefined);
        }
      },
      unobserve: (element: Element) => watched.delete(element),
      disconnect: () => {
        watched.clear();
      },
    };
  });
  const deliver = (targets: readonly Element[]) => {
    const entries = targets.map((target) => {
      watched.set(target, widthOf(target));
      return { target, borderBoxSize: [{ inlineSize: widthOf(target) }] };
    });
    tell!(entries as unknown as ResizeObserverEntry[], Object.create(null));
  };

  return function frame(): Element[] {
    let floor = 0;
    for (;;) {
      const changed = changedIn(watched);
      const told = deeperThan(floor, changed);
      if (told.length === 0) {
        return changed;
      }

      floor = Math.min(...told.map((element) => depth(element)));
      deliver(told);
    }
  };
}

it('takes items away and gives them back in the frame its room changes, and asks its observer for nothing that it cannot tell in that frame', () => {
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => frames.push(callback));
  vi.stubGlobal('cancelAnimationFrame', () => undefined);
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    return new DOMRect(0, 0, widthOf(this), 0);
  });
  const frame = engine();
  const ids = ['one', 'two', 'three', 'four'];
  const entries = new Map(ids.map((id) => [id, { ...FIRST, id, label: id, face: { text: id } }]));
  const bar: ChromeBar = {
    ...standInSeat('none', '').bar,
    ids: () => ids,
    entry: (id) => entries.get(id),
    arrangeable: () => true,
  };
  function Footer() {
    const region = useRef<HTMLDivElement>(null);
    const path = useRef<HTMLElement>(null);
    return (
      <div ref={region}>
        <nav ref={path} />
        <StatusItems bar={bar} region={region} yields={path} />
      </div>
    );
  }
  const shown = () => document.querySelectorAll('[data-shell-part="barItem"]').length;
  const next = () => {
    for (const callback of frames.splice(0)) {
      callback(0);
    }

    return frame();
  };

  // Room for all four and the path's floor of 160.
  total = 600;
  flushSync(() => {
    createRoot(document.body.appendChild(document.createElement('div'))).render(
      <MenuHost>
        <Footer />
      </MenuHost>,
    );
  });
  expect(next()).toEqual([]);
  expect(shown()).toBe(4);

  // Room for three items, but not for three beside More.
  total = 490;
  expect(next()).toEqual([]);
  expect(shown()).toBe(2);
  expect(next()).toEqual([]);
  expect(shown()).toBe(2);

  total = 600;
  expect(next()).toEqual([]);
  expect(shown()).toBe(4);
  expect(next()).toEqual([]);
  expect(shown()).toBe(4);
});
