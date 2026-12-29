import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { contrastRatio } from '../../../tokens/contrast.ts';
import { THEME_DEFINITIONS } from '../../../tokens/themes.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import type { TileVisual } from '../KindTile';
import { VisualSourceProvider } from '../ResourceGlyph';
import { Timeline, type TimelineProps, type TimelineRow } from './Timeline';
import * as examples from './Timeline.examples';

const seconds = (value: number) => String(value);
const draw = (props: Partial<TimelineProps> & { readonly rows: readonly TimelineRow[] }) =>
  render(<Timeline label="Start" domain={[0, 100]} format={seconds} unit="s" {...props} />);
const root = () => screen.getByRole('group', { name: 'Start' });
const parts = (name: string, within: ParentNode = root()) => [
  ...within.querySelectorAll<HTMLElement>(`[data-ov-part="${name}"]`),
];
const row = (id: string) => root().querySelector<HTMLElement>(`[data-ov-row="${id}"]`)!;
const custom = (node: HTMLElement | undefined, name: string) => node?.style.getPropertyValue(name);

describe('a week of the Timeline', () => {
  const rows: TimelineRow[] = [
    {
      id: 'a',
      label: 'Mon',
      spans: [
        { from: 0, to: 12, label: 'Four at once', text: '4' },
        { from: 12, to: 24, label: 'A window', shape: 'bracket' },
      ],
      marks: [
        { at: 6, label: 'On the bar', icon: 'clock' },
        { at: 18, label: 'On the window', icon: 'clock' },
      ],
    },
  ];
  const draw = () =>
    render(<Timeline label="Week" domain={[0, 24]} tickEvery={6} format={String} rows={rows} />)
      .container;

  it('labels a tick at the distance given', () => {
    expect(
      [...draw().querySelectorAll('[data-ov-part="tick"]')].map((tick) => tick.textContent),
    ).toEqual(['0', '6', '12', '18', '24']);
  });

  it('writes the words of a span for the eye alone: the name of the row has its label', () => {
    const root = draw(),
      words = root.querySelector('[data-ov-part="words"]')!;
    expect([words.textContent, words.getAttribute('aria-hidden')]).toEqual(['4', 'true']);
    expect(root.querySelector('[data-ov-part="row"]')?.getAttribute('aria-label')).toContain(
      'Four at once',
    );
  });

  it('gives the words the room up to the first mark, and a window or an open span none', () => {
    const root = render(
      <Timeline
        label="Week"
        domain={[0, 24]}
        format={String}
        rows={[
          {
            id: 'a',
            label: 'Mon',
            spans: [{ from: 0, to: 12, label: 'Four', text: '4' }],
            marks: [
              { at: 9, label: 'Later', icon: 'clock' },
              { at: 3, label: 'Early', icon: 'clock' },
              { at: 20, label: 'Off the span' },
            ],
          },
          {
            id: 'b',
            label: 'Tue',
            spans: [
              { from: 0, to: 12, label: 'Four', text: '4', shape: 'bracket' },
              { from: 12, to: 20, label: 'Runs', text: '2', open: true },
            ],
          },
        ]}
      />,
    ).container;
    const words = root.querySelectorAll<HTMLElement>('[data-ov-part="words"]');
    expect(words).toHaveLength(1);
    expect(words[0]!.style.getPropertyValue('--_room')).toBe('25');
  });

  it('puts a plate under a glyph that stands on a bar, and none on the line of a window', () => {
    expect(
      [...draw().querySelectorAll('[data-ov-part="mark"]')].map((mark) =>
        mark.hasAttribute('data-ov-plate'),
      ),
    ).toEqual([true, false]);
  });
});

describe('Timeline axis', () => {
  it('draws at most five ticks on 1, 2 and 5, the number of each from the caller and the unit once, after the last', () => {
    const format = vi.fn(seconds);
    draw({ domain: [0, 160], format, rows: [] });
    const ticks = parts('tick');
    expect(ticks.map((tick) => tick.textContent)).toEqual(['0', '50', '100', '150 s']);
    expect(ticks.map((tick) => custom(tick, '--_at'))).toEqual(['0', '31.25', '62.5', '93.75']);
    expect(format.mock.calls.map(([value]) => value)).toEqual([0, 50, 100, 150]);
  });

  it('labels a range that 4 ticks left with two: 0 to 90 has five ticks', () => {
    draw({ domain: [0, 90], rows: [] });
    expect(parts('tick').map((tick) => tick.textContent)).toEqual(['0', '20', '40', '60', '80 s']);
  });

  it('draws no unit without one', () => {
    draw({ domain: [0, 160], unit: undefined, rows: [] });
    expect(parts('tick').map((tick) => tick.textContent)).toEqual(['0', '50', '100', '150']);
  });

  it('keeps a label at an end of the axis inside it', () => {
    draw({ domain: [0, 160], rows: [] });
    expect(parts('tick').map((tick) => tick.getAttribute('data-ov-align'))).toEqual([
      'start',
      'center',
      'center',
      'end',
    ]);
  });

  it('has no tick and no place for a domain that is not a range, and does not throw', () => {
    draw({
      domain: [5, 5],
      rows: [
        {
          id: 'a',
          label: 'A',
          spans: [{ from: 1, to: 9, label: 'x' }],
          marks: [{ at: 3, label: 'm' }],
        },
      ],
    });
    expect(parts('tick')).toHaveLength(0);
    expect(custom(parts('span')[0], '--_size')).toBe('0');
    expect(custom(parts('mark')[0], '--_at')).toBe('0');
  });

  it('rescales a reused row with either end of the axis and takes the latest tick formatter', () => {
    const lane: TimelineRow = {
      id: 'a',
      label: 'Read',
      spans: [{ from: 80, to: 120, label: 'Window', shape: 'bracket' }],
      marks: [{ at: 160, label: 'End', icon: 'close' }],
      cadence: { from: 0, every: 40, label: 'Checks' },
    };
    const scene = (start: number, end: number, format = seconds) => (
      <Timeline
        label="Start"
        domain={[start, end]}
        rows={[lane]}
        format={format}
        now={{ at: 120, label: 'Now' }}
      />
    );
    const { rerender } = render(scene(0, 100));
    expect(parts('span')[0]?.getAttribute('data-ov-capped')).toBe('glyph');

    rerender(scene(0, 200));
    expect(parts('span')[0]?.hasAttribute('data-ov-capped')).toBe(false);
    expect(parts('mark')[0]?.hasAttribute('data-ov-edge')).toBe(false);
    expect(custom(parts('mark')[0], '--_at')).toBe('80');
    expect(custom(parts('cadence')[0], '--_gaps')).toBe('5');

    rerender(scene(40, 200));
    expect(custom(parts('span')[0], '--_from')).toBe('25');
    expect(custom(parts('span')[0], '--_size')).toBe('25');
    expect(custom(parts('mark')[0], '--_at')).toBe('75');
    expect(custom(parts('cadence')[0], '--_gaps')).toBe('4');
    expect(custom(parts('now')[0], '--_at')).toBe('50');
    expect(custom(parts('grid-line')[0], '--_at')).toBe('6.25');

    rerender(scene(40, 200, (value) => `+${value}`));
    expect(parts('tick').map((tick) => tick.textContent)).toEqual(['+50', '+100', '+150', '+200']);
  });

  it('is hidden from assistive technology: the rows say their own numbers', () => {
    draw({ rows: [] });
    expect(root().querySelector('[data-ov-part="axis"]')?.getAttribute('aria-hidden')).toBe('true');
  });
});

