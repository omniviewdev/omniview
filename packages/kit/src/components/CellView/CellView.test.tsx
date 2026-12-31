import { act, render } from '@testing-library/react';
import { useState, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { formatSeverity } from '../../signals/severity';
import { ageTip, compactAge, useAge } from '../../table/age';
import { timeText } from '../../signals/timeText';
import { DataTable } from '../DataTable';
import { Link, LinkProvider, type LinkHandler, type LinkTarget } from '../Link';
import { MissingValue } from '../MissingValue';
import { Status } from '../Status';
import type { Cell, CellKind } from './cell';
import { CellView, cellTip } from './CellView';
import styles from './CellView.module.css';
import * as examples from './CellView.examples';

// The cells are plain data; these tests read what each kind draws. The plugin cells at the end are the shapes a plugin's own list drew before the vocabulary existed (a text span, the status part, an age beside its tip,
// a link around a clipped name): the same cell has to be the same elements, attributes and classes.

const NOW = Date.UTC(2026, 10, 17, 12, 0, 0);
const DAY = 86_400_000;
const handler: LinkHandler = {
  hrefOf: ({ page, params }) => `#/${page}?${new URLSearchParams(params).toString()}`,
  onOpen: () => undefined,
};
const around = (node: ReactNode) => <LinkProvider handler={handler}>{node}</LinkProvider>;
const draw = (cell: Cell) => render(around(<CellView cell={cell} />)).container;
const html = (node: ReactNode) => render(around(node)).container.innerHTML;
const elements = (container: HTMLElement) => container.querySelectorAll('*').length;

beforeEach(() => {
  vi.useFakeTimers({ now: NOW });
});

afterEach(() => {
  vi.useRealTimers();
});

describe('CellView', () => {
  it("draws a text as one span that holds its words, and a text in the code face with the code face's class", () => {
    const plain = draw({ kind: 'text', text: 'cart-api' });
    const span = plain.firstElementChild as HTMLElement;
    expect(span.tagName).toBe('SPAN');
    expect(span.textContent).toBe('cart-api');
    expect(span.className).toBe(styles.text);
    // With no tip of its own, the whole is the tip.
    expect(span.getAttribute('data-ov-tip')).toBe('cart-api');
    expect(elements(plain)).toBe(1);

    const code = draw({ kind: 'text', text: '8b8dd1f', code: true, tip: 'the commit' })
      .firstElementChild as HTMLElement;
    expect(code.className).toBe(styles.code);
    expect(code.getAttribute('data-ov-tip')).toBe('the commit');
  });

  it('draws the words of a plugin built before 0.39, whose cell asks for the old code face, as words', () => {
    const old = { kind: 'text', text: '10.0.0.14', mono: true } as const;
    expect(draw(old).firstElementChild?.className).toBe(styles.text);
  });

  it('keeps the end of a long text whole: more than 64 units are drawn in two halves, 64 are one span, and a text in the code face is cut at its end', () => {
    const edge = 'a'.repeat(63) + 'b';
    expect(
      draw({ kind: 'text', text: edge }).firstElementChild?.getAttribute('data-ov-shape'),
    ).toBeNull();

    const long = 'a'.repeat(64) + 'b';
    const split = draw({ kind: 'text', text: long }).firstElementChild as HTMLElement;
    expect(split.getAttribute('data-ov-shape')).toBe('split');
    expect(split.getAttribute('data-ov-full')).toBe(long);
    expect(split.getAttribute('data-ov-tip')).toBeNull();

    const code = draw({ kind: 'text', text: long, code: true }).firstElementChild as HTMLElement;
    expect(code.getAttribute('data-ov-shape')).toBeNull();
    expect(code.className).toBe(styles.code);
  });

  it("draws a status with the status part: the role fixes the glyph, the word is its own, and the tip is the cell's", () => {
    const container = draw({
      kind: 'status',
      label: '1/3',
      role: 'attention',
      tip: '1 of 3 ready',
    });
    const status = container.firstElementChild as HTMLElement;
    expect(status.getAttribute('data-ov-role')).toBe('attention');
    expect(status.getAttribute('data-ov-tip')).toBe('1 of 3 ready');
    expect(status.textContent).toBe('1/3');
    // A state that waits to start has the clock, work under way the loader.
    const queued = html(
      <CellView cell={{ kind: 'status', label: 'Pending', role: 'progress', queued: true }} />,
    );
    const under = html(<CellView cell={{ kind: 'status', label: 'Pending', role: 'progress' }} />);
    expect(queued).not.toBe(under);
    expect(queued).toBe(
      html(
        <Status role="progress" queued>
          Pending
        </Status>,
      ),
    );
  });

  it("draws an age as one unit with the instant and the span in words as its tip, and keeps it current with the page's one clock", () => {
    const container = draw({ kind: 'age', at: NOW - 17 * DAY });
    const span = container.firstElementChild as HTMLElement;
    expect(span.textContent).toBe('17d');
    expect(span.getAttribute('data-ov-tip')).toBe(
      `${timeText(Date.UTC(2026, 9, 31, 12))} · 17 days ago`,
    );
    // One timer for every age on the page, however many cells show one.
    draw({ kind: 'age', at: NOW - 3 * DAY });
    draw({ kind: 'age', at: NOW - 17 * DAY });
    expect(vi.getTimerCount()).toBe(1);

    act(() => {
      vi.advanceTimersByTime(DAY);
    });
    expect(span.textContent).toBe('18d');
    // The tip is read when the cell mounts.
    expect(span.getAttribute('data-ov-tip')).toBe(
      `${timeText(Date.UTC(2026, 9, 31, 12))} · 17 days ago`,
    );
  });

  it('draws the dash for an age that is not an instant', () => {
    const container = draw({ kind: 'age', at: Number.NaN });
    expect(container.firstElementChild?.getAttribute('role')).toBe('img');
    expect(container.textContent).toBe('\u2014');
  });

  it('draws a running span as text that counts on, and a finished span as text that never changes and subscribes to nothing', () => {
    const running = render(around(<CellView cell={{ kind: 'elapsed', since: NOW - 372_000 }} />));
    expect(running.container.textContent).toBe('6 min 12 s');
    expect(elements(running.container)).toBe(0);
    expect(vi.getTimerCount()).toBe(1);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(running.container.textContent).toBe('6 min 13 s');
    running.unmount();
    expect(vi.getTimerCount()).toBe(0);

    const finished = draw({
      kind: 'elapsed',
      since: NOW - 3 * DAY,
      until: NOW - 3 * DAY + 62 * 60_000,
    });
    expect(finished.textContent).toBe('1 h 2 min');
    expect(vi.getTimerCount()).toBe(0);
  });

  it('draws a time as the wall clock of the viewer, as much of it as the cell shows, and the dash for what is not an instant', () => {
    const at = new Date(2026, 10, 16, 14, 3, 7).getTime();
    expect(draw({ kind: 'time', at }).textContent).toBe('Nov 16, 2026, 2:03:07 PM');
    expect(draw({ kind: 'time', at, show: 'date' }).textContent).toBe('Nov 16, 2026');
    expect(draw({ kind: 'time', at, show: 'time' }).textContent).toBe('2:03:07 PM');
    expect(
      draw({ kind: 'time', at: Number.POSITIVE_INFINITY }).querySelector('[role="img"]'),
    ).not.toBeNull();
  });

  it('draws a time in a list in numbers, which its column has room for, and says the whole of it in the tip', () => {
    const at = new Date(2026, 11, 28, 13, 52, 9).getTime();
    const { getByRole } = render(
      <DataTable
        label="Tasks"
        rows={[at]}
        getRowKey={String}
        columns={[
          {
            id: 'start',
            header: 'Start',
            fit: 'fixed',
            width: 160,
            cell: () => <CellView cell={{ kind: 'time', at }} />,
          },
        ]}
      />,
    );
    const time = getByRole('cell').querySelector('[data-ov-tip]')!;
    expect(time.textContent).toBe('12/28/26, 1:52:09 PM');
    expect(time.getAttribute('data-ov-tip')).toBe(timeText(at, 'datetime'));
  });

  it('draws a reference as a link around its clipped name, or as the name alone when it has no destination', () => {
    const to: LinkTarget = { page: 'services', params: { name: 'orders-api' } };
    const linked = draw({ kind: 'ref', text: 'orders-api', to });
    const anchor = linked.firstElementChild as HTMLAnchorElement;
    expect(anchor.tagName).toBe('A');
    expect(anchor.getAttribute('href')).toBe('#/services?name=orders-api');
    const name = anchor.firstElementChild as HTMLElement;
    expect(name.getAttribute('data-ov-clip')).toBe('');
    expect(name.getAttribute('data-ov-tip')).toBe('orders-api');

    const plain = draw({ kind: 'ref', text: 'orders-api', tip: 'orders-api in the north yard' });
    expect(plain.querySelector('a')).toBeNull();
    expect(plain.firstElementChild?.getAttribute('data-ov-tip')).toBe(
      'orders-api in the north yard',
    );
  });

  it('draws nothing known as the dash, named by its reason and never printing it', () => {
    const container = draw({ kind: 'none', reason: 'No selector' });
    const dash = container.firstElementChild as HTMLElement;
    expect(dash.getAttribute('aria-label')).toBe('Not applicable: No selector');
    expect(dash.textContent).toBe('\u2014');
  });

  it.each([
    ['unknown', 'Not known'],
    ['refused', 'Not shared'],
    ['forbidden', 'No access'],
  ] as const)(
    'says of a value that is %s why it is not told, by a glyph, its name and its tip, and never by the dash',
    (state, word) => {
      const [mark, reasoned] = [
        { kind: 'none', state } as const,
        { kind: 'none', state, reason: 'Needs ListQueues' } as const,
      ].map((cell) => draw(cell).firstElementChild as HTMLElement);
      expect([
        mark?.getAttribute('aria-label'),
        mark?.getAttribute('data-ov-tip'),
        mark?.textContent,
      ]).toEqual([word, word, '']);
      expect([reasoned?.getAttribute('aria-label'), reasoned?.getAttribute('data-ov-tip')]).toEqual(
        [`${word}: Needs ListQueues`, `${word}: Needs ListQueues`],
      );
      expect(mark?.querySelector('svg')).not.toBeNull();
      // A reason of nothing but spaces is none.
      const blank = draw({ kind: 'none', state, reason: '  ' }).firstElementChild;
      expect([blank?.getAttribute('aria-label'), blank?.getAttribute('data-ov-tip')]).toEqual([
        word,
        word,
      ]);
    },
  );

  it("draws a number in figures of one width with the unit's reading and the precision it was given, and an amount in the unit's scale", () => {
    const count = draw({ kind: 'number', value: 1204 }).firstElementChild as HTMLElement;
    expect(count.textContent).toBe('1,204');
    expect(count.className).toBe(styles.figure);
    expect(draw({ kind: 'number', value: 42.567, unit: 'percent', precision: 1 }).textContent).toBe(
      '42.6%',
    );
    expect(draw({ kind: 'number', value: 3.14159, precision: 3 }).textContent).toBe('3.142');
    expect(
      draw({ kind: 'number', value: Number.NaN }).querySelector('[role="img"]'),
    ).not.toBeNull();

    const size = draw({ kind: 'quantity', value: 1000 * 1024 ** 2, unit: 'bytes' })
      .firstElementChild as HTMLElement;
    expect(size.textContent).toBe('1,000 MiB');
    expect(size.className).toBe(styles.figure);
    expect(draw({ kind: 'quantity', value: 34_359_738_368, unit: 'bytes' }).textContent).toBe(
      '32 GiB',
    );
    expect(draw({ kind: 'quantity', value: 0.25, unit: 'cores' }).textContent).toBe('250 m');
    expect(draw({ kind: 'quantity', value: 372, unit: 'seconds' }).textContent).toBe('6.2 min');
  });

  it("draws a ratio on the meter in the tone of the highest threshold it has reached, with the share or the plugin's words beside it", () => {
    const thresholds = [
      { at: 0.95, tone: 'error' },
      { at: 0.8, tone: 'warning' },
    ] as const;
    const tone = (value: number, text?: string) => {
      const container = draw({
        kind: 'ratio',
        value,
        label: 'Requests',
        thresholds,
        ...(text === undefined ? {} : { text }),
      });
      return {
        meter: container.firstElementChild as HTMLElement,
        part: container.querySelector('[data-ov-part="part"]'),
        value: container.querySelector('[data-ov-part="value"]')?.textContent,
      };
    };

    expect(tone(0.4).part?.getAttribute('data-ov-tone')).toBeNull();
    expect(tone(0.8).part?.getAttribute('data-ov-tone')).toBe('warning');
    expect(tone(0.97).part?.getAttribute('data-ov-tone')).toBe('error');
    expect(tone(0.4).value).toBe('40%');
    const words = tone(0.97, '1940m of 2');
    expect(words.value).toBe('1940m of 2');
    expect(words.meter.getAttribute('role')).toBe('img');
    expect(words.meter.getAttribute('aria-label')).toContain('Requests');
  });

  it('draws tags as a row of chips, the first eight and one more chip that names the rest, with a link around a tag that leads somewhere', () => {
    const container = draw({
      kind: 'tags',
      items: [
        { text: 'app', value: 'orders' },
        { text: 'Production', tone: 'success', icon: 'check' },
        { text: 'north-yard', to: { page: 'groups', params: { name: 'north-yard' } } },
      ],
    });
    const items = container.querySelectorAll('[data-ov-item]');
    expect(items).toHaveLength(3);
    expect(items[0]?.textContent).toBe('app: orders');
    expect(items[1]?.querySelector('[data-ov-tone="success"] svg')).not.toBeNull();
    expect(items[2]?.querySelector('a')?.getAttribute('href')).toBe('#/groups?name=north-yard');

    const many = draw({
      kind: 'tags',
      items: Array.from({ length: 12 }, (_, index) => ({ text: `region-${String(index + 1)}` })),
    });
    const drawn = many.querySelectorAll('[data-ov-item]');
    expect(drawn).toHaveLength(9);
    expect(drawn[8]?.textContent).toBe('+4');
    expect(drawn[8]?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'region-9, region-10, region-11, region-12',
    );
    expect(draw({ kind: 'tags', items: [] }).querySelector('[role="img"]')).not.toBeNull();
  });

  it('draws a bool as plain words by default and as a state with a mark when the plugin words it', () => {
    expect(draw({ kind: 'bool', value: true }).innerHTML).toBe('Yes');
    expect(draw({ kind: 'bool', value: false }).innerHTML).toBe('No');
    const enabled = draw({
      kind: 'bool',
      value: true,
      trueLabel: 'Enabled',
      falseLabel: 'Disabled',
    }).firstElementChild as HTMLElement;
    expect(enabled.getAttribute('data-ov-role')).toBe('healthy');
    expect(enabled.textContent).toBe('Enabled');
    const disabled = draw({
      kind: 'bool',
      value: false,
      trueLabel: 'Enabled',
      falseLabel: 'Disabled',
    }).firstElementChild as HTMLElement;
    expect(disabled.getAttribute('data-ov-role')).toBe('stopped');
    expect(disabled.textContent).toBe('Disabled');
  });

  it("draws a finding as the state of its worst severity and the count in the kit's count box", () => {
    const roles = { error: 'error', warning: 'attention', info: 'info' } as const;
    for (const worst of ['error', 'warning', 'info'] as const) {
      const container = draw({ kind: 'finding', worst, count: 12 });
      expect(container.querySelector('[data-ov-role]')?.getAttribute('data-ov-role')).toBe(
        roles[worst],
      );
      // The word is the severity scale's own, the one a log row, a problem and a badge say for the same step.
      expect(container.querySelector('[data-ov-role]')?.textContent).toBe(formatSeverity(worst));
      expect(container.querySelector('[data-ov-part="count-box"]')?.textContent).toBe('12');
    }
  });

  it('draws a mark as an image named by its tip or its word, and nothing for a column the row does not have', () => {
    const all = draw({ kind: 'mark', state: 'all' }).firstElementChild as HTMLElement;
    expect(all.getAttribute('role')).toBe('img');
    expect(all.getAttribute('aria-label')).toBe('All');
    expect(all.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('check');

    const some = draw({ kind: 'mark', state: 'some', tip: 'orders, payments' })
      .firstElementChild as HTMLElement;
    expect(some.getAttribute('aria-label')).toBe('orders, payments');
    expect(some.getAttribute('data-ov-tip')).toBe('orders, payments');
    expect(some.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('circle-dashed-check');

    expect(draw({ kind: 'mark', state: 'none' }).childNodes).toHaveLength(0);
  });

  it('draws a sparkline named by its label and its newest sample, a gap as a break, and the dash when no sample is a number', () => {
    const line = draw({
      kind: 'sparkline',
      label: 'Requests',
      values: [3, 5, null, 14],
      unit: 'count_per_second',
    }).firstElementChild as SVGElement;
    expect(line.getAttribute('aria-label')).toBe('Requests 14/s');
    expect(line.getAttribute('data-ov-part')).toBe('sparkline');
    expect(
      draw({ kind: 'sparkline', label: 'Requests', values: [null, null] }).querySelector(
        '[role="img"]',
      )?.tagName,
    ).toBe('SPAN');
    expect(draw({ kind: 'sparkline', label: 'Requests', values: [] }).textContent).toBe('\u2014');
  });

  it('draws a stack bar on the micro track, a part with no tone in the next hue of the data palette, and the dash for no part', () => {
    const container = draw({
      kind: 'stackbar',
      label: 'Subnets',
      parts: [
        { label: 'Public', value: 3 },
        { label: 'Private', value: 6, tone: 'info' },
        { label: 'Isolated', value: 2 },
      ],
    });
    expect(container.firstElementChild?.getAttribute('data-ov-part')).toBe('stack-bar');
    expect(container.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-size')).toBe(
      'micro',
    );
    expect(
      Array.from(container.querySelectorAll('[data-ov-part="part"]'), (part) =>
        part.getAttribute('data-ov-tone'),
      ),
    ).toEqual(['blue', 'info', 'amber']);
    expect(draw({ kind: 'stackbar', label: 'Subnets', parts: [] }).textContent).toBe('\u2014');
  });

  it("draws nothing for a kind it does not know: telling data from the vocabulary is admission's concern", () => {
    const unknown = { kind: 'pending', label: 'Loading' } as unknown as Cell;
    expect(draw(unknown).childNodes).toHaveLength(0);
  });

  it('draws every example', () => {
    for (const [name, Example] of Object.entries(examples)) {
      const { container } = render(<Example />);
      expect(container.querySelector('*'), name).not.toBeNull();
    }
  });
});

// The plugin's own drawing of a cell before the vocabulary: what it drew with the kit's parts, in its own words for the tip. Each case is the same elements, attributes and classes as `CellView` draws for the same cell.
describe("CellView against a plugin's own cells", () => {
  it("draws the same words, tip and classes as a plugin's text span", () => {
    expect(html(<CellView cell={{ kind: 'text', text: 'cart-api' }} />)).toBe(
      html(
        <span className={styles.text} data-ov-tip="cart-api">
          cart-api
        </span>,
      ),
    );
    expect(html(<CellView cell={{ kind: 'text', text: '8b8dd1f', code: true }} />)).toBe(
      html(
        <span className={styles.code} data-ov-tip="8b8dd1f">
          8b8dd1f
        </span>,
      ),
    );
    expect(html(<CellView cell={{ kind: 'text', text: 'a, b +2', tip: 'a, b, c, d' }} />)).toBe(
      html(
        <span className={styles.text} data-ov-tip="a, b, c, d">
          a, b +2
        </span>,
      ),
    );
  });

  it("draws the same link around the same clipped name as a plugin's reference, and the same name alone when there is no page", () => {
    const name = (text: string, tip?: string) => (
      <span className={styles.text} data-ov-clip="" data-ov-tip={tip ?? text}>
        {text}
      </span>
    );
    const to: LinkTarget = { page: 'services', params: { name: 'orders-api' } };
    expect(html(<CellView cell={{ kind: 'ref', text: 'orders-api', to }} />)).toBe(
      html(<Link to={to}>{name('orders-api')}</Link>),
    );
    expect(
      html(<CellView cell={{ kind: 'ref', text: 'archive', tip: 'archive of orders' }} />),
    ).toBe(html(name('archive', 'archive of orders')));
  });

  it("draws the same state as a plugin's status, with the tip on the part itself", () => {
    expect(html(<CellView cell={{ kind: 'status', label: 'Running', role: 'running' }} />)).toBe(
      html(<Status role="running">Running</Status>),
    );
    expect(
      html(
        <CellView
          cell={{ kind: 'status', label: '1/3', role: 'attention', tip: '1 of 3 ready' }}
        />,
      ),
    ).toBe(
      html(
        <Status role="attention" data-ov-tip="1 of 3 ready">
          1/3
        </Status>,
      ),
    );
    expect(
      html(
        <CellView cell={{ kind: 'status', label: 'Pending', role: 'progress', queued: true }} />,
      ),
    ).toBe(
      html(
        <Status role="progress" queued>
          Pending
        </Status>,
      ),
    );
  });

  it("draws the same dash as a plugin's missing value", () => {
    expect(html(<CellView cell={{ kind: 'none', reason: 'The object has no node' }} />)).toBe(
      html(<MissingValue reason="The object has no node" />),
    );
  });

  it("draws the same age as a plugin's age cell: the one unit in a span, the instant and the span in words as its tip", () => {
    // What the plugin drew: the label from the page's clock and the tip it had formatted by itself, `2026-10-31 12:00 UTC · 17 days ago`.
    function PluginAge({ createdAt }: { readonly createdAt: number }) {
      const label = useAge(createdAt, compactAge);
      const [now] = useState(() => Date.now());
      return <span data-ov-tip={ageTip(new Date(createdAt), now)}>{label}</span>;
    }

    const createdAt = NOW - 17 * DAY;
    expect(html(<CellView cell={{ kind: 'age', at: createdAt }} />)).toBe(
      html(<PluginAge createdAt={createdAt} />),
    );
    expect(html(<PluginAge createdAt={createdAt} />)).toBe(
      `<span data-ov-tip="${timeText(Date.UTC(2026, 9, 31, 12))} · 17 days ago">17d</span>`,
    );
  });

  it("draws the same text node as a plugin's running span, and no element", () => {
    expect(html(<CellView cell={{ kind: 'elapsed', since: NOW - 372_000 }} />)).toBe('6 min 12 s');
  });
});

// One of each kind, with all that it can say in a tip. A kind that is added and left out here does not compile.
const SAYS: Readonly<Record<CellKind, Cell>> = {
  text: { kind: 'text', text: 'a, b +2', tip: 'a, b, c, d' },
  status: { kind: 'status', label: '1/3', role: 'attention', tip: '1 of 3 ready' },
  age: { kind: 'age', at: NOW - 3 * DAY },
  elapsed: { kind: 'elapsed', since: NOW - DAY, until: NOW },
  time: { kind: 'time', at: NOW },
  ref: { kind: 'ref', text: 'orders-api', tip: 'orders-api in the north yard' },
  none: { kind: 'none', state: 'refused', reason: 'Ask for it' },
  number: { kind: 'number', value: 1204 },
  quantity: { kind: 'quantity', value: 1048576, unit: 'bytes' },
  ratio: { kind: 'ratio', value: 0.7, label: 'Disk used', text: '7 of 10 TB' },
  tags: {
    kind: 'tags',
    items: Array.from({ length: 10 }, (_, index) => ({ text: `tag-${String(index)}` })),
  },
  bool: { kind: 'bool', value: true },
  finding: { kind: 'finding', worst: 'error', count: 2 },
  mark: { kind: 'mark', state: 'some', tip: 'Only two of the yards' },
  sparkline: { kind: 'sparkline', label: 'Load', values: [1, 2] },
  stackbar: {
    kind: 'stackbar',
    label: 'Kinds',
    parts: [
      { label: 'North', value: 3 },
      { label: 'South', value: 1 },
    ],
  },
};

describe('what a cell says in its tip', () => {
  it.each(Object.values(SAYS))(
    'is all in `cellTip`, for a part that lies over the cell: $kind',
    (cell) => {
      const container = draw(cell);
      const shown = container.textContent ?? '';
      // A tip that is the words that are drawn says nothing more.
      const tips = [...container.querySelectorAll('[data-ov-tip]')]
        .flatMap((each) => (each.getAttribute('data-ov-tip') ?? '').split('\n'))
        .filter((tip) => !shown.includes(tip));
      for (const tip of tips) {
        expect(cellTip(cell) ?? '', `${cell.kind} says ${tip}`).toContain(tip);
      }
    },
  );

  it('names a mark by its word where it has no tip, and says nothing for a blank, a dash and words that say it all', () => {
    expect(cellTip({ kind: 'mark', state: 'all' })).toBe('All');
    for (const cell of [
      { kind: 'mark', state: 'none' },
      { kind: 'none', reason: 'No selector' },
      { kind: 'text', text: '3' },
      { kind: 'bool', value: true },
    ] satisfies Cell[]) {
      expect(cellTip(cell)).toBeUndefined();
    }
  });

  it('says a text that its place may cut', () => {
    expect(cellTip({ kind: 'text', text: 'registry.example.com/shop/orders' })).toBe(
      'registry.example.com/shop/orders',
    );
  });
});
