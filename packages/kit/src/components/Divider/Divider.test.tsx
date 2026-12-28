import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { Divider } from './Divider';
import * as examples from './Divider.examples';

describe('Divider', () => {
  it('is an hr by default, a vertical separator otherwise', () => {
    const { container, rerender } = render(<Divider />);
    expect(container.firstElementChild?.tagName).toBe('HR');
    rerender(<Divider orientation="vertical" />);
    const vertical = container.firstElementChild!;
    expect(vertical.getAttribute('role')).toBe('separator');
    expect(vertical.getAttribute('aria-orientation')).toBe('vertical');
  });

  it('says its bleed and inset only when they are not the default', () => {
    const { container, rerender } = render(<Divider />);
    const line = container.firstElementChild!;
    expect(line.hasAttribute('data-ov-bleed')).toBe(false);
    expect(line.hasAttribute('data-ov-inset')).toBe(false);
    rerender(<Divider bleed="end" inset={2} />);
    expect(line.getAttribute('data-ov-bleed')).toBe('end');
    expect(line.getAttribute('data-ov-inset')).toBe('2');
  });

  it('keeps props closed: only data-* reaches the element', () => {
    const loose: Record<string, unknown> = {
      className: 'x',
      style: { color: 'red' },
      'data-test': 'a',
    };
    const { container } = render(<Divider {...loose} />);
    const line = container.firstElementChild!;
    expect(line.className).not.toContain('x');
    expect(line.getAttribute('style')).toBeNull();
    expect(line.getAttribute('data-test')).toBe('a');
  });

  it('renders every example', () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelector('hr, [role="separator"]'), name).not.toBeNull();
      unmount();
    }
  });
});
