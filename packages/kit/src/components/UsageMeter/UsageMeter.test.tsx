import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { UsageMeter, type UsageReference } from './UsageMeter';
import * as examples from './UsageMeter.examples';

const mebibytes = (value: number) => `${String(value)} MiB`;
const bounds: readonly UsageReference[] = [
  { role: 'target', name: 'Request', value: 128 },
  { role: 'ceiling', name: 'Limit', value: 512 },
];
const usage = () => screen.getByRole('img', { name: /^Memory/u });
const all = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)];
const marks = () => all('[data-ov-part="mark"]').map((mark) => [mark.getAttribute('data-ov-tip'), mark.style.getPropertyValue('--_at')]);
const fill = () => all('[data-ov-part="part"]')[0]?.style.getPropertyValue('--_size');
const cap = () => document.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-cap');
const root = () => document.querySelector('[data-ov-part="usage-meter"]');

const show = (value: number | undefined, references: readonly UsageReference[] = bounds) => <UsageMeter label="Memory" value={value} format={mebibytes} references={references} />;

describe('UsageMeter scale and marks', () => {
  it('is scaled to the ceiling, with the target and the ceiling marked', () => {
    render(show(256));
    expect(fill()).toBe('50');
    expect(marks()).toEqual([['Request 128 MiB', '25'], ['Limit 512 MiB', '100']]);
    expect(cap()).toBe('reserved');
    expect(usage().getAttribute('aria-label')).toBe('Memory, 256 MiB, 50% of limit: 256 MiB; Request 128 MiB; Limit 512 MiB');
  });

  it('keeps its marks where they are however far the usage goes, and says that it is over', () => {
    const { rerender } = render(show(256));
    const before = marks();
    rerender(show(40_000));
    expect(marks()).toEqual(before);
    expect(fill()).toBe('100');
    expect(cap()).toBe('error');
    expect(root()?.getAttribute('data-ov-tone')).toBe('error');
    expect(usage().getAttribute('aria-label')).toContain('7813% of limit');
  });

  it('moves a mark only when its definition changes', () => {
    const { rerender } = render(show(256));
    rerender(show(256, [bounds[0] as UsageReference, { role: 'ceiling', name: 'Limit', value: 1024 }]));
    expect(marks()).toEqual([['Request 128 MiB', '12.5'], ['Limit 1024 MiB', '100']]);
    expect(fill()).toBe('25');
  });

  it('is scaled to the target without a ceiling: open ended, unmarked, and over it in a neutral way', () => {
    const { rerender } = render(show(64, [bounds[0] as UsageReference]));
    expect(document.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-end')).toBe('open');
    expect(fill()).toBe('50');
    expect(marks()).toEqual([]);
    expect(cap()).toBe('reserved');

    rerender(show(192, [bounds[0] as UsageReference]));
    expect(cap()).toBe('neutral');
    expect(root()?.hasAttribute('data-ov-tone')).toBe(false);
  });

  it('draws no scale without a reference, and keeps the room of one', () => {
    render(show(72, []));
    expect(document.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-end')).toBe('none');
    expect(all('[data-ov-part="part"]')).toEqual([]);
    expect(cap()).toBe('reserved');
    expect(usage().getAttribute('aria-label')).toBe('Memory, 72 MiB');
  });

  it('takes no reference that is not a positive amount for one', () => {
    render(show(72, [{ role: 'ceiling', name: 'Limit', value: 0 }, { role: 'target', name: 'Request', value: Number.NaN }]));
    expect(document.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-end')).toBe('none');
  });

  it.each([[357, null], [359, 'warning'], [461, 'error']] as const)('tones %d of 512 as %s', (value, tone) => {
    render(show(value));
    expect(root()?.getAttribute('data-ov-tone')).toBe(tone);
  });
});

describe('UsageMeter states', () => {
  it('keeps the shape of a value while it is being read', () => {
    render(<UsageMeter label="Memory" format={mebibytes} />);
    expect(screen.getByRole('img', { name: 'Memory, reading' })).toBeTruthy();
    expect(document.querySelector('[data-ov-part="meter"]')).not.toBeNull();
    expect(cap()).toBe('reserved');
  });

  it('says why a value is missing with a dash, never a zero', () => {
    render(<UsageMeter label="Memory" format={mebibytes} missing="No metrics server." />);
    expect(screen.getByRole('img', { name: 'No memory: No metrics server.' })).toBeTruthy();
    expect(root()?.textContent).toBe('—');
    expect(document.querySelector('[data-ov-part="meter"]')).toBeNull();
  });

  it('dims an old value and says its age', () => {
    render(<UsageMeter label="Memory" value={256} format={mebibytes} references={bounds} age="2 min ago" />);
    expect(root()?.hasAttribute('data-ov-old')).toBe(true);
    expect(root()?.getAttribute('data-ov-tip')).toContain('Read 2 min ago');
    expect(usage().getAttribute('aria-label')).toContain('read 2 min ago');
  });

  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('img').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => violation.id), name).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'UsageMeter.module.css'), 'utf8');
const meterCss = await readFile(path.join(import.meta.dirname, '../Meter/Meter.module.css'), 'utf8');

describe('the UsageMeter stylesheet', () => {
  it('sets the number in tabular figures', () => {
    expect(declarationsOf(css, '.number')).toMatchObject({ 'font-variant-numeric': 'tabular-nums' });
  });

  it('moves the fill over the short duration, which is 0 ms under reduced motion', () => {
    expect(declarationsOf(meterCss, '.part')?.transition).toContain('var(--ov-duration-short)');
  });
});
