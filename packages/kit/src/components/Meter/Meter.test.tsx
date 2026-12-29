import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Meter, usageScale, type MeterProps, type MeterReference } from './Meter';
import * as examples from './Meter.examples';

const meter = (name = 'Memory') => screen.getByRole('img', { name: new RegExp(`^${name}`, 'u') });
const parts = (root: HTMLElement) => [
  ...root.querySelectorAll<HTMLElement>('[data-ov-part="part"]'),
];
const marks = (root: HTMLElement) => [
  ...root.querySelectorAll<HTMLElement>('[data-ov-part="mark"]'),
];
const custom = (node: HTMLElement | undefined, name: string) => node?.style.getPropertyValue(name);

describe('Meter geometry', () => {
  it('places a part from zero, as a share of the full track', () => {
    render(<Meter label="Memory" max={512} parts={[{ value: 128, label: 'Request' }]} />);
    const [part] = parts(meter());
    expect(custom(part, '--_start')).toBe('0');
    expect(custom(part, '--_size')).toBe('25');
  });

  it('stacks parts one after the other from zero', () => {
    render(
      <Meter
        label="Memory"
        max={300}
        parts={[
          { value: 100, label: 'a' },
          { value: 100, label: 'b' },
          { value: 50, label: 'c' },
        ]}
      />,
    );
    expect(
      parts(meter()).map((part) => [custom(part, '--_start'), custom(part, '--_size')]),
    ).toEqual([
      ['0', '33.333'],
      ['33.333', '33.333'],
      ['66.667', '16.667'],
    ]);
  });

  it('clamps what is beyond the track, as the stack goes, and what is not an amount', () => {
    render(
      <Meter
        label="Memory"
        max={1000}
        parts={[
          { value: 600, label: 'a' },
          { value: 600, label: 'b' },
          { value: 100, label: 'c' },
          { value: -40, label: 'd' },
          { value: Number.NaN, label: 'e' },
        ]}
      />,
    );
    expect(
      parts(meter()).map((part) => [custom(part, '--_start'), custom(part, '--_size')]),
    ).toEqual([
      ['0', '60'],
      ['60', '40'],
      ['100', '0'],
      ['100', '0'],
      ['100', '0'],
    ]);
  });

  it('places a mark on the same scale and keeps one that is out of range on the track', () => {
    render(
      <Meter
        label="Memory"
        max={400}
        parts={[]}
        marks={[
          { at: 100, label: 'a' },
          { at: 400, label: 'b' },
          { at: 900, label: 'c' },
          { at: -5, label: 'd' },
          { at: Number.NaN, label: 'e' },
        ]}
      />,
    );
    expect(marks(meter()).map((mark) => custom(mark, '--_at'))).toEqual([
      '25',
      '100',
      '100',
      '0',
      '0',
    ]);
  });

  it('draws an empty track for a scale that is not a positive number', () => {
    render(
      <Meter
        label="Memory"
        max={0}
        parts={[{ value: 10, label: 'a' }]}
        marks={[{ at: 10, label: 'm' }]}
      />,
    );
    const root = meter();
    expect(parts(root).map((part) => custom(part, '--_size'))).toEqual(['0']);
    expect(marks(root).map((mark) => custom(mark, '--_at'))).toEqual(['0']);
  });

  it('has a track and a name even with nothing to draw', () => {
    render(<Meter label="Memory" max={10} parts={[]} />);
    expect(meter().querySelector('[data-ov-part="track"]')).not.toBeNull();
  });
});

