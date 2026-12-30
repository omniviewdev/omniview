import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MenuHost } from '@omniviewdev/kit';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Session, PanelStore } from '../core/panel';
import { installPopover, teardown } from '../notices/testing';
import { StaticShell } from '../testing';
import { BesideButtons, useBesideEntry } from './Beside';
import type { ReactElement } from 'react';
import { GoneSession } from './SessionRow';
import { focusAfterClose } from './afterClose';
import { ClosePrompt } from './terminal/ClosePrompt';
import { createCloseGuard } from './terminal/closeGuard';
import { closeQuestionOf } from './terminal/state';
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
  ...(key === undefined
    ? {}
    : { context: at(key), subject: { visual: `res:${key}/${title.split('/')[0]}` } }),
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

function mount(
  sessions: readonly StaticSession[],
  body = (one: Session): ReactElement => <Row session={one} />,
) {
  const panel = {
    ...staticPanel({
      tools: [
        { id: 'terminal', label: 'Terminal', icon: 'square-terminal', order: 10 },
        { id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 },
      ],
      open: true,
      sessions,
    }),
    renderBody: body,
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

afterEach(() => {
  vi.restoreAllMocks();
  teardown();
});

describe('the way between the log and the shell of a container', () => {
  /** The keyboard is on the tab of the one session of `tool`, and in nothing that runs. */
  const onTab = async (store: PanelStore, tool: string) => {
    await waitFor(() => {
      expect(document.activeElement?.getAttribute('data-tab-id')).toBe(
        store.selectors.activeSession(store.getSnapshot(), tool),
      );
    });
    expect(document.activeElement).toHaveAttribute('role', 'tab');
  };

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

  it('leaves the one that stays with the keyboard when the other is closed by key', async () => {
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
    await onTab(store, 'logs');
  });

  // What a plugin that has things of several parts gave the panel: the log is of the whole thing and names its connection as its scope, the shell is of one part and has none.
  const THING = 'storefront-84c9778bb4-2zdgh';
  const address = (area: string) =>
    `res:["omniview.address.v1","acme","local:e75f39e3-6e54-4a2e-ae15-3b81ae060382","acme:/instances",[["area","${area}"]],"${THING}"]`;
  const recorded = (tool: string, title: string, scope: string, area = 'demo') => ({
    tool,
    title,
    scope,
    state: 'running' as const,
    subject: { visual: address(area), type: 'type:acme/acme:/instances', fallback: 'box' },
    context: {
      plugin: { id: 'acme', name: 'Acme' },
      connection: { id: 'north-ef3ea97c99', name: 'north', visual: 'conn:acme/north-ef3ea97c99' },
      resource: { kind: 'Instance', name: title },
    },
  });

  it('finds the shell of a thing from its log and back, as the plugin says them', () => {
    const { store, id } = mount([
      recorded('terminal', `${THING}/app`, '', 'other'),
      recorded('terminal', `${THING}/app`, ''),
      recorded('logs', THING, 'north'),
    ]);
    const mine = store.getSnapshot().order[1];
    act(() => {
      store.activateSession(id('logs', THING));
    });
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }));
    expect(store.selectors.activeSession(store.getSnapshot(), 'terminal')).toBe(mine);
    fireEvent.click(screen.getByRole('button', { name: 'Show its log' }));
    expect(bodies()).toEqual([`logs ${THING}`]);
  });

  it('takes the log of one part to the shell of that one, and to none of another', () => {
    const { store, id } = mount([
      recorded('terminal', `${THING}/sidecar`, ''),
      recorded('logs', `${THING}/app`, 'north'),
    ]);
    act(() => {
      store.activateSession(id('logs', `${THING}/app`));
    });
    expect(screen.getByRole('button', { name: 'Show its shell' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  const close = (target: Element, repeat = false) => {
    fireEvent.keyDown(target, { key: 'W', code: 'KeyW', ctrlKey: true, shiftKey: true, repeat });
  };
  const shells = (store: ReturnType<typeof mount>['store']) =>
    Object.values(store.getSnapshot().sessions).filter((one) => one.tool === 'terminal').length;

  it('puts the keyboard on the tab of the shell that stays when the log is closed by key, and the same key closes no shell until the person does something else', async () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
      store.showBeside('logs', 'terminal');
    });
    close(screen.getByRole('textbox', { name: /^logs/ }));
    const stays = screen.getByRole('textbox', { name: /^terminal/ });
    await onTab(store, 'terminal');
    close(document.activeElement ?? stays);
    close(document.activeElement ?? stays, true);
    expect(shells(store)).toBe(2);
    fireEvent.keyDown(stays, { key: 'l', code: 'KeyL' });
    close(document.activeElement ?? stays);
    expect(shells(store)).toBe(1);
  });

  it('keeps the keyboard in the panel when the tab of the pair is closed with Delete, and with Alt on the button', async () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
    });
    const way = screen.getByRole('button', { name: 'Show its shell' });
    way.focus();
    fireEvent.click(way, { altKey: true });
    expect(document.activeElement?.closest('[data-session-id]')).not.toBeNull();
    const tab = screen.getByRole('tab', { name: 'orders · north' });
    tab.focus();
    fireEvent.keyDown(tab, { key: 'Delete' });
    expect(store.getSnapshot().pair).toBeNull();
    await onTab(store, 'terminal');
  });

  it('is off, with the reason, while the terminal is split', () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('terminal', 'orders'));
      store.splitPane('terminal', { plugin: 'host', title: 'beside' }, { extent: 1400 });
      store.activateSession(id('logs', 'orders'));
    });
    expect(
      screen.getByRole('button', { name: 'Show a shell beside (The terminal is split)' }),
    ).toBeDisabled();
    const before = store.getSnapshot().panes;
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }), { altKey: true });
    expect(store.getSnapshot().panes).toEqual(before);
  });

  it('goes to the exact container and never by the name a person gave: a renamed shell of another one is not it', () => {
    const { store, id } = mount([
      recorded('terminal', `${THING}/sidecar`, ''),
      recorded('terminal', `${THING}/app`, ''),
      recorded('logs', `${THING}/app`, 'north'),
    ]);
    const [sidecar, app] = store.getSnapshot().order;
    act(() => {
      store.renameSession(sidecar, 'mine');
      store.activateSession(id('logs', `${THING}/app`));
    });
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }));
    expect(store.selectors.activeSession(store.getSnapshot(), 'terminal')).toBe(app);
    act(() => {
      store.renameSession(app, 'yours');
      store.activateSession(id('logs', `${THING}/app`));
    });
    fireEvent.click(screen.getByRole('button', { name: 'Show its shell' }));
    expect(store.selectors.activeSession(store.getSnapshot(), 'terminal')).toBe(app);
  });

  it('says that there are several instead of opening one of them', () => {
    const { store, id } = mount([
      recorded('terminal', `${THING}/sidecar`, ''),
      recorded('terminal', `${THING}/app`, ''),
      recorded('logs', THING, 'north'),
    ]);
    act(() => {
      store.activateSession(id('logs', THING));
    });
    const way = screen.getByRole('button', { name: 'Show its shell' });
    expect(way).toHaveAccessibleDescription(/Several shells of it are open/);
    fireEvent.click(way);
    expect(bodies()).toEqual([`logs ${THING}`]);
  });

  it('says that the container of a renamed log is not known', () => {
    const { store, id } = mount([
      recorded('terminal', `${THING}/app`, ''),
      recorded('logs', `${THING}/app`, 'north'),
    ]);
    act(() => {
      const log = id('logs', `${THING}/app`);
      store.renameSession(log, 'mine');
      store.activateSession(log);
    });
    expect(screen.getByRole('button', { name: 'Show its shell' })).toHaveAccessibleDescription(
      /renamed/,
    );
  });

  it.each(['w', 'Meta'])('closes again by key once the key was released (%s)', (key) => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
      store.showBeside('logs', 'terminal');
    });
    close(screen.getByRole('textbox', { name: /^logs/ }));
    const stays = screen.getByRole('textbox', { name: /^terminal/ });
    close(stays, true);
    close(stays);
    expect(shells(store)).toBe(2);
    fireEvent.keyUp(stays, { key });
    close(stays);
    expect(shells(store)).toBe(1);
  });

  it('closes by key at once after a close with the mouse', async () => {
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
      store.showBeside('logs', 'terminal');
    });
    screen.getByRole('textbox', { name: /^logs/ }).focus();
    const pressed = document.querySelector(
      '[data-shell-part="sessionTabs"] [aria-selected="true"]',
    )?.parentElement;
    fireEvent.click(pressed!.querySelector('[data-shell-part="sessionClose"]')!);
    await onTab(store, 'terminal');
    const before = shells(store);
    close(document.activeElement!);
    expect(shells(store)).toBe(before - 1);
  });

  it('closes by key at once after Close session in the menu of the tab', async () => {
    installPopover();
    const { store, id } = mount(both);
    act(() => {
      store.activateSession(id('logs', 'orders'));
      store.showBeside('logs', 'terminal');
    });
    screen.getByRole('textbox', { name: /^logs/ }).focus();
    fireEvent.contextMenu(
      document.querySelector('[data-shell-part="sessionTabs"] [aria-selected="true"]')!,
      { button: 2 },
    );
    fireEvent.click(screen.getByRole('menuitem', { name: 'Close session' }));
    await onTab(store, 'terminal');
    const before = shells(store);
    close(document.activeElement!);
    expect(shells(store)).toBe(before - 1);
  });

  it('keeps the keyboard in the panel after a yes to the question of a busy shell', async () => {
    const panel = {
      ...staticPanel({
        tools: [
          { id: 'terminal', label: 'Terminal', icon: 'square-terminal', order: 10 },
          { id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 },
        ],
        open: true,
        sessions: both,
      }),
      renderBody: (one: Session) => <Row session={one} />,
    };
    const guard = createCloseGuard({
      questionOf: () => closeQuestionOf({ state: 'running' }),
      whereOf: () => undefined,
      nameOf: () => 'orders',
      closedLater: (result) => {
        if (result.status === 'done') {
          focusAfterClose(panel.store, 'terminal', result.active);
        }
      },
    });
    // jsdom has the element and not its modal.
    HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
      this.open = true;
    };
    HTMLDialogElement.prototype.close ??= function shut(this: HTMLDialogElement) {
      this.open = false;
    };
    const store = guard.guard(panel.store);
    render(
      <>
        <StaticShell registration={{ plugin: { name: 'Acme' } }} panel={{ ...panel, store }} />
        <ClosePrompt guard={guard} />
      </>,
    );
    const log = Object.values(store.getSnapshot().sessions).find((one) => one.tool === 'logs');
    act(() => {
      store.activateSession(log?.id ?? '');
      store.showBeside('logs', 'terminal');
    });
    const shell = screen.getByRole('textbox', { name: /^terminal/ });
    act(() => {
      shell.focus();
    });
    close(shell);
    fireEvent.click(await screen.findByRole('button', { name: /^Terminate/ }));
    await onTab(store, 'logs');
  });

  it('keeps whose they are and the way out of the pair when a log and a shell of the last run have nothing to show', () => {
    const { store } = mount(both, (session) => (
      <GoneSession session={session} icon="square-terminal" title="Gone" hint="Of the last run" />
    ));
    act(() => {
      store.activateSession(Object.values(store.getSnapshot().sessions)[0].id);
      store.showBeside('logs', 'terminal');
    });
    expect(document.querySelectorAll('[data-shell-part="goneRow"]')).toHaveLength(2);
    expect(
      [...document.querySelectorAll('[data-shell-part="goneRow"] b')].map((one) => one.textContent),
    ).toEqual(['north', 'south']);
    fireEvent.click(screen.getByRole('button', { name: 'Close this pane' }));
    expect(store.getSnapshot().pair).toBeNull();
  });
});