describe('Timeline rows', () => {
  it('is a group named by its label, with one image for each row', () => {
    draw({
      rows: [
        { id: 'a', label: 'Alpha' },
        { id: 'b', label: 'Beta' },
      ],
    });
    expect(screen.getAllByRole('img').map((image) => image.getAttribute('data-ov-row'))).toEqual([
      'a',
      'b',
    ]);
  });

  it('scales a span from the domain, and keeps one that leaves the domain on the track', () => {
    draw({
      domain: [0, 200],
      rows: [
        {
          id: 'a',
          label: 'A',
          spans: [
            { from: 50, to: 100, label: 'in' },
            { from: -40, to: 300, label: 'out' },
            { from: 150, to: 120, label: 'back' },
          ],
        },
      ],
    });
    expect(
      parts('span', row('a')).map((span) => [custom(span, '--_from'), custom(span, '--_size')]),
    ).toEqual([
      ['25', '25'],
      ['0', '100'],
      ['60', '15'],
    ]);
  });

  it('names the shape and the tone of a span, and tips its words', () => {
    draw({
      rows: [
        {
          id: 'a',
          label: 'A',
          spans: [
            { from: 0, to: 10, label: 'Run' },
            { from: 10, to: 20, label: 'Wait', shape: 'hatch', tone: 'warning' },
            { from: 20, to: 30, label: 'Window', shape: 'bracket', tone: 'purple' },
          ],
        },
      ],
    });
    const spans = parts('span');
    expect(spans.map((span) => span.getAttribute('data-ov-shape'))).toEqual([
      'bar',
      'hatch',
      'bracket',
    ]);
    expect(spans.map((span) => span.getAttribute('data-ov-tone'))).toEqual([
      null,
      'warning',
      'purple',
    ]);
    expect(spans.map((span) => span.getAttribute('data-ov-tip'))).toEqual([
      'Run',
      'Wait',
      'Window',
    ]);
  });

  it('draws the rest of an open span to the end of the domain, from where it stops', () => {
    draw({
      rows: [
        {
          id: 'a',
          label: 'A',
          spans: [
            { from: 20, to: 60, label: 'Running', open: true },
            { from: 0, to: 10, label: 'Done' },
          ],
        },
      ],
    });
    const tails = parts('tail');
    expect(tails).toHaveLength(1);
    expect(custom(tails[0], '--_from')).toBe('60');
    expect(custom(tails[0], '--_size')).toBe('40');
    expect(parts('span')[0]?.getAttribute('data-ov-open')).toBe('true');
  });

  it('draws no tail for an open span that already reaches the end', () => {
    draw({
      rows: [{ id: 'a', label: 'A', spans: [{ from: 20, to: 100, label: 'Running', open: true }] }],
    });
    expect(parts('tail')).toHaveLength(0);
  });

  it('puts a mark at its place, with the glyph it asks for, and keeps one that is out of range on the track', () => {
    draw({
      rows: [
        {
          id: 'a',
          label: 'A',
          marks: [
            { at: 25, label: 'Start', icon: 'rotate-cw', tone: 'error' },
            { at: 500, label: 'Late' },
            { at: -5, label: 'Early' },
          ],
        },
      ],
    });
    const marks = parts('mark');
    expect(marks.map((mark) => custom(mark, '--_at'))).toEqual(['25', '100', '0']);
    expect(marks[0]?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('rotate-cw');
    expect(marks[0]?.getAttribute('data-ov-tone')).toBe('error');
    expect(marks[1]?.querySelector('svg')).toBeNull();
    expect(marks.map((mark) => mark.getAttribute('data-ov-tip'))).toEqual([
      'Start',
      'Late',
      'Early',
    ]);
  });

  it('draws the label of a row and one code chip after it, with the whole text as the tip of a cut label', () => {
    draw({
      rows: [
        { id: 'a', label: 'Liveness', meta: 'GET :http 8080 /healthz' },
        { id: 'b', label: 'Startup' },
      ],
    });
    expect(parts('label', row('a'))[0]?.textContent).toBe('Liveness');
    expect(parts('label', row('a'))[0]?.hasAttribute('data-ov-clip')).toBe(true);
    const meta = parts('meta', row('a'));
    expect(meta).toHaveLength(1);
    expect(meta[0]?.textContent).toBe('GET :http 8080 /healthz');
    expect(parts('meta', row('b'))).toHaveLength(0);
  });
});

describe('Timeline row bookends', () => {
  it('resolves the object, type or fallback beside the label, indenting inside the same column by at most two steps', () => {
    const visuals: Readonly<Record<string, TileVisual>> = {
      'res:bundle': { icon: 'package' },
      'type:task': { icon: 'layers' },
    };
    render(
      <VisualSourceProvider
        source={{ get: (key) => visuals[key], subscribe: () => () => undefined }}
      >
        <Timeline
          label="Start"
          domain={[0, 100]}
          format={seconds}
          labelWidth={200}
          rows={[
            {
              id: 'a',
              label: 'Bundle',
              visual: { visual: 'res:bundle', type: 'type:task', fallback: 'box' },
              depth: -1,
            },
            { id: 'b', label: 'Build', visual: { type: 'type:task', fallback: 'box' }, depth: 1 },
            { id: 'c', label: 'Read', visual: { fallback: 'database' }, depth: 8 },
            { id: 'd', label: 'Finish' },
          ]}
        />
      </VisualSourceProvider>,
    );
    expect(
      parts('visual').map((face) => face.querySelector('svg')?.getAttribute('data-ov-glyph')),
    ).toEqual(['package', 'layers', 'database']);
    expect(parts('row').map((face) => face.getAttribute('data-ov-depth'))).toEqual([
      null,
      '1',
      '2',
      null,
    ]);
    expect(screen.getByRole('img', { name: 'Bundle' })).toBe(row('a'));
    expect(parts('visual', row('d'))).toHaveLength(0);
  });

  it('names the verdict with the duration, but does not read an explicit state word twice', () => {
    draw({
      rows: [
        { id: 'done', label: 'Fetch', value: '12 s', status: 'healthy' },
        { id: 'next', label: 'Test', value: 'Queued', status: 'progress', queued: true },
      ],
    });
    expect(screen.getByRole('img', { name: 'Fetch: 12 s; Healthy' })).toBe(row('done'));
    expect(screen.getByRole('img', { name: 'Test: Queued' })).toBe(row('next'));
    expect(
      parts('status').map((face) => face.querySelector('svg')?.getAttribute('data-ov-glyph')),
    ).toEqual(['status-success', 'clock']);
    expect(parts('value').map((face) => face.textContent)).toEqual(['12 s', 'Queued']);
  });

  it('keeps a named status when no row has a value or an action', () => {
    draw({ selectedId: 'failed', rows: [{ id: 'failed', label: 'Upload', status: 'error' }] });
    const image = screen.getByRole('img', { name: 'Upload: Error' });
    expect(image.getAttribute('aria-current')).toBe('true');
    expect(parts('status', image)[0]?.getAttribute('data-ov-tip')).toBe('Error');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('aligns elapsed time independently of the value and leaves an unmeasured row without a time', () => {
    const { rerender } = draw({
      rows: [
        { id: 'read', label: 'Read', duration: '0:06' },
        { id: 'wait', label: 'Wait' },
      ],
    });
    expect(screen.getByRole('img', { name: 'Read: 0:06' })).toBe(row('read'));
    expect(parts('duration', row('wait'))).toHaveLength(0);
    expect(parts('value')).toHaveLength(0);
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={[
          { id: 'read', label: 'Read', value: '200 items', status: 'healthy', duration: '1:11' },
        ]}
      />,
    );
    const measured = screen.getByRole('img', { name: 'Read: 200 items; Healthy; 1:11' });
    expect(parts('value', measured)[0]?.textContent).toBe('200 items');
    expect(parts('duration', measured)[0]?.textContent).toBe('1:11');
  });

  it('moves only one open progress glyph while live, never the queue, a closed span or a paused snapshot', () => {
    const open = [{ from: 12, to: 48, label: 'Processing', open: true }];
    const rows: readonly TimelineRow[] = [
      { id: 'wait', label: 'Wait', status: 'progress', queued: true },
      {
        id: 'past',
        label: 'Earlier',
        status: 'progress',
        spans: [{ from: 0, to: 12, label: 'Previous' }],
      },
      { id: 'first', label: 'Render', status: 'progress', spans: open },
      { id: 'last', label: 'Write', status: 'progress', spans: open },
    ];
    const spinning = () =>
      [...root().querySelectorAll('[data-ov-icon-motion="spin"]')].map((icon) =>
        icon.closest('[data-ov-row]')?.getAttribute('data-ov-row'),
      );
    const { rerender } = draw({ rows, live: true, selectedId: 'last' });
    expect(spinning()).toEqual(['first']);
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={rows}
        live
        selectedId="past"
      />,
    );
    expect(spinning()).toEqual(['first']);

    const done: TimelineRow = {
      id: 'first',
      label: 'Pages',
      status: 'healthy',
      duration: '0:44',
      spans: [{ from: 12, to: 56, label: 'Rendered' }],
    };
    const updated = rows.map((item) => (item.id === done.id ? done : item));
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={updated}
        live
        selectedId="past"
      />,
    );
    expect(spinning()).toEqual(['last']);
    const finished = screen.getByRole('img', { name: 'Pages: Rendered; Healthy; 0:44' });
    expect(parts('status', finished)[0]?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe(
      'status-success',
    );
    expect(custom(parts('span', finished)[0], '--_size')).toBe('44');
    expect(parts('tail', finished)).toHaveLength(0);

    rerender(
      <Timeline label="Start" domain={[0, 100]} format={seconds} rows={rows} selectedId="first" />,
    );
    expect(spinning()).toEqual([]);
    expect(parts('tail')).toHaveLength(2);
  });
});

describe('Timeline selection', () => {
  it('keeps focus and uses the latest action only for row clicks when the playhead moves', () => {
    const before = vi.fn();
    const after = vi.fn();
    const item: TimelineRow = {
      id: 'read',
      label: 'Read',
      marks: [{ at: 10, label: 'Done', icon: 'check' }],
    };
    const scene = (at: number, onSelect?: TimelineProps['onSelect']) => (
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={[item]}
        selectedId="read"
        onSelect={onSelect}
        now={{ at, label: 'Now' }}
      />
    );
    const { rerender } = render(scene(10, before));
    const button = screen.getByRole('button', { pressed: true });
    button.focus();
    rerender(scene(20, after));
    expect(document.activeElement).toBe(button);
    expect(custom(parts('now')[0], '--_at')).toBe('20');
    fireEvent.click(parts('tick').at(0)!);
    fireEvent.click(parts('now').at(0)!);
    fireEvent.click(parts('mark', button).at(0)!.querySelector('svg')!);
    expect(before).not.toHaveBeenCalled();
    expect(after.mock.calls).toEqual([['read']]);

    rerender(scene(30));
    const image = screen.getByRole('img', { name: 'Read: Done' });
    expect(image.getAttribute('aria-current')).toBe('true');
    fireEvent.click(image);
    expect(after).toHaveBeenCalledTimes(1);
  });

  it('makes the entire row one native tab stop, including the plot and both bookends, with controlled selection', () => {
    const onSelect = vi.fn();
    const rows: readonly TimelineRow[] = [
      { id: 'a', label: 'Fetch' },
      {
        id: 'b',
        label: 'Test',
        visual: { fallback: 'beaker' },
        meta: 'run',
        spans: [{ from: 5, to: 9, label: 'Checks' }],
        marks: [{ at: 9, label: 'Done' }],
        value: 'Passed',
        status: 'healthy',
        duration: '0:04',
      },
    ];
    const { rerender } = draw({ rows, onSelect, selectedId: 'a' });
    const button = screen.getByRole('button', {
      name: 'Test, run: Checks; Done; Passed; Healthy; 0:04',
      pressed: false,
    });
    expect(button).toBeInstanceOf(HTMLButtonElement);
    expect(button.getAttribute('type')).toBe('button');
    expect(button.tabIndex).toBe(0);
    button.focus();
    for (const part of ['visual', 'meta', 'span', 'mark', 'status', 'duration']) {
      fireEvent.click(parts(part, button).at(0)!);
      expect(onSelect.mock.calls, part).toEqual([['b']]);
      onSelect.mockClear();
    }

    expect(screen.getByRole('button', { pressed: true })).toBe(row('a'));
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={rows}
        onSelect={onSelect}
        selectedId="b"
      />,
    );
    expect(screen.getByRole('button', { pressed: true })).toBe(button);
    expect(document.activeElement).toBe(button);
  });
});

