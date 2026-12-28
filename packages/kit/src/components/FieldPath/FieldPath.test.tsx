import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, render } from '@testing-library/react';
import { Profiler } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { FieldPath } from './FieldPath';

describe('FieldPath', () => {
  it('reads every path whole and says how many more there are', () => {
    const { container } = render(<FieldPath path="a.b[c]" more={['a.d']} />);
    expect(container.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'a.b[c]\na.d',
    );
    const spoken = [...container.querySelectorAll('[data-ov-full] > :not([aria-hidden])')];
    expect(spoken.map((node) => node.textContent)).toEqual(['a.b[c]\na.d']);
    expect(container.textContent).toContain('+1');
    expect(container.textContent).toContain('1 more');
  });
});

describe('FieldPath on a selected row', () => {
  it('draws its quiet words and keys in the text colour of the row', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'FieldPath.module.css'), 'utf8');
    for (const attribute of ["[aria-selected='true']", '[data-ov-selected]']) {
      for (const part of ['.quiet', '.key']) {
        expect(declarationsOf(css, `:global(${attribute}) ${part}`).color).toBe('inherit');
      }
    }
  });
});

// jsdom lays nothing out: a character of the code face is 7.2 px, a wide one twice that.
const WIDTH = (text: string) =>
  Array.from(text).reduce((sum, character) => sum + (character > '\u2E80' ? 14.4 : 7.2), 0);

function sized() {
  let notify: ResizeObserverCallback | undefined;
  const observer: ResizeObserver = {
    observe: vi.fn<ResizeObserver['observe']>(),
    unobserve: vi.fn<ResizeObserver['unobserve']>(),
    disconnect: vi.fn<ResizeObserver['disconnect']>(),
  };
  vi.stubGlobal('ResizeObserver', function stub(callback: ResizeObserverCallback) {
    notify = callback;
    return observer;
  });
  let room = 0;
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => room);
  vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
    return Math.ceil(WIDTH(this.textContent ?? ''));
  });
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    return DOMRect.fromRect({ width: WIDTH(this.textContent ?? '') });
  });
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(() =>
    Object.assign(Object.create(null), { measureText: (text: string) => ({ width: WIDTH(text) }) }),
  );
  return (target: Element, width: number) => {
    room = width;
    act(() => {
      notify!([Object.assign(Object.create(null), { target, contentRect: { width } })], observer);
    });
  };
}

describe('FieldPath at every width', () => {
  it.each([
    ['ASCII', `data[e].${'a'.repeat(60)}`],
    ['an accent', `data[é].${'a'.repeat(90)}`],
    ['emoji', `data[${'😀'.repeat(19)}].x`],
    ['a CJK leaf', `data[é].${'漢'.repeat(101)}`],
    ['a CJK key', `data[${'漢'.repeat(19)}].x`],
  ])('draws %s at most once a width, and what can fit fits', (_, path) => {
    const resize = sized();
    let renders = 0;
    const view = render(
      <Profiler
        id="path"
        onRender={() => {
          renders += 1;
        }}
      >
        <FieldPath path={path} />
      </Profiler>,
    );
    const area = view.container.querySelector('[data-ov-full]')!;
    const leaf = path.slice(path.lastIndexOf('.') + 1);
    for (let width = 40; width <= 1200; width += 1) {
      const before = renders;
      resize(area, width);
      expect(renders - before).toBeLessThanOrEqual(1);
      const painted = area.querySelector('[aria-hidden]')!.textContent ?? '';
      expect(painted.endsWith(leaf)).toBe(true);
      // Where the leaf leaves room for the least the rest gives way to, all of it is in the room.
      if (width >= WIDTH(leaf) + 100) {
        expect(WIDTH(painted)).toBeLessThanOrEqual(width + 0.1);
      }
    }

    view.unmount();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
});
