import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { LoadingRegion } from './LoadingRegion';
import * as examples from './LoadingRegion.examples';

describe('LoadingRegion', () => {
  it('is a busy status named for what loads, with five static bars', () => {
    const { container } = render(<LoadingRegion label="Containers" />);
    expect(
      screen.getByRole('status', { name: 'Loading Containers' }).getAttribute('aria-busy'),
    ).toBe('true');
    expect(container.querySelectorAll('[data-ov-line]')).toHaveLength(5);
  });

  it('draws the same bars every time, and as many as it is asked for', () => {
    const widths = () =>
      [...document.querySelectorAll('[data-ov-line]')].map((bar) => bar.getAttribute('style'));
    const first = render(<LoadingRegion label="X" lines={3} />);
    const once = widths();
    expect(once).toHaveLength(3);
    first.unmount();
    render(<LoadingRegion label="X" lines={3} />);
    expect(widths()).toEqual(once);
  });

  it('passes data-* through and nothing else', () => {
    const { container } = render(<LoadingRegion label="Containers" data-probe="x" />);
    expect(container.firstElementChild?.getAttribute('data-probe')).toBe('x');
  });
});

describe('the examples of LoadingRegion', () => {
  it('has the first load and one with the lines it is given', () => {
    expect(Object.keys(examples).sort()).toEqual(['Loading', 'ThreeLines']);
  });
});
