import { readFile } from 'node:fs/promises';
import path from 'node:path';

import { MeterStrip, type MeterReference, type MeterStripItem } from '@omniviewdev/kit';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { declarationsOf } from '../../../scripts/cssRules';

const css = await readFile(path.join(import.meta.dirname, 'MeterStrip.module.css'), 'utf8');

const bounds: readonly MeterReference[] = [
  { role: 'target', name: 'Request', value: 128 },
  { role: 'ceiling', name: 'Limit', value: 512 },
];

const mebibytes = (value: number) => `${String(value)} MiB`;
const memory = (more: Partial<MeterStripItem> = {}): MeterStripItem => ({
  id: 'memory',
  label: 'Memory',
  references: bounds,
  format: mebibytes,
  ...more,
});

const strip = (item: MeterStripItem) => <MeterStrip label="Usage" items={[item]} />;
const part = (name: string) => document.querySelector(`[data-ov-part="${name}"]`);
const footer = () => part('meter-strip-words')?.textContent;

describe('MeterStrip', () => {
  it('is a group of one meter an item, each under its label with the share of its limit and what else bounds it', () => {
    render(
      <MeterStrip
        label="Usage"
        items={[memory({ value: 256 }), { id: 'cpu', label: 'CPU', format: String, value: 1 }]}
      />,
    );
    const group = screen.getByRole('group', { name: 'Usage' });
    expect(group.querySelectorAll('[data-ov-part="meter"]')).toHaveLength(2);
    expect(screen.getByRole('img', { name: /^Memory, 256 MiB:/ })).toBeTruthy();
    expect(footer()).toBe('50% of limit (512 MiB) · Request 128 MiB');
  });

  it('keeps its three lines, its marks and its scale while a value is read, when there is none, and when it is old', () => {
    const shape = () => [
      [...part('meter-strip-item')!.children].map((child) => child.getAttribute('data-ov-part')),
      document.querySelectorAll('[data-ov-part="mark"]').length,
      part('meter')?.getAttribute('data-ov-end'),
    ];
    const { rerender } = render(strip(memory({ pending: true })));
    const reading = shape();
    expect(screen.getByRole('img').getAttribute('aria-label')).toContain('Memory, reading');
    expect(footer()).toBe('Request 128 MiB · Limit 512 MiB');

    rerender(strip(memory({ note: 'Could not be read.' })));
    expect(shape()).toEqual(reading);
    expect(screen.getByRole('img').getAttribute('aria-label')).toContain('Memory, —');
    expect(footer()).toBe('Could not be read.');

    rerender(strip(memory({ value: 256, age: '2 min ago' })));
    expect(shape()).toEqual(reading);
    expect(part('meter')?.getAttribute('data-ov-old')).toBe('true');
  });

  it('takes a value that is no number for none', () => {
    render(strip(memory({ value: Number.NaN })));
    expect(screen.getByRole('img').getAttribute('aria-label')).toContain('Memory, —');
  });

  it('draws nothing without an item', () => {
    const { container } = render(<MeterStrip label="Usage" items={[]} />);
    expect(container.innerHTML).toBe('');
  });

  it('keeps the label one line, and the words too where the item is wide', () => {
    expect(declarationsOf(css, '.label')).toMatchObject({
      'white-space': 'nowrap',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'min-block-size': 'var(--ov-lh-16)',
    });
  });

  it('wraps the words of a narrow item, in two lines that it holds whatever it says', () => {
    expect(declarationsOf(css, '.item')).toMatchObject({ 'container-type': 'inline-size' });
    expect(declarationsOf(css, '.words', '@container (width < 300px)')).toEqual({
      'white-space': 'normal',
      'overflow-wrap': 'anywhere',
      'min-block-size': 'calc(2 * var(--ov-lh-16))',
    });
  });
});
