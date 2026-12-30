import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActivityFeed } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { OperationsBody } from '../../panel/operations/OperationsBody';
import { names, task } from '../../panel/operations/testing';
import { LeftOpenRow } from './LeftOpenRow';
import {
  createLeftOpen,
  type LeftOpenApi,
  type LeftOpenDeps,
} from '../../../plugins/host/leftopen/model';
import type { LeftOpenEntry } from './types';

const nothing = (): void => undefined;
const row = () => screen.getAllByRole('button', { name: /^Dismiss/ })[0].parentElement!;
const dismissals = () => screen.queryAllByRole('button', { name: /^Dismiss/ });
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: () => 600,
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: () => 1100,
});

afterEach(cleanup);

const reference = {
  address: { provider: 'acme', authority: 'a', type: 'tasks', id: 'nightly', scope: [] },
};
const entry = (patch: Partial<LeftOpenEntry> = {}): LeftOpenEntry => ({
  id: 'e1',
  state: 'open',
  since: new Date().toISOString(),
  at: new Date(Date.now() - 50 * 3_600_000).toISOString(),
  who: { kind: 'person', label: 'You' },
  plugin: 'acme',
  connection: { id: 'c', name: 'prod-eu' },
  action: { id: 'hold', label: 'Pause' },
  reverse: { id: 'release', label: 'Resume' },
  object: { type: 'tasks', scope: [{ dimension: 'space', value: 'shop' }], name: 'nightly-report' },
  runId: 'r',
  target: { reference, route: { connection: 'c' } },
  ...patch,
});

const draw = (props: Partial<Parameters<typeof LeftOpenRow>[0]> = {}) =>
  render(<LeftOpenRow entry={entry()} onDismiss={vi.fn()} {...props} />);

describe('a row of what was left open', () => {
  it('says the action, the object, where and how old, and offers the opposite by its own name', () => {
    const onRun = vi.fn();
    draw({ onRun });
    expect(row()).toHaveTextContent('Pausenightly-reportprod-eu / shop2 dResume');
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(onRun).toHaveBeenCalledOnce();
  });

  it.each([
    ['2026-12-26T14:02:00', 'Not read since 2:02 PM'],
    ['2026-12-25T23:59:00', 'Not read since Fri 11:59 PM'],
    ['2026-12-01T10:00:00', 'Not read since Dec 1, 10:00 AM'],
  ])('says since when it was not read: %s', (since, said) => {
    vi.useFakeTimers({ now: new Date('2026-12-26T14:30:00') });
    draw({ entry: entry({ state: 'not_read', since, target: undefined }) });
    expect(row()).toHaveTextContent(said);
    vi.useRealTimers();
  });

  it('keeps the button off with the reason, and draws none where the opposite cannot be run', () => {
    const onRun = vi.fn();
    draw({ onRun, offReason: 'Not permitted.' });
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(onRun).not.toHaveBeenCalled();
    cleanup();
    draw({ onRun, entry: entry({ state: 'not_known', target: undefined }) });
    expect(screen.queryByRole('button', { name: 'Resume' })).toBeNull();
    expect(row()).toHaveTextContent('Not known');
  });
});

describe('the store of what was left open', () => {
  const listing = (entries: readonly LeftOpenEntry[], dropped = 0) => ({
    entries,
    dropped,
    unsaved: false,
  });
  const api = (lists: ReadonlyArray<() => Promise<ReturnType<typeof listing>>>) => {
    let changed = nothing;
    let at = 0;
    const made: LeftOpenApi = {
      list: async () => lists[at++]?.() ?? Promise.resolve(listing([])),
      dismiss: async () => undefined,
      subscribe: (listener) => {
        changed = listener;
        return () => {
          changed = nothing;
        };
      },
    };
    return {
      made,
      change: () => {
        changed();
      },
    };
  };

  it('takes the newest read, whichever answers last, and keeps what it holds when a read fails', async () => {
    let late: (value: ReturnType<typeof listing>) => void = nothing;
    const { made, change } = api([
      async () =>
        new Promise((resolve) => {
          late = resolve;
        }),
      async () => Promise.resolve(listing([entry({ id: 'new' })])),
      async () => Promise.reject(new Error('down')),
    ]);
    const store = createLeftOpen({ api: made, fail: vi.fn() });
    vi.spyOn(console, 'warn').mockImplementation(nothing);
    store.subscribe(nothing);
    change();
    await vi.waitFor(() => {
      expect(store.getSnapshot().map((row) => row.entry.id)).toEqual(['new']);
    });
    late(listing([entry({ id: 'old' })]));
    change();
    await vi.waitFor(() => {
      expect(console.warn).toHaveBeenCalled();
    });
    expect(store.getSnapshot().map((row) => row.entry.id)).toEqual(['new']);
  });
});

