import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, render, renderHook, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { boundTo } from '../hooks/boundPlugin';
import type { RunView } from './createObject';
import { RunLine } from './RunLine';
import { useRun, useRuns, type RunEntry } from './runs';

const host = vi.hoisted(() => ({
  call: vi.fn(),
  connect: vi.fn(),
  snapshot: { phase: 'connected' } as { phase: string; message?: string; silent?: boolean },
  events: new Set<(event: unknown) => void>(),
  back: new Set<() => void>(),
}));
vi.mock('@wailsio/runtime', async () => ({
  ...(await import('@wailsio/runtime/cancellable')),
  Call: { ByName: host.call },
  Events: {
    On: (name: string, listener: (event: unknown) => void) => {
      if (name === 'runs/changed') host.events.add(listener);
      return () => host.events.delete(listener);
    },
  },
}));
vi.mock('../eventsReconnect', () => ({
  onEventsReconnect: (listener: () => void) => {
    host.back.add(listener);
    return () => host.back.delete(listener);
  },
}));
vi.mock('../connection/connectionReadiness', () => ({
  connectionReadinessStore: (plugin: string, connection: string) => ({
    getSnapshot: () => host.snapshot,
    retryByPress: async () => {
      host.connect(plugin, connection);
      return Promise.resolve();
    },
  }),
}));

const PLUGIN = 'inventory';
const view = (id: string, more: Partial<RunView> = {}): RunView => ({
  id,
  open: true,
  effect: 'unknown',
  words: `Creating ${id}`,
  can: [],
  ...more,
});
const entry = (run: RunView, more: Partial<RunEntry> = {}): RunEntry => ({
  run,
  connection: 'east',
  type: 'widgets',
  pluginName: 'Inventory',
  ...more,
});

/** The runs that the host holds, by the plugin they are of. */
let held: Record<string, RunEntry[]>;
const reads = () => host.call.mock.calls.filter(([, , lane]) => lane === 'runs').length;
const settle = () =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
const tell = (changed: { plugin?: string; run?: string; connection?: string; type?: string }) =>
  act(async () => {
    for (const listener of host.events) {
      listener({
        data: { plugin: PLUGIN, run: '', connection: 'east', type: 'widgets', ...changed },
      });
    }

    await vi.advanceTimersByTimeAsync(0);
  });

const useOwnRun = boundTo(PLUGIN, useRun);
const useOwnRuns = boundTo(PLUGIN, useRuns);
const Line = boundTo(PLUGIN, RunLine);
const where = { route: { connection: 'east' }, type: 'widgets' };

beforeEach(() => {
  vi.useFakeTimers();
  held = {};
  host.connect.mockReset();
  host.snapshot = { phase: 'connected' };
  host.call
    .mockReset()
    .mockImplementation(async (_method, plugin: string, lane: string, payload: string) => {
      const asked = JSON.parse(payload) as {
        run?: string;
        type?: string;
        route?: { connection: string };
      };
      if (lane !== 'runs') return Promise.resolve({ runs: [] });
      const runs = (held[plugin] ?? []).filter((each) =>
        asked.run === undefined
          ? each.type === asked.type && each.connection === asked.route?.connection
          : each.run.id === asked.run,
      );
      // As Go sends it: an empty list is left out.
      return Promise.resolve(runs.length === 0 ? {} : { runs });
    });
});
afterEach(() => {
  cleanup();
  expect([host.events.size, host.back.size]).toEqual([0, 0]);
  vi.useRealTimers();
});