describe('Timeline items', () => {
  const rows: readonly TimelineRow[] = [
    {
      id: 'web',
      label: 'web',
      marks: [
        { id: 'late', at: 90, label: 'Upgrade r3' },
        { at: 95, label: 'Seen' },
      ],
      spans: [
        { id: 'down', from: 60, to: 70, label: '1 of 3 ready', tone: 'error' },
        { id: 'up', from: 0, to: 60, label: '3 of 3 ready', tone: 'success' },
      ],
      value: '3/3',
    },
    { id: 'plain', label: 'plain', marks: [{ at: 10, label: 'Done' }] },
  ];
  const item = (name: string) => screen.getByRole('button', { name });
  const pick = () => parts('pick')[0]!;

  it('says which span or mark was chosen, and the row alone for everything else on it', () => {
    const onSelect = vi.fn();
    draw({ rows, onSelect });
    fireEvent.click(item('1 of 3 ready'));
    fireEvent.click(item('Upgrade r3'));
    fireEvent.click(pick());
    fireEvent.click(parts('mark', row('web'))[1]!);
    fireEvent.click(parts('value', row('web'))[0]!);
    fireEvent.click(row('plain'));
    expect(onSelect.mock.calls).toEqual([
      ['web', 'down'],
      ['web', 'late'],
      ['web'],
      ['web'],
      ['web'],
      ['plain'],
    ]);
  });

  it('keeps one tab stop in a row and goes through it in the order of time', () => {
    draw({ rows, onSelect: vi.fn() });
    expect(
      [...row('web').querySelectorAll('button')].filter(({ tabIndex }) => tabIndex === 0),
    ).toEqual([pick()]);
    pick().focus();
    const walk = [
      'ArrowRight',
      'ArrowRight',
      'ArrowRight',
      'ArrowRight',
      'ArrowLeft',
      'Home',
      'ArrowLeft',
      'End',
    ].map((key) => {
      fireEvent.keyDown(document.activeElement!, { key });
      return document.activeElement?.getAttribute('data-ov-item') ?? 'row';
    });
    expect(walk).toEqual(['up', 'down', 'late', 'late', 'down', 'row', 'row', 'late']);
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowLeft', metaKey: true });
    expect(document.activeElement).toBe(item('Upgrade r3'));
  });

  it('is in the tab order by its own word, because WebKit leaves a plain button out', () => {
    draw({ rows, onSelect: vi.fn() });
    expect(pick().getAttribute('tabindex')).toBe('0');
  });

  it('keeps the focus on its item when others come and go, and gives it to the row when the item goes', () => {
    const marks = ['m1', 'm2', 'm3'].map((id, index) => ({ id, at: 10 * (index + 1), label: id }));
    const scene = (...ids: string[]) => (
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        onSelect={vi.fn()}
        rows={[{ id: 'web', label: 'web', marks: marks.filter(({ id }) => ids.includes(id)) }]}
      />
    );
    const { rerender } = render(scene('m2', 'm3'));
    item('m2').focus();
    rerender(scene('m1', 'm2', 'm3'));
    expect(document.activeElement).toBe(item('m2'));
    rerender(scene('m2'));
    expect(document.activeElement).toBe(item('m2'));
    rerender(scene('m1', 'm3'));
    expect(document.activeElement).toBe(pick());
    item('m3').focus();
    rerender(scene());
    expect(document.activeElement).toBe(row('web'));
  });

  it('puts the shorter span on top, and lets two marks share what is between them', () => {
    draw({
      onSelect: vi.fn(),
      rows: [
        {
          id: 'web',
          label: 'web',
          spans: [
            { id: 'short', from: 40, to: 42, label: 'short' },
            { id: 'long', from: 0, to: 82, label: 'long' },
          ],
          marks: [
            { id: 'b', at: 52, label: 'b' },
            { id: 'a', at: 50, label: 'a' },
          ],
        },
      ],
    });
    const layer = (name: string) => Number(custom(item(name), '--_layer'));
    expect(layer('long')).toBeLessThan(layer('short'));
    expect(layer('short')).toBeLessThan(layer('a'));
    expect([
      custom(item('a'), '--_before'),
      custom(item('a'), '--_after'),
      custom(item('b'), '--_before'),
      custom(item('b'), '--_after'),
    ]).toEqual(['', '1', '1', '']);
    expect(custom(item('short'), '--_after')).toBe('');
  });

  it('follows the direction of writing', () => {
    draw({ rows, onSelect: vi.fn() });
    root().parentElement!.style.direction = 'rtl';
    row('web').style.direction = 'rtl';
    pick().focus();
    fireEvent.keyDown(pick(), { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(item('3 of 3 ready'));
  });

  it('presses the chosen thing and not its row, and only in the row that is highlighted', () => {
    const twin = { ...rows[0]!, id: 'twin', label: 'twin' };
    const { rerender } = draw({
      rows: [rows[0]!, twin],
      onSelect: vi.fn(),
      selectedId: 'web',
      selectedItem: 'down',
    });
    expect(screen.getAllByRole('button', { pressed: true })).toEqual([
      row('web').querySelector('[data-ov-item="down"]'),
    ]);
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={[rows[0]!, twin]}
        onSelect={vi.fn()}
        selectedId="web"
      />,
    );
    expect(screen.getAllByRole('button', { pressed: true })).toEqual([pick()]);
  });

  it('names the row in full once, and draws no button without onSelect', () => {
    const { rerender } = draw({ rows, onSelect: vi.fn() });
    expect(screen.getByRole('group', { name: 'web' })).toBe(row('web'));
    expect(pick().getAttribute('aria-label')).toBe(
      'web: 1 of 3 ready; 3 of 3 ready; Upgrade r3; Seen; 3/3',
    );
    expect(parts('value', row('web'))[0]!.closest('[aria-hidden="true"]')).not.toBeNull();
    rerender(<Timeline label="Start" domain={[0, 100]} format={seconds} rows={rows} />);
    expect(screen.queryAllByRole('button')).toEqual([]);
    expect(row('web').getAttribute('role')).toBe('img');
  });
});

describe('Timeline caption', () => {
  it('draws the caption in the cell of the axis row that is left of the ticks, as words for the eye', () => {
    draw({ label: 'Start', caption: 'Run', rows: [{ id: 'a', label: 'A' }] });
    const caption = parts('caption');
    expect(caption).toHaveLength(1);
    expect(caption[0]?.textContent).toBe('Run');
    expect(caption[0]?.getAttribute('aria-hidden')).toBe('true');
    expect(caption[0]?.hasAttribute('data-ov-clip')).toBe(true);
  });

  it('leaves the name of the timeline to its label: the caption is not read, and does not rename the group or a row', () => {
    draw({
      label: 'Start',
      caption: 'Run',
      rows: [{ id: 'a', label: 'A', spans: [{ from: 0, to: 10, label: 'Span' }] }],
    });
    expect(root().getAttribute('aria-label')).toBe('Start');
    expect(row('a').getAttribute('aria-label')).toBe('A: Span');
    expect(screen.queryByText('Run', { ignore: '[aria-hidden="true"]' })).toBeNull();
  });

  it('draws no caption without one, and one for the timeline however many rows it has', () => {
    const { unmount } = draw({ rows: [{ id: 'a', label: 'A' }] });
    expect(parts('caption')).toHaveLength(0);
    unmount();
    draw({
      caption: 'Run',
      rows: [
        { id: 'a', label: 'A' },
        { id: 'b', label: 'B' },
      ],
    });
    expect(parts('caption')).toHaveLength(1);
  });

  it('draws the caption with an axis that has no rows', () => {
    draw({ caption: 'Run', rows: [] });
    expect(parts('caption')[0]?.textContent).toBe('Run');
  });
});

describe('Timeline windows', () => {
  const window = (
    spans: TimelineRow['spans'],
    marks: TimelineRow['marks'],
    domain: readonly [number, number] = [0, 100],
  ) => {
    cleanup();
    draw({ domain, rows: [{ id: 'a', label: 'A', spans, marks }] });
    return { spans: parts('span'), marks: parts('mark') };
  };

  const BRACKET = { from: 10, to: 60, label: 'Window', shape: 'bracket' } as const;

  it('is capped by the glyph that stands at its end: its line ends in it, and the glyph knows it is at an end', () => {
    const drawn = window(
      [BRACKET],
      [{ at: 60, label: 'Restart', icon: 'rotate-cw', tone: 'error' }],
    );
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('glyph');
    expect(drawn.marks[0]?.getAttribute('data-ov-edge')).toBe('end');
  });

  it('is capped by a diamond, a mark with no glyph, as by a glyph, and says which', () => {
    const drawn = window([BRACKET], [{ at: 60, label: 'Signal' }]);
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('diamond');
    expect(drawn.marks[0]?.getAttribute('data-ov-edge')).toBe('end');
  });

  it('is capped for the larger of the marks at its end', () => {
    const drawn = window(
      [BRACKET],
      [
        { at: 60, label: 'Signal' },
        { at: 60, label: 'Restart', icon: 'rotate-cw' },
      ],
    );
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('glyph');
  });

  it('keeps its wall and its length when no mark stands at its end: a mark at its start or in the middle is on the line, not a cap', () => {
    const drawn = window(
      [BRACKET],
      [
        { at: 10, label: 'Start' },
        { at: 35, label: 'Middle', icon: 'close' },
        { at: 80, label: 'After' },
      ],
    );
    expect(drawn.spans[0]?.hasAttribute('data-ov-capped')).toBe(false);
    expect(drawn.marks.map((mark) => mark.hasAttribute('data-ov-edge'))).toEqual([
      false,
      false,
      false,
    ]);
  });

  it('takes the end of a window that is given back to front as its end', () => {
    const drawn = window(
      [{ from: 60, to: 10, label: 'Window', shape: 'bracket' }],
      [{ at: 60, label: 'Restart', icon: 'rotate-cw' }],
    );
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('glyph');
  });

  it('takes an end that the domain cuts as the end of the axis, for a window and for its mark alike', () => {
    const drawn = window(
      [{ from: 10, to: 500, label: 'Window', shape: 'bracket' }],
      [{ at: 900, label: 'Kill', icon: 'close' }],
    );
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('glyph');
    expect(drawn.marks[0]?.getAttribute('data-ov-edge')).toBe('end');
  });

  it('compares places as a drawing does, not as arithmetic does: 0.1 and 0.2 end where 0.3 does', () => {
    const drawn = window(
      [{ from: 0, to: 0.3, label: 'Window', shape: 'bracket' }],
      [{ at: 0.1 + 0.2, label: 'Kill', icon: 'close' }],
      [0, 1],
    );
    expect(drawn.spans[0]?.getAttribute('data-ov-capped')).toBe('glyph');
  });

  it('is not capped by a mark of another row, and a bar is never capped, whatever stands at its end', () => {
    cleanup();
    draw({
      rows: [
        { id: 'a', label: 'A', spans: [BRACKET] },
        {
          id: 'b',
          label: 'B',
          spans: [
            { from: 10, to: 60, label: 'Work' },
            { from: 60, to: 80, label: 'Wait', shape: 'hatch' },
          ],
          marks: [
            { at: 60, label: 'Done', icon: 'check' },
            { at: 80, label: 'Gone', icon: 'close' },
          ],
        },
      ],
    });
    expect(parts('span').map((span) => span.hasAttribute('data-ov-capped'))).toEqual([
      false,
      false,
      false,
    ]);
    expect(parts('mark').map((mark) => mark.hasAttribute('data-ov-edge'))).toEqual([false, false]);
  });

  it('caps each window by the mark at its own end', () => {
    const drawn = window(
      [BRACKET, { from: 70, to: 90, label: 'Second', shape: 'bracket' }],
      [
        { at: 90, label: 'Signal' },
        { at: 60, label: 'Restart', icon: 'rotate-cw' },
      ],
    );
    expect(drawn.spans.map((span) => span.getAttribute('data-ov-capped'))).toEqual([
      'glyph',
      'diamond',
    ]);
    expect(drawn.marks.map((mark) => mark.getAttribute('data-ov-edge'))).toEqual(['end', 'end']);
  });
});

describe('Timeline cadence', () => {
  const cadence = (
    from: number,
    every: number,
    until?: number,
    domain: readonly [number, number] = [0, 100],
  ) => {
    cleanup();
    draw({
      domain,
      rows: [{ id: 'a', label: 'A', cadence: { from, every, until, label: 'Every check' } }],
    });
    return parts('cadence')[0];
  };

  it('is one box that repeats a tick, never one node for each tick', () => {
    const drawn = cadence(10, 10, 50);
    expect(parts('cadence')).toHaveLength(1);
    expect([custom(drawn, '--_from'), custom(drawn, '--_size'), custom(drawn, '--_gaps')]).toEqual([
      '10',
      '40',
      '4',
    ]);
  });

  it('runs to the end of the domain without an end of its own', () => {
    const drawn = cadence(0, 10);
    expect([custom(drawn, '--_from'), custom(drawn, '--_size'), custom(drawn, '--_gaps')]).toEqual([
      '0',
      '100',
      '10',
    ]);
  });

  it('runs to the end however small the step is, so that the drawing never says the checks stop early', () => {
    const drawn = cadence(0, 1, undefined, [0, 1000]);
    expect([custom(drawn, '--_from'), custom(drawn, '--_size'), custom(drawn, '--_gaps')]).toEqual([
      '0',
      '100',
      '1000',
    ]);
  });

  it('starts at the first tick that is inside the domain', () => {
    const drawn = cadence(-25, 10);
    expect([custom(drawn, '--_from'), custom(drawn, '--_gaps')]).toEqual(['5', '9']);
  });

  it('is one tick when only one fits, and nothing when none does', () => {
    const one = cadence(100, 10);
    expect(one?.getAttribute('data-ov-single')).toBe('true');
    expect(custom(one, '--_size')).toBe('0');
    expect(cadence(120, 10)).toBeUndefined();
  });

  it('is nothing for a step that is not a positive number', () => {
    expect(cadence(0, 0)).toBeUndefined();
    expect(cadence(0, -5)).toBeUndefined();
    expect(cadence(0, Number.NaN)).toBeUndefined();
  });
});

describe('Timeline columns', () => {
  it('has the label width the caller chose, 130 px by default', () => {
    const { rerender } = draw({ rows: [{ id: 'a', label: 'A' }] });
    expect(root().getAttribute('data-ov-label-width')).toBe('130');
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={[{ id: 'a', label: 'A' }]}
        labelWidth={160}
      />,
    );
    expect(root().getAttribute('data-ov-label-width')).toBe('160');
  });

  it('draws a value column only when some row has a value, and a chip column only when some row has one', () => {
    const { rerender } = draw({
      rows: [
        { id: 'a', label: 'A' },
        { id: 'b', label: 'B' },
      ],
    });
    expect(root().hasAttribute('data-ov-value')).toBe(false);
    expect(root().hasAttribute('data-ov-meta')).toBe(false);
    expect(parts('value')).toHaveLength(0);
    rerender(
      <Timeline
        label="Start"
        domain={[0, 100]}
        format={seconds}
        rows={[
          { id: 'a', label: 'A', value: '30 s', meta: 'TCP :80' },
          { id: 'b', label: 'B' },
        ]}
      />,
    );
    expect(root().getAttribute('data-ov-value')).toBe('true');
    expect(root().getAttribute('data-ov-meta')).toBe('true');
    expect(parts('value').map((value) => value.textContent)).toEqual(['30 s']);
    expect(parts('value', row('b'))).toHaveLength(0);
  });

  it('has the chip width the caller chose, 160 px by default', () => {
    const rows = [{ id: 'a', label: 'A', meta: 'TCP :80' }];
    const { rerender } = draw({ rows });
    expect(root().getAttribute('data-ov-meta-width')).toBe('160');
    rerender(
      <Timeline label="Start" domain={[0, 100]} format={seconds} rows={rows} metaWidth={256} />,
    );
    expect(root().getAttribute('data-ov-meta-width')).toBe('256');
  });
});

