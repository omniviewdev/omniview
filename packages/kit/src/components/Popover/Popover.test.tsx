import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Icon } from '../Icon';
import { SearchField } from '../SearchField';
import { Popover, type PopoverProps } from './Popover';
import * as examples from './Popover.examples';

const trigger = (name = 'Sync') => screen.getByRole('button', { name });
const panel = (name = 'Sync') => screen.getByRole('dialog', { name });

function Sync({ children = 'Detail', ...props }: Partial<PopoverProps>) {
  return (
    <>
      <button type="button">Before</button>
      <Popover
        label="Sync"
        face={
          <>
            <Icon name="refresh" />3
          </>
        }
        {...(props as Record<string, unknown>)}
      >
        {children}
      </Popover>
      <button type="button">After</button>
    </>
  );
}

describe('Popover', () => {
  it('is one button named by its label, with the face drawn in it, and holds no panel while it is closed', () => {
    render(<Sync />);

    const button = trigger();
    expect(button.tagName).toBe('BUTTON');
    expect(button.getAttribute('type')).toBe('button');
    expect(button.textContent).toBe('3');
    expect(button.querySelector('svg[data-ov-glyph="refresh"]')).not.toBeNull();
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    expect(button.getAttribute('aria-expanded')).toBe('false');
    expect(button.hasAttribute('aria-controls')).toBe(false);
    expect(button.hasAttribute('aria-busy')).toBe(false);
    expect(button).toHaveProperty('dataset.ovVariant', 'ghost');
    expect(button).toHaveProperty('dataset.ovSize', 'row');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText('Detail')).toBeNull();
  });

  it('is the square icon command of a toolbar when it is asked to be, and the quiet row command when it is not', () => {
    const { unmount } = render(<Sync />);
    expect(trigger()).toHaveProperty('dataset.ovSize', 'row');
    expect(trigger().hasAttribute('data-ov-shape')).toBe(false);
    unmount();

    render(<Sync iconOnly face={<Icon name="refresh" />} />);
    expect(trigger()).toHaveProperty('dataset.ovSize', 'standard');
    expect(trigger()).toHaveProperty('dataset.ovShape', 'icon');
    expect(trigger().textContent).toBe('');
    expect(trigger().getAttribute('aria-label')).toBe('Sync');
  });

  it('opens a named dialog that the trigger controls when it is pressed, takes the focus into it, and closes on a second press', () => {
    render(<Sync />);

    fireEvent.click(trigger());

    const dialog = panel();
    expect(dialog.textContent).toBe('Detail');
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(trigger().getAttribute('aria-controls')).toBe(dialog.id);
    expect(document.activeElement).toBe(dialog);
    expect(dialog.getAttribute('tabindex')).toBe('-1');

    fireEvent.click(trigger());

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(trigger().hasAttribute('aria-controls')).toBe(false);
  });

  it('enters search after placement and restores the trigger on a controlled close', () => {
    const view = (open: boolean) => (
      <Sync open={open} onOpenChange={() => undefined}>
        <SearchField label="Find" value="" onValueChange={() => undefined} />
      </Sync>
    );
    const result = render(view(true));
    expect(document.activeElement).toBe(screen.getByRole('searchbox'));
    result.rerender(view(false));
    expect(document.activeElement).toBe(trigger());
  });

  it('closes on Escape from the panel and gives the focus back to the trigger, and the page does not hear the key', () => {
    const page = vi.fn();
    document.addEventListener('keydown', page);
    render(<Sync />);
    fireEvent.click(trigger());

    fireEvent.keyDown(panel(), { key: 'Escape' });

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger());
    expect(page).not.toHaveBeenCalled();
    document.removeEventListener('keydown', page);
  });

  it('closes on Escape pressed on the trigger while the panel is open, and leaves the key alone when it is closed', () => {
    const page = vi.fn();
    document.addEventListener('keydown', page);
    render(<Sync />);

    fireEvent.keyDown(trigger(), { key: 'Escape' });
    expect(page).toHaveBeenCalledTimes(1);

    fireEvent.click(trigger());
    trigger().focus();
    fireEvent.keyDown(trigger(), { key: 'Escape' });

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(page).toHaveBeenCalledTimes(1);
    document.removeEventListener('keydown', page);
  });

  it('goes when something else is used, a press or the focus elsewhere, and does not take the focus back from where it was put', () => {
    render(<Sync />);
    fireEvent.click(trigger());
    expect(panel()).toBeTruthy();

    const after = screen.getByRole('button', { name: 'After' });
    after.focus();
    fireEvent.pointerDown(after);

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(after);
  });

  it('stays open for a press inside it, and for a press on its own trigger, which closes it by its own click', () => {
    render(<Sync>{<button type="button">Inside</button>}</Sync>);
    fireEvent.click(trigger());

    fireEvent.pointerDown(screen.getByRole('button', { name: 'Inside' }));
    expect(panel()).toBeTruthy();

    fireEvent.pointerDown(trigger());
    expect(panel()).toBeTruthy();
  });

  it('draws the panel once it is placed, with the place and the width as data parameters, and its side', () => {
    render(<Sync width="wide" align="end" />);
    fireEvent.click(trigger());

    const dialog = panel();
    expect(dialog.getAttribute('data-ov-side')).toMatch(/^(top|bottom)$/);
    expect(dialog.style.getPropertyValue('--_x')).toMatch(/px$/);
    expect(dialog.style.getPropertyValue('--_y')).toMatch(/px$/);
    expect(dialog.style.getPropertyValue('--_width')).toMatch(/px$/);
  });

  it('reports each change and leaves the state to the caller when it is controlled', () => {
    const onOpenChange = vi.fn();
    const { rerender } = render(<Sync open={false} onOpenChange={onOpenChange} />);

    fireEvent.click(trigger());
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    expect(screen.queryByRole('dialog')).toBeNull();

    rerender(<Sync open onOpenChange={onOpenChange} />);
    expect(panel()).toBeTruthy();
    fireEvent.keyDown(panel(), { key: 'Escape' });
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    expect(panel()).toBeTruthy();
    expect(onOpenChange).toHaveBeenCalledTimes(2);
  });

  it('reports a change of its own state when it is not controlled, and starts open when told to', () => {
    const onOpenChange = vi.fn();
    render(<Sync defaultOpen onOpenChange={onOpenChange} />);
    expect(panel()).toBeTruthy();

    fireEvent.click(trigger());

    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('turns its first glyph for the eye when it is busy and never sets aria-busy, which would tell a screen reader to wait for a button', () => {
    render(<Sync busy />);

    expect(trigger().getAttribute('data-ov-busy')).toBe('true');
    expect(trigger().hasAttribute('aria-busy')).toBe(false);
  });

  it('says its state to a screen reader after its name by a description that is never drawn, and the panel keeps the name alone', () => {
    const { rerender } = render(<Sync />);
    expect(trigger().hasAttribute('aria-describedby')).toBe(false);

    rerender(<Sync description="capturing CPU, 2 clients" />);

    const button = trigger();
    const description = document.getElementById(button.getAttribute('aria-describedby') ?? '');
    expect(description?.textContent).toBe('capturing CPU, 2 clients');
    expect(description?.hasAttribute('hidden')).toBe(true);
    expect(button.textContent).toBe('3');

    fireEvent.click(button);
    expect(panel().getAttribute('aria-label')).toBe('Sync');
    expect(panel().textContent).toBe('Detail');
  });

  it("owns its tip when it has a description, its name and then its state, whatever tip a caller gave, and leaves a caller's tip alone when it has none", () => {
    const { rerender } = render(<Sync data-ov-tip="a caller's tip" />);
    expect(trigger().getAttribute('data-ov-tip')).toBe("a caller's tip");

    rerender(<Sync data-ov-tip="a caller's tip" description="capturing CPU, 2 clients" />);

    expect(trigger().getAttribute('data-ov-tip')).toBe('Sync, capturing CPU, 2 clients');
    expect(trigger().getAttribute('aria-label')).toBe('Sync');
  });

  it('keeps its props closed: data attributes reach the trigger and nothing else does', () => {
    const loose: Record<string, unknown> = {
      label: 'Sync',
      face: '3',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      tabIndex: 3,
      'data-testid': 'probe',
    };
    render(<Popover {...(loose as PopoverProps)} />);

    const button = screen.getByTestId('probe');
    expect(button).toBe(trigger());
    expect(button.getAttribute('class')).not.toContain('restyled');
    expect(button.getAttribute('tabindex')).toBe('0');
    for (const attribute of ['style', 'id', 'title']) {
      expect(button.hasAttribute(attribute), attribute).toBe(false);
    }

    // @ts-expect-error className is not a prop of a kit part
    const withClass: PopoverProps = { label: 'Sync', face: '3', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: PopoverProps = { label: 'Sync', face: '3', style: { color: 'red' } };
    expect([withClass, withStyle]).toHaveLength(2);
  });

  it('has no accessibility violation open or closed', async () => {
    const { container } = render(<Sync />);
    expect((await axe.run(container)).violations).toEqual([]);

    fireEvent.click(trigger());
    expect((await axe.run(container)).violations).toEqual([]);
  });

  it('turns only the glyph of a busy face, only where motion is allowed, and draws the panel with the popup roles', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'Popover.module.css'), 'utf8');
    const rules = cssRules(css);
    expect(rules.every(({ context }) => context[0] === '@layer ov.components')).toBe(true);

    const turning = rules.filter(
      (rule) => rule.declarations.animation !== undefined && rule.declarations.animation !== 'none',
    );
    expect(turning.map((rule) => rule.selector)).toEqual([
      ":where(:root:not([data-ov-motion='reduced'])) .trigger[data-ov-busy='true'] > svg:first-child",
    ]);
    const stilled = declarationsOf(
      css,
      ":where(:root:not([data-ov-motion='normal'])) .trigger[data-ov-busy='true'] > svg:first-child",
      'prefers-reduced-motion: reduce',
    );
    expect(stilled.animation).toBe('none');

    const surface = declarationsOf(css, '.panel');
    expect(surface['background-color']).toBe('var(--ov-surface-sheet-raised)');
    expect(surface['border-radius']).toBe('var(--ov-radius-popup)');
    expect(surface['box-shadow']).toBe('var(--ov-shadow-popup)');
    expect(surface.border).toBe('1px solid var(--ov-border-popup)');
    expect(declarationsOf(css, ".trigger[aria-expanded='true']")['--_bg']).toBe(
      'var(--ov-selection-inactive)',
    );
  });

  it.each(Object.entries(examples))(
    'draws the %s example as a named trigger with a closed panel',
    (_name, Example) => {
      const Component = Example as ComponentType;
      const { unmount } = render(<Component />);
      const triggers = screen
        .getAllByRole('button')
        .filter((button) => button.getAttribute('aria-haspopup') === 'dialog');
      expect(triggers.length).toBeGreaterThan(0);
      for (const button of triggers) {
        expect(button.getAttribute('aria-label') ?? '').not.toBe('');
        expect(button.getAttribute('aria-expanded')).toBe('false');
      }

      expect(screen.queryByRole('dialog')).toBeNull();
      unmount();
    },
  );
});
