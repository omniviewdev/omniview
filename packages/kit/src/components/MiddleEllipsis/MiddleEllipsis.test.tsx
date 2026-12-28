import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, waitFor } from '@testing-library/react';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { MiddleEllipsis, type MiddleEllipsisProps } from './MiddleEllipsis';
import * as examples from './MiddleEllipsis.examples';
import { NameStem, StemDecisions } from './stemCuts';

const NAME = 'report-renderer-7d8c6f49b-7x5nx';

// The two drawn halves are the first two children; each carries its text as an attribute that the stylesheet draws (see the module).
const halves = (root: Element) =>
  [...root.children].slice(0, 2).map((child) => child.getAttribute('data-ov-text'));

/** What assistive technology reads inside `node`: its text, minus whatever is hidden from it (`aria-hidden`). */
function exposedText(node: Node): string {
  if (node instanceof Element && node.getAttribute('aria-hidden') === 'true') {
    return '';
  }

  return node.nodeType === Node.TEXT_NODE
    ? (node.textContent ?? '')
    : [...node.childNodes].map(exposedText).join('');
}

/** The elements that hold `text` as text of their own. */
const holding = (container: Element, text: string) =>
  [...container.querySelectorAll('*')].filter((element) =>
    [...element.childNodes].some(
      (child) => child.nodeType === Node.TEXT_NODE && child.textContent === text,
    ),
  );