describe('Meter looks', () => {
  it('is standard and closed unless it says otherwise, and open when it has no upper bound', () => {
    const { rerender } = render(<Meter label="Memory" max={10} parts={[]} />);
    expect(meter().getAttribute('data-ov-size')).toBe('standard');
    expect(meter().getAttribute('data-ov-end')).toBe('closed');
    rerender(<Meter label="Memory" max={10} parts={[]} end="open" size="tall" />);
    expect(meter().getAttribute('data-ov-end')).toBe('open');
    expect(meter().getAttribute('data-ov-size')).toBe('tall');
  });

  it('says a part is derived with a hatch, and gives each part its tone', () => {
    render(
      <Meter
        label="Memory"
        max={10}
        parts={[
          { value: 2, label: 'Request from the limit', hatch: true, tone: 'warning' },
          { value: 2, label: 'Plain' },
          { value: 2, label: 'Purple', tone: 'purple' },
        ]}
      />,
    );
    const drawn = parts(meter());
    expect(drawn.map((part) => part.getAttribute('data-ov-hatch'))).toEqual(['true', null, null]);
    expect(drawn.map((part) => part.getAttribute('data-ov-tone'))).toEqual([
      'warning',
      null,
      'purple',
    ]);
  });

  it('gives every part and mark its words as a tip', () => {
    render(
      <Meter
        label="Memory"
        max={10}
        parts={[{ value: 2, label: 'Request 2 MiB' }]}
        marks={[{ at: 8, label: 'Limit 8 MiB', tone: 'error', dashed: true }]}
      />,
    );
    const root = meter();
    expect(parts(root)[0]?.getAttribute('data-ov-tip')).toBe('Request 2 MiB');
    const [limit] = marks(root);
    expect(limit?.getAttribute('data-ov-tip')).toBe('Limit 8 MiB');
    expect(limit?.getAttribute('data-ov-tone')).toBe('error');
    expect(limit?.getAttribute('data-ov-dashed')).toBe('true');
  });

  it('prints the value beside the bar, and the name of a part inside a tall one', () => {
    render(
      <Meter
        label="Memory"
        max={10}
        size="tall"
        valueText="2 MiB / 8 MiB"
        parts={[
          { value: 5, label: 'Request', text: 'api' },
          { value: 2, label: 'Other' },
        ]}
      />,
    );
    const root = meter();
    expect(root.querySelector('[data-ov-part="value"]')?.textContent).toBe('2 MiB / 8 MiB');
    expect(
      [...root.querySelectorAll('[data-ov-part="text"]')].map((node) => node.textContent),
    ).toEqual(['api']);
  });

  it('prints no word inside a bar that is not tall, and at most two marks on a micro one', () => {
    render(
      <>
        <Meter label="Standard" max={10} parts={[{ value: 5, label: 'Request', text: 'api' }]} />
        <Meter
          label="Micro"
          max={10}
          size="micro"
          parts={[{ value: 5, label: 'Request', text: 'api' }]}
          marks={[
            { at: 2, label: 'First' },
            { at: 4, label: 'Second' },
            { at: 6, label: 'Third' },
          ]}
          valueText="5 / 10"
        />
      </>,
    );
    expect(meter('Standard').querySelector('[data-ov-part="text"]')).toBeNull();
    const micro = meter('Micro');
    expect(micro.querySelector('[data-ov-part="text"]')).toBeNull();
    expect(marks(micro).map((mark) => mark.getAttribute('data-ov-tip'))).toEqual([
      'First',
      'Second',
    ]);
    expect(micro.querySelector('[data-ov-part="value"]')?.textContent).toBe('5 / 10');
  });

  it('draws the end past the track that it was asked for, and has none otherwise', () => {
    const { rerender } = render(<Meter label="Memory" max={10} parts={[]} />);
    expect(meter().hasAttribute('data-ov-cap')).toBe(false);
    expect(meter().querySelector('[data-ov-part="cap"]')).toBeNull();
    rerender(<Meter label="Memory" max={10} parts={[]} cap="reserved" />);
    expect(meter().querySelector('[data-ov-part="cap"]')).toBeNull();
    rerender(<Meter label="Memory" max={10} parts={[]} cap="error" />);
    expect(meter().querySelector('[data-ov-part="cap"]')).not.toBeNull();
    expect(meter().getAttribute('data-ov-cap')).toBe('error');
  });

  it('gives the value a column of the width the caller chose, so that tracks on one scale end together', () => {
    const { rerender } = render(<Meter label="Memory" max={10} parts={[]} valueText="2 MiB" />);
    expect(meter().querySelector('[data-ov-part="value"]')?.hasAttribute('data-ov-width')).toBe(
      false,
    );
    rerender(<Meter label="Memory" max={10} parts={[]} valueText="2 MiB" valueWidth={10} />);
    expect(meter().querySelector('[data-ov-part="value"]')?.getAttribute('data-ov-width')).toBe(
      '10',
    );
  });

  it('draws no value column when there is no value text', () => {
    render(<Meter label="Memory" max={10} parts={[]} />);
    expect(meter().querySelector('[data-ov-part="value"]')).toBeNull();
  });
});

describe('Meter accessible name', () => {
  it('is an image named by its label, its value and the words of every part and mark', () => {
    render(
      <Meter
        label="Memory"
        max={10}
        valueText="2 MiB / 8 MiB"
        parts={[{ value: 2, label: 'Request' }]}
        marks={[{ at: 8, label: 'Limit' }]}
      />,
    );
    expect(screen.getByRole('img', { name: 'Memory, 2 MiB / 8 MiB: Request; Limit' })).toBeTruthy();
  });

  it('is just the label for an empty meter, and without a value text it has no comma', () => {
    const { rerender } = render(<Meter label="Memory" max={10} parts={[]} />);
    expect(screen.getByRole('img', { name: 'Memory' })).toBeTruthy();
    rerender(<Meter label="Memory" max={10} parts={[{ value: 1, label: 'Request' }]} />);
    expect(screen.getByRole('img', { name: 'Memory: Request' })).toBeTruthy();
  });

  it('is not a progress bar: it measures nothing that is under way', () => {
    render(<Meter label="Memory" max={10} parts={[{ value: 1, label: 'Request' }]} />);
    expect(screen.queryByRole('progressbar')).toBeNull();
  });
});

