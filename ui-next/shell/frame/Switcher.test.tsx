import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Switcher } from './Switcher';
import type { PlacesSource, ShellPlaces, SwitcherRow, SwitcherSection } from './types';

// jsdom hides a `[popover]` that no rule shows, and what is hidden takes no focus: the setup's stand-in marks one that is shown.
beforeEach(() => {
  const shown = document.createElement('style');
  shown.textContent = '[data-test-popover-open] { display: block !important; }';
  document.head.append(shown);
  return () => {
    shown.remove();
  };
});
afterEach(cleanup);

const row = (name: string, over: Partial<SwitcherRow> = {}): SwitcherRow => ({
  id: name,
  key: name,
  name,
  identity: { visual: `conn:cloud/${name}`, name },
  app: 'Cloud',
  state: { role: 'healthy', word: 'Connected' },
  open: false,
  ...over,
});

function mount(fill?: (one: SwitcherRow) => boolean) {
  let sections: readonly SwitcherSection[] = [
    { id: 'here', label: 'This one', rows: [row('eu')] },
    { id: 'back', label: 'Back to', rows: [row('us', { folder: 'Store', open: true })] },
    { id: 'app', label: 'More', rows: [row('lab'), row('labs-us', { detail: 'account 42' })] },
  ];
  let said: ShellPlaces = { units: [] };
  const listeners = new Set<() => void>();
  const choose = vi.fn<PlacesSource['choose']>();
  const disconnect = vi.fn<() => void>();
  render(
    <Switcher
      name="eu"
      acts={[{ label: 'Disconnect', icon: 'unplug', onSelect: disconnect }]}
      fill={fill}
      places={{
        getSnapshot: () => said,
        subscribe: (listener) => {
          listeners.add(listener);
          return () => listeners.delete(listener);
        },
        of: () => '',
        here: () => '',
        choose,
        switcher: () => sections,
        home: () => undefined,
        itemsOf: () => [],
      }}
    >
      eu
    </Switcher>,
  );
  const say = (next: readonly SwitcherSection[]): void => {
    act(() => {
      sections = next;
      said = { units: [] };
      for (const listener of listeners) {
        listener();
      }
    });
  };
  const cell = screen.getByRole('button', { name: 'Switch from eu' });
  const marked = () => screen.getByRole('option', { selected: true }).getAttribute('aria-label');
  return {
    user: userEvent.setup(),
    choose,
    disconnect,
    say,
    cell,
    marked,
    sections: () => sections,
  };
}

describe('the switcher', () => {
  it('takes what is typed from the press on, and goes to the first that it finds', async () => {
    const { user, choose, cell } = mount();
    await user.click(cell);
    await user.keyboard('store{Enter}');
    expect(choose.mock.calls).toEqual([['us', false]]);
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('starts at the place before, and opens it in a tab of its own on Command or Control Enter', async () => {
    const { user, choose, cell, marked } = mount();
    await user.click(cell);
    expect(marked()).toBe('us, Store, Cloud, Connected, shows its tab');
    await user.keyboard('{ArrowDown}{ArrowDown}{Control>}{Enter}{/Control}');
    expect(choose.mock.calls).toEqual([['labs-us', true]]);
  });

  it('stays on its connection when the list changes, and goes nowhere once that is gone', async () => {
    const { user, choose, cell, marked, say, sections } = mount();
    await user.click(cell);
    await user.keyboard('{ArrowDown}');
    expect(marked()).toMatch(/^lab,/);
    say([{ id: 'new', label: 'New', rows: [row('new')] }, ...sections()]);
    expect(marked()).toMatch(/^lab,/);
    say([]);
    await user.keyboard('{Enter}');
    expect(choose).not.toHaveBeenCalled();
    expect(screen.getByText('No connections')).toBeVisible();
  });

  it('gives the focus back on Escape', async () => {
    const { user, cell } = mount();
    await user.click(cell);
    expect(screen.getByRole('combobox')).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(cell).toHaveFocus();
  });

  it('closes on a press anywhere else, which does there what it does, and stays open for one in it', async () => {
    const pressed = vi.fn();
    const { user, cell } = mount();
    const other = document.createElement('button');
    other.textContent = 'Other';
    other.addEventListener('click', pressed);
    document.body.append(other);
    await user.click(cell);
    await user.click(screen.getByRole('combobox'));
    expect(screen.getByRole('listbox')).toBeInTheDocument();
    await user.click(other);
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(pressed).toHaveBeenCalledOnce();
    await user.click(cell);
    await user.pointer({ target: document.body, keys: '[MouseLeft>]' });
    // The release may never come: the system has the rest of a press that moves the window.
    expect(screen.queryByRole('listbox')).toBeNull();
    other.remove();
  });

  it('closes when the window loses the focus, and on a second press of its cell', async () => {
    const { user, cell } = mount();
    await user.click(cell);
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    await waitFor(() => {
      expect(screen.queryByRole('listbox')).toBeNull();
    });
    await user.click(cell);
    await user.click(cell);
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('fills a page that waits for a connection, and only that', async () => {
    const fill = vi.fn((one: SwitcherRow) => one.key === 'lab');
    const { user, choose, cell } = mount(fill);
    await user.click(cell);
    await user.click(screen.getByRole('option', { name: /^lab,/ }));
    expect(choose).not.toHaveBeenCalled();
    await user.click(cell);
    await user.click(screen.getByRole('option', { name: /^us,/ }));
    expect(choose.mock.calls).toEqual([['us', false]]);
  });

  it('does what can be done with the connection on screen', async () => {
    const { user, disconnect, cell } = mount();
    await user.click(cell);
    await user.click(
      within(screen.getByRole('group', { name: 'This one' })).getByRole('button', {
        name: 'Disconnect',
        hidden: true,
      }),
    );
    expect(disconnect).toHaveBeenCalledTimes(1);
  });
});