describe('MiddleEllipsis', () => {
  describe('a sentence that is cut', () => {
    it('keeps an end that begins at a word, so that a number is not cut through, and says the whole text in its tip', () => {
      const said =
        'failed to pull image "ghcr.io/acme/missing:0": failed to resolve reference: unexpected status: 403 Forbidden';
      const { container } = render(<MiddleEllipsis>{said}</MiddleEllipsis>);
      const root = container.firstElementChild!;
      expect(halves(root)[1]).toBe('403 Forbidden');
      expect(root.getAttribute('data-ov-full')).toBe(said);
    });

    it('cuts as a name is cut where the word to keep is longer than about sixteen letters, which a narrow cell would cut in turn', () => {
      for (const said of [
        'shop-system resolver-76f75df574-abcd',
        'Back-off restarting failed container in unit cart-7d9f8b6c5-abcd0',
      ]) {
        const { container, unmount } = render(<MiddleEllipsis>{said}</MiddleEllipsis>);
        expect(halves(container.firstElementChild!)[1]).toBe(said.slice(-12));
        unmount();
      }
    });

    it('starts at the next word where the word the cut falls in is too long', () => {
      const { container } = render(
        <MiddleEllipsis>Waiting for the administrator-of-the-answer to finish</MiddleEllipsis>,
      );
      expect(halves(container.firstElementChild!)[1]).toBe('to finish');
    });

    it('leaves a path to the rule of paths, which cuts at a slash and never inside a folder', () => {
      const { container } = render(
        <MiddleEllipsis path>/Users/jo/Library/Application Support/clusters.yaml</MiddleEllipsis>,
      );
      expect(halves(container.firstElementChild!)[1]).toBe('/clusters.yaml');
    });
  });

  describe('a name that can be cut', () => {
    it('is a span in two halves: the head, which gives way, and the tail, which stays whole', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      expect(root.tagName).toBe('SPAN');
      expect(root).toHaveProperty('dataset.ovShape', 'split');
      expect(halves(root)).toEqual(['report-renderer-7d8c6f49b', '-7x5nx']);
      expect([...root.children].map((child) => child.tagName)).toEqual(['SPAN', 'SPAN', 'SPAN']);
    });

    it('reads once, whole, as one text: the halves are drawn and hidden from assistive technology, one element holds the name', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      const [head, tail, name] = [...root.children];
      expect(head?.getAttribute('aria-hidden')).toBe('true');
      expect(tail?.getAttribute('aria-hidden')).toBe('true');
      expect(name?.hasAttribute('aria-hidden')).toBe(false);
      // what is announced is the one string, with no break and no space where the cut falls
      expect(exposedText(root)).toBe(NAME);
      expect(holding(root, NAME)).toEqual([name]);
    });

    it('copies once, whole: the halves hold no text of their own, so a selection and find-in-page meet the name only once', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      expect([...root.children].slice(0, 2).map((half) => half.textContent)).toEqual(['', '']);
      expect(root.textContent).toBe(NAME);
    });

    it('reads as the whole name, once: the halves are one text, and nothing else is drawn', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      expect(container.textContent).toBe(NAME);
      expect(container.querySelector('[title], [role], [aria-label]')).toBeNull();
    });

    it('carries the signal for the tip: the marker of a clipping box, and the whole name for the stylesheet and the host', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      expect(root.hasAttribute('data-ov-clip')).toBe(true);
      expect(root.getAttribute('data-ov-full')).toBe(NAME);
    });

    it('keeps the number of trailing characters the caller says: `-7x5nx` stays whole', () => {
      const { container } = render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
      expect(container.querySelectorAll('span')[2]?.getAttribute('data-ov-text')).toBe('-7x5nx');
      const { container: timestamped } = render(
        <MiddleEllipsis tail={9}>nightly-backup-28733280</MiddleEllipsis>,
      );
      expect(halves(timestamped.firstElementChild!)).toEqual(['nightly-backup', '-28733280']);
    });

    it("keeps a third of the name, from 6 to 12 characters, when it is not told: the mock's rule", () => {
      const tails = new Map<number, number>([
        [13, 6],
        [18, 6],
        [24, 8],
        [31, 10],
        [36, 12],
        [100, 12],
      ]);
      for (const [length, tail] of tails) {
        const name = 'x'.repeat(length - 1) + 'y';
        const { container, unmount } = render(<MiddleEllipsis>{name}</MiddleEllipsis>);
        const [head, end] = halves(container.firstElementChild!);
        expect(end?.length, `a name of ${length} characters`).toBe(tail);
        expect(`${head}${end}`).toBe(name);
        unmount();
      }
    });

    it('never keeps the whole name as its tail: at least one character is left for the head', () => {
      const { container } = render(<MiddleEllipsis tail={99}>abcdefghijklm</MiddleEllipsis>);
      expect(halves(container.firstElementChild!)).toEqual(['a', 'bcdefghijklm']);
    });

    it('takes a tail that is not a positive whole number for no tail, and keeps the default', () => {
      for (const tail of [0, -3, 2.5, Number.NaN]) {
        const { container, unmount } = render(<MiddleEllipsis tail={tail}>{NAME}</MiddleEllipsis>);
        expect(halves(container.firstElementChild!)[1]?.length, String(tail)).toBe(10);
        unmount();
      }
    });

    it('counts characters, not code units: a pair is never split', () => {
      const { container } = render(
        <MiddleEllipsis tail={1}>{'abcdefghijkl\u{1F600}'}</MiddleEllipsis>,
      );
      expect(halves(container.firstElementChild!)).toEqual(['abcdefghijkl', '\u{1F600}']);
      const { container: twelve } = render(
        <MiddleEllipsis>{'\u{1F600}'.repeat(12)}</MiddleEllipsis>,
      );
      expect(twelve.firstElementChild).toHaveProperty('dataset.ovShape', 'plain');
    });

    it('keeps the spaces of the name: the halves are not trimmed', () => {
      const { container } = render(
        <MiddleEllipsis tail={4}>{'first part  and last'}</MiddleEllipsis>,
      );
      expect(halves(container.firstElementChild!)).toEqual(['first part  and ', 'last']);
    });
  });

  describe('a short name', () => {
    it('is one span that holds the name: twelve characters or fewer are cut at the end, if at all', () => {
      const { container } = render(<MiddleEllipsis tail={3}>exactly-12ch</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      expect(root.tagName).toBe('SPAN');
      expect(root).toHaveProperty('dataset.ovShape', 'plain');
      expect(root.children).toHaveLength(0);
      expect(root.textContent).toBe('exactly-12ch');
    });

    it('is still a clipping box for the tip, and needs no copy of its name: its own text is the name', () => {
      const { container } = render(<MiddleEllipsis>worker-0</MiddleEllipsis>);
      const root = container.firstElementChild as HTMLElement;
      expect(root.hasAttribute('data-ov-clip')).toBe(true);
      expect(root.hasAttribute('data-ov-full')).toBe(false);
    });

    it('turns into two halves at the thirteenth character', () => {
      const { container } = render(<MiddleEllipsis>exactly-13chr</MiddleEllipsis>);
      expect(container.firstElementChild).toHaveProperty('dataset.ovShape', 'split');
    });

    it('renders an empty name as an empty box', () => {
      const { container } = render(<MiddleEllipsis>{''}</MiddleEllipsis>);
      expect(container.firstElementChild?.textContent).toBe('');
    });
  });

  it('has the elements it says: one for a short name, four for a name that can be cut (the root, the two drawn halves, the name)', () => {
    expect(
      render(<MiddleEllipsis>worker-0</MiddleEllipsis>).container.querySelectorAll('*'),
    ).toHaveLength(1);
    expect(
      render(<MiddleEllipsis>{NAME}</MiddleEllipsis>).container.querySelectorAll('*'),
    ).toHaveLength(4);
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = MiddleEllipsis as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      children: NAME,
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      'aria-label': 'Name',
      role: 'img',
    };
    const { getByTestId } = render(<Loose {...loose} />);
    const root = getByTestId('probe');
    expect(root.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'aria-label', 'role']) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: a name that is text and a tail that is a number, no className, no style', () => {
    // Types only: these are never rendered.
    const accepted: MiddleEllipsisProps[] = [
      { children: NAME },
      { children: NAME, tail: 6 },
      { children: NAME, tail: undefined, 'data-testid': 'probe' },
    ];
    // @ts-expect-error a name is required
    const nameless: MiddleEllipsisProps = {};
    // @ts-expect-error the name is text, not an element
    const elementName: MiddleEllipsisProps = { children: <b>{NAME}</b> };
    // @ts-expect-error a tail is a number of characters
    const textTail: MiddleEllipsisProps = { children: NAME, tail: '6' };
    // @ts-expect-error className is not a prop of a kit part
    const withClass: MiddleEllipsisProps = { children: NAME, className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: MiddleEllipsisProps = { children: NAME, style: { width: 10 } };
    // @ts-expect-error a title is not a prop: the tip is the shared host's, shown only while the name is cut
    const withTitle: MiddleEllipsisProps = { children: NAME, title: NAME };
    expect([
      accepted,
      nameless,
      elementName,
      textTail,
      withClass,
      withStyle,
      withTitle,
    ]).toHaveLength(7);
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const records: MutationRecord[] = [];
    const observer = new MutationObserver((list) => records.push(...list));
    observer.observe(root, { attributes: true });
    render(<MiddleEllipsis tail={6}>{NAME}</MiddleEllipsis>);
    observer.disconnect();
    expect(records).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The stylesheet, as the rules it holds (jsdom lays nothing out: the cut itself is probed in WebKit and Chromium, packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'MiddleEllipsis.module.css'), 'utf8');
const rule = (selector: string, within?: string) => declarationsOf(css, selector, within);

describe('the MiddleEllipsis stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('makes the root the clipping box, in both shapes, so the host can measure the cut on it: overflow hidden, never visible', () => {
    expect(rule(".root[data-ov-shape='split']")).toMatchObject({
      position: 'relative',
      display: 'flex',
      'min-width': '0',
      'max-width': '100%',
      overflow: 'hidden',
    });
    expect(rule(".root[data-ov-shape='plain']")).toMatchObject({
      display: 'block',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'white-space': 'nowrap',
    });
    expect(css).not.toMatch(/overflow(?:-x)?\s*:\s*visible/);
  });

  it('lets the head give way with an ellipsis and keeps the tail whole, on one line', () => {
    expect(rule('.head')).toMatchObject({
      flex: '0 1 auto',
      'min-width': '0',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'white-space': 'pre',
    });
    expect(rule('.tail')).toMatchObject({ flex: '0 0 auto', 'white-space': 'pre' });
    // A tail that is wider than the whole box says that it is cut too.
    expect(rule('.tail')).toMatchObject({
      'max-width': '100%',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
    });
  });

  it("measures the cut with a hidden copy of the whole name, so the root's scroll width is the width of the full name", () => {
    expect(rule(".root[data-ov-shape='split']::after")).toMatchObject({
      content: 'attr(data-ov-full)',
      position: 'absolute',
      'inset-block-start': '0',
      'inset-inline-start': '0',
      visibility: 'hidden',
      'white-space': 'pre',
      'pointer-events': 'none',
    });
  });

  it("draws the halves from their attribute only while the name is cut, and the name itself otherwise: a halves' text is generated, the name is real and selects whole under them", () => {
    expect(rule('.head::before')).toMatchObject({ content: 'attr(data-ov-text)' });
    expect(rule('.tail::before')).toMatchObject({ content: 'attr(data-ov-text)' });
    expect(rule(".root[data-ov-shape='split']:not([data-ov-cut]) > [aria-hidden]")).toEqual({
      display: 'none',
    });
    expect(rule('.name').position).toBeUndefined();
    expect(rule('.root[data-ov-cut] > .name')).toMatchObject({
      position: 'absolute',
      inset: '0',
      color: 'transparent',
    });
  });

  it('gives the pointer to the root, not to the halves, so one hover lands on the box that holds the whole name', () => {
    expect(rule('.head')['pointer-events']).toBe('none');
    expect(rule('.tail')['pointer-events']).toBe('none');
  });

  it('takes the type of the context it sits in: it declares no font, no colour and no spacing', () => {
    // But for the name that lies unseen over its halves, and the quiet stem that siblings share.
    const declared = new Set(
      cssRules(css)
        .filter((entry) => !entry.selector.includes('.stem'))
        .flatMap((entry) =>
          Object.entries(entry.declarations)
            .filter(([property, value]) => property !== 'color' || value !== 'transparent')
            .map(([property]) => property),
        ),
    );
    for (const property of [
      'font-family',
      'font-size',
      'font-weight',
      'line-height',
      'color',
      'padding',
      'margin',
      'letter-spacing',
    ]) {
      expect(declared.has(property), property).toBe(false);
    }
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state a MiddleEllipsis is shown in.
type Row = {
  readonly text: string;
  readonly shape: 'plain' | 'split';
  readonly halves?: readonly [string, string];
};
const MATRIX: Readonly<Record<string, Row>> = {
  Short: { text: 'worker-0', shape: 'plain' },
  GeneratedName: { text: NAME, shape: 'split', halves: ['report-renderer-7d8c6f49b', '-7x5nx'] },
  LongGeneratedName: {
    text: 'payments-reconciliation-worker-6f9d8b7c5d-x7k2m',
    shape: 'split',
    halves: ['payments-reconciliation-worker-6f9d8b7c5d', '-x7k2m'],
  },
  Timestamped: {
    text: 'nightly-backup-28733280',
    shape: 'split',
    halves: ['nightly-backup', '-28733280'],
  },
  DefaultTail: {
    text: 'a-long-name-with-no-tail-rule-at-all-1234567',
    shape: 'split',
    halves: ['a-long-name-with-no-tail-rule-at', '-all-1234567'],
  },
  TwelveCharacters: { text: 'exactly-12ch', shape: 'plain' },
  ThirteenCharacters: { text: 'exactly-13chr', shape: 'split', halves: ['exactly', '-13chr'] },
  Path: {
    text: '/etc/ssl/orders/certificates/chain',
    shape: 'split',
    halves: ['/etc/ssl/orders', '/certificates/chain'],
  },
};

describe('MiddleEllipsis examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: ${row.text}, a ${row.shape} box`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const root = container.querySelector<HTMLElement>('[data-ov-clip]');
      expect(root, 'the clipping box').not.toBeNull();
      expect(root?.getAttribute('data-ov-shape')).toBe(row.shape);
      // the name reads once and whole, whatever is cut on screen
      expect(container.textContent).toBe(row.text);
      expect(exposedText(container)).toBe(row.text);
      if (row.halves !== undefined) {
        expect(halves(root as Element)).toEqual([...row.halves]);
        expect(root?.getAttribute('data-ov-full')).toBe(row.text);
      }

      // text, not a control, and named by nothing but its own words
      expect(container.querySelectorAll('button, a, [tabindex]')).toHaveLength(0);
      expect(container.querySelector('[title], [role], [aria-label]')).toBeNull();
    });
  }
});

