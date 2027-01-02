import { act, fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { Field } from '../Field';
import { RichSelect, type RichSelectOption, type RichSelectProps } from './RichSelect';

const OPTIONS: readonly RichSelectOption[] = [
  {
    value: 'atlas',
    label: 'Atlas Deploy',
    visual: { icon: 'puzzle', tone: 'teal', image: '/_/plugins/atlas/icon?v=1' },
  },
  { value: 'borealis', label: 'Borealis Registry', visual: { icon: 'package', tone: 'blue' } },
  {
    value: 'cirrus',
    label: 'Cirrus Metrics',
    visual: { icon: 'package' },
    disabledReason: 'Not running.',
  },
  { value: 'delta', label: 'Delta Vault' },
];

type HarnessProps = {
  readonly initial?: string;
  readonly options?: readonly RichSelectOption[];
  readonly onValueChange?: (value: string) => void;
  readonly select?: Partial<RichSelectProps>;
};

/** A select written the way a consumer writes it: in a field, the caller holding the choice. */
function Harness({ initial = '', options = OPTIONS, onValueChange, select }: HarnessProps) {
  const [value, setValue] = useState(initial);
  return (
    <Field label="Plugin" required>
      <RichSelect
        value={value}
        options={options}
        placeholder="Choose a plugin"
        onValueChange={(next) => {
          onValueChange?.(next);
          setValue(next);
        }}
        {...select}
      />
    </Field>
  );
}

const trigger = () => screen.getByRole('combobox', { name: 'Plugin' });
const list = () => screen.getByRole('listbox', { name: 'Plugin' });
const rows = () => screen.queryAllByRole('option');
/** The words of a row: its label, without anything drawn beside it. */
const label = (row: HTMLElement | null | undefined) =>
  row?.querySelector('[data-ov-part="option-label"]')?.textContent ?? null;
/** The row the list says is active. */
const active = () =>
  label(document.getElementById(list().getAttribute('aria-activedescendant') ?? ''));
const open = () => {
  fireEvent.click(trigger());
  return list();
};

const css = await readFile(path.join(import.meta.dirname, 'RichSelect.module.css'), 'utf8');

afterEach(() => {
  vi.restoreAllMocks();
});

describe('RichSelect', () => {
  it('says what is chosen with the mark of the option, and the placeholder while nothing is', () => {
    const { rerender } = render(<Harness />);
    expect(trigger().tagName).toBe('BUTTON');
    expect(trigger().textContent).toBe('Choose a plugin');
    expect(trigger().querySelector('img')).toBeNull();

    // The option's image is its mark, and an option with a glyph only draws the glyph; one with no visual draws its words alone.
    rerender(<Harness key="atlas" initial="atlas" />);
    expect(trigger().textContent).toBe('Atlas Deploy');
    expect(trigger().querySelector('img')?.getAttribute('src')).toBe('/_/plugins/atlas/icon?v=1');
    rerender(<Harness key="borealis" initial="borealis" />);
    expect(trigger().querySelector('svg[data-ov-glyph="package"]')).not.toBeNull();
    rerender(<Harness key="delta" initial="delta" />);
    expect(trigger().textContent).toBe('Delta Vault');
    expect(
      trigger().querySelector('[data-ov-part="value"] svg, [data-ov-part="value"] img'),
    ).toBeNull();

    // A value that no option has is not said to be another option's: the placeholder stands.
    rerender(<Harness key="gone" initial="gone" />);
    expect(trigger().textContent).toBe('Choose a plugin');
  });

  it('opens into a list named by its field, a row to each option with its mark, the chosen one ticked, and the focus in the list on that row', async () => {
    render(<Harness initial="borealis" />);
    expect(trigger().getAttribute('aria-haspopup')).toBe('listbox');
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('listbox')).toBeNull();

    const box = open();
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(trigger().getAttribute('aria-controls')).toBe(box.id);
    expect(box.getAttribute('aria-multiselectable')).toBeNull();
    expect(
      rows().map((row) => [
        label(row),
        row.getAttribute('aria-selected'),
        row.getAttribute('aria-disabled'),
      ]),
    ).toEqual([
      ['Atlas Deploy', 'false', null],
      ['Borealis Registry', 'true', null],
      ['Cirrus Metrics', 'false', 'true'],
      ['Delta Vault', 'false', null],
    ]);
    expect(rows()[0]?.querySelector('img')?.getAttribute('src')).toBe('/_/plugins/atlas/icon?v=1');
    expect(rows()[1]?.querySelector('svg[data-ov-glyph="package"]')).not.toBeNull();
    expect(rows()[3]?.querySelector('img, [data-ov-part="facet-label"] svg')).toBeNull();
    // The chosen row has the tick, and no other does; no row has the box of a list of several.
    expect(rows().map((row) => row.querySelector('svg[data-ov-glyph="check"]') !== null)).toEqual([
      false,
      true,
      false,
      false,
    ]);
    expect(rows().some((row) => row.hasAttribute('data-ov-checkable'))).toBe(false);
    // The option that cannot be chosen says why, in its second line and its tooltip.
    expect(rows()[2]?.textContent).toContain('Not running.');
    expect(rows()[2]?.getAttribute('data-ov-tip')).toBe('Not running.');
    // The focus is in the list, whose active row is the chosen one.
    expect(document.activeElement).toBe(box);
    expect(active()).toBe('Borealis Registry');

    const result = await axe.run(document.body, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    });
    expect(
      result.violations.map(
        (violation) =>
          `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
      ),
    ).toEqual([]);
  });

  it('opens on the first row that can be chosen while nothing is chosen', () => {
    render(<Harness />);
    const box = open();
    expect(box.getAttribute('aria-activedescendant')).not.toBeNull();
    expect(active()).toBe('Atlas Deploy');
    expect(rows().map((row) => row.getAttribute('aria-selected'))).toEqual([
      'false',
      'false',
      'false',
      'false',
    ]);
  });

  it('keeps an option whose value is the empty string: it is what the select says, and the list ticks it and opens on it', () => {
    render(
      <Harness
        options={[
          { value: 'atlas', label: 'Atlas Deploy' },
          { value: '', label: 'None' },
        ]}
      />,
    );
    expect(trigger().textContent).toBe('None');
    const box = open();
    expect(rows().map((row) => [label(row), row.getAttribute('aria-selected')])).toEqual([
      ['Atlas Deploy', 'false'],
      ['None', 'true'],
    ]);
    expect(rows().map((row) => row.querySelector('svg[data-ov-glyph="check"]') !== null)).toEqual([
      false,
      true,
    ]);
    expect(box.getAttribute('aria-activedescendant')).not.toBeNull();
    expect(active()).toBe('None');
  });

  it('chooses with the pointer: it says so once, closes, and gives the focus back to the select', () => {
    const onValueChange = vi.fn();
    render(<Harness onValueChange={onValueChange} />);
    open();
    fireEvent.click(screen.getByRole('option', { name: 'Delta Vault' }));
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenCalledWith('delta');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(trigger().textContent).toBe('Delta Vault');
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(trigger());
  });

  it('moves with the arrows, Home and End, chooses with Enter and Space, and does not choose what cannot be chosen', () => {
    const onValueChange = vi.fn();
    render(<Harness onValueChange={onValueChange} />);
    const box = open();
    fireEvent.keyDown(box, { key: 'ArrowDown' });
    expect(active()).toBe('Borealis Registry');
    fireEvent.keyDown(box, { key: 'ArrowDown' });
    // The arrows reach the option that cannot be chosen, and Enter on it does nothing.
    expect(active()).toBe('Cirrus Metrics');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(onValueChange).not.toHaveBeenCalled();
    expect(screen.queryByRole('listbox')).not.toBeNull();
    fireEvent.keyDown(box, { key: 'End' });
    expect(active()).toBe('Delta Vault');
    fireEvent.keyDown(box, { key: 'Home' });
    expect(active()).toBe('Atlas Deploy');
    fireEvent.keyDown(box, { key: 'ArrowUp' });
    expect(active()).toBe('Delta Vault');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(onValueChange).toHaveBeenLastCalledWith('delta');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger());

    // Space chooses as Enter does.
    open();
    fireEvent.keyDown(list(), { key: 'Home' });
    fireEvent.keyDown(list(), { key: ' ' });
    expect(onValueChange).toHaveBeenLastCalledWith('atlas');
    expect(onValueChange).toHaveBeenCalledTimes(2);
  });

  it('opens with ArrowDown and ArrowUp on the select, and closes with Escape without changing anything, the focus back and the key its own', () => {
    const onValueChange = vi.fn();
    const heard: string[] = [];
    render(
      <div
        onKeyDown={(event) => {
          heard.push(event.key);
        }}
      >
        <Harness initial="atlas" onValueChange={onValueChange} />
      </div>,
    );
    act(() => {
      trigger().focus();
    });
    fireEvent.keyDown(trigger(), { key: 'ArrowDown' });
    expect(screen.queryByRole('listbox')).not.toBeNull();
    fireEvent.keyDown(list(), { key: 'Escape' });
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger());
    expect(onValueChange).not.toHaveBeenCalled();
    expect(trigger().textContent).toBe('Atlas Deploy');
    // The popup's own key: the dialog or the page around it never hears it.
    expect(heard).not.toContain('Escape');

    fireEvent.keyDown(trigger(), { key: 'ArrowUp' });
    expect(screen.queryByRole('listbox')).not.toBeNull();
    fireEvent.click(trigger());
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('closes when something else is pressed, and leaves the focus where the person put it', () => {
    render(
      <>
        <Harness />
        <button type="button">Elsewhere</button>
      </>,
    );
    open();
    const elsewhere = screen.getByRole('button', { name: 'Elsewhere' });
    act(() => {
      elsewhere.focus();
    });
    fireEvent.pointerDown(elsewhere);
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(elsewhere);
  });

  it('gives the focus back to the select when a lock closes the list the focus is in, and moves no focus when a lock arrives with the list closed', () => {
    const { rerender } = render(<Harness />);
    const box = open();
    expect(box.contains(document.activeElement)).toBe(true);
    rerender(<Harness select={{ disabledReason: 'The plugin is chosen.' }} />);
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger());

    // With the list closed, nobody had the focus, and a lock does not give it to the select.
    rerender(<Harness select={{}} />);
    act(() => {
      trigger().blur();
    });
    expect(document.activeElement).toBe(document.body);
    rerender(<Harness select={{ readOnly: true }} />);
    expect(document.activeElement).toBe(document.body);
  });

  it('is locked by a reason or by read-only: it does not open, by pointer or key, and the reason is its description', () => {
    const { rerender } = render(<Harness select={{ disabledReason: 'The plugin is chosen.' }} />);
    expect(trigger().getAttribute('aria-disabled')).toBe('true');
    expect(trigger().getAttribute('data-ov-tip')).toBe('The plugin is chosen.');
    expect(
      screen.getByRole('combobox', { name: 'Plugin', description: 'The plugin is chosen.' }),
    ).toBe(trigger());
    fireEvent.click(trigger());
    fireEvent.keyDown(trigger(), { key: 'ArrowDown' });
    expect(screen.queryByRole('listbox')).toBeNull();

    rerender(<Harness select={{ readOnly: true }} />);
    fireEvent.click(trigger());
    fireEvent.keyDown(trigger(), { key: 'ArrowUp' });
    expect(trigger().getAttribute('aria-disabled')).toBe('true');
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('is named and marked invalid by its field, and is a Tab stop of its own', () => {
    render(
      <Field label="Plugin" required message={{ kind: 'error', text: 'Choose a plugin.' }}>
        <RichSelect
          value=""
          options={OPTIONS}
          placeholder="Choose a plugin"
          onValueChange={() => undefined}
        />
      </Field>,
    );
    expect(trigger().getAttribute('aria-invalid')).toBe('true');
    expect(trigger().getAttribute('aria-required')).toBe('true');
    expect(trigger().getAttribute('aria-describedby')).not.toBeNull();
    // WebKit leaves a button out of the Tab order unless it names a tabindex, as the kit's Button does: the property of a button is 0 in jsdom whatever it says, so the attribute is what is read.
    expect(trigger().getAttribute('tabindex')).toBe('0');
    // Without a field it is named by its own label.
    render(<RichSelect label="Type" value="" options={OPTIONS} onValueChange={() => undefined} />);
    expect(screen.getByRole('combobox', { name: 'Type' })).toBeTruthy();
  });

  it('keeps its props closed, and draws no markup of an option: the words are text', () => {
    const withClass: RichSelectProps = {
      value: '',
      options: [],
      onValueChange: () => undefined,
      // @ts-expect-error props are closed: no className
      className: 'x',
    };
    const withStyle: RichSelectProps = {
      value: '',
      options: [],
      onValueChange: () => undefined,
      // @ts-expect-error props are closed: no style
      style: { color: 'red' },
    };
    expect([withClass, withStyle]).toHaveLength(2);
    render(<Harness options={[{ value: 'a', label: '<b>Bold</b>' }]} />);
    open();
    expect(rows()[0]?.querySelector('b')).toBeNull();
    expect(label(rows()[0])).toBe('<b>Bold</b>');
  });
});

describe('RichSelect typeahead', () => {
  const WORDS: readonly RichSelectOption[] = [
    { value: 'atlas', label: 'Atlas Deploy' },
    { value: 'borealis', label: 'Borealis Registry' },
    { value: 'cirrus', label: 'Cirrus Metrics', disabledReason: 'Not running.' },
    { value: 'delta', label: 'Delta Vault' },
    { value: 'delphi', label: 'Delphi Oracle' },
    { value: 'dune', label: 'Dune Mail' },
    { value: 'north-east', label: 'North East' },
    { value: 'north-west', label: 'North West' },
  ];
  /** What is typed is one text while the keys are less than half a second apart: the clock is the test's own. */
  const pause = () => {
    vi.advanceTimersByTime(600);
  };

  const typeOn = (target: HTMLElement, text: string) => {
    for (const key of text) {
      fireEvent.keyDown(target, { key });
    }
  };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('chooses, closed, the option that starts with what is typed, as a closed select does: it does not open, passes over what cannot be chosen, goes on with the same letter, and takes a capital for a letter', () => {
    const onValueChange = vi.fn();
    render(<Harness initial="atlas" options={WORDS} onValueChange={onValueChange} />);
    act(() => {
      trigger().focus();
    });
    const said = () => trigger().textContent;
    typeOn(trigger(), 'b');
    expect([said(), onValueChange.mock.calls.at(-1)]).toEqual(['Borealis Registry', ['borealis']]);
    expect(screen.queryByRole('listbox')).toBeNull();

    // Cirrus cannot be chosen now: nothing moves.
    pause();
    typeOn(trigger(), 'c');
    expect(said()).toBe('Borealis Registry');
    expect(onValueChange).toHaveBeenCalledTimes(1);

    // A letter goes to the first option after the chosen one that starts with it, and the same letter again to the next, all the way round.
    pause();
    typeOn(trigger(), 'd');
    expect(said()).toBe('Delta Vault');
    typeOn(trigger(), 'd');
    expect(said()).toBe('Delphi Oracle');
    typeOn(trigger(), 'd');
    expect(said()).toBe('Dune Mail');
    typeOn(trigger(), 'd');
    expect(said()).toBe('Delta Vault');

    // More letters keep to the words they spell, from the chosen option on; Shift only makes a capital.
    pause();
    typeOn(trigger(), 'delp');
    expect(said()).toBe('Delphi Oracle');
    pause();
    fireEvent.keyDown(trigger(), { key: 'N', shiftKey: true });
    expect(said()).toBe('North East');
    pause();
    fireEvent.keyDown(trigger(), { key: 'N', shiftKey: true });
    expect(said()).toBe('North West');

    // A Space that starts the typing is the button's own (it opens the list), and a key with Ctrl or Cmd is a command: neither is typing.
    pause();
    expect(fireEvent.keyDown(trigger(), { key: ' ' })).toBe(true);
    fireEvent.keyDown(trigger(), { key: 'b', ctrlKey: true });
    fireEvent.keyDown(trigger(), { key: 'b', metaKey: true });
    expect(said()).toBe('North West');
  });

  it('takes no typing when it is locked', () => {
    const onValueChange = vi.fn();
    render(
      <Harness
        initial="atlas"
        options={WORDS}
        select={{ disabledReason: 'The plugin is chosen.' }}
        onValueChange={onValueChange}
      />,
    );
    typeOn(trigger(), 'b');
    expect(onValueChange).not.toHaveBeenCalled();
    expect(trigger().textContent).toBe('Atlas Deploy');
  });

  it('ends what was typed when an arrow opens the list, so a Space after the list is closed again is the button’s own', () => {
    render(<Harness initial="atlas" options={WORDS} />);
    act(() => {
      trigger().focus();
    });
    typeOn(trigger(), 'b');
    fireEvent.keyDown(trigger(), { key: 'ArrowDown' });
    expect(screen.queryByRole('listbox')).not.toBeNull();
    fireEvent.keyDown(list(), { key: 'Escape' });
    expect(screen.queryByRole('listbox')).toBeNull();
    // Still within the half second: the words are over, and the Space is not a part of them.
    expect(fireEvent.keyDown(trigger(), { key: ' ' })).toBe(true);
  });

  it('moves, open, to the option that starts with what is typed and chooses nothing until Enter: the same letter goes on, a space goes on with the words, and what cannot be chosen is passed over', () => {
    const onValueChange = vi.fn();
    render(<Harness initial="atlas" options={WORDS} onValueChange={onValueChange} />);
    const box = open();
    expect(active()).toBe('Atlas Deploy');
    typeOn(box, 'd');
    expect(active()).toBe('Delta Vault');
    typeOn(box, 'd');
    expect(active()).toBe('Delphi Oracle');
    expect(onValueChange).not.toHaveBeenCalled();
    expect(trigger().textContent).toBe('Atlas Deploy');

    pause();
    typeOn(box, 'c');
    expect(active()).toBe('Delphi Oracle');

    // The space is a part of the words typed, not the key that chooses.
    pause();
    typeOn(box, 'north w');
    expect(active()).toBe('North West');
    expect(onValueChange).not.toHaveBeenCalled();
    expect(screen.queryByRole('listbox')).not.toBeNull();

    pause();
    fireEvent.keyDown(box, { key: 'B', shiftKey: true });
    expect(active()).toBe('Borealis Registry');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange).toHaveBeenLastCalledWith('borealis');
    expect(document.activeElement).toBe(trigger());
  });

  it('ends what was typed when a key moves the active row, so the Space after it chooses that row and does not go on with the words', () => {
    const onValueChange = vi.fn();
    render(<Harness initial="atlas" options={WORDS} onValueChange={onValueChange} />);
    // b, then End: the last row is active, and the Space within the half second chooses it.
    let box = open();
    typeOn(box, 'b');
    expect(active()).toBe('Borealis Registry');
    fireEvent.keyDown(box, { key: 'End' });
    expect(active()).toBe('North West');
    fireEvent.keyDown(box, { key: ' ' });
    expect(onValueChange).toHaveBeenLastCalledWith('north-west');

    // d, then Home: the first row.
    box = open();
    typeOn(box, 'd');
    expect(active()).toBe('Delta Vault');
    fireEvent.keyDown(box, { key: 'Home' });
    expect(active()).toBe('Atlas Deploy');
    fireEvent.keyDown(box, { key: ' ' });
    expect(onValueChange).toHaveBeenLastCalledWith('atlas');

    // n, then ArrowUp: the row above North East.
    box = open();
    typeOn(box, 'n');
    expect(active()).toBe('North East');
    fireEvent.keyDown(box, { key: 'ArrowUp' });
    expect(active()).toBe('Dune Mail');
    fireEvent.keyDown(box, { key: ' ' });
    expect(onValueChange).toHaveBeenLastCalledWith('dune');
  });
});

describe('the RichSelect stylesheet', () => {
  const rule = (selector: string) => declarationsOf(css, selector);

  it('dims the arrow of a select that is locked: the arrow is inside the select, so the rule reaches into it', () => {
    expect(rule(".trigger[aria-disabled='true'] .chevron")).toMatchObject({
      '--_arrow': 'var(--ov-icon-disabled)',
    });
  });
});

describe('RichSelect with a search', () => {
  const TARGETS: readonly RichSelectOption[] = [
    { value: 'a', label: 'orders-api', description: 'orders.example.test', meta: 'north' },
    { value: 'b', label: 'billing', description: 'billing.example.test', meta: 'south' },
    { value: 'c', label: 'old orders', meta: 'south', disabledReason: 'Deleted.' },
  ];
  const field = () => screen.getByRole<HTMLInputElement>('combobox', { name: 'Search targets' });
  const shown = () => rows().map(label);
  const setup = (initial = '') => {
    const onValueChange = vi.fn();
    render(
      <Harness
        initial={initial}
        options={TARGETS}
        select={{ search: 'Search targets' }}
        onValueChange={onValueChange}
      />,
    );
    fireEvent.click(trigger());
    return onValueChange;
  };

  it('gives the focus to a field that narrows the options by their label or their second line', () => {
    setup();
    expect(document.activeElement).toBe(field());
    fireEvent.change(field(), { target: { value: 'ORDERS' } });
    expect(shown()).toEqual(['orders-api', 'old orders']);
    fireEvent.change(field(), { target: { value: 'billing.example' } });
    expect(shown()).toEqual(['billing']);
    fireEvent.change(field(), { target: { value: 'nothing' } });
    expect(shown()).toEqual([]);
  });

  it('leaves every typed character to the field: a letter does not move the active row, and neither does a space inside the words choose', () => {
    const onValueChange = setup();
    expect(fireEvent.keyDown(field(), { key: 'b' })).toBe(true);
    fireEvent.change(field(), { target: { value: 'orders' } });
    expect(fireEvent.keyDown(field(), { key: ' ' })).toBe(true);
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it('leaves a Space to the field before anything is typed too, after an arrow moved the active row', () => {
    const onValueChange = setup();
    fireEvent.keyDown(field(), { key: 'ArrowDown' });
    expect(fireEvent.keyDown(field(), { key: ' ' })).toBe(true);
    expect(onValueChange).not.toHaveBeenCalled();
    expect(list()).toBeDefined();
  });

  it('takes an empty name for no search, and no words for no place at the end of a row', () => {
    render(
      <Harness
        options={[{ value: 'a', label: 'orders', meta: '' }]}
        initial="a"
        select={{ search: '' }}
      />,
    );
    expect(trigger().querySelector('[data-ov-part="meta"]')).toBeNull();
    fireEvent.click(trigger());
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(document.querySelector('input')).toBeNull();
    expect(rows()[0]?.hasAttribute('data-ov-counted')).toBe(false);
  });

  it('chooses the active row with Enter, closes, gives the focus back, and starts the next search empty', () => {
    const onValueChange = setup();
    fireEvent.change(field(), { target: { value: 'bill' } });
    fireEvent.keyDown(field(), { key: 'Enter' });
    expect(onValueChange.mock.calls).toEqual([['b']]);
    expect(document.activeElement).toBe(trigger());
    fireEvent.click(trigger());
    expect(field().value).toBe('');
    expect(shown()).toHaveLength(3);
  });

  it('does not choose an option that is unavailable, by Enter or by a press', () => {
    const onValueChange = setup();
    fireEvent.change(field(), { target: { value: 'old' } });
    fireEvent.keyDown(field(), { key: 'Enter' });
    fireEvent.click(rows()[0]!);
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it('closes on Escape and changes nothing', () => {
    const onValueChange = setup('a');
    fireEvent.change(field(), { target: { value: 'bill' } });
    fireEvent.keyDown(field(), { key: 'Escape' });
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger());
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it('says the few words of an option in its row and in the closed select', () => {
    setup('b');
    expect(trigger().querySelector('[data-ov-part="meta"]')?.textContent).toBe('south');
    expect(trigger().textContent).toBe('billing south');
    expect(rows()[0]?.querySelector('[data-ov-part="option-meta"]')?.textContent).toBe('north');
  });
});
