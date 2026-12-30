import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from '../../shell';
import { installPopover, teardown } from '../../shell/notices/testing';
import { fakeFeed, type FakeFeed } from '../../shell/panel/logs/testing';
import type { LogTargetV1, PanelHostV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS } from '../testing';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// Where the host saves the log a person exports (LOGS-MS 4.5): the window decides the route. The native window has a save dialog and a write of a whole file (`window.SaveService`'s `SaveFileDialog` and `WriteFileContent`, bound by the runtime), and the
// web view of that window handles no download by itself, so an anchor that carries a name would save nothing there; a browser that serves the app (server mode) saves a download. The runtime's two calls are the test's.

const world = vi.hoisted(() => ({
  dialog: vi.fn<(options: unknown) => Promise<string>>(),
  write: vi.fn<(path: string, text: string) => Promise<void>>(),
}));

vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  SaveFileDialog: async (options: unknown) => world.dialog(options),
  WriteFileContent: async (path: string, text: string) => world.write(path, text),
}));

function mount() {
  const panel: PanelStore = createPanelStore();
  let handle: PanelHostV1 | undefined;
  const page = widgetPage('Widgets', (context) => {
    handle = context.panel;
    return answering(WIDGETS)(context);
  });
  const entries: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme plugin',
      phase: 'ready',
      contribution: acme({ pages: { widgets: page }, home: 'widgets' }),
    },
  ];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  render(
    <MenuHost>
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={NO_ROUTE}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
        panel={panel}
        session={startedOn(entries)}
      />
    </MenuHost>,
  );
  return {
    panel,
    handle: async (): Promise<PanelHostV1> => {
      await waitFor(() => {
        expect(handle).toBeDefined();
      });
      if (handle === undefined) {
        throw new Error('the page was given no panel handle');
      }

      return handle;
    },
  };
}

const target = (feed: FakeFeed): LogTargetV1 => ({
  id: 'widget/alpha/app',
  title: 'alpha/app',
  scope: 'north',
  open: () => feed,
});

/** Opens a session on a feed and waits until the host's view has drawn `lines` lines of it. */
async function opened(handle: () => Promise<PanelHostV1>, lines: number): Promise<HTMLElement> {
  const feed = fakeFeed({ state: 'streaming' });
  const logs = (await handle()).logs;
  act(() => {
    logs.open(target(feed));
  });
  const log = await screen.findByRole('group', { name: 'Log, alpha/app · north' });
  await waitFor(() => {
    expect(feed.reads()).toBeGreaterThan(0);
  });
  act(() => {
    feed.push(lines, 'source/main', '2024-01-15T10:30:00.123Z');
  });
  await waitFor(() => {
    expect(within(log).getByRole('grid').getAttribute('aria-rowcount')).toBe(String(lines + 1));
  });
  return log;
}

const note = (log: HTMLElement) =>
  within(within(log).getByRole('group', { name: 'Session status' })).getByRole('status');

/** Presses Export and chooses a format in its menu. */
async function exportAs(user: UserEvent, format: string) {
  await user.click(screen.getByRole('button', { name: 'More actions' }));
  await user.click(screen.getByRole('menuitem', { name: 'Export' }));
  await user.click(
    within(screen.getByRole('menu', { name: 'Export' })).getByRole('menuitem', { name: format }),
  );
}

const clicked: Array<{ readonly download: string }> = [];

// jsdom has no Popover API: the export's menu is a popover, and `installPopover` is the rule that shows it (the same as the shell's own tests use).
beforeAll(installPopover);
afterAll(teardown);

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  world.dialog.mockReset();
  world.write.mockReset();
  world.write.mockResolvedValue(undefined);
  clicked.length = 0;
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    value: () => 'blob:the-file',
  });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: () => undefined });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click(
    this: HTMLAnchorElement,
  ) {
    clicked.push({ download: this.download });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  Reflect.deleteProperty(window, 'webkit');
  Reflect.deleteProperty(URL, 'createObjectURL');
  Reflect.deleteProperty(URL, 'revokeObjectURL');
});

/** The page runs in the app's own window: its web view carries the message handler the Wails runtime talks to the app through. */
const nativeWindow = () => {
  Object.defineProperty(window, 'webkit', {
    configurable: true,
    value: { messageHandlers: { external: { postMessage: () => undefined } } },
  });
};

describe('the export of a log in the native window', () => {
  it("asks the host's save dialog and writes the file where the person chose, in the one call the host has, and says the name they gave it", async () => {
    nativeWindow();
    world.dialog.mockResolvedValue('/Users/me/Documents/my orders.log');
    const user = userEvent.setup();
    const { handle } = mount();
    const log = await opened(handle, 4);
    await exportAs(user, 'Text');
    await waitFor(() => {
      expect(note(log).textContent).toBe('Exported 4 lines as my orders.log.');
    });
    expect(world.dialog).toHaveBeenCalledTimes(1);
    expect(world.dialog.mock.calls[0]?.[0]).toMatchObject({
      title: 'Save the log',
      filters: [{ displayName: 'LOG files (*.log)', pattern: '*.log' }],
    });
    expect(world.dialog.mock.calls[0]?.[0]).toMatchObject({
      defaultFilename: expect.stringMatching(
        /^alpha-app-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z\.log$/,
      ),
    });
    expect(world.write).toHaveBeenCalledTimes(1);
    expect(world.write.mock.calls[0]?.[0]).toBe('/Users/me/Documents/my orders.log');
    const text = world.write.mock.calls[0]?.[1] ?? '';
    expect(text.endsWith('\n')).toBe(true);
    expect(text.split('\n').filter(Boolean)).toHaveLength(4);
    expect(clicked).toEqual([]);
  });

  it('says nothing and writes nothing when the person cancels the dialog, which the host answers with no path', async () => {
    nativeWindow();
    world.dialog.mockResolvedValue('');
    const user = userEvent.setup();
    const { handle } = mount();
    const log = await opened(handle, 4);
    await exportAs(user, 'Text');
    await waitFor(() => {
      expect(world.dialog).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: 'More actions' }).getAttribute('aria-busy'),
      ).toBeNull();
    });
    expect(note(log).textContent).toBe('');
    expect(world.write).not.toHaveBeenCalled();
  });

  it('says that the log could not be exported, and why, when the host cannot write the file: nothing is reported that was not written', async () => {
    nativeWindow();
    world.dialog.mockResolvedValue('/Users/me/Documents/orders.log');
    world.write.mockRejectedValue(new Error('permission denied'));
    const user = userEvent.setup();
    const { handle } = mount();
    const log = await opened(handle, 4);
    await exportAs(user, 'Text');
    await waitFor(() => {
      expect(note(log).textContent).toBe('Could not export the log: permission denied.');
    });
    expect(clicked).toEqual([]);
  });
});

describe('the export of a log in a browser that serves the app', () => {
  it('saves a download with the name the host chose, and asks the host for no dialog and no write: server mode is denied them', async () => {
    const user = userEvent.setup();
    const { handle } = mount();
    const log = await opened(handle, 4);
    await exportAs(user, 'Text');
    await waitFor(() => {
      expect(note(log).textContent).toMatch(
        /^Exported 4 lines as alpha-app-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z\.log\.$/,
      );
    });
    expect(clicked).toHaveLength(1);
    expect(clicked[0]?.download).toMatch(/^alpha-app-.*\.log$/);
    expect(world.dialog).not.toHaveBeenCalled();
    expect(world.write).not.toHaveBeenCalled();
  });
});
