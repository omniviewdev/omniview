import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { ValueChange, type ValueChangeProps } from './ValueChange';
import * as examples from './ValueChange.examples';

const part = (container: HTMLElement, name: string) =>
  container.querySelector<HTMLElement>(`[data-ov-part="${name}"]`);

describe('ValueChange', () => {
  it('reads, and copies, as "old to new": the arrow is decoration', () => {
    const { container } = render(<ValueChange from="0.36.0" to="0.37.0" />);
    expect(container.textContent).toBe('0.36.0 to 0.37.0');
    expect(container.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
  });

  it.each([undefined, '', '  ', '0.37.0'])(
    'draws the new value alone when nothing moved (from %j)',
    (from) => {
      const { container } = render(<ValueChange from={from} to="0.37.0" />);
      expect(container.textContent).toBe('0.37.0');
      expect(container.querySelector('svg')).toBeNull();
      expect(part(container, 'from')).toBeNull();
    },
  );

  it('marks both values as clipped text, so that the tooltip host shows one that is cut whole', () => {
    const { container } = render(<ValueChange from="a" to="b" />);
    expect(part(container, 'from')?.hasAttribute('data-ov-clip')).toBe(true);
    expect(part(container, 'to')?.hasAttribute('data-ov-clip')).toBe(true);
  });

  it('passes data attributes through but owns the part name and the styling', () => {
    const Loose = ValueChange as unknown as (props: Record<string, unknown>) => ReactElement;
    const { getByTestId } = render(
      <Loose
        from="a"
        to="b"
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('value-change');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error there is always a value now
    const gone: ValueChangeProps = { from: '1' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: ValueChangeProps = { to: '1', style: { width: 1 } };
    expect([gone, styled]).toHaveLength(2);
  });
});

describe('the ValueChange examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(
        container.querySelectorAll('[data-ov-part="value-change"]').length,
        name,
      ).toBeGreaterThan(0);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map((violation) => violation.id),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'ValueChange.module.css'), 'utf8');

describe('the ValueChange stylesheet', () => {
  it('writes only into the component layer, and sets no size, line height or colour of its own: it is a line of the words around it', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    const root = declarationsOf(css, '.root');
    expect(root).toMatchObject({
      display: 'inline-flex',
      'align-items': 'baseline',
      'white-space': 'nowrap',
    });
    for (const property of ['font-size', 'line-height', 'color']) {
      expect(root[property], property).toBeUndefined();
    }
  });

  it('lets the old value give way before the new one', () => {
    expect(declarationsOf(css, '.from').flex).toBe('0 1000 auto');
    expect(declarationsOf(css, '.to').flex).toBe('0 1 auto');
  });
});
