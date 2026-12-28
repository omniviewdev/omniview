import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import type { ComponentType } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Readout, type ReadoutProps } from './Readout';
import * as examples from './Readout.examples';

describe('Readout', () => {
  it('distinguishes a measured zero from a share with no denominator', () => {
    render(<examples.PartialMetrics />);
    expect(screen.getByText('0 MiB')).toBeTruthy();
    expect(screen.getByRole('img', { name: 'Cache share: No limit reported' })).toBeTruthy();
    expect(screen.queryByText('0%')).toBeNull();
  });
  it('holds its value as body text in a slot that is short unless it is told otherwise', () => {
    const { rerender } = render(<Readout data-testid="slot">12%</Readout>);

    const slot = screen.getByTestId('slot');
    expect(slot.textContent).toBe('12%');
    expect(slot.querySelector('[data-ov-variant="body"]')?.textContent).toBe('12%');
    expect(slot).toHaveProperty('dataset.ovWidth', 'short');

    rerender(
      <Readout data-testid="slot" width="long">
        1,204.5 MiB
      </Readout>,
    );
    expect(screen.getByTestId('slot')).toHaveProperty('dataset.ovWidth', 'long');
  });

  it('keeps its props closed: data attributes reach the slot and nothing else does', () => {
    const loose: Record<string, unknown> = {
      children: '12%',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      tabIndex: 3,
      'data-testid': 'probe',
    };
    render(<Readout {...(loose as ReadoutProps)} />);

    const slot = screen.getByTestId('probe');
    expect(slot.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title', 'tabindex']) {
      expect(slot.hasAttribute(attribute), attribute).toBe(false);
    }

    // @ts-expect-error className is not a prop of a kit part
    const withClass: ReadoutProps = { children: '1', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: ReadoutProps = { children: '1', style: { color: 'red' } };
    expect([withClass, withStyle]).toHaveLength(2);
  });

  it('sets its value in tabular figures at the end edge of a slot that is 6, 9 or 12 characters wide at least, and never cuts it', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Readout.module.css'), 'utf8');
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);

    const slot = declarationsOf(css, '.root');
    expect(slot['font-variant-numeric']).toBe('tabular-nums');
    expect(slot['text-align']).toBe('end');
    expect(slot['white-space']).toBe('nowrap');
    expect(slot['font-size']).toBe('var(--ov-fs-13)');
    const widths = Object.fromEntries(
      ['short', 'medium', 'long'].map((width) => [
        width,
        declarationsOf(css, `.root[data-ov-width='${width}']`)['min-inline-size'],
      ]),
    );
    expect(widths).toEqual({ short: '6ch', medium: '9ch', long: '12ch' });
    expect(slot['inline-size']).toBeUndefined();
    expect(css).not.toMatch(/overflow/);
  });

  it.each(Object.entries(examples))(
    'draws the %s example with at least one readout',
    (_name, Example) => {
      const Component = Example as ComponentType;
      const { container, unmount } = render(<Component />);
      expect(container.querySelectorAll('[data-ov-part="readout"]').length).toBeGreaterThan(0);

      unmount();
    },
  );
});