describe('MiddleEllipsis while it is cut', () => {
  it('is marked when its box is narrower than the name, again for another name, and no longer once it fits', () => {
    const observed: Element[] = [];
    let tell: ((entries: Array<{ target: Element }>) => void) | undefined;
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: (entries: Array<{ target: Element }>) => void) {
          tell = callback;
        }

        observe(element: Element) {
          observed.push(element);
        }

        unobserve() {
          observed.push(document.body);
        }

        disconnect() {
          // The last name went: nothing of this double is left to stop.
        }
      },
    );
    // The mark is written in the next frame: the frame here is now.
    vi.stubGlobal('requestAnimationFrame', (frame: FrameRequestCallback) => {
      frame(0);
      return 0;
    });
    const { container, rerender } = render(
      <MiddleEllipsis>payments-reconciliation-worker</MiddleEllipsis>,
    );
    const root = container.firstElementChild!;
    const size = (scroll: number) => {
      Object.defineProperty(root, 'scrollWidth', { configurable: true, value: scroll });
      Object.defineProperty(root, 'clientWidth', { configurable: true, value: 100 });
      tell!([{ target: root }]);
    };

    size(200);
    expect(root.hasAttribute('data-ov-cut')).toBe(true);
    rerender(<MiddleEllipsis>short-but-split</MiddleEllipsis>);
    expect(observed.filter((element) => element === root)).toHaveLength(2);
    size(100);
    expect(root.hasAttribute('data-ov-cut')).toBe(false);
    expect(root.textContent).toBe('short-but-split');
    // Upright (a Matrix column), the name is cut along its height, and its width says nothing.
    (root as HTMLElement).style.writingMode = 'vertical-rl';
    Object.defineProperty(root, 'scrollHeight', { configurable: true, value: 200 });
    Object.defineProperty(root, 'clientHeight', { configurable: true, value: 100 });
    size(100);
    expect(root.hasAttribute('data-ov-cut')).toBe(true);
    vi.unstubAllGlobals();
  });
});