describe('useRun', () => {
  it('follows the record of the host by its events, and hears none of another run or plugin', async () => {
    held[PLUGIN] = [entry(view('a'))];
    const { result } = renderHook(() => useOwnRun('a'));
    expect(result.current).toBeUndefined();
    await settle();
    expect(result.current?.words).toBe('Creating a');

    held[PLUGIN] = [entry(view('a', { open: false, outcome: 'refused', words: 'Not created' }))];
    await tell({ plugin: 'other', run: 'a' });
    await tell({ run: 'b' });
    expect(result.current?.open).toBe(true);
    await tell({ run: 'a' });
    expect(result.current).toMatchObject({ outcome: 'refused', words: 'Not created' });
  });

  it('reads again when the words change by themselves, and not once the run has ended', async () => {
    held[PLUGIN] = [entry(view('a'), { againMs: 1_000 })];
    const { result } = renderHook(() => useOwnRun('a'));
    await settle();
    held[PLUGIN] = [entry(view('a', { open: false, words: 'Created' }))];
    await act(async () => vi.advanceTimersByTimeAsync(1_000));
    expect(result.current?.words).toBe('Created');
    await act(async () => vi.advanceTimersByTimeAsync(60_000));
    expect(reads()).toBe(2);
  });

  it('keeps what it knows when a read fails, and reads again', async () => {
    held[PLUGIN] = [entry(view('a'))];
    const { result } = renderHook(() => useOwnRun('a'));
    await settle();
    held[PLUGIN] = [entry(view('a', { words: 'Created' }))];
    host.call.mockRejectedValueOnce(new Error('gone'));
    await tell({ run: 'a' });
    expect(result.current?.words).toBe('Creating a');
    await act(async () => vi.advanceTimersByTimeAsync(5_000));
    expect(result.current?.words).toBe('Created');
  });

  it('reads once more for a change that comes while it reads', async () => {
    const first = Promise.withResolvers<unknown>();
    host.call.mockReturnValueOnce(first.promise);
    const { result } = renderHook(() => useOwnRun('a'));
    held[PLUGIN] = [entry(view('a', { words: 'Created' }))];
    await tell({ run: 'a' });
    first.resolve({ runs: [entry(view('a'))] });
    await settle();
    expect(result.current?.words).toBe('Created');
  });

  it('asks nothing for no run, and nothing where no plugin is known', async () => {
    renderHook(() => useOwnRun(undefined));
    renderHook(() => useRun('a'));
    await settle();
    expect(reads()).toBe(0);
  });
});

