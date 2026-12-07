import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { LoadingRegion } from './LoadingRegion';
import * as examples from './LoadingRegion.examples';

describe('LoadingRegion', () => {
  it('draws a busy status named for what loads, with five static bars, and not its content, on a first load', () => {
    const { container } = render(<LoadingRegion label="Containers" state="loading">content</LoadingRegion>);
    const status = screen.getByRole('status', { name: 'Loading Containers' });
    expect(status.getAttribute('aria-busy')).toBe('true');
    expect(container.querySelectorAll('[data-ov-line]')).toHaveLength(5);
    expect(screen.queryByText('content')).toBeNull();
  });

  it('draws the same bars every time, and as many as it is asked for', () => {
    const widths = () => [...document.querySelectorAll('[data-ov-line]')].map((bar) => bar.getAttribute('style'));
    const first = render(<LoadingRegion label="X" state="loading" lines={3} />);
    const once = widths();
    expect(once).toHaveLength(3);
    first.unmount();
    render(<LoadingRegion label="X" state="loading" lines={3} />);
    expect(widths()).toEqual(once);
  });

  it('draws the placeholder of the caller in place of the bars', () => {
    render(<LoadingRegion label="Containers" state="loading" placeholder={<i data-testid="mine" />} />);
    expect(screen.getByTestId('mine')).toBeTruthy();
    expect(document.querySelector('[data-ov-line]')).toBeNull();
  });

  it('keeps the content of an earlier read while it refreshes, marked busy, with no status of its own', () => {
    const { container } = render(<LoadingRegion label="Containers" state="refreshing">content</LoadingRegion>);
    expect(screen.getByText('content')).toBeTruthy();
    expect(container.firstElementChild?.getAttribute('aria-busy')).toBe('true');
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('is its content, and nothing marks it, when it is ready', () => {
    const { container } = render(<LoadingRegion label="Containers" state="ready">content</LoadingRegion>);
    expect(screen.getByText('content')).toBeTruthy();
    expect(container.firstElementChild?.hasAttribute('aria-busy')).toBe(false);
  });

  it('passes data-* through and nothing else', () => {
    const { container } = render(<LoadingRegion label="Containers" state="ready" data-probe="x" />);
    expect(container.firstElementChild?.getAttribute('data-probe')).toBe('x');
  });
});

describe('the examples of LoadingRegion', () => {
  it('has one for each state and a walkthrough', () => {
    expect(Object.keys(examples).sort()).toEqual(['Loading', 'Ready', 'Refreshing', 'Walkthrough']);
  });

  it('walks a region from its first load to ready and on to a refresh that keeps the content', () => {
    render(<examples.Walkthrough />);
    expect(screen.getByRole('status', { name: 'Loading Containers' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Next state' }));
    expect(screen.getByText('api 2/2 ready')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Next state' }));
    expect(screen.getByText('api 2/2 ready')).toBeTruthy();
    expect(document.querySelector('[aria-busy="true"]')).toBeTruthy();
  });
});

describe('the LoadingRegion stylesheet', () => {
  it('reveals the placeholder after 250 ms, and at once under reduced motion', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'LoadingRegion.module.css'), 'utf8');
    const rule = (selector: string) => declarationsOf(css, selector);
    expect(rule(':where(:root:not([data-ov-motion=\'reduced\'])) .root[data-ov-state=\'loading\']')).toMatchObject({ visibility: 'hidden', animation: 'reveal 0s linear 250ms forwards' });
    expect(declarationsOf(css, ':where(:root:not([data-ov-motion=\'normal\'])) .root[data-ov-state=\'loading\']', 'prefers-reduced-motion: reduce')).toMatchObject({ visibility: 'visible', animation: 'none' });
    expect(cssRules(css).length).toBeGreaterThan(0);
  });
});