describe('Meter props', () => {
  it('pass data attributes through but own the role, the name, the children and the styling', () => {
    const Loose = Meter as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Memory"
        max={10}
        parts={[]}
        data-testid="probe"
        data-ov-part="overridden"
        role="progressbar"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
        tabIndex={0}
      >
        extra
      </Loose>,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('img');
    expect(root.getAttribute('aria-label')).toBe('Memory');
    expect(root.getAttribute('data-ov-part')).toBe('meter');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
    expect(root.hasAttribute('tabindex')).toBe(false);
    expect(root.textContent).toBe('');
  });

  it('is typed closed', () => {
    // @ts-expect-error the meter needs its accessible name
    const noLabel: MeterProps = { max: 1, parts: [] };
    // @ts-expect-error the scale is the caller's, so that callers share one
    const noMax: MeterProps = { label: 'a', parts: [] };
    // @ts-expect-error the size comes from a closed set
    const size: MeterProps = { label: 'a', max: 1, parts: [], size: 'huge' };
    // @ts-expect-error the value column comes from a closed set
    const valueWidth: MeterProps = { label: 'a', max: 1, parts: [], valueWidth: 7 };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: MeterProps = { label: 'a', max: 1, parts: [], style: { width: 1 } };
    expect([noLabel, noMax, size, valueWidth, styled]).toHaveLength(5);
  });
});