describe('names that share a stem', () => {
  it('give it way together when one does not fit, keep it given while their room is the same, and say the whole name in a tip', async () => {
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
    // Only the target of an entry is read.
    const deliver = (targets: Element[]) => {
      notify!(
        targets.map((target) => Object.assign(Object.create(null), { target })),
        observer,
      );
    };
    const width = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(100);
    const scroll = vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (
      this: Element,
    ) {
      return this.getAttribute('data-ov-full') === 'omni-a-long-name' ? 200 : 100;
    });
    const view = render(
      <div data-ov-stem-group="">
        <MiddleEllipsis stem="omni-">omni-a-long-name</MiddleEllipsis>
        <MiddleEllipsis stem="omni-">omni-b</MiddleEllipsis>
      </div>,
    );
    const [long, short] = [...view.container.querySelectorAll('[data-ov-stem]')];
    deliver([long!, short!]);
    await waitFor(() => {
      expect(short!.hasAttribute('data-ov-cut')).toBe(true);
    });
    expect(short!.getAttribute('data-ov-tip')).toBe('omni-b');

    // The long one scrolls out of a windowed table: the room is the same, so the stem stays given.
    view.rerender(
      <div data-ov-stem-group="">
        {null}
        <MiddleEllipsis stem="omni-">omni-b</MiddleEllipsis>
      </div>,
    );
    const left = view.container.querySelector('[data-ov-stem]')!;
    deliver([left]);
    await new Promise((resolve) => requestAnimationFrame(resolve));
    expect(left.hasAttribute('data-ov-cut')).toBe(true);

    width.mockReturnValue(300);
    deliver([left]);
    await waitFor(() => {
      expect(left.hasAttribute('data-ov-cut')).toBe(false);
    });
    expect(left.hasAttribute('data-ov-tip')).toBe(false);
    width.mockRestore();
    scroll.mockRestore();
    vi.unstubAllGlobals();
  });
});

