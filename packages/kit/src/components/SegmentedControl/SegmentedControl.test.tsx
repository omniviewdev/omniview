import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Field } from '../Field';
import { SegmentedControl, type SegmentedOption } from './SegmentedControl';

type View = 'table' | 'cards' | 'list';
const options: ReadonlyArray<SegmentedOption<View>> = [
  { value: 'table', label: 'Table' },
  { value: 'cards', label: 'Cards' },
  { value: 'list', label: 'List', disabledReason: 'Not in this build.' },
];

function Harness({ onChange }: { readonly onChange?: (value: View) => void }) {
  const [value, setValue] = useState<View>('table');
  return (
    <SegmentedControl
      label="View as"
      options={options}
      value={value}
      onValueChange={(next) => {
        onChange?.(next);
        setValue(next);
      }}
    />
  );
}

describe('SegmentedControl', () => {
  it('is a named radiogroup of radios that say which one is chosen, with one Tab stop', () => {
    render(<Harness />);
    expect(screen.getByRole('radiogroup', { name: 'View as' })).toBeTruthy();
    expect(screen.getAllByRole('radio').map((radio) => radio.getAttribute('aria-checked'))).toEqual(
      ['true', 'false', 'false'],
    );
    expect(screen.getAllByRole('radio').map((radio) => radio.tabIndex)).toEqual([0, -1, -1]);
  });

  it('counts what an option stands for, in its name too, and keeps the room of a count that is zero', () => {
    render(
      <SegmentedControl
        label="State"
        value="a"
        onValueChange={vi.fn()}
        options={[
          { value: 'a', label: 'All' },
          { value: 'b', label: 'Failed', count: 0 },
          { value: 'c', label: 'Running', count: 1200 },
        ]}
      />,
    );
    const [all, failed, running] = screen.getAllByRole('radio');
    expect(all?.querySelector('span')).toBeNull();
    expect(failed?.querySelector('span')?.textContent).toBe('');
    expect(screen.getByRole('radio', { name: 'Failed' })).toBe(failed);
    expect(screen.getByRole('radio', { name: 'Running 1,200' })).toBe(running);
    expect(running?.textContent).toBe('Running99+');
  });

  it('inherits a Field’s name, description, error and lock without replacing the radio names', () => {
    const change = vi.fn();
    render(
      <Field
        label="Density"
        help="Row spacing."
        message={{ kind: 'error', text: 'Save failed.' }}
        disabledReason="Locked."
      >
        <Harness onChange={change} />
      </Field>,
    );
    const group = screen.getByRole('radiogroup', { name: 'Density' });
    expect(group.getAttribute('aria-invalid')).toBe('true');
    const description = group
      .getAttribute('aria-describedby')!
      .split(' ')
      .map((id) => document.getElementById(id)?.textContent)
      .join(' ');
    expect(description).toMatch(/Row spacing\..*Save failed\..*Locked\./);
    const selected = screen.getByRole('radio', { name: 'Table' });
    expect(selected.tabIndex).toBe(0);
    expect(selected.getAttribute('aria-disabled')).toBe('true');
    fireEvent.keyDown(selected, { key: 'End' });
    fireEvent.click(screen.getByRole('radio', { name: 'Cards' }));
    expect(change).not.toHaveBeenCalled();
  });

  it('moves and chooses with the arrows, Home and End, and skips an option that is unavailable', () => {
    const onChange = vi.fn();
    render(<Harness onChange={onChange} />);
    const [table, cards] = screen.getAllByRole('radio') as [HTMLElement, HTMLElement, HTMLElement];
    table.focus();
    fireEvent.keyDown(table, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(cards);
    expect(onChange).toHaveBeenLastCalledWith('cards');
    expect(cards.getAttribute('aria-checked')).toBe('true');
    expect(cards.tabIndex).toBe(0);
    // End goes to the last option that can be chosen, and the arrow past it wraps to the first
    fireEvent.keyDown(cards, { key: 'End' });
    expect(document.activeElement).toBe(cards);
    fireEvent.keyDown(cards, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(table);
    expect(onChange).toHaveBeenLastCalledWith('table');
    fireEvent.keyDown(table, { key: 'Home' });
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  it('chooses an option by a click, and does nothing for one that is unavailable', () => {
    const onChange = vi.fn();
    render(<Harness onChange={onChange} />);
    const list = screen.getByRole('radio', { name: 'List' });
    expect(list.getAttribute('aria-disabled')).toBe('true');
    expect(list.getAttribute('data-ov-tip')).toBe('Not in this build.');
    expect(list.hasAttribute('disabled')).toBe(false);
    fireEvent.click(list);
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('radio', { name: 'Cards' }));
    expect(onChange).toHaveBeenCalledWith('cards');
  });

  it('names an icon-only option by its tip', () => {
    render(
      <SegmentedControl
        label="View as"
        options={[
          { value: 'table', icon: 'table', tip: 'Table' },
          { value: 'cards', icon: 'layout-grid', tip: 'Cards' },
        ]}
        value="table"
        onValueChange={() => undefined}
      />,
    );
    expect(screen.getByRole('radio', { name: 'Cards' })).toBeTruthy();
  });

  it('is unavailable as a whole for a reason: nothing is chosen, and the group says why', () => {
    const chosen = vi.fn();
    render(
      <SegmentedControl
        label="Shows"
        options={[
          { value: 'a', label: 'A' },
          { value: 'b', label: 'B' },
        ]}
        value="a"
        onValueChange={chosen}
        disabledReason="Saving"
      />,
    );
    fireEvent.click(screen.getByRole('radio', { name: 'B' }));
    expect(chosen).not.toHaveBeenCalled();
    expect(screen.getByRole('radio', { name: 'B' }).getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(screen.getByRole('radiogroup').getAttribute('aria-describedby') ?? '')
        ?.textContent,
    ).toBe('Saving');
  });
});
