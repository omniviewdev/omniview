import type { Call } from '@omniviewdev/runtime/runtime';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { useContext } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TerminalsOptions } from '../../shell';
import type { TerminalChannels } from '../../shell/panel/terminal/channel';
import {
  attachLocalTerminal,
  localRestartTarget,
  restoreLocalTerminals,
} from '../../shell/panel/terminal/localShell';
import { loadAppTerminalChannels } from '../../shell/panel/terminal/terminalChannel';
import { hostAgentAccess } from '../../shell/settings/agentAccessService';
import { category, setting } from '../../shell/settings/model/testing';
import type { ExtensionAuthority, ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import type { SeenSlot } from '../../shell/whats-new/seen';
import { PluginHostScreen } from './PluginHostScreen';
import type { PluginStore } from '../loader/pluginStore';
import type { PortForwardNetwork } from './panel/portForward';
import type { RailControls } from './window/railLayout';
import type { WindowScopes } from './window/windowScopes';

// What the screen of contributed pages gives the Terminal tool for a reload (#693 step 4): the terminal channels of the page, with the capabilities its window kept, read beside its session and its notifications; and a way to
// find the terminals the window left, and to attach one again, through those channels. The host is drawn once all three have been read, so that the terminals the window left are found from the first frame. Everything outside
// the screen is what the test says: the host's window service is a map of slots, the loader of the channels is a promise the test settles, and the host component records the props it was given.

type Inventory = {
  readonly plugins: readonly unknown[];
  readonly withoutPage?: readonly string[];
  readonly state: 'ready' | 'loading' | 'failed';
  readonly retry: () => void;
};

/** What the host is given, as far as these tests read it. */
type Given = {
  readonly earlierTabs?: (() => Promise<boolean>) | undefined;
  readonly newsSlot?: SeenSlot | undefined;
  readonly agentAccess?: unknown;
  readonly terminals?: TerminalsOptions | undefined;
  readonly networker?: PortForwardNetwork | undefined;
  readonly plugins?: PluginStore;
  readonly openSettingsWindow?: ((target?: string) => Promise<unknown>) | undefined;
  readonly scopes?: WindowScopes | undefined;
  readonly rail?: RailControls | undefined;
};

const world = vi.hoisted(() => {
  const inventory: Inventory = { plugins: [], state: 'ready', retry: () => undefined };
  return {
    /** The slots of the window, as the host's window service keeps them. */
    slots: new Map<string, string>(),
    /** The props the host was given, in order. */
    given: [] as Given[],
    /** What the inventory says; a test changes it to have the screen drawn again. */
    inventory,
    /** The runtime's typed start of a forward, which the screen's networker calls through to. */
    start: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
    /** The runtime's close of a forward by its id, which the screen's networker calls through to. */
    close: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
    /** The host's opener (`openExternalURL` of the runtime's api), which the Terminal tool's way to open an address calls. */
    openExternal: vi.fn<(...args: unknown[]) => Promise<void>>(),
    /** The runtime's `Events.On`, which the screen's lifecycle listeners and its networker's closed feed subscribe through. */
    on: vi.fn<
      (name: string, callback: (event: { readonly data?: unknown }) => void) => () => void
    >(),
    attachInventory: vi.fn<() => Promise<unknown>>(),
    cancelAttachment: vi.fn(async () => undefined),
    reconnects: new Set<() => void>(),
    reads: [] as string[],
    /** The host's answer to a question of its own settings, which the screen's switches of extension points ask. */
    settings: vi.fn<() => Promise<unknown>>(),
    /** The host's `PageStarted`, which the screen tells of a new page before it draws the host. */
    pageStarted: vi.fn<(began: number) => Promise<void>>(async () => undefined),
    /** The host's `OpenSettings` of the runtime's window client, which the screen's way to show the Settings window calls through to. */
    openSettings: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
    /** The host's `GetRailLayout`, `MoveRailEntry` and `SetRailEntryHidden`, which the screen's order of the rail calls through to. */
    railRead: vi.fn<() => Promise<unknown>>(),
    railMove: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
    railHide: vi.fn<(...args: unknown[]) => Promise<unknown>>(),
    /** The authority the screen made, as the host was given it. */
    authority: undefined as ExtensionAuthority | undefined,
  };
});

// Whether the tabs come back is not what these tests are about, and it is a question of the same host call: it is answered here, and has its own tests (`restoreSession.test.ts`).
vi.mock('./window/restoreSession', () => ({
  readRestoreSession: async () => Promise.resolve(true),
}));

vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  WindowClient: {
    GetState: async (name: string) => {
      world.reads.push(name);
      return Object.fromEntries(world.slots);
    },
    SaveState: async (_name: string, slot: string, json: string) => {
      world.slots.set(slot, json);
      return Promise.resolve();
    },
    List: async () => Promise.resolve([{ name: 'main' }]),
    OpenSettings: async (...args: unknown[]) => world.openSettings(...args),
    PageStarted: async (began: number) => world.pageStarted(began),
  },
  // the host's opener: the screen gives the Terminal tool this one, never the runtime's own browser call
  openExternalURL: async (...args: unknown[]) => world.openExternal(...args),
  NetworkerClient: {
    StartResourcePortForwardingSession: async (...args: unknown[]) => world.start(...args),
    ClosePortForwardSession: async (...args: unknown[]) => world.close(...args),
  },
  SettingsService: {
    GetSnapshot: async () => world.settings(),
    Commit: async () => Promise.reject(new Error('the screen writes no setting')),
  },
  PluginManager: {
    GetRailLayout: async () => world.railRead(),
    MoveRailEntry: async (...args: unknown[]) => world.railMove(...args),
    SetRailEntryHidden: async (...args: unknown[]) => world.railHide(...args),
  },
}));

