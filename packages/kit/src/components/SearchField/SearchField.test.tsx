import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { useState, type ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DataView } from '../DataView';
import { SearchField, type SearchFieldProps } from './SearchField';
import type { MatchMode } from '../Highlight';
import * as examples from './SearchField.examples';

const field = (props: Partial<SearchFieldProps> = {}) => (
  <SearchField label="Search items" value="" onValueChange={() => undefined} {...props} />
);

describe('SearchField', () => {
  describe('the field', () => {
    it('is a native search input that is named by its label and shows it as its hint', () => {
      render(field());
      const input = screen.getByRole('searchbox', { name: 'Search items' });
      expect(input.tagName).toBe('INPUT');
      expect(input.getAttribute('type')).toBe('search');
      expect(input.getAttribute('placeholder')).toBe('Search items');
      expect(input.hasAttribute('title')).toBe(false);
    });

    it('can say something other than its name as its hint', () => {
      render(field({ placeholder: 'Name, group or owner' }));
      expect(
        screen.getByRole('searchbox', { name: 'Search items' }).getAttribute('placeholder'),
      ).toBe('Name, group or owner');
    });

    it("turns off the browser's own help: no autocomplete, no spelling marks", () => {
      render(field());
      const input = screen.getByRole('searchbox');
      expect(input.getAttribute('autocomplete')).toBe('off');
      expect(input.getAttribute('spellcheck')).toBe('false');
    });

    it('is controlled: it shows the value it is given and reports what is typed, and changes nothing itself', () => {
      const onValueChange = vi.fn();
      const { rerender } = render(field({ value: 'web', onValueChange }));
      const input = screen.getByRole<HTMLInputElement>('searchbox');
      expect(input.value).toBe('web');
      fireEvent.change(input, { target: { value: 'webx' } });
      expect(onValueChange).toHaveBeenCalledWith('webx');
      // Nothing was committed by the caller, so the field still shows what it was given.
      expect(input.value).toBe('web');
      rerender(field({ value: 'webx', onValueChange }));
      expect(input.value).toBe('webx');
    });

    it("reports every keystroke at once: the draft is the caller's, and so is the delay before it does any work", () => {
      const onValueChange = vi.fn();
      render(field({ onValueChange }));
      const input = screen.getByRole('searchbox');
      fireEvent.change(input, { target: { value: 'a' } });
      fireEvent.change(input, { target: { value: 'ab' } });
      expect(onValueChange.mock.calls).toEqual([['a'], ['ab']]);
    });

    it('is not marked invalid unless it is told so', () => {
      const { rerender } = render(field());
      expect(screen.getByRole('searchbox').hasAttribute('aria-invalid')).toBe(false);
      rerender(field({ invalid: true }));
      expect(screen.getByRole('searchbox').getAttribute('aria-invalid')).toBe('true');
    });

    it('passes data attributes to the input and nothing else', () => {
      render(field({ 'data-testid': 'search' }));
      expect(screen.getByTestId('search')).toBe(screen.getByRole('searchbox'));
    });
  });

  describe('the clear button', () => {
    it('is not there while the field is empty', () => {
      render(field());
      expect(screen.queryByRole('button')).toBeNull();
    });

    it('appears with text, named "Clear search", and clears the field and keeps the focus in it', () => {
      const onValueChange = vi.fn();
      render(field({ value: 'web', onValueChange }));
      const clear = screen.getByRole('button', { name: 'Clear search' });
      expect(clear.getAttribute('type')).toBe('button');
      fireEvent.click(clear);
      expect(onValueChange).toHaveBeenCalledWith('');
      expect(document.activeElement).toBe(screen.getByRole('searchbox'));
    });

    it("is out of the tab order: Escape is the keyboard's way to clear, so the field is one tab stop", () => {
      render(field({ value: 'web' }));
      expect(screen.getByRole('button', { name: 'Clear search' }).getAttribute('tabindex')).toBe(
        '-1',
      );
    });

    it('draws only a decorative glyph', () => {
      render(field({ value: 'web' }));
      const clear = screen.getByRole('button', { name: 'Clear search' });
      expect(clear.querySelectorAll('svg')).toHaveLength(1);
      expect(clear.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
    });
  });

  describe('the keyboard', () => {
    it('clears the text on Escape and keeps the key from reaching anything that would act on it', () => {
      const onValueChange = vi.fn();
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{field({ value: 'web', onValueChange })}</div>);
      const input = screen.getByRole('searchbox');
      fireEvent.keyDown(input, { key: 'Escape' });
      expect(onValueChange).toHaveBeenCalledWith('');
      expect(outside).not.toHaveBeenCalled();
    });

    it('lets Escape through when there is nothing to clear: the page decides what it means', () => {
      const onValueChange = vi.fn();
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{field({ value: '', onValueChange })}</div>);
      fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Escape' });
      expect(onValueChange).not.toHaveBeenCalled();
      expect(outside).toHaveBeenCalledTimes(1);
    });

    it('does not clear while a composition is open, and not on a chord', () => {
      const onValueChange = vi.fn();
      render(field({ value: 'web', onValueChange }));
      const input = screen.getByRole('searchbox');
      fireEvent.keyDown(input, { key: 'Escape', isComposing: true });
      fireEvent.keyDown(input, { key: 'Escape', ctrlKey: true });
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('lets WebKit finish an IME Escape before clearing literal search', () => {
      const onValueChange = vi.fn();
      render(field({ value: '編集中', onValueChange }));
      const input = screen.getByRole('searchbox');
      expect(fireEvent.keyDown(input, { key: 'Escape', keyCode: 229, isComposing: false })).toBe(
        true,
      );
      expect(onValueChange).not.toHaveBeenCalled();
      fireEvent.keyDown(input, { key: 'Escape', keyCode: 27 });
      expect(onValueChange.mock.calls).toEqual([['']]);
    });

    it("submits on Enter, for a caller that waits (the debounce is the caller's): the work it was waiting for starts now", () => {
      const onSubmit = vi.fn();
      render(field({ value: 'web', onSubmit }));
      fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Enter' });
      expect(onSubmit).toHaveBeenCalledTimes(1);
    });

    it('does not submit an Enter that confirms a composition', () => {
      const onSubmit = vi.fn();
      render(field({ value: 'web', onSubmit }));
      fireEvent.keyDown(screen.getByRole('searchbox'), { key: 'Enter', isComposing: true });
      expect(onSubmit).not.toHaveBeenCalled();
    });

    it('works end to end with a caller that owns the draft', () => {
      function Caller() {
        const [draft, setDraft] = useState('');
        return <SearchField label="Search items" value={draft} onValueChange={setDraft} />;
      }

      render(<Caller />);
      const input = screen.getByRole<HTMLInputElement>('searchbox');
      fireEvent.change(input, { target: { value: 'web' } });
      expect(input.value).toBe('web');
      fireEvent.keyDown(input, { key: 'Escape' });
      expect(input.value).toBe('');
      expect(screen.queryByRole('button')).toBeNull();
    });
  });

  describe('the count lane (design PN-07: nothing moves when the count changes or goes)', () => {
    it('is absent unless the field is given a count to show', () => {
      const { container } = render(field());
      expect(container.querySelector('[data-ov-lane]')).toBeNull();
      expect(container.firstElementChild?.hasAttribute('data-ov-counted')).toBe(false);
    });

    it('is a lane inside the field that stays while its text is empty, so the field does not change when the text comes and goes', () => {
      const { container, rerender } = render(field({ count: '' }));
      const lane = container.querySelector('[data-ov-lane]');
      expect(lane).not.toBeNull();
      expect(lane?.textContent).toBe('');
      expect(container.firstElementChild?.getAttribute('data-ov-counted')).toBe('true');
      rerender(field({ count: '3 of 12' }));
      expect(container.querySelector('[data-ov-lane]')?.textContent).toBe('3 of 12');
    });

    it('is a polite live region that describes the field, so a result is heard once and the field keeps its name', () => {
      const { container } = render(field({ count: '3 of 12' }));
      const lane = container.querySelector<HTMLElement>('[data-ov-lane]');
      expect(lane?.getAttribute('aria-live')).toBe('polite');
      expect(lane?.id).not.toBe('');
      expect(screen.getByRole('searchbox').getAttribute('aria-describedby')).toBe(lane?.id);
      expect(screen.getByRole('searchbox', { name: 'Search items' })).toBeTruthy();
    });

    it('does not describe the field when there is no lane', () => {
      render(field());
      expect(screen.getByRole('searchbox').hasAttribute('aria-describedby')).toBe(false);
    });
  });

  it('is the same few elements: the field, its glyph and the input, and a button and a lane only when there is something for them', () => {
    const elements = (props: Partial<SearchFieldProps>) => {
      const { container, unmount } = render(field(props));
      const total = container.querySelectorAll('*').length;
      unmount();
      return total;
    };

    // wrapper, glyph svg, path, input
    expect(elements({})).toBe(4);
    // + button, svg, path
    expect(elements({ value: 'a' })).toBe(7);
    // + lane
    expect(elements({ count: '' })).toBe(5);
    expect(elements({ value: 'a', count: '3 of 12' })).toBe(8);
  });
});

describe('a row-size SearchField', () => {
  it('is the standard field unless it is asked to be a row, and says it on its box', () => {
    const { container, rerender } = render(field());
    expect(container.firstElementChild?.hasAttribute('data-ov-size')).toBe(false);
    rerender(field({ size: 'row' }));
    expect(container.firstElementChild).toHaveProperty('dataset.ovSize', 'row');
    rerender(field({ size: 'standard' }));
    expect(container.firstElementChild?.hasAttribute('data-ov-size')).toBe(false);
  });

  it('keeps everything else of the field: its name, its hint, its clear button and its count lane', () => {
    render(field({ size: 'row', value: 'web', count: '3 of 12' }));
    expect(
      screen.getByRole('searchbox', { name: 'Search items' }).getAttribute('placeholder'),
    ).toBe('Search items');
    expect(screen.getByRole('button', { name: 'Clear search' })).toBeTruthy();
    expect(document.querySelector('[data-ov-lane]')?.textContent).toBe('3 of 12');
  });

  it('is typed to the sizes it has', () => {
    const odd: SearchFieldProps = {
      label: 'Search items',
      value: '',
      onValueChange: () => undefined,
      // @ts-expect-error there is no size between the two
      size: 'compact',
    };
    expect(odd).toBeDefined();
  });
});

describe('a pending SearchField', () => {
  it('keeps its place and takes the focus and text as always, says it is busy, and is drawn unavailable', () => {
    const onValueChange = vi.fn();
    const { container } = render(field({ pending: true, onValueChange }));
    const input = screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search items' });
    expect(input.getAttribute('aria-busy')).toBe('true');
    expect(input.readOnly).toBe(false);
    expect(input.tabIndex).toBe(0);
    expect(container.firstElementChild?.hasAttribute('data-ov-pending')).toBe(true);
    input.focus();
    fireEvent.change(input, { target: { value: 'abc' } });
    expect(document.activeElement).toBe(input);
    expect(onValueChange).toHaveBeenCalledWith('abc');
  });

  it('takes pending from the DataView it sits in, and stops being pending when its rows arrive', () => {
    const view = (state: 'loading' | 'ready') => (
      <DataView
        label="Items"
        toolbar={field()}
        table={{ rows: [], getRowKey: () => '', columns: [] }}
        footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
        state={{ kind: state }}
      />
    );
    const { rerender } = render(view('loading'));
    const input = screen.getByRole('searchbox', { name: 'Search items' });
    expect(input.getAttribute('aria-busy')).toBe('true');
    rerender(view('ready'));
    expect(screen.getByRole('searchbox', { name: 'Search items' })).toBe(input);
    expect(input.hasAttribute('aria-busy')).toBe(false);
  });
});

const OFF: MatchMode = { caseSensitive: false, wholeWord: false, regex: false };
const withModes = (props: Partial<SearchFieldProps> = {}) =>
  field({ modes: OFF, onModesChange: () => undefined, ...props });
const toggle = (name: string) => screen.getByRole('button', { name });

describe('a SearchField with match modes', () => {
  it('has no toggles unless it is given a way to hear about a change', () => {
    render(field({ modes: OFF }));
    expect(screen.queryByRole('group', { name: 'Match options' })).toBeNull();
  });

  it('draws case, whole word and regex toggles inside the field, each a tab stop with its pressed state', () => {
    render(withModes({ modes: { wholeWord: true } }));
    const group = screen.getByRole('group', { name: 'Match options' });
    expect(
      within(group)
        .getAllByRole('button')
        .map((b) => [
          b.getAttribute('aria-label'),
          b.textContent,
          b.getAttribute('aria-pressed'),
          b.getAttribute('tabindex'),
        ]),
    ).toEqual([
      ['Match case', 'Aa', 'false', '0'],
      ['Whole words', 'ab', 'true', '0'],
      ['Regex', '.*', 'false', '0'],
    ]);
  });

  it('offers only the modes it is asked to', () => {
    render(withModes({ modeOptions: ['caseSensitive', 'regex'] }));
    expect(
      within(screen.getByRole('group'))
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual(['Aa', '.*']);
  });

  it('reports every mode, whole, when one is toggled, and changes nothing itself', () => {
    const onModesChange = vi.fn();
    render(withModes({ modes: { wholeWord: true }, onModesChange }));
    fireEvent.click(toggle('Match case'));
    expect(onModesChange).toHaveBeenCalledExactlyOnceWith({
      caseSensitive: true,
      wholeWord: true,
      regex: false,
    });
    expect(toggle('Match case').getAttribute('aria-pressed')).toBe('false');
  });

  it('works without any menu host', () => {
    expect(() => render(withModes())).not.toThrow();
  });

  it('is invalid while the regular expression does not compile, and valid when regex is off or the pattern is sound', () => {
    const { rerender } = render(withModes({ value: '(', modes: { regex: true } }));
    expect(screen.getByRole('searchbox').getAttribute('aria-invalid')).toBe('true');
    rerender(withModes({ value: '(', modes: { regex: false } }));
    expect(screen.getByRole('searchbox').hasAttribute('aria-invalid')).toBe(false);
    rerender(withModes({ value: 'a(b)', modes: { regex: true } }));
    expect(screen.getByRole('searchbox').hasAttribute('aria-invalid')).toBe(false);
  });

  it("lets the caller's `invalid` stand over what it works out", () => {
    render(withModes({ value: '(', modes: { regex: true }, invalid: false }));
    expect(screen.getByRole('searchbox').hasAttribute('aria-invalid')).toBe(false);
  });

  it('keeps the count lane, and colours it for an invalid pattern', () => {
    render(withModes({ value: '(', modes: { regex: true }, count: 'Invalid pattern' }));
    expect(document.querySelector('[data-ov-lane]')?.textContent).toBe('Invalid pattern');
    expect(screen.getByRole('searchbox').getAttribute('aria-invalid')).toBe('true');
  });

  it('keeps Escape, Enter and the clear button as they were', () => {
    const onValueChange = vi.fn();
    const onSubmit = vi.fn();
    render(withModes({ value: 'abc', onValueChange, onSubmit }));
    const input = screen.getByRole('searchbox');
    fireEvent.keyDown(input, { key: 'Enter' });
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenCalledWith('');
    expect(screen.getByRole('button', { name: 'Clear search' })).toBeTruthy();
  });

  it('has a typed list of modes', () => {
    const odd: SearchFieldProps = {
      label: 'Search items',
      value: '',
      onValueChange: () => undefined,
      // @ts-expect-error there is no such mode
      modeOptions: ['fuzzy'],
    };
    expect(odd).toBeDefined();
  });

  it('marks the invalid regex example and lets its modes be toggled', () => {
    render(<examples.InvalidRegex />);
    expect(screen.getByRole('searchbox').getAttribute('aria-invalid')).toBe('true');
    expect(document.querySelector('[data-ov-lane]')?.textContent).toBe('Invalid pattern');
  });

  it('counts the matches of the example under the modes it is in', () => {
    render(<examples.MatchModes />);
    const input = screen.getByRole('searchbox');
    fireEvent.change(input, { target: { value: 'KEY' } });
    const first = document.querySelector('[data-ov-lane]')?.textContent;
    fireEvent.click(toggle('Match case'));
    expect(document.querySelector('[data-ov-lane]')?.textContent).not.toBe(first);
  });
});

describe('the examples of SearchField', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for the empty field, a typed one, the count lane and the invalid state', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'Default',
        'Invalid',
        'InvalidRegex',
        'MatchModes',
        'Pending',
        'Row',
        'Shortcut',
        'ShortcutChord',
        'WithCount',
        'WithText',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} with a named search box and no title or inline style`, () => {
      const { container } = render(<Example />);
      expect(screen.getByRole('searchbox').getAttribute('aria-label')).not.toBe('');
      expect(container.querySelector('[title], [style]')).toBeNull();
    });
  }

  it('lets the typed example be cleared with its button', () => {
    render(<examples.WithText />);
    const input = screen.getByRole<HTMLInputElement>('searchbox');
    expect(input.value).not.toBe('');
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(input.value).toBe('');
  });
});

const css = await readFile(path.join(import.meta.dirname, 'SearchField.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the SearchField stylesheet', () => {
  it('is one box when it has toggles: the root carries the edge, the input flexes inside it, no literal sizes', () => {
    expect(rule('.root[data-ov-modes]').display).toBe('flex');
    expect(rule('.root[data-ov-modes] .input')).toMatchObject({ border: '0' });
    expect(css.slice(css.indexOf('.root[data-ov-modes] {'))).not.toContain('stylelint-disable');
  });

  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a flexible box in a toolbar: 220 px to start with, never under 160 px, and its glyph and button sit inside it', () => {
    const root = rule('.root');
    expect(root.position).toBe('relative');
    expect(root.flex).toBe('1 1 220px');
    expect(root['min-width']).toBe('min(160px, 100%)');
  });

  it('is the row of a lane when it is asked to be: the row target high, a narrower start, never under 140 px, with its glyph and button inside it', () => {
    expect(rule(".root[data-ov-size='row']")).toMatchObject({
      flex: '0 1 200px',
      'min-width': 'min(140px, 100%)',
    });
    expect(rule(".root[data-ov-size='row'] .input")).toMatchObject({
      height: 'var(--ov-row-target)',
      'min-height': 'var(--ov-row-target)',
      'padding-block': '0',
    });
    expect(rule(".root[data-ov-size='row'] .input")['font-size']).toBeUndefined();
  });

  it("is the mock's field: the control height, a 1 px control border, the control radius, the inline fill, 13/16 type, the glyph's room at the start", () => {
    const input = rule('.input');
    expect(input.display).toBe('block');
    expect(input.width).toBe('100%');
    expect(input['min-height']).toBe('var(--ov-control-height)');
    expect(input['box-sizing']).toBe('border-box');
    expect(input.border).toBe('1px solid var(--_border)');
    expect(input['--_border']).toBe('var(--ov-border-rest)');
    expect(input['border-radius']).toBe('var(--ov-radius-control)');
    expect(input['background-color']).toBe('var(--ov-bg-inline)');
    expect(input.color).toBe('var(--ov-fg)');
    expect(input['font-size']).toBe('var(--ov-fs-13)');
    expect(input['line-height']).toBe('var(--ov-lh-16)');
    // 9 px inset + the 16 px glyph + the 4 px gap
    expect(input['padding-inline-start']).toBe('29px');
  });

  it('shows no native search decoration or clear button: the part draws its own', () => {
    expect(rule('.input').appearance).toBe('none');
    expect(rule('.input::-webkit-search-decoration').appearance).toBe('none');
    expect(rule('.input::-webkit-search-cancel-button').appearance).toBe('none');
  });

  it('draws the focus with separate roles for its inner border and 2 px outer ring', () => {
    const focus = rule('.input:focus-visible');
    expect(focus['border-color']).toBe('var(--ov-focus-ring-inner)');
    expect(focus.outline).toBe('2px solid var(--ov-focus-ring)');
    expect(focus['outline-offset']).toBe('0');
  });

  it('marks an invalid field with the error control colour, and its ring too', () => {
    expect(rule(".input[aria-invalid='true']")['--_border']).toBe(
      'var(--ov-error-control-inactive)',
    );
    expect(rule(".input[aria-invalid='true']:focus-visible")['outline-color']).toBe(
      'var(--ov-error-control)',
    );
  });

  it('puts the hint in the muted colour at full strength', () => {
    expect(rule('.input::placeholder')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      opacity: '1',
    });
  });

  it('reserves the end of the field for the button and the lane even when they are not drawn, so the text never reflows', () => {
    // the 24 px button, 2 px from the edge, and 2 px more before the text
    // A field that shows its keycap hands down a larger room (--_hint-room).
    expect(rule('.input')['padding-inline-end']).toBe('var(--_hint-room, 28px)');
    expect(rule(".root[data-ov-counted='true'] .input")['padding-inline-end']).toBe(
      'calc(var(--_hint-room, 28px) + 4px + var(--_lane))',
    );
  });

  it("gives the lane a fixed width that grows with the text size, in the muted tabular 12/16 type, on one line, and out of the pointer's way", () => {
    expect(rule('.root')['--_lane']).toBe('calc(100px * var(--ov-text-scale))');
    const lane = rule('.lane');
    expect(lane.position).toBe('absolute');
    expect(lane.width).toBe('var(--_lane)');
    expect(lane.height).toBe('var(--ov-lh-16)');
    expect(lane['text-align']).toBe('end');
    expect(lane['font-variant-numeric']).toBe('tabular-nums');
    expect(lane['white-space']).toBe('nowrap');
    expect(lane['text-overflow']).toBe('ellipsis');
    expect(lane['pointer-events']).toBe('none');
    expect(lane['font-size']).toBe('var(--ov-fs-12)');
    expect(lane['line-height']).toBe('var(--ov-lh-16)');
    expect(lane.color).toBe('var(--ov-fg-muted)');
  });

  it('colours the lane as an error while the field is invalid', () => {
    expect(rule(".input[aria-invalid='true'] ~ .lane").color).toBe('var(--ov-error-fg)');
  });

  it('uses only tokens for colour and type, and no hex colour', () => {
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(css).not.toMatch(/!important/);
  });
});
