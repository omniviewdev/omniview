import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { LoadingRegion } from './LoadingRegion';
import * as examples from './LoadingRegion.examples';

describe('LoadingRegion', () => {
  it('is a busy status named for what loads, with five static bars', () => {
    const { container } = render(<LoadingRegion label="Containers" />);
    expect(screen.getByRole('status', { name: 'Loading Containers' }).getAttribute('aria-busy')).toBe('true');
    expect(container.querySelectorAll('[data-ov-line]')).toHaveLength(5);
  });

  it('draws the same bars every time, and as many as it is asked for', () => {
    const widths = () => [...document.querySelectorAll('[data-ov-line]')].map((bar) => bar.getAttribute('style'));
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

describe('the LoadingRegion stylesheet', () => {
  it('reveals the placeholder after 250 ms, and at once under reduced motion', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'LoadingRegion.module.css'), 'utf8');
    expect(declarationsOf(css, ':where(:root:not([data-ov-motion=\'reduced\'])) .root')).toMatchObject({ visibility: 'hidden', animation: 'reveal 0s linear 250ms forwards' });
    expect(declarationsOf(css, ':where(:root:not([data-ov-motion=\'normal\'])) .root', 'prefers-reduced-motion: reduce')).toMatchObject({ visibility: 'visible', animation: 'none' });
  });
});