vi.mock('@omniviewdev/runtime/runtime', async (importOriginal) => {
  const runtime = await importOriginal<Record<string, unknown> & { Call: typeof Call }>();
  return {
    ...runtime,
    Call: {
      ...runtime.Call,
      // oxlint-disable-next-line typescript/promise-function-async -- An async wrapper loses the binding promise's cancel method.
      ByName: (name: string, ...args: unknown[]) =>
        name.endsWith('.EstateInventoryBinding.AttachEstateInventory')
          ? Object.assign(world.attachInventory(), { cancel: world.cancelAttachment })
          : runtime.Call.ByName(name, ...args),
    },
    onEventsReconnect: (listener: () => void) => {
      world.reconnects.add(listener);
      return () => world.reconnects.delete(listener);
    },
    Window: { Name: async () => Promise.resolve('main'), Close: async () => Promise.resolve() },
    Events: {
      On: (name: string, callback: (event: { readonly data?: unknown }) => void) =>
        world.on(name, callback),
    },
  };
});

vi.mock('../../shell/panel/terminal/localShell', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  restoreLocalTerminals: vi.fn(),
  attachLocalTerminal: vi.fn(),
  localRestartTarget: vi.fn(),
}));
vi.mock('../../shell/panel/terminal/terminalChannel', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  loadAppTerminalChannels: vi.fn(),
}));

vi.mock('./window/useInstalledPlugins', () => {
  const roleOwners = [] as const;
  return { useInstalledPlugins: () => ({ ...world.inventory, roleOwners }) };
});

vi.mock('./extensions/ServesFollowers', () => ({ default: () => <p>following catalogs</p> }));

vi.mock('./PluginHost', () => ({
  PluginHost: (props: Given) => {
    world.given.push(props);
    world.authority = useContext(ExtensionAuthorityContext) ?? undefined;
    return null;
  },
}));

const channels = { name: 'the channels of the page' } as unknown as TerminalChannels;

