// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LayoutSwitch } from './LayoutSwitch';
import * as examples from './LayoutSwitch.examples';

afterEach(cleanup);

const LAYOUTS = [
  { value: 'cards', label: 'Cards', icon: 'layout-grid' },
  {
    value: 'workbench',
    label: 'Workbench',
    icon: 'panel-left',
    hint: 'A list beside the one that is open.',
  },
] as const;

function Held({ onChange }: { readonly onChange: (value: string) => void }) {
  const [value, setValue] = useState('cards');
  return (
    <LayoutSwitch
      page="Data sources"
      layouts={LAYOUTS}
      value={value}
      onValueChange={(next) => {
        setValue(next);
        onChange(next);
      }}
    />
  );
}

describe('LayoutSwitch', () => {
  it('is one Tab stop and changes the layout on an arrow, with the focus on the option it moved to', () => {
    const onChange = vi.fn();
    render(<Held onChange={onChange} />);
    const [cards, workbench] = screen.getAllByRole('radio') as [HTMLElement, HTMLElement];
    expect([cards.tabIndex, workbench.tabIndex]).toEqual([0, -1]);
    cards.focus();
    fireEvent.keyDown(cards, { key: 'ArrowRight' });
    expect(onChange).toHaveBeenLastCalledWith('workbench');
    expect(document.activeElement).toBe(workbench);
    expect([cards.tabIndex, workbench.tabIndex]).toEqual([-1, 0]);
    fireEvent.keyDown(workbench, { key: 'Home' });
    expect(onChange).toHaveBeenLastCalledWith('cards');
  });

  it('names its group after the page, and each option by its layout whether or not the word is drawn', () => {
    render(<Held onChange={() => undefined} />);
    expect(screen.getByRole('radiogroup', { name: 'Layout of Data sources' })).toBeTruthy();
    const cards = screen.getByRole('radio', { name: 'Cards' });
    // The name is the button's own, so hiding the drawn word (a narrow page) cannot take it away.
    expect(cards.getAttribute('aria-label')).toBe('Cards');
    expect(cards.querySelector('[data-ov-part="label"]')?.textContent).toBe('Cards');
    expect(cards.getAttribute('data-ov-tip')).toBe('Cards');
    expect(screen.getByRole('radio', { name: 'Workbench' }).getAttribute('data-ov-tip')).toBe(
      'Workbench. A list beside the one that is open.',
    );
  });

  it('has an example for the wide and the narrow page', () => {
    expect(Object.keys(examples).sort()).toEqual(['Narrow', 'Wide']);
  });
});
