import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Count, type CountProps } from './Count';
import * as examples from './Count.examples';

const box = (container: HTMLElement) =>
  container.querySelector<HTMLElement>('[data-ov-part="count-box"]');

describe('Count', () => {
  it('draws the number in one box of its own, and nothing else', () => {
    const { container } = render(<Count value={9} />);
    expect(container.children).toHaveLength(1);
    expect(box(container)?.textContent).toBe('9');
    expect(box(container)?.children).toHaveLength(0);
  });

  it('prints zero as 0: zero is a count', () => {
    const { container } = render(<Count value={0} />);
    expect(box(container)?.textContent).toBe('0');
  });

  it('groups the thousands with a comma, as the footers of a collection do', () => {
    const { container, rerender } = render(<Count value={1204} />);
    expect(box(container)?.textContent).toBe('1,204');
    rerender(<Count value={12} />);
    expect(box(container)?.textContent).toBe('12');
    rerender(<Count value={1234567} />);
    expect(box(container)?.textContent).toBe('1,234,567');
  });

  it('follows a number that is a floor with a plus', () => {
    const { container } = render(<Count value={250} atLeast />);
    expect(box(container)?.textContent).toBe('250+');
  });

  it('passes data attributes through but owns the part, the children and the styling', () => {
    const Loose = Count as unknown as (props: Record<string, unknown>) => ReactElement;
    const { container } = render(
      <Loose
        value={3}
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
        role="status"
        aria-label="Other"
      >
        extra
      </Loose>,
    );
    const counted = screen.getByTestId('probe');
    expect(counted).toBe(box(container));
    expect(counted.getAttribute('data-ov-part')).toBe('count-box');
    expect(counted.getAttribute('class')).not.toContain('restyled');
    expect(counted.hasAttribute('style')).toBe(false);
    expect(counted.hasAttribute('role')).toBe(false);
    expect(counted.hasAttribute('aria-label')).toBe(false);
    expect(counted.textContent).toBe('3');
  });

  it('is typed closed', () => {
    // @ts-expect-error a count needs its number
    const noValue: CountProps = {};
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: CountProps = { value: 1, className: 'x' };
    // @ts-expect-error a count is a number, not words
    const words: CountProps = { value: 'three' };
    expect([noValue, styled, words]).toHaveLength(3);
  });
});

describe('the Count examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-part="count-box"]').length, name).toBeGreaterThan(
        0,
      );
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

const css = await readFile(path.join(import.meta.dirname, 'Count.module.css'), 'utf8');

describe('the Count stylesheet', () => {
  it('writes only into the component layer, with no opacity and no colour of its own', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(css).not.toMatch(/opacity\s*:/);
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b/iu);
  });

  it('is a box less than one line of text high and at least as wide, so that a single figure is a square, and every count of the kit is one size that follows the size of the text', () => {
    const rule = declarationsOf(css, '.root');
    expect(rule['block-size']).toContain('var(--ov-lh-16)');
    expect(rule['min-inline-size']).toBe(rule['block-size']);
    expect(rule['box-sizing']).toBe('border-box');
    expect(rule['border-radius']).toBe('var(--ov-radius-control)');
  });

  it('sets its figures in the interface face at the small size, in the figures of a table, centred in the box and never wrapped', () => {
    const rule = declarationsOf(css, '.root');
    expect(rule['font-size']).toBe('var(--ov-fs-12)');
    expect(rule['line-height']).toBe('var(--ov-lh-16)');
    expect(rule['font-variant-numeric']).toBe('tabular-nums');
    expect(rule['font-family']).toBe('var(--ov-font-ui)');
    expect(rule['white-space']).toBe('nowrap');
    expect(rule['justify-content']).toBe('center');
    expect(rule['align-items']).toBe('center');
  });

  it('paints from tokens: a quiet overlay that reads on any surface, the plain text colour, and a subtle edge that the high contrast themes show', () => {
    const rule = declarationsOf(css, '.root');
    expect(rule['background-color']).toBe('var(--ov-hover-toolbar)');
    expect(rule.color).toBe('var(--ov-fg)');
    expect(rule.border).toBe('1px solid var(--ov-border-subtle)');
  });
});