beforeEach(() => {
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  vi.mocked(restoreLocalTerminals).mockReset();
  vi.mocked(attachLocalTerminal).mockReset();
  vi.mocked(localRestartTarget).mockReset();
  vi.mocked(loadAppTerminalChannels).mockReset();
  vi.mocked(loadAppTerminalChannels).mockReturnValue(channels);
  world.openExternal.mockReset();
  world.start.mockReset();
  world.close.mockReset();
  world.on.mockReset();
  world.on.mockImplementation(() => () => undefined);
  world.attachInventory.mockReset();
  world.attachInventory.mockResolvedValue(false);
  world.cancelAttachment.mockClear();
  world.settings.mockReset();
  world.openSettings.mockReset();
  world.settings.mockResolvedValue({ categories: {} });
  world.openExternal.mockResolvedValue(undefined);
  world.railRead.mockReset();
  world.railMove.mockReset();
  world.railHide.mockReset();
  world.railRead.mockResolvedValue({ entries: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  world.slots.clear();
  world.reads.length = 0;
  world.given.length = 0;
  vi.useRealTimers();
  world.authority = undefined;
  world.reconnects.clear();
  world.inventory = { plugins: [], state: 'ready', retry: () => undefined };
});

/** What the host was given when it was drawn last. */
const drawn = (): Given | undefined => world.given.at(-1);

/** Lets the reads and writes that are ready run. */
async function turns(): Promise<void> {
  for (let turn = 0; turn < 12; turn += 1) {
    await Promise.resolve();
  }
}

async function advance(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

function reconnect() {
  for (const listener of [...world.reconnects]) {
    listener();
  }
}

it('tells of the tabs of the earlier version from what was saved when the window started, though this window has saved its own since', async () => {
  world.slots.set(
    'pages',
    JSON.stringify({ version: 1, tabs: { t1: { id: 't1', path: '/resources/acme/north' } } }),
  );
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  // A tab opened while the notice was still on its way.
  world.slots.set('session', '{"version":1}');

  expect(await drawn()?.earlierTabs?.()).toBe(true);
  expect(world.slots.get('earlier-told')).toBe('true');
});

it('gives the window the host’s policy for agents, from which it says what saved rules refuse', async () => {
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  expect(drawn()?.agentAccess).toBe(hostAgentAccess);
});

it('follows the catalogs that placements ask of, from when one first asks', async () => {
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(world.authority).toBeDefined();
  });
  expect(screen.queryByText('following catalogs')).toBeNull();
  const authority = world.authority!;
  vi.spyOn(authority, 'asks').mockReturnValue(true);
  await act(async () => {
    authority.showPage('owner', 'c1');
  });
  expect(await screen.findByText('following catalogs')).toBeTruthy();
});

it('draws the shell while background resource inventory cannot answer', async () => {
  world.attachInventory.mockReturnValue(new Promise<never>(() => undefined));
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  expect(world.attachInventory).toHaveBeenCalledOnce();
});

it('reads one consistent set of window slots per mount and restores again after a reload', async () => {
  const first = render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  expect(world.reads).toEqual(['main']);
  first.unmount();
  world.given.length = 0;
  world.slots.set('supplied', 'true');
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  expect(world.reads).toEqual(['main', 'main']);
  expect(world.slots.get('supplied')).toBe('false');
});

it('asks the host for the record of what was told each time, not the slots it restored from', async () => {
  render(<PluginHostScreen />);
  await waitFor(() => {
    expect(drawn()).toBeDefined();
  });
  const slot = drawn()!.newsSlot!;
  expect(await slot.read()).toBeUndefined();
  await slot.write('{"version":"0.38.0","done":[]}');
  expect(await slot.read()).toBe('{"version":"0.38.0","done":[]}');
});

it('attaches after a browser socket registers late', async () => {
  vi.useFakeTimers();
  world.attachInventory.mockResolvedValueOnce(true).mockResolvedValue(false);
  render(<PluginHostScreen />);

  await advance(1_000);

  expect(world.attachInventory).toHaveBeenCalledTimes(2);
});

it('attaches after a window slot opens beyond the old retry cutoff without flooding the host', async () => {
  vi.useFakeTimers();
  world.attachInventory.mockResolvedValue(true);
  render(<PluginHostScreen />);

  await advance(60_000);
  const refusals = world.attachInventory.mock.calls.length;
  expect(refusals).toBeGreaterThan(9);
  expect(refusals).toBeLessThan(24);

  world.attachInventory.mockResolvedValue(false);
  await advance(5_000);
  expect(world.attachInventory).toHaveBeenCalledTimes(refusals + 1);

  await advance(10_000);
  expect(world.attachInventory).toHaveBeenCalledTimes(refusals + 1);
});

it('stops trying to attach after a non-retryable refusal', async () => {
  vi.useFakeTimers();
  world.attachInventory.mockRejectedValue(new Error('FORBIDDEN'));
  render(<PluginHostScreen />);

  await advance(60_000);
  expect(world.attachInventory).toHaveBeenCalledOnce();
});

it('cancels the old attachment and ignores its late reply when the browser socket is replaced', async () => {
  vi.useFakeTimers();
  const old = Promise.withResolvers<unknown>();
  world.attachInventory.mockReturnValueOnce(old.promise);
  render(<PluginHostScreen />);

  act(reconnect);
  old.resolve(true);
  await advance(10_000);

  expect(world.cancelAttachment).toHaveBeenCalledOnce();
  expect(world.attachInventory).toHaveBeenCalledTimes(2);
});

it('releases the attachment retry when the window unmounts during reconnect dispatch', async () => {
  vi.useFakeTimers();
  world.attachInventory.mockResolvedValue(true);
  world.reconnects.add(() => {
    unmount();
  });
  const { unmount } = render(<PluginHostScreen />);
  await advance(0);

  act(reconnect);
  await advance(10_000);

  expect(world.attachInventory).toHaveBeenCalledOnce();
});

describe('the terminal channels the screen gives the Terminal tool', () => {
  it("are loaded from the tab's storage once, before the host is drawn, and the host is drawn with them", async () => {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(loadAppTerminalChannels).toHaveBeenCalledTimes(1);
  });

  it('come as a way to find the terminals the window left, a way to attach one again, a way to start an ended one again, and the way to open a link, and nothing else: no page key, no reconnection signal', async () => {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(Object.keys(drawn()?.terminals ?? {}).sort()).toEqual([
      'openExternal',
      'reattach',
      'restart',
      'restore',
    ]);
  });

  it('are what the way to find the terminals the window left asks, when it is asked and not before', async () => {
    const found = [
      { plugin: 'host', id: 'local', title: 'zsh', sessionId: 'term-1', open: vi.fn() },
    ];
    vi.mocked(restoreLocalTerminals).mockResolvedValue(found);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(restoreLocalTerminals).not.toHaveBeenCalled();
    await expect(drawn()?.terminals?.restore?.()).resolves.toBe(found);
    expect(restoreLocalTerminals).toHaveBeenCalledTimes(1);
    expect(restoreLocalTerminals).toHaveBeenCalledWith(channels);
  });

  it('are what the way to attach a terminal again attaches through, when it is asked and not before', async () => {
    const target = {
      plugin: 'host',
      id: 'local',
      title: 'zsh',
      sessionId: 'term-7',
      open: vi.fn(),
    };
    vi.mocked(attachLocalTerminal).mockReturnValue(target);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(attachLocalTerminal).not.toHaveBeenCalled();
    expect(drawn()?.terminals?.reattach?.('term-7')).toBe(target);
    expect(attachLocalTerminal).toHaveBeenCalledTimes(1);
    expect(attachLocalTerminal).toHaveBeenCalledWith('term-7', undefined, channels);
  });

  it("are what the way to start an ended terminal again makes its target through, with the page's channels, when it is asked and not before (#695 step 5)", async () => {
    const target = {
      plugin: 'host',
      id: 'local',
      title: 'Terminal',
      sessionId: 'tab-3',
      open: vi.fn(),
    };
    vi.mocked(localRestartTarget).mockReturnValue(target);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(localRestartTarget).not.toHaveBeenCalled();
    const made = { id: 'old', command: ['/bin/zsh'] };
    expect(drawn()?.terminals?.restart?.(made, 'tab-3')).toBe(target);
    expect(localRestartTarget).toHaveBeenCalledTimes(1);
    expect(localRestartTarget).toHaveBeenCalledWith(made, 'tab-3', channels);
  });

  it('carry what the lost terminal was asked to start with into the terminal it attaches again, so that a restart after a take-back keeps the environment and the arguments (#695 step 5)', async () => {
    vi.mocked(attachLocalTerminal).mockReturnValue({
      plugin: 'host',
      id: 'local',
      title: 'zsh',
      sessionId: 'term-7',
      open: vi.fn(),
    });
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const launch = { command: ['/bin/zsh', '-f'], env: { A: '1' } };
    drawn()?.terminals?.reattach?.('term-7', { launch: () => launch } as never);
    expect(attachLocalTerminal).toHaveBeenCalledWith('term-7', undefined, channels, { launch });
  });

  it("keep the window's slots as they were: the screen writes none for the terminals, which the channels keep themselves", async () => {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect([...world.slots.keys()]).not.toContain('terminal-page-key');
  });

  it('are handed to the host as one set of options for the life of the window, however often the screen is drawn', async () => {
    const view = render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const before = world.given.length;
    world.inventory = { ...world.inventory, state: 'loading' };
    view.rerender(<PluginHostScreen />);
    expect(world.given.length).toBeGreaterThan(before);
    expect(new Set(world.given.map((props) => props.terminals)).size).toBe(1);
  });
});

describe('the way the screen gives the Terminal tool to open an address outside the app (T3a)', () => {
  it("is the host's opener, which checks the address and answers: it opens the address once for each call, and not before one is made", async () => {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const open = drawn()?.terminals?.openExternal;
    expect(open).toBeTypeOf('function');
    expect(world.openExternal).not.toHaveBeenCalled();
    await open?.('https://example.com/docs');
    expect(world.openExternal).toHaveBeenCalledTimes(1);
    expect(world.openExternal).toHaveBeenCalledWith('https://example.com/docs');
    await open?.('http://localhost:3000');
    expect(world.openExternal).toHaveBeenCalledTimes(2);
    expect(world.openExternal).toHaveBeenLastCalledWith('http://localhost:3000');
  });

  it("lets the host's refusal through, for the Terminal tool to warn of: the screen swallows nothing and says nothing itself", async () => {
    const refused = new Error('the host does not open an address with a semicolon in it');
    world.openExternal.mockRejectedValue(refused);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    await expect(drawn()?.terminals?.openExternal?.('https://example.com/a;b')).rejects.toBe(
      refused,
    );
    expect(console.warn).not.toHaveBeenCalled();
  });
});

describe('the way the screen gives the host to reach the networker for a port forward (PF1)', () => {
  const options = {
    local_port: 0,
    remote_port: 8080,
    protocol: 'TCP',
    connection_type: 'RESOURCE',
    connection: {
      plugin_id: 'acme',
      connection_id: 'north',
      resource_id: 'alpha',
      resource_key: 'widgets',
    },
  } as const;

  /** The networker the screen gave the host, once the host was drawn. */
  async function networkerGiven(): Promise<PortForwardNetwork> {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const networker = drawn()?.networker;
    if (networker === undefined) {
      throw new Error('the host was given no networker');
    }

    return networker;
  }

  it("starts through the runtime's typed start, as it is: the plugin and the connection are its routing, the request its options, and nothing is asked before a call is made", async () => {
    const started = { id: 'forward-1', local_port: 41_234 };
    world.start.mockResolvedValue(started);
    const { start } = await networkerGiven();
    expect(start).toBeTypeOf('function');
    expect(world.start).not.toHaveBeenCalled();
    await expect(start('acme', 'north', options)).resolves.toBe(started);
    expect(world.start).toHaveBeenCalledTimes(1);
    expect(world.start).toHaveBeenCalledWith('acme', 'north', options);
  });

  it("lets the host's refusal of a start through as it came, for the forward to word: the screen swallows nothing and says nothing itself", async () => {
    const refused = new Error('the host did not answer');
    world.start.mockRejectedValue(refused);
    const { start } = await networkerGiven();
    await expect(start('acme', 'north', options)).rejects.toBe(refused);
    expect(console.warn).not.toHaveBeenCalled();
  });

  it("stops through the runtime's close of a forward, by its id, as it is: nothing is asked before a call is made, and the session the host answers is not the window's to read", async () => {
    world.close.mockResolvedValue({ id: 'forward-1', state: 'STOPPED' });
    const { stop } = await networkerGiven();
    expect(stop).toBeTypeOf('function');
    expect(world.close).not.toHaveBeenCalled();
    await expect(stop('forward-1', 7)).resolves.toBeUndefined();
    expect(world.close).toHaveBeenCalledTimes(1);
    expect(world.close).toHaveBeenCalledWith('forward-1', 7);
    expect(world.start).not.toHaveBeenCalled();
  });

  it("lets the host's refusal of a stop through as it came, for the forward to word: the screen swallows nothing and says nothing itself", async () => {
    const refused = new Error('the host did not answer');
    world.close.mockRejectedValue(refused);
    const { stop } = await networkerGiven();
    await expect(stop('forward-1', 7)).rejects.toBe(refused);
    expect(console.warn).not.toHaveBeenCalled();
  });

  it('is one networker for the life of the window, however often the screen is drawn', async () => {
    const view = render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const before = world.given.length;
    world.inventory = { ...world.inventory, state: 'loading' };
    view.rerender(<PluginHostScreen />);
    expect(world.given.length).toBeGreaterThan(before);
    expect(drawn()?.networker).toBeDefined();
    expect(new Set(world.given.map((props) => props.networker)).size).toBe(1);
  });
});

// PF2: the networker's word that a forward is closed is the host's event of that name, heard through the runtime. The screen subscribes to it only when the host asks for it (the window asks while it counts a forward), and it
// gives the host the id of the forward that was closed and nothing else: what the event carries beyond it is the Ports tool's to read.
describe("the closed events the screen gives the host's count of forwards (PF2)", () => {
  const CLOSED = 'core/networker/portforward/closed';

  /** The networker the screen gave the host. */
  async function networkerGiven(): Promise<PortForwardNetwork> {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    const networker = drawn()?.networker;
    if (networker === undefined) {
      throw new Error('the host was given no networker');
    }

    return networker;
  }

  /** The callbacks the runtime was given for the closed event, in order. */
  const closedHandlers = () =>
    world.on.mock.calls.filter(([name]) => name === CLOSED).map(([, callback]) => callback);

  it("are not listened to until the host asks: the screen subscribes to nothing of the host's forwards by itself", async () => {
    await networkerGiven();
    expect(closedHandlers()).toHaveLength(0);
  });

  it('are listened to through the runtime when the host asks, once for each ask, and give the host the id of the forward that was closed', async () => {
    const { onClosed } = await networkerGiven();
    const closed: string[] = [];
    onClosed((sessionId) => {
      closed.push(sessionId);
    });
    expect(closedHandlers()).toHaveLength(1);
    closedHandlers()[0]?.({ data: { id: 'forward-7', state: 'STOPPED', local_port: 41_234 } });
    expect(closed).toEqual(['forward-7']);
  });

  it.each([
    ['no payload', {}],
    ['a payload that is nothing', { data: null }],
    ['a payload that is text', { data: 'forward-7' }],
    ['a payload with no id', { data: { state: 'STOPPED' } }],
    ['a payload whose id is not text', { data: { id: 7 } }],
    ['a payload whose id is empty', { data: { id: '' } }],
  ])(
    'does not tell the host of an event with %s: there is no forward to say it was closed',
    async (_name, event) => {
      const { onClosed } = await networkerGiven();
      const closed: string[] = [];
      onClosed((sessionId) => {
        closed.push(sessionId);
      });
      closedHandlers()[0]?.(event);
      expect(closed).toEqual([]);
    },
  );

  it('stops listening with the function the runtime answered, when the host says so, and not before', async () => {
    const unsubscribe = vi.fn();
    world.on.mockImplementation((name) => (name === CLOSED ? unsubscribe : () => undefined));
    const { onClosed } = await networkerGiven();
    const stop = onClosed(() => undefined);
    expect(unsubscribe).not.toHaveBeenCalled();
    stop();
    expect(unsubscribe).toHaveBeenCalledTimes(1);
  });
});

describe('the plugins the screen holds for the window', () => {
  it('forgets one the host says has no page: a plugin asked for a page before the host knew it had none is not one that did not load (EX2b)', async () => {
    // A route-less contributor linked to its source tree, while its dev server was down: the host listed it with no word of a page, and the window held it as one that did not start.
    world.inventory = {
      ...world.inventory,
      plugins: [{ id: 'acme', name: 'Acme', dev: true, failed: true }],
    };
    const view = render(<PluginHostScreen />);
    await waitFor(() => {
      expect(
        drawn()
          ?.plugins?.getSnapshot()
          .map((held) => held.id),
      ).toEqual(['acme']);
    });

    // The dev server answers: the plugin has no page of its own.
    world.inventory = { ...world.inventory, plugins: [], withoutPage: ['acme'] };
    view.rerender(<PluginHostScreen />);

    expect(drawn()?.plugins?.getSnapshot()).toEqual([]);
    // Dropping a plugin's modules asks the loader, which the store imports when it first needs it: the test does not end before that import has.
    await vi.dynamicImportSettled();
  });
});

// EX5a: what a person turned off. The screen reads it from the host's settings beside the first paint and tells it to the authority, which places no contribution until it has been told: the window is drawn at once, and nothing a person turned off is placed first and taken back. The
// host's answer is what the test says; the authority is the screen's own, as the host was given it.
describe('the switches of extension points that the screen tells the authority (EX5a)', () => {
  const locator = { package: '@unit/points', version: '1.0.0', export: 'tabs' };
  const view = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
  const owner: ExtensionSource = {
    id: 'owner',
    generation: 'one',
    ordinaryReady: true,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'owner',
      points: [{ ...view, id: 'tabs', placement: 'detail-tab', label: 'Tabs', contract: locator }],
      offers: [],
      bindings: [],
    }),
  };
  const peer: ExtensionSource = {
    id: 'peer',
    generation: 'one',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'peer',
      points: [],
      offers: ['detail', 'more'].map((id) => ({ ...view, id, label: id, requests: [] })),
      bindings: ['detail', 'more'].map((offer) => ({ offer, target: 'owner/tabs' })),
    }),
  };

  /** The host's snapshot of its own settings, with what a person turned off. */
  const turned = (enabled: boolean, disabled: readonly string[]) => ({
    categories: {
      extensions: category('extensions', 'Extensions', '', 'LuPuzzle', [
        setting('enabled', 'toggle', 'Plugin extensions', '', enabled),
        setting('disabled', 'text', 'Turned-off extensions', '', JSON.stringify(disabled)),
      ]),
    },
  });

  /** Gives the two plugins to the authority the screen made, and reads what it places at the owner's point. */
  const give = async (): Promise<void> => world.authority?.replaceSources([owner, peer]);
  const offers = (): readonly string[] =>
    world.authority?.point('owner/tabs').map((binding) => binding.offer) ?? [];

  it('draws the host at once, places nothing until the host has said what is off, and then places only what is not', async () => {
    const answer = Promise.withResolvers<unknown>();
    world.settings.mockReturnValue(answer.promise);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    await give();
    expect(offers()).toEqual([]);
    await act(async () => {
      answer.resolve(turned(true, ['peer/more']));
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(offers()).toEqual(['peer/detail']);
    });
  });

  it('places everything when the host does not say within a deadline: a host that cannot be asked turns nothing off', async () => {
    vi.useFakeTimers();
    world.settings.mockReturnValue(new Promise(() => undefined));
    render(<PluginHostScreen />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    await give();
    expect(offers()).toEqual([]);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1400);
    });
    expect(offers()).toEqual([]);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    expect(offers()).toEqual(['peer/detail', 'peer/more']);
  });

  it('are told again when the host says its settings changed, whoever changed them, and places everything when the host says that nothing is off', async () => {
    world.settings.mockResolvedValue(turned(true, []));
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    await give();
    await waitFor(() => {
      expect(offers()).toEqual(['peer/detail', 'peer/more']);
    });
    world.settings.mockResolvedValue(turned(true, ['peer/more']));
    // The host tells every window part that listens (the layout store listens too), with the categories a commit wrote to, and each asks again for its own: a commit of the layout is the layout store's alone.
    const tell = (categories: readonly string[]): void => {
      for (const [name, listener] of world.on.mock.calls) {
        if (name === 'settings/changed') {
          listener({ data: { kind: 'host', categories } });
        }
      }
    };

    const asked = world.settings.mock.calls.length;
    tell(['layout']);
    expect(world.settings.mock.calls.length - asked).toBe(1);
    await act(async () => {
      await Promise.resolve();
    });
    expect(offers()).toEqual(['peer/detail', 'peer/more']);
    tell(['extensions']);
    expect(world.settings.mock.calls.length - asked).toBe(2);
    await waitFor(() => {
      expect(offers()).toEqual(['peer/detail']);
    });
  });
});