describe('Timeline now', () => {
  it('draws one line at the moment, named, over the rows', () => {
    draw({
      domain: [0, 200],
      now: { at: 50, label: 'Now', tone: 'info' },
      rows: [{ id: 'a', label: 'A' }],
    });
    const now = parts('now');
    expect(now).toHaveLength(1);
    expect(custom(now[0], '--_at')).toBe('25');
    expect(now[0]?.getAttribute('data-ov-tip')).toBe('Now');
    expect(now[0]?.getAttribute('data-ov-tone')).toBe('info');
    expect(screen.getByRole('img', { name: 'Now' })).toBeTruthy();
  });

  it('draws no line without a moment', () => {
    draw({ rows: [{ id: 'a', label: 'A' }] });
    expect(parts('now')).toHaveLength(0);
  });
});

describe('Timeline accessible names', () => {
  it('names a row by its label, its chip, what it draws and its value', () => {
    draw({
      rows: [
        {
          id: 'a',
          label: 'Liveness',
          meta: 'TCP :80',
          spans: [{ from: 0, to: 10, label: 'Initial delay' }],
          cadence: { from: 10, every: 10, label: 'Every 10 s' },
          marks: [{ at: 30, label: 'Restart' }],
          value: '30 s',
        },
      ],
    });
    expect(
      screen.getByRole('img', {
        name: 'Liveness, TCP :80: Initial delay; Every 10 s; Restart; 30 s',
      }),
    ).toBeTruthy();
  });

  it('is only the label for a row with nothing to draw', () => {
    draw({ rows: [{ id: 'a', label: 'Alpha' }] });
    expect(screen.getByRole('img', { name: 'Alpha' })).toBeTruthy();
  });
});