describe('a stem in names as wide as their text, and in a name with a tip', () => {
  const observed = () => {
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
    return async (targets: Element[]) => {
      notify!(
        targets.map((target) => Object.assign(Object.create(null), { target })),
        observer,
      );
      await new Promise((resolve) => requestAnimationFrame(resolve));
    };
  };
  const sized = (element: Element) => (element.textContent ?? '').length * 7;

  it('stays given while the cell is as wide, whatever the width of the names left in it', async () => {
    const deliver = observed();
    let cell = 220;
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
      return this.tagName === 'TD' ? cell : Math.min(sized(this), cell);
    });
    vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
      return sized(this);
    });
    const long = `omni-${'x'.repeat(60)}`;
    const table = (names: readonly string[]) => (
      <table data-ov-stem-group="">
        <tbody>
          {names.map((name) => (
            <tr key={name}>
              <td>
                <MiddleEllipsis stem="omni-">{name}</MiddleEllipsis>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    );
    const view = render(table([long, 'omni-ab']));
    await deliver([...view.container.querySelectorAll('[data-ov-stem]')]);
    view.rerender(table(['omni-abcdef']));
    const left = view.container.querySelector('[data-ov-stem]')!;
    await deliver([left]);
    expect(left.hasAttribute('data-ov-cut')).toBe(true);

    cell = 600;
    await deliver([left]);
    expect(left.hasAttribute('data-ov-cut')).toBe(false);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('leaves the tip its caller gave', async () => {
    const deliver = observed();
    let width = 10;
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => width);
    vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockReturnValue(100);
    const view = render(
      <div data-ov-stem-group="">
        <MiddleEllipsis stem="omni-" data-ov-tip="More words">
          omni-abc
        </MiddleEllipsis>
      </div>,
    );
    const name = view.container.querySelector('[data-ov-stem]')!;
    await deliver([name]);
    expect(name.getAttribute('data-ov-tip')).toBe('More words');
    width = 200;
    await deliver([name]);
    expect(name.getAttribute('data-ov-tip')).toBe('More words');
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
});

describe('the stem on a selected row', () => {
  it('takes the text colour of the row, however the row says it is selected', () => {
    for (const attribute of ["[aria-selected='true']", '[data-ov-selected]']) {
      expect(rule(`:global(${attribute}) .stem`).color).toBe('inherit');
    }
  });
});

describe('a stem name given an undefined tip, and the group it is in', () => {
  it('still takes its whole name as a tip, and watches the table and the column head', async () => {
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
    let width = 10;
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(() => width);
    vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockReturnValue(100);
    const view = render(
      <table data-ov-stem-group="">
        <thead>
          <tr>
            <th>Name</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>
              <MiddleEllipsis stem="omni-" data-ov-tip={undefined}>
                omni-abc
              </MiddleEllipsis>
            </td>
          </tr>
        </tbody>
      </table>,
    );
    const table = view.container.querySelector('table')!;
    const head = view.container.querySelector('th')!;
    const name = view.container.querySelector('[data-ov-stem]')!;
    expect(observer.observe).toHaveBeenCalledWith(table);
    expect(observer.observe).toHaveBeenCalledWith(head);
    const deliver = async (target: Element) => {
      notify!([Object.assign(Object.create(null), { target })], observer);
      await new Promise((resolve) => requestAnimationFrame(resolve));
    };
    await deliver(name);
    expect(name.getAttribute('data-ov-tip')).toBe('omni-abc');

    // The column widens: only its head says so.
    width = 200;
    await deliver(head);
    expect(name.hasAttribute('data-ov-cut')).toBe(false);
    view.unmount();
    expect(observer.unobserve).toHaveBeenCalledWith(table);
    expect(observer.unobserve).toHaveBeenCalledWith(head);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
});

describe('the stems of one table column', () => {
  it('give way together whatever each stem is, as soon as one name does not fit, and another column keeps its own', async () => {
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
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(100);
    vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
      return this.getAttribute('data-ov-full') === 'omni-a-long' ? 200 : 100;
    });
    const view = render(
      <table data-ov-stem-group="">
        <tbody>
          <tr>
            <td>
              <MiddleEllipsis stem="omni-">omni-a-long</MiddleEllipsis>
            </td>
            <td>
              <MiddleEllipsis stem="omni-">omni-b</MiddleEllipsis>
            </td>
          </tr>
          <tr>
            <td>
              <MiddleEllipsis stem="omni-grafana-">omni-grafana-57f8</MiddleEllipsis>
            </td>
            <td>
              <MiddleEllipsis stem="omni-">omni-c</MiddleEllipsis>
            </td>
          </tr>
        </tbody>
      </table>,
    );
    const names = [...view.container.querySelectorAll('[data-ov-stem]')];
    notify!(
      names.map((target) => Object.assign(Object.create(null), { target })),
      observer,
    );
    await new Promise((resolve) => requestAnimationFrame(resolve));
    expect(names.map((name) => name.hasAttribute('data-ov-cut'))).toEqual([
      true,
      false,
      true,
      false,
    ]);
    view.unmount();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
});

describe('a name decided for its whole column', () => {
  it('keeps the decision when a measurement asked for before it comes in after', async () => {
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
    const shown = (cuts: ReadonlyMap<string, boolean>) => (
      <NameStem.Provider value={{ id: 'name', stem: 'omni-' }}>
        <StemDecisions.Provider value={cuts}>
          <MiddleEllipsis>omni-abc</MiddleEllipsis>
        </StemDecisions.Provider>
      </NameStem.Provider>
    );
    const view = render(shown(new Map()));
    const name = view.container.querySelector('[data-ov-stem]')!;
    // Asked for while the column was not decided, answered in the next frame.
    notify!([Object.assign(Object.create(null), { target: name })], observer);
    view.rerender(shown(new Map([['name', true]])));
    await new Promise((resolve) => requestAnimationFrame(resolve));
    expect(name.hasAttribute('data-ov-cut')).toBe(true);
    expect(name.getAttribute('data-ov-tip')).toBe('omni-abc');
    view.unmount();
    vi.unstubAllGlobals();
  });
});