describe('the way the screen gives the host to show the Settings window', () => {
  it("is the host's window call with the target it is given, whole, and with none when it is given none: it is the app's own window that has it", async () => {
    world.openSettings.mockResolvedValue(undefined);
    Reflect.set(window, 'webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
    try {
      render(<PluginHostScreen />);
      await waitFor(() => {
        expect(drawn()?.openSettingsWindow).toEqual(expect.any(Function));
      });
      await drawn()?.openSettingsWindow?.('/settings?section=plugins&plugin=acme');
      await drawn()?.openSettingsWindow?.();
    } finally {
      Reflect.deleteProperty(window, 'webkit');
    }

    expect(world.openSettings.mock.calls).toEqual([
      ['/settings?section=plugins&plugin=acme'],
      [''],
    ]);
  });
});

// What the person chose in each connection (SC1): read from the slot `scopes` of the window before the host is drawn, saved to it from then on, and one set of stores for the life of the window.
describe('the scope choices the screen gives the host (SC1)', () => {
  const zone = {
    dimension: 'zone',
    label: 'Zones',
    icon: 'layers',
    words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
  } as const;
  const saved = JSON.stringify({
    version: 1,
    choices: [{ plugin: 'acme', connection: 'north', dimension: 'zone', values: ['inner'] }],
  });

  async function drawnWith(slot?: string) {
    if (slot !== undefined) {
      world.slots.set('scopes', slot);
    }

    const view = render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    return view;
  }

  it('are the choices the window saved in the slot `scopes`, read before the host is drawn: the host starts from them', async () => {
    await drawnWith(saved);

    expect(drawn()?.scopes?.saved.store.get('acme', 'north', [zone])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner'] },
    ]);
    expect(drawn()?.scopes?.saved.store.get('acme', 'south', [zone])).toEqual([
      { dimension: 'zone', match: 'any' },
    ]);
  });

  it('are every value for a window that saved none, with a store of values that has read nothing', async () => {
    await drawnWith();

    expect(drawn()?.scopes?.saved.store.get('acme', 'north', [zone])).toEqual([
      { dimension: 'zone', match: 'any' },
    ]);
    expect(drawn()?.scopes?.values.get('acme', 'north', 'zone')).toEqual({
      status: 'idle',
      values: [],
    });
  });

  it('are saved to the same slot: a choice made is written there when the host stops saving, after the ones that were read', async () => {
    await drawnWith(saved);
    const scopes = drawn()?.scopes;
    const stop = scopes?.saved.attach({ lifecycle: { onHide: () => () => undefined } });
    scopes?.saved.store.set('acme', 'south', zone, ['outer']);
    stop?.();
    await turns();

    expect(JSON.parse(world.slots.get('scopes') ?? '{}').choices).toEqual([
      { plugin: 'acme', connection: 'north', dimension: 'zone', values: ['inner'] },
      { plugin: 'acme', connection: 'south', dimension: 'zone', values: ['outer'] },
    ]);
  });

  it('are one set of stores for the life of the window, however often the screen is drawn', async () => {
    const view = await drawnWith(saved);
    const before = world.given.length;
    world.inventory = { ...world.inventory, state: 'loading' };
    view.rerender(<PluginHostScreen />);

    expect(world.given.length).toBeGreaterThan(before);
    expect(new Set(world.given.map((props) => props.scopes)).size).toBe(1);
    expect(drawn()?.scopes).toBeDefined();
  });
});