describe('Timeline props', () => {
  it('pass data attributes through but own the role, the name and the styling', () => {
    const Loose = Timeline as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Start"
        domain={[0, 1]}
        format={seconds}
        rows={[]}
        data-testid="probe"
        role="list"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const group = screen.getByTestId('probe');
    expect(group.getAttribute('role')).toBe('group');
    expect(group.getAttribute('aria-label')).toBe('Start');
    expect(group.getAttribute('class')).not.toContain('restyled');
    expect(group.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the timeline needs its accessible name
    const noLabel: TimelineProps = { domain: [0, 1], format: seconds, rows: [] };
    const width: TimelineProps = {
      label: 'a',
      domain: [0, 1],
      format: seconds,
      rows: [],
      // @ts-expect-error the label width comes from a closed set
      labelWidth: 100,
    };
    const meta: TimelineProps = {
      label: 'a',
      domain: [0, 1],
      format: seconds,
      rows: [],
      // @ts-expect-error the chip width comes from a closed set
      metaWidth: 200,
    };
    const shape: TimelineRow = {
      id: 'a',
      label: 'a',
      // @ts-expect-error a span shape comes from a closed set
      spans: [{ from: 0, to: 1, label: 'x', shape: 'wavy' }],
    };
    const styled: TimelineProps = {
      label: 'a',
      domain: [0, 1],
      format: seconds,
      rows: [],
      // @ts-expect-error a consumer cannot restyle a kit part
      style: { width: 1 },
    };
    expect([noLabel, width, meta, shape, styled]).toHaveLength(5);
  });
});

describe('the Timeline examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('group').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'Timeline.module.css'), 'utf8');

describe('the Timeline stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('shares the columns of the whole timeline with every row, so that the labels and the lanes line up', () => {
    expect(declarationsOf(css, '.row')).toMatchObject({
      'grid-template-columns': 'subgrid',
      'grid-column': '1 / -1',
    });
  });

  it('takes the two layers behind and over the rows out of the placement, so that they span every row', () => {
    for (const selector of ['.grid', '.over']) {
      expect(declarationsOf(css, selector).position).toBe('absolute');
    }
  });

  it('gives the chip and the value columns widths that do not depend on the rows, so that stacked timelines line up', () => {
    const columns = cssRules(css)
      .map((entry) => entry.declarations['grid-template-columns'] ?? '')
      .join('\n');
    expect(columns).not.toMatch(/fit-content|auto/u);
    expect(columns).toContain('72px');
    expect(columns).toContain('var(--_meta)');
    for (const width of ['160', '256']) {
      expect(declarationsOf(css, `.root[data-ov-meta-width='${width}']`)['--_meta']).toBe(
        `${width}px`,
      );
    }
  });

  it('paints chart guides independently of the accent or categorical fill used by spans and their tails', () => {
    expect(declarationsOf(css, '.line')['background-color']).toBe('var(--ov-chart-grid)');
    for (const selector of ['.span', '.tail']) {
      expect(declarationsOf(css, selector)['--_fill']).toBe('var(--ov-accent)');
      for (const hue of DATA_COLORS) {
        expect(declarationsOf(css, `${selector}[data-ov-tone='${hue}']`)['--_fill']).toBe(
          `var(--ov-data-${hue})`,
        );
      }
    }
  });

  it('does not pinch an open span where it meets its tail, and fades toward the end in either direction of writing', () => {
    expect(declarationsOf(css, ".span[data-ov-open='true']")).toMatchObject({
      'border-start-end-radius': '0',
      'border-end-end-radius': '0',
    });
    expect(declarationsOf(css, '.tail')).toMatchObject({
      'border-start-start-radius': '0',
      'border-end-start-radius': '0',
    });
    expect(declarationsOf(css, '.tail')['background-image']).toContain('var(--_direction)');
    expect(declarationsOf(css, '.root')['--_direction']).toBe('to right');
    expect(declarationsOf(css, '.root:dir(rtl)')['--_direction']).toBe('to left');
  });

  it('takes the label width from the closed set', () => {
    for (const width of ['96', '130', '160', '200']) {
      expect(declarationsOf(css, `.root[data-ov-label-width='${width}']`)['--_label']).toBe(
        `${width}px`,
      );
    }
  });

  it('draws a waiting span hatched, never as colour alone', () => {
    expect(declarationsOf(css, ".span[data-ov-shape='hatch']")['background-image']).toMatch(
      /^repeating-linear-gradient\(/u,
    );
  });

  it('draws a window on the line of the row: a line of 1 px through a box as high as a bar, with a wall at each end, so that the marks of the row stand on it', () => {
    const bracket = declarationsOf(css, ".span[data-ov-shape='bracket']");
    expect(bracket).toMatchObject({
      'border-style': 'none solid',
      'border-radius': '0',
      'background-color': 'transparent',
      'background-size': '100% 1px',
      'background-repeat': 'no-repeat',
    });
    expect(bracket['background-image']).toMatch(/^linear-gradient\(/u);
    // The box is the bar's (8 px on the middle of the row): the rule sets no place and no height of its own.
    expect(bracket['inset-block-start']).toBeUndefined();
    expect(bracket['block-size']).toBeUndefined();
    expect(declarationsOf(css, '.span')).toMatchObject({
      'inset-block-start': 'calc(50% - 4px)',
      'block-size': '8px',
    });
  });

  it('ends the line of a capped window at the mark that caps it: no wall, and shorter by half of the mark', () => {
    expect(declarationsOf(css, ".span[data-ov-capped='glyph']")).toMatchObject({
      'border-inline-end-style': 'none',
      'inline-size': 'calc(var(--_size, 0) * 1% - 6px)',
    });
    expect(declarationsOf(css, ".span[data-ov-capped='diamond']")).toMatchObject({
      'border-inline-end-style': 'none',
      'inline-size': 'calc(var(--_size, 0) * 1% - 5px)',
    });
  });

  it('draws the caption in the first cell of the first row of the grid, beside the axis, on the line of its ticks', () => {
    expect(declarationsOf(css, '.caption')).toMatchObject({
      'grid-row': '1',
      'grid-column': '1',
      'align-self': 'start',
      'font-size': 'var(--ov-fs-12)',
      'font-weight': '600',
      'line-height': 'var(--ov-lh-16)',
      'text-overflow': 'ellipsis',
    });
    expect(declarationsOf(css, '.tick')).toMatchObject({
      'inset-block-start': '0',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
    });
  });

  it('draws cadence as a repeating tick of one box', () => {
    expect(declarationsOf(css, '.cadence')['background-image']).toMatch(
      /^repeating-linear-gradient\(/u,
    );
  });
});

describe('Timeline, a pending row', () => {
  it('keeps its label and value, draws none of its spans or marks and says it is loading', () => {
    render(
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        onSelect={() => undefined}
        rows={[
          {
            id: 'a',
            label: 'api',
            value: '1/1',
            pending: true,
            spans: [{ id: 's', from: 0, to: 5, label: 'Ready' }],
            marks: [{ id: 'm', at: 2, label: 'Restart' }],
          },
        ]}
      />,
    );
    const row = screen.getByRole('button', { name: 'api: Loading; 1/1' }).closest('[data-ov-row]')!;
    expect(row.querySelector('[data-ov-part="pending"]')).not.toBeNull();
    expect(row.querySelector('[data-ov-part="span"], [data-ov-part="mark"]')).toBeNull();
  });
});

describe('the Timeline stylesheet, a row lead', () => {
  it('paints the lead in the tone it was given', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Timeline.module.css'), 'utf8');
    expect(declarationsOf(css, '.lead').color).toBe('var(--_lead)');
    expect(declarationsOf(css, '.diamond')['background-color']).toBe('var(--_lead)');
  });

  it('draws a gap as a gap even with words or still going on', () => {
    const { container } = render(
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        rows={[
          {
            id: 'a',
            label: 'api',
            spans: [
              { from: 0, to: 5, label: 'Not recorded', shape: 'gap', text: 'no', open: true },
            ],
          },
        ]}
      />,
    );
    expect(container.querySelector('[data-ov-part="words"], [data-ov-part="tail"]')).toBeNull();
  });
});

describe('a lead on a selected row', () => {
  it('reads at 3:1 or better against the selection in every theme, whatever its tone', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Timeline.module.css'), 'utf8');
    const ink = declarationsOf(css, ".row[data-ov-selected='true'] .lead")['--_lead'];
    const role = /^var\(--ov-([a-z-]+)\)$/.exec(ink ?? '')?.[1] as 'fg';
    expect(role).toBeDefined();
    for (const theme of THEME_DEFINITIONS) {
      expect(
        contrastRatio(
          theme.colors[role],
          theme.colors['selection-active'],
          theme.colors['bg-island'],
        ),
        theme.id,
      ).toBeGreaterThanOrEqual(3);
    }
  });
});

