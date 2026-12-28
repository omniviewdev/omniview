import { fireEvent, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { GroupHeader } from './GroupHeader';
import * as examples from './GroupHeader.examples';

const TITLE_CASE = /^[A-Z][\w&-]*(?: (?:[A-Z][\w&-]*|and|or|of|the|in|on|to|for|a|an))*$/;

describe('GroupHeader', () => {
  it('names a group that does not fold by its heading and has no button', () => {
    render(
      <GroupHeader title="Theme">
        <p>row</p>
      </GroupHeader>,
    );
    expect(screen.getByRole('heading', { level: 3, name: 'Theme' })).toBeDefined();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByRole('region', { name: 'Theme' }).textContent).toContain('row');
  });

  it('draws a heading of the level asked', () => {
    render(
      <GroupHeader title="Opacity" level={4}>
        <p>row</p>
      </GroupHeader>,
    );
    expect(screen.getByRole('heading', { level: 4 })).toBeDefined();
  });

  it('folds with one native button in the heading and mounts the body only while open', () => {
    const onOpenChange = vi.fn();
    render(
      <GroupHeader title="Profiling" collapsible onOpenChange={onOpenChange}>
        <p>row</p>
      </GroupHeader>,
    );
    const trigger = screen.getByRole('button', { name: 'Profiling' });
    expect(trigger.parentElement?.tagName).toBe('H3');
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText('row')).toBeNull();
    fireEvent.click(trigger);
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    const region = screen.getByRole('region', { name: 'Profiling' });
    expect(trigger.getAttribute('aria-controls')).toBe(region.id);
    fireEvent.click(trigger);
    expect(screen.queryByText('row')).toBeNull();
  });

  it('opens and closes from the keyboard through the native button', () => {
    render(
      <GroupHeader title="Profiling" collapsible defaultOpen>
        <p>row</p>
      </GroupHeader>,
    );
    const trigger = screen.getByRole('button', { name: 'Profiling' });
    trigger.focus();
    expect(document.activeElement).toBe(trigger);
    fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
  });

  it('shows what it is told when `open` is given: the change is reported, not applied', () => {
    const onOpenChange = vi.fn();
    render(
      <GroupHeader title="Profiling" collapsible open={false} onOpenChange={onOpenChange}>
        <p>row</p>
      </GroupHeader>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Profiling' }));
    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(true);
    expect(screen.queryByText('row')).toBeNull();
  });

  it('draws the changed count only while folded, and not zero', () => {
    const { container, rerender } = render(
      <GroupHeader title="Profiling" collapsible count={3}>
        <p>row</p>
      </GroupHeader>,
    );
    expect(container.querySelector('[data-ov-part="count-box"]')?.textContent).toBe('3');
    rerender(
      <GroupHeader title="Profiling" collapsible count={0}>
        <p>row</p>
      </GroupHeader>,
    );
    expect(container.querySelector('[data-ov-part="count-box"]')).toBeNull();
    rerender(
      <GroupHeader title="Profiling" collapsible defaultOpen count={3}>
        <p>row</p>
      </GroupHeader>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Profiling' }));
    expect(container.querySelector('[data-ov-part="count-box"]')).toBeNull();
  });

  it('keeps the aside outside the heading, as its own Tab stop, and the line out of the accessibility tree', () => {
    const { container } = render(
      <GroupHeader title="Layout" aside={<button type="button">Restore defaults</button>}>
        <p>row</p>
      </GroupHeader>,
    );
    const aside = screen.getByRole('button', { name: 'Restore defaults' });
    expect(aside.closest('h3')).toBeNull();
    expect(container.querySelector('[data-ov-part="line"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
  });

  it('says its bleed and openness as attributes the stylesheet reads', () => {
    const { container, rerender } = render(
      <GroupHeader title="Opacity" collapsible defaultOpen>
        <p>row</p>
      </GroupHeader>,
    );
    const root = container.firstElementChild!;
    expect(root.getAttribute('data-ov-open')).toBe('true');
    expect(container.querySelector('[data-ov-part="line"]')?.getAttribute('data-ov-bleed')).toBe(
      'end',
    );
    rerender(
      <GroupHeader title="Opacity" bleed="none">
        <p>row</p>
      </GroupHeader>,
    );
    expect(container.querySelector('[data-ov-part="line"]')?.hasAttribute('data-ov-bleed')).toBe(
      false,
    );
  });

  it('keeps props closed: only data-* reaches the element', () => {
    const loose: Record<string, unknown> = {
      className: 'x',
      style: { color: 'red' },
      'data-test': 'a',
    };
    const { container } = render(
      <GroupHeader title="Theme" {...loose}>
        <p>row</p>
      </GroupHeader>,
    );
    const root = container.firstElementChild!;
    expect(root.className).not.toContain('x');
    expect(root.getAttribute('style')).toBeNull();
    expect(root.getAttribute('data-test')).toBe('a');
  });

  it('titles every example in Title Case, four words at most, and renders them all', () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      const titles = [...container.querySelectorAll('[data-ov-part="heading"]')].map(
        (heading) => heading.textContent ?? '',
      );
      expect(titles.length, name).toBeGreaterThan(0);
      for (const title of titles) {
        expect(title.split(' ').length, `${name}: ${title}`).toBeLessThanOrEqual(4);
        expect(title, `${name}: ${title}`).toMatch(TITLE_CASE);
      }

      unmount();
    }
  });
});