// The order of the rail is the host's (`railLayout.ts`): the screen reads it once the host has answered the inventory, tells the plugin store each plugin's place, and gives the host the plugins the person took off the rail
// and the two things they can say, which reach the host's calls. Everything outside the screen is what the test says.
describe('the order of the rail the screen gives the host', () => {
  const layout = (...places: ReadonlyArray<readonly [string, boolean?]>) => ({
    entries: places.map(([id, hidden]) => ({ id, hidden: hidden === true })),
  });
  const failed = (id: string) => ({ id, name: id.toUpperCase(), failed: true });

  async function drawnReady() {
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(drawn()?.rail?.status).toBe('ready');
    });
  }

  it('is asked of the host once the inventory has answered, and not before; the window waits for it, and does not wait for it on top of the inventory', async () => {
    world.inventory = { ...world.inventory, state: 'loading' };
    const view = render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    await turns();
    expect(world.railRead).not.toHaveBeenCalled();
    expect(drawn()?.rail?.status).toBe('ready');

    world.inventory = { ...world.inventory, state: 'ready' };
    view.rerender(<PluginHostScreen />);
    expect(drawn()?.rail?.status).toBe('loading');
    await waitFor(() => {
      expect(drawn()?.rail?.status).toBe('ready');
    });
    expect(world.railRead).toHaveBeenCalledTimes(1);
  });

  it('tells the plugin store where the host puts each plugin, so that every list that takes its order from the rail is in it', async () => {
    world.inventory = { ...world.inventory, plugins: [failed('a'), failed('b'), failed('c')] };
    world.railRead.mockResolvedValue(layout(['c'], ['a']));
    await drawnReady();
    const places = Object.fromEntries(
      (drawn()?.plugins?.getSnapshot() ?? []).map((entry) => [entry.id, entry.place]),
    );
    expect(places).toEqual({ a: 1, b: undefined, c: 0 });
  });

  it('gives the host the plugins the person took off the rail', async () => {
    world.railRead.mockResolvedValue(layout(['a'], ['b', true], ['c', true]));
    await drawnReady();
    expect([...(drawn()?.rail?.hidden ?? [])]).toEqual(['b', 'c']);
  });

  it('says what the person did to the host: an entry dropped before another, or last, and an entry taken off the rail or put back', async () => {
    world.railRead.mockResolvedValue(layout(['a'], ['b'], ['c']));
    world.railMove.mockResolvedValue(layout(['b'], ['a'], ['c']));
    world.railHide.mockResolvedValue(layout(['b'], ['a', true], ['c']));
    await drawnReady();

    act(() => {
      drawn()?.rail?.onMove('b', 'a');
    });
    await turns();
    expect(world.railMove).toHaveBeenLastCalledWith('b', 'a');
    act(() => {
      drawn()?.rail?.onMove('a', undefined);
    });
    await turns();
    expect(world.railMove).toHaveBeenLastCalledWith('a', '');
    act(() => {
      drawn()?.rail?.onHide('a', true);
    });
    await turns();
    expect(world.railHide).toHaveBeenLastCalledWith('a', true);
    expect([...(drawn()?.rail?.hidden ?? [])]).toEqual(['a']);
  });

  it('reads the order again when the host says it changed, a plugin was installed or the events connection came back, and tells the store what moved', async () => {
    const heard = new Map<string, (event: { readonly data?: unknown }) => void>();
    world.on.mockImplementation(
      (name: string, callback: (event: { readonly data?: unknown }) => void) => {
        heard.set(name, callback);
        return () => undefined;
      },
    );
    world.inventory = { ...world.inventory, plugins: [failed('a'), failed('b')] };
    world.railRead.mockResolvedValue(layout(['a'], ['b']));
    await drawnReady();
    expect(
      drawn()
        ?.plugins?.getSnapshot()
        .map((entry) => [entry.id, entry.place]),
    ).toEqual([
      ['a', 0],
      ['b', 1],
    ]);

    world.railRead.mockResolvedValue(layout(['b'], ['a']));
    act(() => {
      heard.get('plugin/rail_changed')?.({});
    });
    await waitFor(() => {
      expect(
        drawn()
          ?.plugins?.getSnapshot()
          .map((entry) => [entry.id, entry.place]),
      ).toEqual([
        ['a', 1],
        ['b', 0],
      ]);
    });
    expect([...heard.keys()]).toEqual(
      expect.arrayContaining([
        'plugin/rail_changed',
        'plugin/inventory_changed',
        'plugin/install_finished',
        'plugin/init_complete',
      ]),
    );
  });

  it('does not hold the window when the host cannot answer: the rail is drawn in the order the plugins declare, and the failure is said on the console', async () => {
    world.railRead.mockRejectedValue(new Error('no host'));
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(drawn()?.rail?.status).toBe('failed');
    });
    expect([...(drawn()?.rail?.hidden ?? [])]).toEqual([]);
    expect(console.warn).toHaveBeenCalledWith(expect.stringContaining('[rail]'), expect.any(Error));
  });
});