describe('the Timeline stylesheet, label widths', () => {
  it('has the label column of 220 px', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Timeline.module.css'), 'utf8');
    expect(declarationsOf(css, ".root[data-ov-label-width='220']")['--_label']).toBe('220px');
  });
});

describe('a Timeline row whose answer arrives', () => {
  it('keeps its element and its name, whether or not it comes with things to choose', () => {
    const timeline = (row: Partial<TimelineRow>) => (
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        onSelect={() => undefined}
        rows={[{ id: 'a', label: 'api', ...row }]}
      />
    );
    const view = render(timeline({ pending: true }));
    const element = view.container.querySelector('[data-ov-row="a"]');
    const label = view.container.querySelector('[data-ov-part="label"]');
    view.rerender(timeline({ spans: [{ id: 's', from: 0, to: 5, label: 'Ready' }] }));
    expect(view.container.querySelector('[data-ov-row="a"]')).toBe(element);
    expect(view.container.querySelector('[data-ov-part="label"]')).toBe(label);
  });
});

describe('a click on the lane of a row', () => {
  it('gives the focus to the row’s button, for a row with things to choose too', () => {
    render(
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        onSelect={() => undefined}
        rows={[{ id: 'a', label: 'api', spans: [{ id: 's', from: 0, to: 5, label: 'Ready' }] }]}
      />,
    );
    const lane = document.querySelector('[data-ov-row="a"] [data-ov-part="plot"]')!;
    fireEvent.click(lane);
    expect(document.activeElement).toBe(
      document.querySelector('[data-ov-row="a"] [data-ov-part="pick"]'),
    );
  });
});

