import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MenuHost } from '@omniviewdev/kit';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../notices/testing';
import { StaticShell } from '../testing';
import { staticPanel, type StaticSession } from './testing';
import { EnvironmentsContext } from '../organization/environment';

// The sessions of a connection stand together, and what closes one of them leaves the keyboard where a person expects it.

const at = (key: string) => ({
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: key, name: key, visual: `connection:acme/${key}` },
});
const session = (
  title: string,
  key?: string,
  more: Partial<StaticSession> = {},
): StaticSession => ({
  tool: 'logs',
  title,
  state: 'running',
  ...(key === undefined ? {} : { context: at(key) }),
  ...more,
});

const production = { word: 'Production', production: true };

function mount(sessions: readonly StaticSession[]) {
  const panel = {
    ...staticPanel({
      tools: [{ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 }],
      open: true,
      sessions,
    }),
  };
  render(
    <EnvironmentsContext
      value={{
        of: (_plugin, key) => (key === 'south' ? production : undefined),
        follow: () => () => undefined,
      }}
    >
      <MenuHost>
        <StaticShell registration={{ plugin: { name: 'Acme' } }} panel={panel} />
      </MenuHost>
    </EnvironmentsContext>,
  );
  return { store: panel.store, user: userEvent.setup() };
}

const tab = (name: string) => screen.getByRole('tab', { name });
const strip = () =>
  within(screen.getByRole('tablist', { name: 'Logs sessions' }))
    .getAllByRole('tab')
    .map((one) => one.getAttribute('aria-label'));
const closeKey = (target: HTMLElement, repeat = false) => {
  fireEvent.keyDown(target, { key: 'W', code: 'KeyW', ctrlKey: true, shiftKey: true, repeat });
};

afterEach(teardown);

describe('sessions of several connections', () => {
  it('stand with those of their connection, which are marked off from the ones before', () => {
    mount([session('a', 'north'), session('b', 'south'), session('c', 'north'), session('here')]);
    expect(strip()).toEqual(['here', 'a · north', 'c · north', 'b · south']);
    expect(
      [...document.querySelectorAll('[data-shell-part="sessionTab"]')].map((one) =>
        one.hasAttribute('data-leads'),
      ),
    ).toEqual([false, true, false, true]);
  });

  it('move among those of their connection and not out of them', () => {
    mount([session('a', 'north'), session('b', 'south'), session('c', 'north')]);
    fireEvent.keyDown(tab('a · north'), { key: 'End', altKey: true, shiftKey: true });
    expect(strip()).toEqual(['c · north', 'a · north', 'b · south']);
  });

  it('can be closed together from the menu of one', () => {
    installPopover();
    mount([session('a', 'north'), session('b', 'south'), session('c', 'north')]);
    fireEvent.contextMenu(tab('a · north'), { button: 2 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Close all sessions in north' }));
    expect(strip()).toEqual(['b · south']);
  });
});

describe('the close key', () => {
  it('closes the tab that has the keyboard, also when another is shown, and the keyboard goes to the next', async () => {
    const { store } = mount([session('a'), session('b'), session('c')]);
    act(() => {
      tab('b').focus();
    });
    closeKey(tab('b'));
    expect(strip()).toEqual(['a', 'c']);
    expect(store.selectors.activeSession(store.getSnapshot(), 'logs')).toBe(
      Object.values(store.getSnapshot().sessions).find((one) => one.title === 'a')?.id,
    );
    await waitFor(() => {
      expect(tab('c')).toHaveFocus();
    });
  });

  it('closes one session however long it is held', () => {
    mount([session('a'), session('b'), session('c')]);
    act(() => {
      tab('a').focus();
    });
    closeKey(tab('a'));
    closeKey(
      document.body.contains(screen.queryByRole('tab', { name: 'b' })) ? tab('b') : document.body,
      true,
    );
    expect(strip()).toEqual(['b', 'c']);
  });

  it('leaves the keyboard on the tool when the last session goes', async () => {
    mount([session('a')]);
    act(() => {
      tab('a').focus();
    });
    closeKey(tab('a'));
    await waitFor(() => {
      expect(tab('Logs')).toHaveFocus();
    });
  });
});

describe('the list of all sessions', () => {
  it('says how many have no room, has each under its connection with the word of production, and closes the ended ones', async () => {
    installPopover();
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(150);
    vi.spyOn(HTMLElement.prototype, 'offsetLeft', 'get').mockImplementation(function left(
      this: HTMLElement,
    ) {
      return [...(this.parentElement?.children ?? [])].indexOf(this) * 154;
    });
    const { user } = mount([
      session('a', 'north'),
      session('b', 'south'),
      session('c', 'north', { state: 'ended' }),
    ]);
    await user.click(await screen.findByRole('button', { name: 'All Logs sessions, 2 more' }));
    const north = await screen.findByRole('list', { name: 'north' });
    const names = (list: HTMLElement) =>
      within(list)
        .getAllByRole('listitem')
        .map((one) => one.querySelector('[data-tab-row]')?.getAttribute('aria-label'));
    expect(names(north)).toEqual(['a · north', 'c · north, ended']);
    const south = screen.getByRole('list', { name: /^south\s*Production$/ });
    expect(names(south)).toEqual(['b · south']);
    expect(north.previousElementSibling).not.toHaveTextContent(/production/i);
    expect(south.previousElementSibling).toHaveTextContent(/^south\s*Production$/);
    await user.click(screen.getByRole('button', { name: 'Close 1 ended' }));
    expect(strip()).toEqual(['a · north', 'b · south']);
    await waitFor(() => {
      expect(document.activeElement).toHaveAttribute('role', 'tab');
    });
    expect(document.activeElement).toHaveAttribute('aria-selected', 'true');
  });

  it('has the sessions of a plugin that says no connection apart from those of this computer', async () => {
    installPopover();
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    const { user, store } = mount([session('here')]);
    act(() => {
      store.syncPlugins([{ id: 'github-actions', tools: [] }]);
      store.openSession({ tool: 'logs', plugin: 'github-actions', title: 'Watch run 812' });
      store.openSession({ tool: 'logs', plugin: 'host', title: 'here too', state: 'running' });
    });
    await user.click(await screen.findByRole('button', { name: /^All Logs sessions/ }));
    const rows = (name: string) =>
      within(screen.getByRole('list', { name }))
        .getAllByRole('listitem')
        .map((one) => one.querySelector('[data-tab-row]')?.getAttribute('aria-label'));
    expect(rows('This computer')).toEqual(['here', 'here too']);
    expect(rows('No connection')).toEqual([expect.stringContaining('Watch run 812')]);
  });
});