describe('useRuns', () => {
  it('finds the runs of its plugin again after a reload, of one type and connection', async () => {
    held[PLUGIN] = [
      entry(view('b')),
      entry(view('a')),
      entry(view('c'), { connection: 'west' }),
      entry(view('d'), { type: 'gadgets' }),
    ];
    held.other = [entry(view('e'))];
    // A page that knows no id, as after a start.
    const { result } = renderHook(() => useOwnRuns({ ...where, route: { connection: 'east' } }));
    await settle();
    expect(result.current.map(({ id }) => id)).toEqual(['b', 'a']);
    // A list that is asked for anew at each render is one question, and its answer one list.
    expect(reads()).toBe(1);
  });

  it('hears of its own type and connection, and of a change that names neither', async () => {
    renderHook(() => useOwnRuns(where));
    await settle();
    await tell({ connection: 'west' });
    await tell({ type: 'gadgets' });
    expect(reads()).toBe(1);
    await tell({ run: 'x' });
    await tell({ type: '' });
    await tell({ connection: '', type: '' });
    expect(reads()).toBe(4);
  });

  it('reads again when the events come back', async () => {
    renderHook(() => useOwnRuns(where));
    await settle();
    await act(async () => {
      for (const listener of host.back) listener();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(reads()).toBe(2);
  });
});

describe('RunLine', () => {
  const draw = async (run: RunView, props: Partial<Parameters<typeof RunLine>[0]> = {}) => {
    held[PLUGIN] = [entry(run)];
    render(
      <MenuHost>
        <Line run={run} {...props} />
      </MenuHost>,
    );
    await settle();
  };

  const press = (name: string) =>
    act(async () => {
      screen.getByRole('button', { name }).click();
      await vi.advanceTimersByTimeAsync(0);
    });
  const done = () =>
    host.call.mock.calls
      .filter(([, , lane]) => lane === 'run-do')
      .map(([, plugin, , payload]) => [plugin, JSON.parse(payload as string)]);

  it("draws the host's words, and the plugin's sentence apart under the plugin's name", async () => {
    await draw(view('a', { open: false, outcome: 'failed', words: 'Failed', said: 'Quota used.' }));
    expect(screen.getByText('Failed')).toBeTruthy();
    expect(screen.getByText('Inventory says: Quota used.')).toBeTruthy();
    expect(screen.queryAllByRole('button')).toEqual([]);
  });

  it("draws each warning of the plugin on a line of its own, under the plugin's name", async () => {
    await draw(view('a', { said: 'Quota is low.', warnings: ['Not encrypted.', 'Costs money.'] }));
    for (const sentence of ['Quota is low.', 'Not encrypted.', 'Costs money.']) {
      expect(screen.getByText(`Inventory says: ${sentence}`)).toBeTruthy();
    }
  });

  it('shows two buttons and keeps the rest in a menu, Create again last, whatever order the host names them in', async () => {
    const onCreateAgain = vi.fn();
    await draw(view('a', { can: ['dismiss', 'createAgain', 'stopChecking', 'look', 'check'] }), {
      onCreateAgain,
    });
    const names = () =>
      screen
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label') ?? button.textContent);
    expect(names()).toEqual(['Check again', 'Look for it', 'More actions', 'Dismiss']);

    await press('More actions');
    const items = screen.getAllByRole('menuitem');
    expect(items.map((item) => item.textContent)).toEqual(['Stop checking', 'Create again']);
    await act(async () => {
      items[0]?.click();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(done()).toEqual([[PLUGIN, { run: 'a', do: 'stopChecking' }]]);

    await press('More actions');
    await act(async () => {
      screen.getByRole('menuitem', { name: 'Create again' }).click();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(onCreateAgain).toHaveBeenCalledExactlyOnceWith('a');
  });

  it('Dismiss takes the line of a write that cannot be read off the page, and no other', async () => {
    held[PLUGIN] = [
      entry(view('lost', { words: 'A write that Omniview cannot read', can: ['dismiss'] })),
      entry(view('a')),
    ];
    const Page = () => useOwnRuns(where).map((run) => <Line key={run.id} run={run} />);
    render(<Page />);
    await settle();
    await press('Dismiss');
    expect(done()).toEqual([[PLUGIN, { run: 'lost', do: 'dismiss' }]]);
    held[PLUGIN] = [entry(view('a'))];
    // The host names no connection or type: the file tells none.
    await tell({ run: 'lost', connection: '', type: '' });
    expect(screen.queryByText('A write that Omniview cannot read')).toBeNull();
    expect(screen.getByText('Creating a')).toBeTruthy();
  });

  it('has no menu for two', async () => {
    await draw(view('a', { can: ['look', 'createAgain'] }), { onCreateAgain: vi.fn() });
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
    expect(screen.getAllByRole('button')).toHaveLength(2);
  });

  it("does not draw the plugin's sentence while its name is not known", async () => {
    render(
      <Line run={view('gone', { said: 'Everything is fine.', warnings: ['Everything costs.'] })} />,
    );
    await settle();
    expect(screen.getByText('Creating gone')).toBeTruthy();
    expect(screen.queryByText(/Everything/)).toBeNull();
  });

  it('follows the run that a page gave it once', async () => {
    await draw(view('a'));
    held[PLUGIN] = [entry(view('a', { open: false, outcome: 'succeeded', words: 'Created' }))];
    await tell({ run: 'a' });
    expect(screen.getByText('Created')).toBeTruthy();
    expect(screen.queryByText('Creating a')).toBeNull();
  });

  it.each([
    ['Check again', 'check'],
    ['Look for it', 'look'],
    ['Stop checking', 'stopChecking'],
    ['Dismiss', 'dismiss'],
  ] as const)('%s asks the host, for this run', async (name, can) => {
    await draw(view('a', { can: [can] }));
    await press(name);
    expect(done()).toEqual([[PLUGIN, { run: 'a', do: can }]]);
    expect(host.connect).not.toHaveBeenCalled();
  });

  it('names the object before the words, and never twice', async () => {
    await draw(
      view('a', { open: false, outcome: 'failed', words: 'Failed', name: 'web-1', effect: 'none' }),
    );
    expect(screen.getByRole('status').textContent).toBe('web-1 Failed');
    held[PLUGIN] = [
      entry(view('a', { words: 'Found again. Creating web-1, 12 s', name: 'web-1' })),
    ];
    await tell({ run: 'a' });
    expect(screen.getAllByText(/web-1/)).toHaveLength(1);
    expect(screen.getByText('Found again. Creating web-1, 12 s')).toBeTruthy();
    // Words that hold the letters of a name do not name it.
    held[PLUGIN] = [entry(view('a', { words: 'Checking if it was created', name: 'it' }))];
    await tell({ run: 'a' });
    expect(screen.getByText('it', { exact: true })).toBeTruthy();
  });

  it('says a success quietly, with its name and its buttons, and still tells it to a screen reader', async () => {
    const onOpen = vi.fn();
    const reference = {
      address: { provider: 'p', authority: 'a', type: 'widgets', id: 'a', scope: [] },
    };
    const made = view('a', {
      open: false,
      outcome: 'succeeded',
      effect: 'all',
      words: 'Created',
      name: 'web-1',
      can: ['open', 'dismiss'],
      reference,
    });
    await draw(made, { onOpen });
    expect(screen.getByRole('status').textContent).toBe('web-1 Created');
    expect(document.querySelector('[data-ov-part="notice"]')).toBeNull();
    await press('Open');
    expect(onOpen).toHaveBeenCalledExactlyOnceWith(reference);
    await press('Dismiss');
    expect(done()).toEqual([[PLUGIN, { run: 'a', do: 'dismiss' }]]);
    for (const outcome of ['failed', 'refused', 'unknown'] as const) {
      held[PLUGIN] = [entry(view('a', { open: false, outcome, can: ['dismiss'] }))];
      await tell({ run: 'a' });
      expect(document.querySelector('[data-ov-part="notice"]')).not.toBeNull();
    }
  });

  it('warns of a run that has ended and does not say how, and not of one that goes on', async () => {
    const tone = () =>
      document.querySelector('[data-ov-part="notice"]')?.getAttribute('data-ov-tone');
    await draw(view('a', { open: false, words: 'A write that Omniview cannot read' }));
    expect(tone()).toBe('warning');
    held[PLUGIN] = [entry(view('a'))];
    await tell({ run: 'a' });
    expect(tone()).toBe('info');
  });

  it('closes with the cross of the line, which takes no place of a command', async () => {
    await draw(view('a', { open: false, outcome: 'unknown', can: ['check', 'look', 'dismiss'] }));
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Dismiss' }).textContent).toBe('');
  });

  it.each([
    ['whose record stays', [entry(view('a', { open: false, outcome: 'unknown' }))]],
    ['whose record goes', []],
  ])(
    'is gone once it was dismissed, though the page still holds the run, %s',
    async (_name, after) => {
      await draw(view('a', { open: false, outcome: 'unknown', can: ['dismiss'] }));
      held[PLUGIN] = after;
      await press('Dismiss');
      await tell({ run: 'a' });
      expect(screen.queryByText('Creating a')).toBeNull();
      expect(screen.queryAllByRole('button')).toEqual([]);
    },
  );

  it.each([
    view('a', { open: false, outcome: 'failed', words: 'Failed', can: ['dismiss'] }),
    view('a', { words: 'Found again. Creating a' }),
  ])('comes back when a later look finds something else: %o', async (found) => {
    await draw(view('a', { open: false, outcome: 'unknown', can: ['dismiss'] }));
    held[PLUGIN] = [entry(view('a', { open: false, outcome: 'unknown' }))];
    await press('Dismiss');
    await tell({ run: 'a' });
    held[PLUGIN] = [entry(found)];
    await tell({ run: 'a' });
    expect(screen.getByText(found.words)).toBeTruthy();
  });

  it('is gone too where another window dismissed it first, and stays where the host could not', async () => {
    const refuse = (code: string, status: number) =>
      host.call.mockRejectedValueOnce(
        new Error(JSON.stringify({ type: 'omniview:x', title: 'No', status, code, detail: 'No.' })),
      );
    await draw(view('a', { open: false, outcome: 'unknown', can: ['dismiss'] }));
    refuse('UNAVAILABLE', 503);
    await press('Dismiss');
    expect(screen.getByText('No.')).toBeTruthy();
    expect(screen.getByText('Creating a')).toBeTruthy();
    refuse('NOT_FOUND', 404);
    held[PLUGIN] = [];
    await press('Dismiss');
    await tell({ run: 'a' });
    expect(screen.queryByText('Creating a')).toBeNull();
  });

  it.each([
    ['Sign in', 'signIn'],
    ['Connect', 'connect'],
  ] as const)("%s connects the run's own connection", async (name, can) => {
    await draw(view('a', { can: [can] }));
    await press(name);
    expect(host.connect).toHaveBeenCalledExactlyOnceWith(PLUGIN, 'east');
    expect(done()).toEqual([]);
  });

  it.each([
    ['Sign in', 'signIn', { phase: 'unauthorized', message: 'The login was refused.' }],
    ['Connect', 'connect', { phase: 'error', message: 'The server did not answer.' }],
    ['Connect', 'connect', { phase: 'connected', silent: true, message: 'The server is silent.' }],
  ] as const)('%s that fails says why, for as long as it is offered', async (name, can, found) => {
    await draw(view('a', { can: [can] }));
    host.snapshot = found;
    await press(name);
    expect(screen.getByText(found.message)).toBeTruthy();
    held[PLUGIN] = [entry(view('a'))];
    await tell({ run: 'a' });
    expect(screen.queryByText(found.message)).toBeNull();
  });

  it('that fails without a sentence says so, and one that goes on is no failure', async () => {
    await draw(view('a', { can: ['connect'] }));
    host.snapshot = { phase: 'connecting' };
    await press('Connect');
    expect(screen.queryByText('The connection is not connected.')).toBeNull();
    host.snapshot = { phase: 'disconnected' };
    await press('Connect');
    expect(screen.getByText('The connection is not connected.')).toBeTruthy();
  });

  it('sends one request for an action at a time, and holds up no other action', async () => {
    await draw(view('a', { open: false, outcome: 'unknown', can: ['check', 'look', 'dismiss'] }));
    const reply = Promise.withResolvers<unknown>();
    host.call.mockReturnValueOnce(reply.promise);
    await press('Look for it');
    await press('Look for it');
    await press('Check again');
    await press('Look for it');
    expect(done().map(([, asked]) => (asked as { do: string }).do)).toEqual(['look', 'check']);
    expect(screen.getByRole('button', { name: 'Look for it' }).getAttribute('aria-busy')).toBe(
      'true',
    );
    await act(async () => {
      reply.resolve({ runs: [] });
      await vi.advanceTimersByTimeAsync(0);
    });
    await press('Look for it');
    expect(done()).toHaveLength(3);
  });

  describe('that is given another run', () => {
    const can = ['check', 'look', 'createAgain'] as const;
    const of = (id: string) => view(id, { open: false, outcome: 'unknown', can });
    const both = async () => {
      const onCreateAgain = vi.fn();
      held[PLUGIN] = [entry(of('a')), entry(of('b'))];
      const line = (id: string) => (
        <MenuHost>
          <Line run={of(id)} onCreateAgain={onCreateAgain} />
        </MenuHost>
      );
      const { rerender } = render(line('a'));
      await settle();
      const change = async () => {
        rerender(line('b'));
        await settle();
      };

      return { change, onCreateAgain };
    };

    it('has no menu of the first any more', async () => {
      const { change, onCreateAgain } = await both();
      await press('More actions');
      await change();
      expect(screen.queryByRole('menuitem')).toBeNull();
      await press('More actions');
      await act(async () => {
        screen.getByRole('menuitem', { name: 'Create again' }).click();
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(onCreateAgain).toHaveBeenCalledExactlyOnceWith('b');
    });

    it('says no error of the first, and acts for the plugin of the page', async () => {
      const { change } = await both();
      const reply = Promise.withResolvers<unknown>();
      host.call.mockReturnValueOnce(reply.promise);
      await press('Look for it');
      await change();
      expect(
        screen.getByRole('button', { name: 'Look for it' }).getAttribute('aria-busy'),
      ).toBeNull();
      await act(async () => {
        reply.reject(
          new Error(
            JSON.stringify({ type: 'omniview:x', title: 'No', status: 503, detail: 'No.' }),
          ),
        );
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.queryByText('No.')).toBeNull();
      await press('Look for it');
      expect(done().at(-1)).toEqual([PLUGIN, { run: 'b', do: 'look' }]);
    });
  });

  it('Open and Create again are the page’s', async () => {
    const reference = {
      address: { provider: 'p', authority: 'a', type: 'widgets', id: 'a', scope: [] },
    };
    const onOpen = vi.fn();
    const onCreateAgain = vi.fn();
    await draw(view('a', { can: ['open', 'createAgain'], reference }), { onOpen, onCreateAgain });
    await press('Open');
    expect(onOpen).toHaveBeenCalledExactlyOnceWith(reference);
    await press('Create again');
    expect(onCreateAgain).toHaveBeenCalledExactlyOnceWith('a');
    expect(done()).toEqual([]);
  });

  it('has no button that nobody serves: no handler, or no object to open', async () => {
    await draw(view('a', { can: ['open', 'createAgain'] }), { onOpen: vi.fn() });
    expect(screen.queryAllByRole('button')).toEqual([]);
  });

  it('says why a press did nothing, in the words of the host', async () => {
    await draw(view('a', { can: ['check'] }));
    host.call.mockRejectedValueOnce(
      new Error(
        JSON.stringify({
          type: 'omniview:x',
          title: 'Unavailable',
          status: 503,
          detail: 'The run could not be checked.',
        }),
      ),
    );
    await press('Check again');
    expect(screen.getByText('The run could not be checked.')).toBeTruthy();
    await press('Check again');
    expect(screen.queryByText('The run could not be checked.')).toBeNull();
  });
});