describe('the Timeline stylesheet, hover', () => {
  it('leaves a row that holds items under the lines of the axis, as every row is, but while it has the focus', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Timeline.module.css'), 'utf8');
    expect(declarationsOf(css, ".row[data-ov-items='true']").position).toBeUndefined();
    expect(declarationsOf(css, ".row[data-ov-items='true']:focus-within").position).toBe(
      'relative',
    );
  });
});

describe('the stems of a Timeline', () => {
  it('give way for all rows from the widest label, by what leads each, with nothing measured of a name', () => {
    const style = window.getComputedStyle.bind(window);
    vi.spyOn(window, 'getComputedStyle').mockImplementation((element) => {
      const declared = style(element);
      return new Proxy(declared, {
        get: (target, key) => {
          if (key === 'fontSize') {
            return '13px';
          }

          const value: unknown = Reflect.get(target, key);
          return typeof value === 'function' ? value.bind(target) : value;
        },
      });
    });
    const shown = (names: readonly string[]) => (
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        rows={names.map((name) => ({ id: name, label: name, stem: 'omni-' }))}
      />
    );
    const cut = (container: Element) =>
      [...container.querySelectorAll('[data-ov-stem]')].map((name) =>
        name.hasAttribute('data-ov-cut'),
      );
    const view = render(shown(['omni-a', `omni-${'W'.repeat(12)}`]));
    expect(cut(view.container)).toEqual([true, true]);
    view.rerender(shown(['omni-a', `omni-${'i'.repeat(12)}`]));
    expect(cut(view.container)).toEqual([false, false]);
    vi.restoreAllMocks();
  });
});

