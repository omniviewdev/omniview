import { afterEach, expect, it, vi } from 'vitest';
import { followScrollbars } from './scrollbars';

let bar = 0;
let changed: () => void = () => undefined;

function onAMac(yes: boolean) {
  vi.stubGlobal('CSS', { supports: () => yes });
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      constructor(read: () => void) {
        changed = read;
      }
      disconnect() {
        changed = () => undefined;
      }
    },
  );
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(40);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => 40 - bar);
}

const said = () => document.documentElement.getAttribute('data-ov-scrollbars');

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.documentElement.removeAttribute('data-ov-scrollbars');
});

it('says when the system draws its bars over the content, follows a change, and leaves nothing behind', () => {
  onAMac(true);
  bar = 0;
  const stop = followScrollbars(document);
  expect(said()).toBe('over');

  bar = 17;
  changed();
  expect(said()).toBeNull();

  bar = 0;
  changed();
  expect(said()).toBe('over');

  stop();
  expect(said()).toBeNull();
  expect(document.querySelector('[data-ov-scrollbars]')).toBeNull();
});

it('says nothing where the bar is always the app’s own', () => {
  onAMac(false);
  bar = 0;
  followScrollbars(document)();
  followScrollbars(document);
  expect(said()).toBeNull();
});
