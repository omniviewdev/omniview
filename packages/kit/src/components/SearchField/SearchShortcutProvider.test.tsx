import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { renderToString } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { focusSearch } from '../../shared/entry';
import { SearchField } from './SearchField';
import { SearchShortcutProvider } from './SearchShortcutProvider';

const field = (label: string, value = '') => (
  <SearchField label={label} value={value} onValueChange={() => undefined} />
);

function Surface({
  keys = '/',
  children,
}: {
  readonly keys?: string | null;
  readonly children: ReactNode;
}) {
  const root = useRef<HTMLElement>(null);
  return (
    <section ref={root} data-testid="surface">
      <SearchShortcutProvider keys={keys ?? undefined} root={root}>
        {children}
      </SearchShortcutProvider>
    </section>
  );
}

const input = (name: string) => screen.getByRole('searchbox', { name });
const hints = () => document.querySelectorAll('[data-ov-search-hint]');
/** The fields that say they have the key, each with whether it draws the hint. */
const hinted = () =>
  screen
    .getAllByRole('searchbox')
    .filter((box) => box.hasAttribute('aria-keyshortcuts'))
    .map((box) => box.getAttribute('aria-label'));

describe('SearchShortcutProvider', () => {
  it('hints only the field that focusSearch focuses, hidden from assistive technology', () => {
    render(
      <Surface>
        {field('First')}
        {field('Second')}
      </Surface>,
    );

    expect(hinted()).toEqual(['First']);
    expect(input('First').getAttribute('aria-keyshortcuts')).toBe('/');
    expect(hints()).toHaveLength(1);
    expect(input('First').nextElementSibling).toBe(hints()[0]);
    expect(hints()[0]?.getAttribute('aria-hidden')).toBe('true');
    expect(focusSearch(screen.getByTestId('surface'))).toBe(true);
    expect(document.activeElement).toBe(input('First'));
  });

  it('passes over the field of a dialog or popover inside the surface', () => {
    render(
      <Surface>
        <dialog open>{field('In the dialog')}</dialog>
        <div popover="auto">{field('In the popover')}</div>
        {field('On the page')}
      </Surface>,
    );

    expect(hinted()).toEqual(['On the page']);
    expect(hints()).toHaveLength(1);
  });

  it('draws no keycap beside text, and keeps the attribute', () => {
    render(<Surface>{field('Search items', 'rows')}</Surface>);

    expect(hints()).toHaveLength(0);
    expect(hinted()).toEqual(['Search items']);
  });

  it('moves to the next field when the first leaves', () => {
    const { rerender } = render(
      <Surface>
        {field('First')}
        {field('Second')}
      </Surface>,
    );
    rerender(
      <Surface>
        {null}
        {field('Second')}
      </Surface>,
    );

    expect(hinted()).toEqual(['Second']);
    expect(hints()).toHaveLength(1);
  });

  it('moves when a part of the surface is hidden without a field mounting or leaving', async () => {
    const page = (hidden: boolean) => (
      <Surface>
        <div hidden={hidden}>{field('First')}</div>
        {field('Second')}
      </Surface>
    );
    const { rerender } = render(page(true));
    expect(hinted()).toEqual(['Second']);

    await act(async () => {
      rerender(page(false));
    });
    expect(hinted()).toEqual(['First']);
  });

  it('follows the nearest provider', () => {
    render(
      <Surface keys="/">
        <Surface keys="F3">{field('Inner')}</Surface>
        {field('Outer')}
      </Surface>,
    );

    expect(input('Inner').getAttribute('aria-keyshortcuts')).toBe('F3');
    expect(input('Outer').hasAttribute('aria-keyshortcuts')).toBe(false);
  });

  it('puts the focus in the field on a press on the keycap', () => {
    render(<Surface>{field('Search items')}</Surface>);

    expect(fireEvent.mouseDown(hints()[0]!)).toBe(false);
    expect(document.activeElement).toBe(input('Search items'));
  });

  it('hints nothing with no provider', () => {
    render(field('Search items'));

    expect(hints()).toHaveLength(0);
    expect(input('Search items').hasAttribute('aria-keyshortcuts')).toBe(false);
  });

  it('hints nothing in a provider with no key', () => {
    render(<Surface keys={null}>{field('Search items')}</Surface>);

    expect(hints()).toHaveLength(0);
    expect(input('Search items').hasAttribute('aria-keyshortcuts')).toBe(false);
  });

  it('hints no second field, not even in the first commit', () => {
    const seen: Array<Array<string | null>> = [];
    function Probe() {
      useLayoutEffect(() => {
        seen.push(hinted());
      }, []);
      return null;
    }

    render(
      <Surface>
        {field('First')}
        {field('Second')}
        <Probe />
      </Surface>,
    );

    expect(seen).toEqual([[]]);
    expect(hinted()).toEqual(['First']);
  });

  it('renders on a server, with no hint', () => {
    expect(renderToString(field('Search items'))).not.toContain('data-ov-search-hint');
    expect(renderToString(<Surface>{field('Search items')}</Surface>)).not.toContain(
      'aria-keyshortcuts',
    );
  });

  it('hints the field of a surface that stops being inert, as a staged page does when it is shown', async () => {
    const page = (inert: boolean) => (
      <Surface>
        <div inert={inert}>{field('Staged')}</div>
      </Surface>
    );
    const { rerender } = render(page(true));
    expect(hints()).toHaveLength(0);

    await act(async () => {
      rerender(page(false));
    });
    expect(hinted()).toEqual(['Staged']);
  });

  it('follows another root when it is given one', () => {
    function Page({ right }: { readonly right: boolean }) {
      const one = useRef<HTMLDivElement>(null);
      const two = useRef<HTMLDivElement>(null);
      return (
        <SearchShortcutProvider keys="/" root={right ? two : one}>
          <div ref={one}>{field('Left')}</div>
          <div ref={two}>{field('Right')}</div>
        </SearchShortcutProvider>
      );
    }

    const { rerender } = render(<Page right={false} />);
    expect(hinted()).toEqual(['Left']);
    rerender(<Page right />);
    expect(hinted()).toEqual(['Right']);
  });

  it('gives a modifier chord its own width, and the text the room before it', async () => {
    const width = vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(52);
    render(<Surface keys="Mod+K">{field('Search items')}</Surface>);
    width.mockRestore();
    const box = input('Search items');

    expect(box.getAttribute('aria-keyshortcuts')).toBe('Control+K');
    expect(hints()[0]?.querySelectorAll('[data-ov-key-cap]')).toHaveLength(2);
    expect(box.parentElement!.style.getPropertyValue('--_hint')).toBe('52px');

    const css = await readFile(path.join(import.meta.dirname, 'SearchField.module.css'), 'utf8');
    const hintedRoot = '.root:not([data-ov-modes], :focus-within):has(> .hint)';
    const declared = (selector: string) =>
      cssRules(css).find((rule) => rule.selector === selector)?.declarations;
    // The field alone is asked about the focus; its text and its count lane take the room it hands down.
    expect(declared(hintedRoot)?.['--_hint-room']).toBe(
      'max(28px, calc(var(--_hint, 0px) + var(--ov-spacing-8)))',
    );
    expect(declared('.input')?.['padding-inline-end']).toBe('var(--_hint-room, 28px)');
    expect(declared('.lane')?.['inset-inline-end']).toBe('var(--_hint-room, 28px)');
  });
});
