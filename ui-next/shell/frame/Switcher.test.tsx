import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { guardHeldKeys } from '../heldKey';
import { Switcher } from './Switcher';
import type { PlacesSource, SeveralWay, ShellPlaces, SwitcherRow, SwitcherSection } from './types';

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

function mount(fill?: (one: SwitcherRow) => boolean, several?: SeveralWay) {
  let sections: readonly SwitcherSection[] = [
    { id: 'here', label: 'This one', rows: [row('eu')] },
    { id: 'back', label: 'Back to', rows: [row('us', { folder: 'Store', open: true })] },
    { id: 'app', label: 'More', rows: [row('lab'), row('labs-us', { detail: 'account 42' })] },
  ];
  let said: ShellPlaces = { units: [] };
  let here = '';
  const listeners = new Set<() => void>();
  const choose = vi.fn<PlacesSource['choose']>();
  const disconnect = vi.fn<() => void>();
  // One object for the life of the window, as the host has it.
  const places: PlacesSource = {
    getSnapshot: () => said,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    of: () => '',
    here: () => here,
    several,
    choose,
    switcher: () => sections,
    home: () => undefined,
    itemsOf: () => [],
  };
  const drawn = () => (
    <Switcher
      name="eu"
      acts={[{ label: 'Disconnect', icon: 'unplug', onSelect: disconnect }]}
      fill={fill}
      places={places}
    >
      eu
    </Switcher>
  );
  render(drawn());
  const tell = (change: () => void): void => {
    act(() => {
      change();
      said = { units: [] };
      for (const listener of listeners) {
        listener();
      }
    });
  };
  const say = (next: readonly SwitcherSection[]): void => {
    tell(() => {
      sections = next;
    });
  };
  const cell = screen.getByRole('button', { name: 'Switch from eu' });
  const marked = () => screen.getByRole('option', { selected: true }).getAttribute('aria-label');
  return {
    user: userEvent.setup(),
    goTo: (place: string) => {
      tell(() => {
        here = place;
      });
    },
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

  it('is a dialog with a name, and gives the focus back on Escape', async () => {
    const { user, cell } = mount();
    await user.click(cell);
    expect(screen.getByRole('dialog', { name: 'Connections' })).toBeVisible();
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

  it('does what can be done with the connection on screen by the keyboard too, and says it', async () => {
    const { user, choose, disconnect, cell } = mount();
    await user.click(cell);
    const act = screen.getByRole('button', { name: 'Disconnect' });
    await user.tab();
    expect(act).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(disconnect).toHaveBeenCalledOnce();
    expect(choose).not.toHaveBeenCalled();
  });

  it('keeps what the arrows mark in sight, the way to several too', async () => {
    const seen: string[] = [];
    vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function scrolled(
      this: Element,
    ) {
      seen.push(this.getAttribute('aria-label') ?? this.textContent);
    });
    const { user, cell } = mount(undefined, {
      label: () => 'Several',
      list: () => undefined,
      open: () => undefined,
      asked: () => () => undefined,
    });
    await user.click(cell);
    await user.keyboard('{ArrowDown}');
    expect(seen.at(-1)).toMatch(/^lab,/);
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(seen.at(-1)).toBe('Several');
  });

  it('does what can be done with the connection on screen', async () => {
    const { user, disconnect, cell } = mount();
    await user.click(cell);
    await user.click(
      within(screen.getByRole('group', { name: 'This one' })).getByRole('button', {
        name: 'Disconnect',
      }),
    );
    expect(disconnect).toHaveBeenCalledTimes(1);
  });
});

describe('the ticks of a list over several connections', () => {
  const ticks = async () => {
    const apply = vi.fn<(ids: readonly string[]) => void>();
    const rows = ['eu', 'us', 'qa'].map((name) => ({ ...row(name), down: false }));
    const mounted = mount(undefined, {
      label: () => 'Several',
      list: () => ({
        title: 'Clusters in this list',
        find: 'Find a cluster',
        empty: 'No cluster has this name.',
        sections: [{ id: 'one', label: 'Store', whole: true, rows }],
        ticked: ['eu'],
        most: 8,
        full: 'Full',
        button: () => ({ label: 'Show', off: undefined }),
        apply,
      }),
      open: () => undefined,
      asked: () => () => undefined,
    });
    const { user, cell } = mounted;
    const on = () =>
      screen
        .getAllByRole('option', { selected: true })
        .map((one) => one.getAttribute('aria-label')?.split(',')[0]);
    const open = async () => {
      await user.click(cell);
      const way = screen.queryByRole('option', { name: 'Several' });
      if (way !== null) {
        await user.click(way);
      }
    };
    await open();
    await user.click(screen.getByRole('option', { name: /^qa,/ }));
    expect(on()).toEqual(['eu', 'qa']);
    return { ...mounted, apply, on, open };
  };

  it('are there again after a press beside the list, and after one on what opened it', async () => {
    const { user, cell, on } = await ticks();
    await user.type(screen.getByRole('combobox'), 'us');
    await user.click(document.body);
    expect(screen.queryByRole('listbox')).toBeNull();
    await user.click(cell);
    expect(on()).toEqual(['eu', 'qa']);
    await user.click(cell);
    expect(screen.queryByRole('listbox')).toBeNull();
    await user.click(cell);
    expect(on()).toEqual(['eu', 'qa']);
  });

  it('are given up by Cancel, and by Escape once nothing is typed', async () => {
    const { user, on, open } = await ticks();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await open();
    expect(on()).toEqual(['eu']);
    await user.click(screen.getByRole('option', { name: /^qa,/ }));
    await user.type(screen.getByRole('combobox'), 'us{Escape}');
    expect(screen.getByRole('combobox')).toHaveValue('');
    expect(on()).toEqual(['eu', 'qa']);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('listbox')).toBeNull();
    await open();
    expect(on()).toEqual(['eu']);
  });

  it('are given up by an Enter that is held on Cancel, and nothing opens after them', async () => {
    const stop = guardHeldKeys(window);
    const { choose, cell } = await ticks();
    screen.getByRole('button', { name: 'Cancel' }).focus();
    for (const repeat of [false, true, true, true]) {
      const on = document.activeElement!;
      if (fireEvent.keyDown(on, { key: 'Enter', code: 'Enter', repeat })) {
        act(() => {
          (on as HTMLElement).click();
        });
      }
    }

    stop();
    expect(choose).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(cell).toHaveFocus();
  });

  it('are given up with the button, and when another page comes while the list is away', async () => {
    const { user, apply, on, open, goTo } = await ticks();
    await user.click(screen.getByRole('button', { name: 'Show' }));
    expect(apply).toHaveBeenCalledExactlyOnceWith(['eu', 'qa']);
    await open();
    expect(on()).toEqual(['eu']);
    await user.click(screen.getByRole('option', { name: /^qa,/ }));
    await user.click(document.body);
    goTo('another');
    goTo('');
    await open();
    expect(on()).toEqual(['eu']);
  });

  it('do not bring the ticking list back where nobody ticked anything', async () => {
    const { user, cell, open } = await ticks();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await open();
    await user.click(document.body);
    await user.click(cell);
    expect(screen.getByRole('option', { name: 'Several' })).toBeVisible();
  });

  it('come at their key on the page of now, in a window that began on another', async () => {
    let show: () => void = () => undefined;
    let ticked = ['eu'];
    const { user, goTo } = mount(undefined, {
      label: () => 'Several',
      list: () => ({
        title: 'Clusters in this list',
        find: 'Find a cluster',
        empty: 'No cluster has this name.',
        sections: [
          {
            id: 'one',
            label: 'Store',
            whole: true,
            rows: ['eu', 'us'].map((name) => ({ ...row(name), down: false })),
          },
        ],
        ticked,
        most: 8,
        full: 'Full',
        button: () => ({ label: 'Show', off: undefined }),
        apply: () => undefined,
      }),
      open: () => undefined,
      asked: (next) => {
        show = next;
        return () => undefined;
      },
    });
    goTo('cluster');
    act(() => {
      show();
    });
    await user.click(screen.getByRole('option', { name: /^us,/ }));
    await user.click(document.body);
    // Another list of the same place, with ticks of its own.
    ticked = ['us'];
    act(() => {
      show();
    });
    expect(screen.getAllByRole('option', { selected: true })).toHaveLength(1);
    expect(screen.getByRole('option', { selected: true })).toHaveAccessibleName(/^us,/);
  });
});

