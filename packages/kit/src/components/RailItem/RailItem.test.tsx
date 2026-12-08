import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { RailItem } from './RailItem';
import * as examples from './RailItem.examples';

describe('RailItem', () => {
  it('is a native button named by its label, with the glyph 24 px square and hidden from assistive technology', () => {
    const { container } = render(<RailItem icon="box" label="Boxes" />);
    const button = screen.getByRole('button', { name: 'Boxes' });
    expect(button.tagName).toBe('BUTTON');
    expect(button.getAttribute('type')).toBe('button');
    const svg = container.querySelector('svg');
    expect(svg?.getAttribute('data-ov-size')).toBe('24');
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(button.hasAttribute('aria-current')).toBe(false);
  });

  it('names itself in a tip that opens at once, and says what is wrong under the name', () => {
    const { rerender } = render(<RailItem icon="box" label="Boxes" />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('data-ov-tip')).toBe('Boxes');
    expect(button.getAttribute('data-ov-tip-delay')).toBe('0');
    expect(button.hasAttribute('title')).toBe(false);
    rerender(<RailItem icon="status-error" label="Boxes, did not load" problem="The interface could not be read." />);
    expect(screen.getByRole('button').getAttribute('data-ov-tip')).toBe('Boxes, did not load\nThe interface could not be read.');
  });

  it('says that it is the current one with aria-current, and nothing otherwise', () => {
    const { rerender } = render(<RailItem icon="box" label="Boxes" current />);
    expect(screen.getByRole('button').getAttribute('aria-current')).toBe('true');
    rerender(<RailItem icon="box" label="Boxes" current={false} />);
    expect(screen.getByRole('button').hasAttribute('aria-current')).toBe(false);
  });

  it('says that it opens a menu, and passes data attributes through and nothing else', () => {
    const bypassed: Record<string, unknown> = { className: 'x', style: { color: 'red' } };
    render(<RailItem icon="ellipsis" label="More" aria-haspopup="menu" data-testid="probe" {...bypassed} />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('aria-haspopup')).toBe('menu');
    expect(button.getAttribute('data-testid')).toBe('probe');
    expect(button.hasAttribute('style')).toBe(false);
    expect(button.className).not.toContain('x');
  });

  it('calls onClick with the click', () => {
    const onClick = vi.fn();
    render(<RailItem icon="box" label="Boxes" onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});

// The paint is a stylesheet's: what it says is read from the stylesheet, as the other parts' tests do.
const css = await readFile(path.join(import.meta.dirname, 'RailItem.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('RailItem paint', () => {
  it('fills the whole cell: as wide as its rail, 40 px high, the glyph centred, so that the room on both sides is the same', () => {
    const root = rule('.root');
    expect(root['inline-size']).toBe('100%');
    expect(root['block-size']).toBe('40px');
    expect(root['place-items']).toBe('center');
  });

  it('paints the item whose place is shown in the accent, with the active glyph, with no condition on the focus', () => {
    const open = cssRules(css).filter((entry) => entry.selector.includes('[aria-current=\'true\']'));
    expect(open.length).toBeGreaterThan(0);
    for (const entry of open) {
      expect(entry.selector, 'the open place is the same whether the rail has the focus or not').not.toMatch(/:focus(?!-visible)|focus-within/);
    }

    expect(rule('.root[aria-current=\'true\']')).toMatchObject({ 'background-color': 'var(--ov-accent)', color: 'var(--ov-icon-active)' });
  });

  it('keeps hover different from the open place: the neutral fill under the pointer, and the accent stays under it', () => {
    const rules = cssRules(css);
    const hover = rules.findIndex((entry) => entry.selector === '.root:hover');
    const open = rules.findIndex((entry) => entry.selector === '.root[aria-current=\'true\']');
    expect(rule('.root:hover')['background-color']).toBe('var(--ov-hover-toolbar)');
    expect(open, 'the open place comes after the hover, so that it wins').toBeGreaterThan(hover);
  });

  it('draws the ring inside the cell, so that the rail\'s edge never cuts it, and in the glyph\'s colour on the accent', () => {
    expect(rule('.root:focus-visible')).toMatchObject({ outline: '2px solid var(--ov-accent)', 'outline-offset': '-2px' });
    expect(rule('.root[aria-current=\'true\']:focus-visible')['outline-color']).toBe('var(--ov-icon-active)');
  });
});

describe('RailItem examples', () => {
  it('has the examples the parts page draws', () => {
    expect(Object.keys(examples)).toEqual(['Rail', 'WithProblem']);
  });

  it('draws the item\'s own image in the box, with what happened to it as a badge on it, and the 24 px glyph while it has none', () => {
    const { container, rerender } = render(<RailItem icon="layers" label="Alpha" image="/_/plugins/alpha/icon?v=1" status="error" />);
    expect(container.querySelector('img')?.getAttribute('src')).toBe('/_/plugins/alpha/icon?v=1');
    expect(container.querySelector('[data-ov-status]')?.getAttribute('data-ov-status')).toBe('error');
    rerender(<RailItem icon="layers" label="Alpha" />);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('svg')?.getAttribute('data-ov-size')).toBe('24');
  });
});