describe('the tip of a row value', () => {
  it('is the tip of the value and a part of the row’s spoken name', () => {
    const { container } = render(
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        rows={[{ id: 'a', label: 'api', value: 'No trace', valueTip: 'Upgrades erase traces' }]}
      />,
    );
    expect(screen.getByRole('img', { name: 'api: No trace; Upgrades erase traces' })).toBeDefined();
    expect(container.querySelector('[data-ov-part="value"]')?.getAttribute('data-ov-tip')).toBe(
      'No trace · Upgrades erase traces',
    );
  });
});

describe('a row value with a tip', () => {
  const value = (row: Partial<TimelineRow>) =>
    render(
      <Timeline
        label="Life"
        domain={[0, 10]}
        format={String}
        rows={[{ id: 'a', label: 'api', value: 'No trace', ...row }]}
      />,
    ).container.querySelector('[data-ov-part="value"]')!;

  it('says the value before the tip, so that a clipped value can still be read whole', () => {
    expect(value({ valueTip: 'Upgrades erase traces' }).getAttribute('data-ov-tip')).toBe(
      'No trace · Upgrades erase traces',
    );
  });

  it('has no tip and no extra words for a blank one', () => {
    const shown = value({ valueTip: ' ' });
    expect(shown.hasAttribute('data-ov-tip')).toBe(false);
    expect(screen.getByRole('img', { name: 'api: No trace' })).toBeDefined();
  });
});
