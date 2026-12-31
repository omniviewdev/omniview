import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, PANEL_HOST, type TerminalsOptions } from '../../shell';
import { manualClock } from '../../shell/core/fields/testing';
import {
  fakeEngineLoader,
  fakeTerminalFeed,
  type FakeEngineLoader,
} from '../../shell/panel/terminal/testing';
import { createSettingsSession } from '../../shell/settings/model/session';
import { fakeHost } from '../../shell/settings/model/testing';
import type * as settingsRuntime from '../../shell/settings/runtime';
import { TextSizeFailures } from '../../textSizeFailures';
import { acme, startedOn } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';
import type { WindowService } from './window/windows';

// The native menu (`backend/menus`) reaches the window it was chosen in, and no other, as the event `menu/command` with the id of a host command: the page runs it as the palette runs a chosen row, with the palette
// closed, and says why when it cannot. A browser tab has no window service, so it listens to nothing.

const EVENT = 'menu/command';
const entries: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

const nativeList = vi.hoisted(() => vi.fn());
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetActions: nativeList,
}));
vi.mock('../../shell/settings/runtime', async (original) => ({
  ...(await original<typeof settingsRuntime>()),
  createSession: () =>
    createSettingsSession({ client: fakeHost().client, scheduler: manualClock().scheduler }),
}));

// Warm the lazy Settings module so opening the real sheet does not race its first transform.
beforeAll(async () => {
  await import('../../shell/settings/surface');
}, 60_000);

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (what a modal does in a real engine is the shell's probes').
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