// What the window does for all that is in it.
describe('the switcher, by an Enter that is held', () => {
  beforeEach(() => guardHeldKeys(window));
  /** The key goes to what has the focus, and presses a button as an engine does. */
  const enter = (init: KeyboardEventInit = {}) => {
    const on = document.activeElement!;
    if (fireEvent.keyDown(on, { key: 'Enter', ...init }) && on instanceof HTMLButtonElement) {
      act(() => {
        on.click();
      });
    }
  };

  it('opens on the press and chooses nothing on the repeats, and goes back on a second press', () => {
    const { cell, choose } = mount();
    cell.focus();
    enter();
    enter({ repeat: true });
    enter({ repeat: true });
    expect(choose).not.toHaveBeenCalled();
    expect(screen.getByRole('combobox')).toHaveFocus();
    fireEvent.keyUp(document.activeElement!, { key: 'Enter' });
    enter();
    expect(choose.mock.calls).toEqual([['us', false]]);
  });

  it('does what a button of the list says, once, and opens nothing after it', () => {
    const { cell, choose, disconnect } = mount();
    cell.focus();
    enter();
    screen.getByRole('button', { name: 'Disconnect' }).focus();
    enter();
    enter({ repeat: true });
    enter({ repeat: true });
    expect(disconnect).toHaveBeenCalledTimes(1);
    expect(choose).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('goes nowhere with the Enter that takes the word of an input method', () => {
    const { cell, choose } = mount();
    cell.focus();
    enter();
    enter({ keyCode: 229 });
    expect(choose).not.toHaveBeenCalled();
  });
});