describe('a new page of the window', () => {
  const TOLD = Symbol.for('omniview.window.pageStarted');
  beforeEach(() => {
    Reflect.deleteProperty(window, TOLD);
    world.pageStarted.mockReset();
    world.pageStarted.mockResolvedValue(undefined);
    world.given.length = 0;
  });

  it('is told to the host before anything of a plugin is drawn, and once in the life of the document', async () => {
    let answer = (): void => undefined;
    world.pageStarted.mockReturnValueOnce(
      new Promise<void>((resolve) => {
        answer = resolve;
      }),
    );
    const first = render(<PluginHostScreen />);
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(world.pageStarted).toHaveBeenCalledExactlyOnceWith(performance.timeOrigin);
    expect(world.given, 'the host is not drawn before the answer').toEqual([]);
    await act(async () => {
      answer();
      await Promise.resolve();
    });
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    first.unmount();
    world.given.length = 0;
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(world.pageStarted, 'the same page, drawn again').toHaveBeenCalledOnce();
  });

  it('is not told by a document in a frame, whose window has a living page', async () => {
    const parent = vi
      .spyOn(window, 'parent', 'get')
      .mockReturnValue({} as Window & typeof globalThis);
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
    expect(world.pageStarted).not.toHaveBeenCalled();
    parent.mockRestore();
  });

  it('is drawn all the same when the host does not know the call', async () => {
    world.pageStarted.mockRejectedValue(new Error('unknown method'));
    render(<PluginHostScreen />);
    await waitFor(() => {
      expect(world.given.length).toBeGreaterThan(0);
    });
  });
});
