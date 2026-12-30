import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, HOST } from '../../core/panel';
import { installPopover, teardown } from '../../notices/testing';
import { staticTabs } from '../../testing';
import { PanelProvider } from '../context';
import { PaneSeatProvider, type PaneSeat } from '../panes/room';
import { BodyFrame, staticPanel, statusBarText } from '../testing';
import { createScreenReaderChoice } from './screenReader';
import { TerminalBody } from './TerminalBody';
import { createTerminalSessions } from './TerminalSessions';
import { fakeEngineLoader, fakeTerminalFeed } from './testing';
import { TERMINAL_TOOL } from './tool';

// The one row over a terminal: whose it is, and which of its tools stand in it.

const north = {
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: 'north', name: 'north', visual: 'connection:acme/north' },
};
const south = {
  plugin: { id: 'acme', name: 'Acme' },
  connection: { id: 'south', name: 'south', visual: 'connection:acme/south' },
};

let width = 0;
beforeEach(() => {
  width = 0;
  installPopover();
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => width,
  });
});

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth');
  teardown();
});

async function mount({
  local = false,
  seat = null,
}: { local?: boolean; seat?: PaneSeat | null } = {}) {
  const store = createPanelStore();
  store.registerTool(TERMINAL_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const sessions = createTerminalSessions(store);
  sessions.attach();
  const feed = fakeTerminalFeed({ state: 'running' });
  const id =
    sessions.open(
      { plugin: local ? HOST : 'acme', id: 'one', title: 'orders/app', open: () => feed },
      { focus: false },
    )?.id ?? '';
  const session = store.getSnapshot().sessions[id];
  const open = vi.fn();
  const tabs = staticTabs(
    [
      { title: 'North', icon: 'box', path: ['North'], context: north },
      { title: 'South', icon: 'box', path: ['South'], context: south },
    ],
    0,
  );
  render(
    <PanelProvider panel={staticPanel({ linkOf: () => ({ href: '#', open }) })}>
      <BodyFrame tabs={tabs}>
        <PaneSeatProvider value={seat}>
          <TerminalBody
            sessions={sessions}
            session={
              local
                ? session
                : {
                    ...session,
                    context: north,
                    route: { plugin: 'acme', contribution: 'unit', params: {} },
                  }
            }
            visible
            load={fakeEngineLoader().load}
            screenReader={createScreenReaderChoice()}
          />
        </PaneSeatProvider>
      </BodyFrame>
    </PanelProvider>,
  );
  await act(async () => {
    await Promise.resolve();
  });
  return { tabs, open };
}

const tools = () =>
  [...document.querySelectorAll('[data-terminal-tool]')].map((one) =>
    one.getAttribute('data-terminal-tool'),
  );

describe('the row of a terminal', () => {
  it('says whose terminal it is, and opens what it is of while the page is of another connection', async () => {
    const { tabs, open } = await mount();
    const row = document.querySelector('[data-shell-part="terminalRow"]');
    expect(row).toHaveTextContent('north');
    expect(row).toHaveTextContent('orders/app');
    expect(row).not.toHaveAttribute('data-tone');
    expect(screen.queryByRole('button', { name: 'Show north' })).toBeNull();
    act(() => {
      tabs.goto(2);
    });
    expect(row).toHaveAttribute('data-tone', 'warning');
    expect(row).toHaveTextContent('Page shows south');
    fireEvent.click(screen.getByRole('button', { name: 'Show north' }));
    expect(open).toHaveBeenCalledOnce();
  });

  it('says that a shell of this computer is one, whatever the page is of', async () => {
    const { tabs } = await mount({ local: true });
    const row = document.querySelector('[data-shell-part="terminalRow"]');
    expect(row).toHaveTextContent('This computer');
    act(() => {
      tabs.goto(2);
    });
    expect(row).not.toHaveAttribute('data-tone');
  });

  it('gives its tools to the menu where they have no room, and the menu has them all', async () => {
    // An engine that has no observer reads the row as it is drawn.
    vi.stubGlobal('ResizeObserver', undefined);
    // Everything in the row is 100 px wide and stands beside the one before it.
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: Element,
    ) {
      const at = [...(this.parentElement?.children ?? [])].indexOf(this) * 100;
      return new DOMRect(at, 0, this.matches('[role="toolbar"]') ? this.children.length * 40 : 100);
    });
    width = 390;
    await mount();
    expect(tools()).toEqual(['find', 'clear', 'more']);
    cleanup();
    width = 310;
    await mount();
    expect(tools()).toEqual(['more']);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    expect(screen.getAllByRole('menuitem').map((one) => one.textContent)).toEqual(
      expect.arrayContaining([expect.stringMatching(/^Copy/), 'Paste', 'Rename session…']),
    );
  });

  it('speaks in the status bar for the pane with the keyboard alone', async () => {
    await mount({ seat: { index: 0, count: 2, active: false } });
    expect(statusBarText()).toBe('');
    cleanup();
    await mount({ seat: { index: 0, count: 2, active: true } });
    expect(statusBarText()).toBe('Running');
  });
});