beforeEach(() => {
  // The menu bar holds the keyboard while an item is chosen in it, so the page says it has no focus.
  vi.spyOn(document, 'hasFocus').mockReturnValue(false);
  nativeList.mockReset().mockResolvedValue([]);
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** The host's window service as far as the tree reads it: it keeps the listeners by event name, and tells the test which are listening. */
function service() {
  const listeners = new Map<string, Set<(data: unknown) => void>>();
  const emitted = vi.fn<WindowService['emit']>(async () => undefined);
  const on = vi.fn<WindowService['on']>((event, listener) => {
    const set = listeners.get(event) ?? new Set();
    set.add(listener);
    listeners.set(event, set);
    return () => {
      set.delete(listener);
    };
  });
  const windows = {
    name: async () => 'main',
    viewport: async () => undefined,
    unsaved: async () => undefined,
    confirmDiscard: async () => false,
    list: async () => [],
    on,
    emit: emitted,
  } as unknown as WindowService;
  return {
    windows,
    on,
    emitted,
    listening: () => listeners.get(EVENT)?.size ?? 0,
    emit: (data: unknown) => {
      act(() => {
        for (const listener of listeners.get(EVENT) ?? []) {
          listener(data);
        }
      });
    },
  };
}

function mount(
  windows?: WindowService,
  options: Pick<PluginHostProps, 'openSettingsWindow' | 'session'> = {},
) {
  const loader: FakeEngineLoader = fakeEngineLoader();
  const terminals: TerminalsOptions = {
    load: loader.load,
    target: () => ({
      plugin: PANEL_HOST,
      id: 'fake',
      title: 'Terminal',
      open: () => fakeTerminalFeed(),
    }),
  };
  const panel = createPanelStore();
  const view = render(
    <QueryClientProvider client={new QueryClient()}>
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
        panel={panel}
        terminals={terminals}
        windows={windows}
        {...options}
      />
    </QueryClientProvider>,
  );
  return { ...view, loader, panel };
}

/** What the window's polite live region was told, in order. */
function told(): { readonly said: string[]; readonly stop: () => void } {
  const region = document.querySelector('[data-notices-part="live"]');
  if (region === null) {
    throw new Error('the window has no polite live region');
  }

  const said: string[] = [];
  const observer = new MutationObserver(() => {
    const text = region.textContent ?? '';
    if (text !== '' && said.at(-1) !== text) {
      said.push(text);
    }
  });
  observer.observe(region, { subtree: true, childList: true, characterData: true });
  return {
    said,
    stop: () => {
      observer.disconnect();
    },
  };
}

describe("the menu's commands in a native window", () => {
  it('runs the host command the id names while the menu bar holds the focus: host.terminal.new opens the panel on the Terminal with a session, and each one adds another', async () => {
    const world = service();
    const { loader } = mount(world.windows);
    expect(screen.queryByRole('button', { name: 'New terminal' })).toBeNull();

    world.emit('host.terminal.new');
    await waitFor(() => {
      expect(loader.engines).toHaveLength(1);
    });
    expect(screen.getAllByRole('tab', { name: /Terminal/ }).length).toBeGreaterThan(0);

    world.emit('host.terminal.new');
    await waitFor(() => {
      expect(loader.engines).toHaveLength(2);
    });
  });

  it.each(['the menu', 'the palette'])(
    'gives a new terminal the keyboard when %s starts it while a search field has it',
    async (from) => {
      const world = service();
      const { loader } = mount(world.windows);
      // A search field of the page, as Home and Connections have one.
      const field = document.createElement('input');
      field.type = 'search';
      document.querySelector('[data-shell-region="island"]')?.append(field);
      act(() => {
        field.focus();
      });
      expect(field).toHaveFocus();

      if (from === 'the menu') {
        world.emit('host.terminal.new');
      } else {
        const user = userEvent.setup();
        world.emit('host.search');
        await user.type(await screen.findByRole('combobox'), '>new terminal{Enter}');
      }

      await waitFor(() => {
        expect(loader.engines[0]?.focuses()).toBeGreaterThan(0);
      });
    },
  );

  it('leaves a field before Back of the Go menu goes, as a click on the arrow does, and keeps the cursor in it where Back goes nowhere', async () => {
    const world = service();
    mount(world.windows, { session: startedOn(entries) });
    const typing = () => {
      const field = document.createElement('input');
      document.querySelector('[data-shell-region="island"]')?.append(field);
      act(() => {
        field.focus();
      });
      return field;
    };
    const can = (back: boolean) => {
      expect(world.emitted).toHaveBeenLastCalledWith('window/history', {
        back,
        forward: expect.any(Boolean),
      });
    };

    await waitFor(() => {
      can(false);
    });
    const nowhere = typing();
    const { said, stop } = told();
    world.emit('host.tab.back');
    await waitFor(() => {
      expect(said).toHaveLength(1);
    });
    stop();
    expect(nowhere).toHaveFocus();

    fireEvent.click(await screen.findByRole('treeitem', { name: /Gadgets/ }));
    await waitFor(() => {
      can(true);
    });
    const field = typing();
    const left: boolean[] = [];
    field.addEventListener('blur', () => {
      left.push((world.emitted.mock.lastCall?.[1] as { readonly back: boolean }).back);
    });
    world.emit('host.tab.back');
    await waitFor(() => {
      can(false);
    });
    expect(left).toEqual([true]);
  });

  it('runs any other command of the host the same way: host.panel.toggle toggles the panel, host.search opens the palette', async () => {
    const world = service();
    const { panel } = mount(world.windows);

    world.emit('host.panel.toggle');
    expect(panel.getSnapshot().open).toBe(true);

    world.emit('host.search');
    expect(await screen.findByRole('dialog')).toBeTruthy();
  });

  it('tells the person that the text size could not be saved', async () => {
    const world = service();
    const host = (failures: number) => (
      <TextSizeFailures value={failures}>
        <PluginHost
          plugins={plugins}
          inventory="ready"
          link={NO_ROUTE}
          onRetry={() => undefined}
          onRetryInventory={() => undefined}
          windows={world.windows}
        />
      </TextSizeFailures>
    );
    const view = render(host(0));
    expect(screen.queryByText('Couldn’t save the text size')).toBeNull();
    view.rerender(host(1));
    expect(await screen.findByText('Couldn’t save the text size')).toBeInTheDocument();
  });

  it("leaves the zoom items to the window's appearance reader, and says nothing of its own about them", async () => {
    const world = service();
    mount(world.windows);
    const region = told();

    world.emit('host.view.zoomIn');
    world.emit('host.view.zoomOut');
    world.emit('host.view.zoomReset');
    await act(async () => {
      await new Promise<void>((resolve) => {
        queueMicrotask(resolve);
      });
    });
    region.stop();

    expect(region.said).toEqual([]);
  });

  it('is ignored while the palette is open: nothing runs behind a modal', async () => {
    const user = userEvent.setup();
    const world = service();
    const { panel } = mount(world.windows);
    await user.click(screen.getByRole('button', { name: /^Search/ }));
    expect(await screen.findByRole('dialog')).toBeTruthy();

    world.emit('host.panel.toggle');

    expect(panel.getSnapshot().open).toBe(false);
  });

  it('keeps the action draft and ignores other native commands until the form closes', async () => {
    const user = userEvent.setup();
    const rename: ActionDescriptor = {
      id: 'rename',
      label: 'Rename widget',
      description: '',
      icon: 'box',
      scope: 'plugin',
      effect: 'write',
      streaming: false,
      presentation: { palette: true },
      paramsSchema: {
        type: 'object',
        properties: { name: { type: 'string' } },
        required: ['name'],
      },
    };
    nativeList.mockResolvedValue([rename]);
    const world = service();
    const { panel } = mount(world.windows, { session: startedOn(entries) });

    world.emit('host.search');
    await user.type(await screen.findByRole('combobox'), 'Rename widget');
    await user.click(await screen.findByRole('option', { name: /Rename widget/ }));
    const form = await screen.findByRole('dialog', { name: 'Rename widget' });
    const name = within(form).getByRole('textbox', { name: 'Name' });
    await user.type(name, 'unsent draft');

    world.emit('host.search');
    world.emit('host.panel.toggle');
    expect(screen.getAllByRole('dialog')).toEqual([form]);
    expect(name).toHaveValue('unsent draft');
    expect(panel.getSnapshot().open).toBe(false);

    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(form).not.toBeInTheDocument();
    });
    world.emit('host.panel.toggle');
    expect(panel.getSnapshot().open).toBe(true);
  });

  it('opens Keyboard locally but ignores native Search while Settings is open', async () => {
    const user = userEvent.setup();
    const world = service();
    const openSettingsWindow = vi.fn(async () => undefined);
    const { panel } = mount(world.windows, { openSettingsWindow });

    world.emit('host.settings.keymap');
    const settings = await screen.findByRole('dialog', { name: 'Settings' });
    expect(openSettingsWindow).not.toHaveBeenCalled();
    world.emit('host.search');
    world.emit('host.panel.toggle');
    expect(screen.getAllByRole('dialog')).toEqual([settings]);
    expect(panel.getSnapshot().open).toBe(false);

    await user.click(within(settings).getByRole('button', { name: 'Close' }));
    world.emit('host.panel.toggle');
    expect(panel.getSnapshot().open).toBe(true);
  });

  it('is ignored while the question of closing a running terminal is open: nothing runs behind that modal either', async () => {
    const world = service();
    const { loader, panel } = mount(world.windows);
    world.emit('host.terminal.new');
    await waitFor(() => {
      expect(loader.engines).toHaveLength(1);
    });
    fireEvent.keyDown(
      document.querySelector('[data-shell-part="sessionTab"] [role="tab"]') ?? document.body,
      { key: 'Delete' },
    );
    expect(await screen.findByRole('alertdialog')).toBeTruthy();

    world.emit('host.panel.toggle');

    expect(panel.getSnapshot().open).toBe(true);
  });

  it('says why a command cannot run, through the polite live region, and says nothing for a payload that is no id', async () => {
    const world = service();
    mount(world.windows);
    const heard = told();

    world.emit('host.tab.reopen');
    await waitFor(() => {
      expect(heard.said).toEqual(['There are no recently closed tabs']);
    });

    world.emit('host.nope');
    await waitFor(() => {
      expect(heard.said).toEqual([
        'There are no recently closed tabs',
        'This command is not available.',
      ]);
    });

    world.emit(undefined);
    world.emit(42);
    await act(async () => {
      await Promise.resolve();
    });
    expect(heard.said).toHaveLength(2);
    heard.stop();
  });

  it('goes back from the menu, says why when there is nowhere to go, and tells the app which of the two can go', async () => {
    const world = service();
    mount(world.windows);
    await waitFor(() => {
      expect(world.emitted).toHaveBeenLastCalledWith('window/history', {
        back: false,
        forward: false,
      });
    });
    const heard = told();
    world.emit('host.tab.back');
    await waitFor(() => {
      expect(heard.said).toEqual(['There is no tab']);
    });
    heard.stop();
  });

  it('stops listening when the window goes', () => {
    const world = service();
    const { unmount } = mount(world.windows);
    expect(world.listening()).toBe(1);

    unmount();

    expect(world.listening()).toBe(0);
  });

  it('registers nothing in a browser tab, which has no window service', () => {
    const world = service();
    mount(undefined);

    expect(world.on).not.toHaveBeenCalled();
    expect(world.listening()).toBe(0);
  });
});
