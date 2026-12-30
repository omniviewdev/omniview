import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { followOwnScrollers } from './ownScrollers';

let sized: () => void = () => undefined;

beforeEach(() => {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      disconnect = vi.fn();
      constructor(read: () => void) {
        sized = read;
      }
    },
  );
  // Every box is as wide as the page, and what is marked reaches 12 px into its inset.
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    const right = Number(this.getAttribute('data-right') ?? '988');
    return new DOMRect(0, 0, this.getAttribute('data-ov-scrolls') === 'found' ? right + 12 : right);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.replaceChildren();
  document.head.replaceChildren();
});

function draw(html: string) {
  const style = document.createElement('style');
  style.textContent = `.scrolls { overflow-y: auto } [data-ov-scrolls='found'] { overflow-y: scroll } .clips { overflow-x: hidden; overflow-y: hidden }`;
  document.head.append(style);
  document.body.innerHTML = `<div id="slot" data-right="1000" style="padding-inline-end: 12px; padding-right: 12px">${html}</div>`;
  const slot = document.querySelector<HTMLElement>('#slot')!;
  const stop = followOwnScrollers(slot);
  sized();
  return { slot, stop };
}

const marked = () =>
  [...document.querySelectorAll('[data-ov-scrolls="found"]')].map((element) => element.id);

it('marks the outermost scroller at the edge of the page, and no part of the kit, no box short of the edge and none behind a clip', () => {
  const { stop } = draw(`
    <div><div id="page" class="scrolls"><pre id="inner" class="scrolls"></pre></div></div>
    <div id="kit" class="scrolls" data-ov-part="tree"></div>
    <div id="left" class="scrolls" data-right="400"></div>
    <div class="clips"><div id="clipped" class="scrolls"></div></div>`);
  expect(marked()).toEqual(['page']);
  stop();
});

it('marks a scroller that the page draws later', async () => {
  const { slot, stop } = draw('<div></div>');
  expect(marked()).toEqual([]);
  slot.firstElementChild!.innerHTML = '<div id="late" class="scrolls"></div>';
  await Promise.resolve();
  expect(marked()).toEqual(['late']);
  stop();
});

it('marks the whole page instead of its list when another size makes that the one that scrolls, and the list again after it', () => {
  const { stop } = draw('<div id="page"><div id="list" class="scrolls"></div></div>');
  expect(marked()).toEqual(['list']);
  document.querySelector('#page')!.className = 'scrolls';
  sized();
  expect(marked()).toEqual(['page']);
  document.querySelector('#page')!.className = '';
  sized();
  expect(marked()).toEqual(['list']);
  stop();
});
