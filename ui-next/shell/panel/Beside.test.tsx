import { act, fireEvent, render, screen } from '@testing-library/react';
import { MenuHost } from '@omniviewdev/kit';
import { afterEach, describe, expect, it } from 'vitest';
import type { Session } from '../core/panel';
import { teardown } from '../notices/testing';
import { StaticShell } from '../testing';
import { BesideButtons, useBesideEntry } from './Beside';
import { staticPanel, type StaticSession } from './testing';

// A log and a shell of one container: from the row of either the other is one press away, and beside it with Alt.

const at = (key: string) => ({
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: key, name: key, visual: `connection:acme/${key}` },
});
const session = (tool: string, title: string, key?: string): StaticSession => ({
  tool,
  title,
  state: 'running',
  ...(key === undefined ? {} : { context: at(key) }),
});

function Row({ session: one }: { readonly session: Session }) {
  const entry = useBesideEntry(one.id);
  return (
    <div>
      <textarea aria-label={`${one.tool} ${one.title}`} data-body-focus="" />
      <BesideButtons id={one.id} />
      <button type="button" disabled={entry?.reason !== undefined} onClick={entry?.run}>
        {`${entry?.label ?? ''}${entry?.reason === undefined ? '' : ` (${entry.reason})`}`}
      </button>
    </div>
  );
}

function mount(sessions: readonly StaticSession[]) {
  const panel = {
    ...staticPanel({
      tools: [
        { id: 'terminal', label: 'Terminal', icon: 'square-terminal', order: 10 },
        { id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 },
      ],
      open: true,
      sessions,
    }),
    renderBody: (one: Session) => <Row session={one} />,
  };
  render(
    <MenuHost>
      <StaticShell registration={{ plugin: { name: 'Acme' } }} panel={panel} />
    </MenuHost>,
  );
  const id = (tool: string, title: string) =>
    Object.values(panel.store.getSnapshot().sessions).find(
      (one) => one.tool === tool && one.title === title,
    )?.id ?? '';
  return { store: panel.store, id };
}

/** The bodies on screen, in the order they are drawn. */
const bodies = () => screen.getAllByRole('textbox').map((one) => one.getAttribute('aria-label'));
const chosenTool = () => screen.getByRole('tab', { name: 'Logs' }).getAttribute('aria-selected');

afterEach(teardown);

describe('the way between the log and the shell of a container', () => {
  const both = [
    session('terminal', 'orders', 'south'),
    session('terminal', 'orders', 'north'),
    session('logs', 'orders', 'north'),
  ];

  it('is a press, which goes to the one of the same connection', () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
    });
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }));
    expect(bodies()).toEqual(['terminal orders']);
    expect(screen.getByRole('tab', { name: 'orders · north' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Show its log' }));
    expect(bodies()).toEqual(['logs orders']);
  });

  it('is beside it with Alt: the log first, the strip that of the one that was asked', () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
    });
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }), { altKey: true });
    expect(bodies().sort()).toEqual(['logs orders', 'terminal orders']);
    expect(chosenTool()).toBe('true');
    expect(store.getSnapshot().pair).toMatchObject({ tools: ['logs', 'terminal'], active: 'logs' });
    expect(screen.queryByRole('button', { name: /^Show its/ })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Close this pane' }));
    expect(bodies()).toEqual(['logs orders']);
  });

  it('is off where the other has none of that container, and More actions brings the one the other shows', () => {
    const { store, id } = mount([session('terminal', 'zsh'), session('logs', 'orders', 'north')]);
    act(() => {
      store.activateSession(id('logs', 'orders'));
    });
    expect(screen.getByRole('button', { name: 'Show its shell' })).toHaveAccessibleDescription(
      /No shell of it is open/,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Show a shell beside' }));
    expect(bodies().sort()).toEqual(['logs orders', 'terminal zsh']);
    fireEvent.click(screen.getAllByRole('button', { name: 'Show alone' })[0]);
    expect(bodies()).toHaveLength(1);
  });

  it('says why there is nothing to bring', () => {
    const { store, id } = mount([session('logs', 'orders', 'north')]);
    act(() => {
      store.activateSession(id('logs', 'orders'));
    });
    expect(
      screen.getByRole('button', { name: 'Show a shell beside (No shell is open)' }),
    ).toBeDisabled();
  });

  it('leaves the one that stays with the keyboard when the other is closed by key', () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
      store.showBeside('logs', 'terminal');
      store.focusPane('terminal', 'terminal');
    });
    fireEvent.keyDown(screen.getByRole('textbox', { name: /^terminal/ }), {
      key: 'W',
      code: 'KeyW',
      ctrlKey: true,
      shiftKey: true,
    });
    expect(bodies()).toEqual(['logs orders']);
    expect(
      Object.values(store.getSnapshot().sessions).filter((one) => one.tool === 'terminal'),
    ).toHaveLength(1);
    expect(
      document.activeElement?.closest('[data-session-id]')?.getAttribute('data-session-id'),
    ).toBe(id('logs', 'orders'));
    expect(chosenTool()).toBe('true');
  });
});