describe('the Meter examples', () => {
  it('keeps the original amounts and threshold readable beside normalized geometry', () => {
    render(<examples.Allocation />);
    const key = screen.getByRole('list', { name: 'Memory allocation' });
    expect(key.textContent).toContain('29.1 GiB');
    expect(key.textContent).toContain('25.6 GiB');
    expect(screen.getByRole('img', { name: /29\.1 GiB.*25\.6 GiB/u })).toBeTruthy();
  });
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('img').length, name).toBeGreaterThan(0);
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

const mebibytes = (value: number) => `${String(value)} MiB`;
const bounds: readonly MeterReference[] = [
  { role: 'target', name: 'Request', value: 128 },
  { role: 'ceiling', name: 'Limit', value: 512 },
];
/** A usage in a table row, as a consumer draws it. */
const usage = (
  value: number | undefined,
  references: readonly MeterReference[] = bounds,
  age?: string,
) => (
  <Meter
    label="Memory"
    size="micro"
    valuePlace="above"
    valueText={value === undefined ? undefined : mebibytes(value)}
    age={age}
    {...usageScale(value, references, mebibytes)}
  />
);
const fill = () => parts(meter())[0]?.style.getPropertyValue('--_size');
const markPlaces = () =>
  marks(meter()).map((mark) => [mark.getAttribute('data-ov-tip'), custom(mark, '--_at')]);

describe('usageScale', () => {
  it('scales to the ceiling and marks the target and the ceiling', () => {
    render(usage(256));
    expect(fill()).toBe('50');
    expect(markPlaces()).toEqual([
      ['Request 128 MiB', '25'],
      ['Limit 512 MiB', '100'],
    ]);
    expect(meter().getAttribute('data-ov-cap')).toBe('reserved');
    expect(meter().getAttribute('aria-label')).toBe(
      'Memory, 256 MiB: 50% of limit (512 MiB); Request 128 MiB; Limit 512 MiB',
    );
  });

  it('keeps the marks where they are however far the usage goes, and says that it is over', () => {
    const { rerender } = render(usage(256));
    const before = markPlaces();
    rerender(usage(40_000));
    expect(markPlaces()).toEqual(before);
    expect(fill()).toBe('100');
    expect(meter().getAttribute('data-ov-cap')).toBe('error');
    expect(meter().getAttribute('aria-label')).toContain('7813% of limit');
  });

  it('moves a mark only when its definition changes', () => {
    const { rerender } = render(usage(256));
    rerender(usage(256, [bounds[0]!, { role: 'ceiling', name: 'Limit', value: 1024 }]));
    expect(markPlaces()).toEqual([
      ['Request 128 MiB', '12.5'],
      ['Limit 1024 MiB', '100'],
    ]);
    expect(fill()).toBe('25');
  });

  it('scales to the target without a ceiling: open ended, unmarked, and over it in a neutral way', () => {
    const { rerender } = render(usage(64, [bounds[0]!]));
    expect(meter().getAttribute('data-ov-end')).toBe('open');
    expect(fill()).toBe('50');
    expect(marks(meter())).toEqual([]);

    rerender(usage(192, [bounds[0]!]));
    expect(meter().getAttribute('data-ov-cap')).toBe('neutral');
    expect(parts(meter())[0]?.hasAttribute('data-ov-tone')).toBe(false);
  });

  it('draws no scale without a positive reference, and keeps the room of one', () => {
    render(
      usage(72, [
        { role: 'ceiling', name: 'Limit', value: 0 },
        { role: 'target', name: 'Request', value: Number.NaN },
      ]),
    );
    expect(meter().getAttribute('data-ov-end')).toBe('none');
    expect(parts(meter())).toEqual([]);
    expect(meter().getAttribute('data-ov-cap')).toBe('reserved');
  });

  it.each([
    [357, null],
    [359, 'warning'],
    [461, 'error'],
  ] as const)('tones %d of 512 as %s', (value, tone) => {
    render(usage(value));
    expect(parts(meter())[0]?.getAttribute('data-ov-tone')).toBe(tone);
  });
});

describe('Meter with its value above', () => {
  it('gives the value and the end past the track the tip of the bar', () => {
    render(usage(640));
    const tipOf = (part: string) =>
      meter().querySelector(`[data-ov-part="${part}"]`)?.getAttribute('data-ov-tip');
    expect(tipOf('value')).toBe('125% of limit (512 MiB), over');
    expect(tipOf('cap')).toBe('125% of limit (512 MiB), over');
  });

  it('says over above the scale, also where the share still rounds to a hundred', () => {
    const { rerender } = render(usage(512));
    expect(parts(meter())[0]?.getAttribute('data-ov-tip')).toBe('100% of limit (512 MiB)');
    rerender(usage(513));
    expect(meter().getAttribute('aria-label')).toContain('100% of limit (512 MiB), over;');
  });

  it('moves nothing when a value goes away and comes back', () => {
    for (const references of [bounds, [bounds[0]!]]) {
      const held = () => [
        markPlaces(),
        meter().getAttribute('data-ov-end'),
        meter().getAttribute('data-ov-cap'),
      ];
      const { rerender, unmount } = render(usage(64, references));
      const before = held();
      rerender(usage(undefined, references));
      expect(held()).toEqual(before);
      unmount();
    }

    expect(usageScale(undefined, bounds, mebibytes).max).toBe(512);
  });

  it.each([Number.NaN, Number.POSITIVE_INFINITY])('takes %d for no value', (value) => {
    expect(usageScale(value, bounds, mebibytes)).toEqual(usageScale(undefined, bounds, mebibytes));
  });

  it('keeps the clock of an old value outside the text that is cut', () => {
    render(usage(256, bounds, '2 min ago'));
    const figure = meter().querySelector('[data-ov-part="value"]')!;
    expect(
      [...figure.children].map(
        (child) => child.getAttribute('data-ov-part') ?? child.tagName.toLowerCase(),
      ),
    ).toEqual(['figure', 'svg']);
    expect(declarationsOf(css, '.figure')).toMatchObject({
      'min-inline-size': '0',
      overflow: 'hidden',
    });
  });

  it('says of a usage that rounds to nothing that it is under one percent', () => {
    render(usage(1));
    expect(parts(meter())[0]?.getAttribute('data-ov-tip')).toBe('<1% of limit (512 MiB)');
    expect(parts(meter())[0]?.hasAttribute('data-ov-empty')).toBe(false);
  });

  it('has the shape of a value while there is none yet', () => {
    render(usage(undefined));
    expect(
      screen.getByRole('img', { name: 'Memory, reading: Request 128 MiB; Limit 512 MiB' }),
    ).toBeTruthy();
    expect(meter().querySelector('[data-ov-part="value"]')).not.toBeNull();
    expect(meter().querySelector('[data-ov-part="track"]')).not.toBeNull();
    expect(meter().getAttribute('data-ov-cap')).toBe('reserved');
  });

  it('dims an old value and says its age', () => {
    render(usage(256, bounds, '2 min ago'));
    expect(meter().hasAttribute('data-ov-old')).toBe(true);
    expect(meter().getAttribute('aria-label')).toContain('read 2 min ago');
    expect(meter().querySelector('[data-ov-part="value"]')?.getAttribute('data-ov-tip')).toBe(
      '50% of limit (512 MiB)\nRead 2 min ago',
    );
  });
});

const css = await readFile(path.join(import.meta.dirname, 'Meter.module.css'), 'utf8');
const tokens = await readFile(path.join(import.meta.dirname, '../../generated/tokens.css'), 'utf8');

describe('the Meter stylesheet', () => {
  it('sets a value above its bar in figures of one width, and moves the fill over the short duration, 0 ms under reduced motion', () => {
    expect(declarationsOf(css, '.value')).toMatchObject({ 'font-variant-numeric': 'tabular-nums' });
    expect(declarationsOf(css, '.part')?.transition).toContain('var(--ov-duration-short)');
    expect(declarationsOf(tokens, ":root[data-ov-motion='reduced']")).toMatchObject({
      '--ov-duration-short': '0ms',
    });
  });

  it('draws a usage above zero at least one pixel long, and outlines the empty track where its colour would read as full', () => {
    expect(declarationsOf(css, '.part')).toMatchObject({ 'min-inline-size': '1px' });
    // `declarationsOf` splits a selector at its commas, so the rule with `:is(a, b)` is read as text.
    expect(css).toMatch(
      /\[data-ov-theme='high-contrast-light'\]\)\)\s+\.root:not\(\[data-ov-end='none'\]\)\s+>\s+\.track\s+>\s+\.rail\s+\{\s*background-color:\s+transparent;\s*box-shadow:\s+inset\s+0\s+0\s+0\s+1px\s+var\(--ov-progress-track\);/,
    );
  });

  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('draws the three sizes, 4, 12 and 24 px, on the progress track', () => {
    expect(declarationsOf(css, ".root[data-ov-size='micro']")).toMatchObject({
      '--_height': '4px',
    });
    expect(declarationsOf(css, ".root[data-ov-size='standard']")).toMatchObject({
      '--_height': '12px',
    });
    expect(declarationsOf(css, ".root[data-ov-size='tall']")).toMatchObject({
      '--_height': '24px',
    });
    expect(declarationsOf(css, '.rail')).toMatchObject({
      'background-color': 'var(--ov-progress-track)',
    });
  });

  it('uses the accent paint pair until a tone selects a fill with its own foreground', () => {
    expect(declarationsOf(css, '.part')).toMatchObject({
      '--_fill': 'var(--ov-accent)',
      '--_ink': 'var(--ov-fg-over-accent)',
      'background-color': 'var(--_fill)',
      color: 'var(--_ink)',
    });
    expect(declarationsOf(css, '.part[data-ov-tone]')['--_ink']).toBe('var(--ov-fg-on-data)');
    for (const hue of DATA_COLORS) {
      expect(declarationsOf(css, `.part[data-ov-tone='${hue}']`)['--_fill']).toBe(
        `var(--ov-data-${hue})`,
      );
    }
  });

  it('fades the end of an open meter, the track and the amounts alike, and never the marks', () => {
    expect(declarationsOf(css, ".root[data-ov-end='open'] > .track > .rail")['mask-image']).toMatch(
      /^linear-gradient\(/u,
    );
    expect(
      declarationsOf(css, ".root[data-ov-end='open'] > .track > .fills")['mask-image'],
    ).toMatch(/^linear-gradient\(/u);
    expect(
      cssRules(css).filter((entry) => entry.declarations['mask-image'] !== undefined),
    ).toHaveLength(2);
  });

  it('fades toward the end of the track in either direction of writing', () => {
    expect(declarationsOf(css, '.root')['--_direction']).toBe('to right');
    expect(declarationsOf(css, '.root:dir(rtl)')['--_direction']).toBe('to left');
    for (const entry of cssRules(css).filter(
      (rule) => rule.declarations['mask-image'] !== undefined,
    )) {
      expect(entry.declarations['mask-image']).toContain('var(--_direction)');
    }
  });

  it('keeps a track at least 60 px long, and a value column that a longer value widens and never cuts', () => {
    expect(declarationsOf(css, '.track')['min-inline-size']).toBe('60px');
    expect(declarationsOf(css, ".value[data-ov-width='10']")['min-inline-size']).toBe('10ch');
    expect(declarationsOf(css, '.value')['text-align']).toBe('end');
  });

  it('hatches a derived part with stripes of its own fill, and never marks by colour alone', () => {
    expect(declarationsOf(css, ".part[data-ov-hatch='true']")['background-image']).toMatch(
      /^repeating-linear-gradient\(/u,
    );
    expect(declarationsOf(css, ".mark[data-ov-dashed='true']")['background-image']).toMatch(
      /^repeating-linear-gradient\(/u,
    );
  });
});