describe('Left open in Activity', () => {
  const body = (entries: readonly LeftOpenEntry[]) => {
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push([]);
    const leftOpen = createLeftOpen({
      api: {
        list: async () => ({ entries, dropped: 0, unsaved: false }),
        dismiss: async () => undefined,
        subscribe: () => nothing,
      },
      fail: vi.fn(),
    });
    render(
      <OperationsBody
        finding={() => null}
        operations={operations}
        open={vi.fn()}
        leftOpen={leftOpen}
      />,
    );
    return leftOpen;
  };

  it('is a filter that lists what is open, where no run is left', async () => {
    body([entry()]);
    fireEvent.click(await screen.findByRole('radio', { name: /^Left open/ }));
    expect(screen.getByRole('region', { name: 'Left open' })).toHaveTextContent('nightly-report');
  });

  it('is nowhere while nothing is open', async () => {
    const store = body([]);
    await act(async () => undefined);
    expect(store.getSnapshot()).toEqual([]);
    expect(screen.queryByRole('radio', { name: /^Left open/ })).toBeNull();
    expect(screen.getByText('No activity')).toBeInTheDocument();
  });
});

describe('the cases of the host', () => {
  /** One host's list that windows read, and tell each other of. */
  const host = (first: readonly LeftOpenEntry[], dropped = 0, unsaved = false) => {
    let entries = first;
    const windows = new Set<() => void>();
    const api: LeftOpenApi = {
      list: async () => ({ entries, dropped, unsaved }),
      dismiss: async (id) => {
        if (!entries.some((one) => one.id === id)) {
          throw new Error('There is no such entry.');
        }

        entries = entries.filter((one) => one.id !== id);
        for (const changed of windows) {
          changed();
        }
      },
      subscribe: (changed) => {
        windows.add(changed);
        return () => {
          windows.delete(changed);
        };
      },
    };
    return api;
  };

  const opened = async (
    api: LeftOpenApi,
    actions?: LeftOpenDeps['actions'],
    records: Parameters<ReturnType<typeof createActivityFeed>['push']>[0] = [],
  ) => {
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push(records);
    const fail = vi.fn();
    const store = createLeftOpen({ api, actions, fail });
    render(
      <OperationsBody
        finding={() => null}
        operations={operations}
        open={vi.fn()}
        leftOpen={store}
      />,
    );
    fireEvent.click(await screen.findByRole('radio', { name: /^Left open/ }));
    return { store, fail };
  };

  /** The action host as far as the store asks it: one catalog with the opposite in it. */
  const actionsWith = (disabledReason?: string) => {
    const runAction = vi.fn(async () => undefined);
    const item = { descriptor: { id: 'release', label: 'Resume' }, disabledReason };
    const actions = {
      store: {
        retain: () => () => undefined,
        subscribe: () => () => undefined,
        items: () => [item],
        current: () => true,
        requestAccess: () => () => undefined,
      },
      runner: { runAction },
      connectionReady: () => true,
      subscribe: () => () => undefined,
    };
    return { actions: actions as unknown as NonNullable<LeftOpenDeps['actions']>, runAction };
  };

  it('names the agent that suspended it, and runs the opposite as the action it is', async () => {
    const { actions, runAction } = actionsWith();
    await opened(host([entry({ who: { kind: 'agent', label: 'Claude Code' } })]), actions);
    expect(row().getAttribute('data-ov-tip')).toBe('Claude Code');
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(runAction).toHaveBeenCalledOnce();
  });

  it('says since when a connection that is off was not read, with no button', async () => {
    await opened(host([entry({ state: 'not_read', target: undefined })]), actionsWith().actions);
    expect(row()).toHaveTextContent(/Not read since \d+:\d\d [AP]M/);
    expect(screen.queryByRole('button', { name: 'Resume' })).toBeNull();
  });

  it('keeps the entry and does not run where the right to resume is missing', async () => {
    const { actions, runAction } = actionsWith('Not permitted.');
    await opened(host([entry()]), actions);
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(runAction).not.toHaveBeenCalled();
    expect(row()).toBeInTheDocument();
  });

  it('takes a dismissed row out of both windows, and a second dismiss of it is no failure', async () => {
    const api = host([entry(), entry({ id: 'e2' })]);
    const other = createLeftOpen({ api, fail: vi.fn() });
    other.subscribe(() => undefined);
    const { store, fail } = await opened(api);
    fireEvent.click(dismissals()[0]);
    await vi.waitFor(() => {
      expect(dismissals()).toHaveLength(1);
      expect(other.getSnapshot()).toHaveLength(1);
    });
    await act(async () => {
      void store.dismiss(entry());
    });
    expect(fail).not.toHaveBeenCalled();
  });

  it('draws only the rows in view of 500, and says how many were let go', async () => {
    await opened(
      host(
        Array.from({ length: 500 }, (_, at) => entry({ id: `e${String(at)}` })),
        3,
      ),
    );
    expect(dismissals().length).toBeGreaterThan(0);
    expect(dismissals().length).toBeLessThan(100);
    expect(screen.getByText('3 dropped')).toBeInTheDocument();
  });

  it('says that the list was not saved, even where nothing is in it', async () => {
    await opened(host([], 0, true));
    expect(screen.getByText('Not saved')).toBeInTheDocument();
  });

  it('keeps the age current', async () => {
    vi.useFakeTimers({ now: Date.parse('2026-12-26T12:00:00Z') });
    draw({ entry: entry({ at: '2026-12-26T11:59:00Z' }) });
    expect(row()).toHaveTextContent('1 min');
    await act(async () => vi.advanceTimersByTimeAsync(120_000));
    expect(row()).toHaveTextContent('3 min');
    vi.useRealTimers();
  });

  it('moves the focus to the next row, and after the last to the filter', async () => {
    await opened(host([entry(), entry({ id: 'e2' })]), undefined, [
      task('t', { title: 'Task', at: 1 }),
    ]);
    dismissals()[0].focus();
    fireEvent.click(dismissals()[0]);
    await vi.waitFor(() => {
      expect(document.activeElement).toBe(dismissals()[0]);
      expect(dismissals()).toHaveLength(1);
    });
    fireEvent.click(dismissals()[0]);
    await vi.waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('radio', { name: 'All' }));
    });
  });

  it('keeps the focus in the tool when the last row of all is dismissed', async () => {
    await opened(host([entry()]));
    dismissals()[0].focus();
    fireEvent.click(dismissals()[0]);
    await vi.waitFor(() => {
      expect(screen.getByText('No activity')).toBeInTheDocument();
      expect(document.activeElement).not.toBe(document.body);
    });
  });

  it('is one Tab stop whose arrows go from row to row, and says at the object who did it', async () => {
    await opened(
      host([entry({ who: { kind: 'agent', label: 'Claude Code' } }), entry({ id: 'e2' })]),
      actionsWith().actions,
    );
    const names = () => screen.getAllByRole('button', { name: 'nightly-report' });
    expect(names()[0].getAttribute('aria-description')).toBe('Claude Code');
    names()[0].focus();
    fireEvent.keyDown(names()[0], { key: 'ArrowDown' });
    expect(document.activeElement).toBe(names()[1]);
    fireEvent.keyDown(names()[1], { key: 'ArrowRight' });
    expect(document.activeElement).toHaveAccessibleName('Resume');
  });

  it('reads again after a read that failed, with growing pauses', async () => {
    vi.useFakeTimers();
    vi.spyOn(console, 'warn').mockImplementation(nothing);
    const list = vi
      .fn<LeftOpenApi['list']>()
      .mockRejectedValueOnce(new Error('down'))
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValue({ entries: [entry()], dropped: 0, unsaved: false });
    const store = createLeftOpen({
      api: { list, dismiss: async () => undefined, subscribe: () => nothing },
      fail: vi.fn(),
    });
    const stop = store.subscribe(nothing);
    await vi.advanceTimersByTimeAsync(1000);
    expect(list).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1000);
    expect(list).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1000);
    expect(store.getSnapshot()).toHaveLength(1);
    stop();
    vi.useRealTimers();
  });

  it('keeps saying that activity could not be read while a row is left open', async () => {
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push([], 'Activity is down.');
    render(
      <OperationsBody
        finding={() => null}
        operations={operations}
        open={vi.fn()}
        leftOpen={createLeftOpen({ api: host([entry()]), fail: vi.fn() })}
      />,
    );
    await screen.findByRole('radio', { name: /^Left open/ });
    expect(screen.getByRole('alert')).toHaveTextContent("Couldn't read activity");
  });

  it('shows its filter when it was chosen from elsewhere before Activity was opened', async () => {
    const store = createLeftOpen({ api: host([entry()]), fail: vi.fn() });
    store.choose(true);
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    render(
      <OperationsBody
        finding={() => null}
        operations={operations}
        open={vi.fn()}
        leftOpen={store}
      />,
    );
    expect(await screen.findByRole('region', { name: 'Left open' })).toBeInTheDocument();
  });
});
