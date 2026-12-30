import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActivityBinding } from './ActivityIndicator';
import { activity } from './activity';
import { installPopover, teardown } from './notices/testing';
import {
  createActivityFeed,
  type ActivityRecordLike,
  type StopAsked,
  type TaskState,
} from './panel/activity';
import { createOperations, OPERATIONS_TOOL, OPERATIONS_TOOL_ID } from './panel/operations';
import { names } from './panel/operations/testing';
import { staticPanel } from './panel/testing';
import { StaticShell } from './testing';

// jsdom has no `showModal`, which a dialog uses.
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.open = true;
};

afterEach(teardown);

const NAME = /^Activity/;
const bar = () => within(screen.getByRole('contentinfo', { name: 'Status bar' }));
/** The indicator, and not the word of the panel's tool beside it. */
const triggers = () =>
  bar()
    .queryAllByRole('button', { name: NAME })
    .filter((one) => one.dataset.toolId === undefined);
const trigger = () => triggers()[0];
const list = () => within(screen.getByRole('dialog', { name: NAME }));

function record(
  id: string,
  state: TaskState,
  over: Partial<ActivityRecordLike> = {},
): ActivityRecordLike {
  const now = new Date().toISOString();
  return {
    id,
    kind: 'task',
    severity: 'info',
    createdAt: now,
    finishedAt: state === 'running' ? undefined : now,
    actor: { kind: 'you' },
    source: {
      pluginID: 'alpha',
      connectionID: 'c-1',
      resource: {
        route: { connection: 'c-1' },
        reference: {
          address: {
            provider: 'p',
            authority: '',
            type: 'service',
            scope: [{ dimension: 'zone', value: 'z' }],
            id,
          },
        },
      },
    },
    action: { id: 'restart', label: 'Restart', scope: 'instance', effect: 'write', digest: '' },
    presentation: { title: 'Restart', message: state === 'failed' ? 'Image not found' : undefined },
    task: { state, cancellation: 'unsupported' },
    visibility: { read: false },
    ...over,
  };
}

function mount(
  records: readonly ActivityRecordLike[],
  keep = true,
  cancel = vi.fn(async (): Promise<ActivityRecordLike | undefined> => undefined),
  askStop = async (_id: string): Promise<StopAsked | undefined> => ({ id: 'q-1' }),
) {
  installPopover();
  const change = (id: string, visibility: ActivityRecordLike['visibility']) => {
    control.push(
      control.feed.getSnapshot().map((row) => (row.id === id ? { ...row, visibility } : row)),
    );
  };

  const control = createActivityFeed({
    askStop,
    cancel,
    markRead: async (ids) => {
      ids.forEach((id) => {
        change(id, { read: true });
      });
    },
    clear: async (id) => {
      if (!keep) {
        throw new Error('no');
      }

      change(id, { read: false, toastDismissed: true });
    },
    restore: async (id) => {
      change(id, { read: false });
    },
  });
  const operations = createOperations({
    feed: control.feed,
    resolve: { ...names().resolve, shows: () => true },
  });
  operations.attach();
  control.push(records);
  const open = vi.fn<ActivityBinding['open']>();
  const clearFailed = vi.fn();
  const panel = staticPanel({ tools: [OPERATIONS_TOOL] });
  render(
    <StaticShell
      registration={{ plugin: { name: 'Acme' } }}
      panel={panel}
      activity={{ operations, open, clearFailed }}
    />,
  );
  return { push: control.push, open, clearFailed, panel, cancel };
}

it('shows nothing where all that ended is a read that nobody asked for', () => {
  mount([
    record('a', 'succeeded', {
      actor: { kind: 'agent' },
      action: { id: 'look', label: 'Look', scope: 'instance', effect: 'read', digest: '' },
    }),
  ]);
  expect(triggers()).toEqual([]);
});

it('counts what Show all has more, with the reads that the list leaves out', async () => {
  mount([
    record('mine', 'succeeded'),
    record('a', 'succeeded', {
      actor: { kind: 'agent' },
      action: { id: 'look', label: 'Look', scope: 'instance', effect: 'read', digest: '' },
    }),
  ]);
  await userEvent.click(trigger());
  expect(await screen.findByRole('button', { name: 'Show all · 1 more' })).toBeVisible();
});

it('shows nothing when nothing was ever done', () => {
  mount([]);
  expect(triggers()).toEqual([]);
});

describe('Stop', () => {
  const runs = (
    cancellation: 'unsupported' | 'available' | 'requested',
    state: TaskState = 'running',
  ) => [record('web', state, { task: { state, cancellation } })];
  /** The question comes once the host has answered, and takes the focus after it is drawn. */
  const question = async (name = 'Stop “Restart web”?') => {
    const dialog = await screen.findByRole('dialog', { name });
    await waitFor(() => {
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
    });
    return dialog;
  };

  it('asks first, in this window, and stops the run once', async () => {
    const user = userEvent.setup();
    const { cancel, push } = mount(runs('available'));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    await user.click(within(await question()).getByRole('button', { name: 'Cancel' }));
    expect(cancel).not.toHaveBeenCalled();
    expect(trigger()).toHaveFocus();

    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    await user.click(within(await question()).getByRole('button', { name: 'Stop' }));
    expect(cancel).toHaveBeenCalledExactlyOnceWith('web', 'q-1');
    act(() => {
      push(runs('requested'));
    });
    await user.click(trigger());
    expect(list().getByRole('listitem')).toHaveTextContent('Stopping…');
    expect(list().getByRole('button', { name: 'Stop Restart web' })).toHaveAccessibleDescription(
      'Stopping…',
    );
    // The plugin has not heard of it: nothing is stopping yet.
    act(() => {
      push(runs('requested').map((record) => ({ ...record, stopPending: true })));
    });
    expect(list().getByRole('listitem')).toHaveTextContent('Stop asked');
  });

  it('is one press and no question where it only ends the watching, and the row says what goes on', async () => {
    const user = userEvent.setup();
    const task = {
      state: 'running' as const,
      cancellation: 'available' as const,
      cancelEffect: 'detach' as const,
    };
    const cancel = vi.fn(async (): Promise<ActivityRecordLike | undefined> => undefined);
    const { push } = mount([record('web', 'running', { task })], true, cancel, async () => ({
      id: '',
      none: true,
    }));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop watching Restart web' }));
    await waitFor(() => {
      expect(cancel).toHaveBeenCalledExactlyOnceWith('web', '');
    });
    expect(screen.queryByRole('dialog', { name: /^Stop/ })).not.toBeInTheDocument();
    act(() => {
      push([
        record('web', 'cancelled', {
          unfollowed: true,
          presentation: { title: 'Restart web', message: 'What it started goes on.' },
        }),
      ]);
    });
    expect(list().getByRole('listitem')).toHaveTextContent('Not watched');
    expect(list().getByRole('listitem')).toHaveTextContent('Goes on in north');
  });

  it('asks where the host asks, whatever the row says', async () => {
    const user = userEvent.setup();
    const task = {
      state: 'running' as const,
      cancellation: 'available' as const,
      cancelEffect: 'detach' as const,
    };
    const cancel = vi.fn(async (): Promise<ActivityRecordLike | undefined> => undefined);
    mount(
      [record('web', 'running', { task }), record('all', 'running', { task, batchSize: 2 })],
      true,
      cancel,
    );
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart all' }));
    const batch = within(await question('Stop “Restart all”?'));
    expect(batch.getByText('What has begun goes on.')).toBeInTheDocument();
    await user.click(batch.getByRole('button', { name: 'Cancel' }));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop watching Restart web' }));
    expect(await question('Stop watching “Restart web”?')).toBeInTheDocument();
    expect(cancel).not.toHaveBeenCalled();
  });

  it('leaves the question to the host where that asks in a window of its own, and says so until it is answered', async () => {
    const user = userEvent.setup();
    const answer = Promise.withResolvers<ActivityRecordLike | undefined>();
    const cancel = vi.fn(async (): Promise<ActivityRecordLike | undefined> => answer.promise);
    const asked = Promise.withResolvers<StopAsked>();
    mount(runs('available'), true, cancel, async () => asked.promise);
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    expect(
      screen.queryByRole('dialog', { name: 'Stop “Restart web”?' }),
      'not before it is known who asks',
    ).not.toBeInTheDocument();
    await act(async () => {
      asked.resolve({ id: 'q-2', apart: true });
    });
    await waitFor(() => {
      expect(cancel).toHaveBeenCalledExactlyOnceWith('web', 'q-2');
    });
    expect(screen.queryByRole('dialog', { name: 'Stop “Restart web”?' })).not.toBeInTheDocument();
    await user.click(trigger());
    expect(list().getByRole('listitem')).toHaveTextContent('Running');
    expect(list().getByRole('listitem')).not.toHaveTextContent('Stopping…');
    expect(list().getByRole('button', { name: 'Stop Restart web' })).toHaveAccessibleDescription(
      'Waiting for your answer',
    );
    await act(async () => {
      answer.resolve(undefined);
    });
    expect(
      list().getByRole('button', { name: 'Stop Restart web' }),
      'the person said no',
    ).not.toHaveAccessibleDescription('Waiting for your answer');
  });

  it('is of the attempt it was pressed for', async () => {
    const user = userEvent.setup();
    const first = {
      ...record('web', 'running', { task: { state: 'running', cancellation: 'available' } }),
      retryRootId: 'web',
      attempt: 1,
    };
    const { push } = mount([first]);
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    await question();
    act(() => {
      push([
        { ...first, task: { state: 'failed', cancellation: 'unsupported' } },
        { ...first, id: 'again', attempt: 2 },
      ]);
    });
    expect(await question()).toHaveTextContent('It has ended.');
  });

  it('says that the run has ended while it asked', async () => {
    const user = userEvent.setup();
    const { cancel, push } = mount(runs('available'));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    await question();
    act(() => {
      push(runs('unsupported', 'succeeded'));
    });
    expect(await question()).toHaveTextContent('It has ended.');
    expect(
      within(await question()).queryByRole('button', { name: 'Stop' }),
    ).not.toBeInTheDocument();
    expect(cancel).not.toHaveBeenCalled();
  });

  it('asks nothing more of a run that another window stopped while it asked', async () => {
    const user = userEvent.setup();
    const { cancel, push } = mount(runs('available'));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Stop Restart web' }));
    await question();
    act(() => {
      push(runs('requested'));
    });
    await user.click(within(await question()).getByRole('button', { name: 'Stop' }));
    expect(cancel).not.toHaveBeenCalled();
  });

  it('is not there for a run that has none', async () => {
    const user = userEvent.setup();
    mount(runs('unsupported'));
    await user.click(trigger());
    expect(list().queryByRole('button', { name: /^Stop/ })).not.toBeInTheDocument();
  });
});

describe('a failed operation', () => {
  it('is counted until its object was opened, and stays in the list', async () => {
    const user = userEvent.setup();
    const { open } = mount([record('web', 'failed'), record('api', 'running')]);
    expect(trigger()).toHaveAccessibleName(
      /^Activity: Restart web north failed \d+:\d\d [AP]M, 1 running$/,
    );
    expect(trigger()).toHaveAccessibleDescription('Image not found');
    await user.click(trigger());
    expect(
      list()
        .getAllByRole('listitem')
        .map((row) => row.getAttribute('data-activity')),
    ).toEqual(['api', 'web']);
    expect(list().getByRole('button', { name: /^Restart web, north \/ z,/ })).toHaveTextContent(
      'north / z',
    );
    await user.click(list().getByRole('button', { name: /^Restart web/ }));
    expect(open.mock.calls.map(([subject]) => subject)).toEqual([
      {
        kind: 'resource',
        plugin: 'alpha',
        connection: 'c-1',
        address: {
          provider: 'p',
          type: 'service',
          id: 'web',
          scope: [{ dimension: 'zone', value: 'z' }],
        },
      },
    ]);
    expect(screen.queryByRole('dialog', { name: NAME })).toBeNull();
    expect(trigger()).toHaveAccessibleName(/^Activity: Restart api/);
    await user.click(trigger());
    expect(list().getByRole('button', { name: 'Clear Restart web' })).toBeInTheDocument();
  });

  it('leaves the bar when it is cleared, stays in the open list, and comes back with Undo on the button that has the focus', async () => {
    const user = userEvent.setup();
    mount([record('web', 'failed'), record('api', 'failed')]);
    await user.click(trigger());
    const [button] = list().getAllByRole('button', { name: /^Clear Restart/ });
    const name = button.getAttribute('aria-label')!;
    button.focus();
    await user.keyboard('{Enter}');
    expect(list().getAllByRole('listitem')).toHaveLength(2);
    expect(button).toHaveFocus();
    expect(button).toHaveAccessibleName(`Undo ${name[0].toLowerCase()}${name.slice(1)}`);
    await user.keyboard('{Enter}');
    expect(button).toHaveAccessibleName(name);
  });

  it('can be brought back for some seconds after the list was closed', async () => {
    const user = userEvent.setup();
    mount([record('web', 'failed'), record('api', 'failed')]);
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Clear 2' }));
    expect(trigger()).toHaveAccessibleName('Activity');
    await user.keyboard('{Escape}');
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Undo clear' }));
    expect(list().getByRole('button', { name: 'Clear 2' })).toBeInTheDocument();
  });

  it('keeps Clear for the rest when two were cleared one by one', async () => {
    const user = userEvent.setup();
    mount(['a', 'b', 'c', 'd'].map((id) => record(id, 'failed')));
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Clear Restart a' }));
    await user.click(list().getByRole('button', { name: 'Clear Restart b' }));
    expect(list().getByRole('button', { name: 'Undo clear' })).toBeInTheDocument();
    await user.click(list().getByRole('button', { name: 'Clear 2' }));
    expect(list().queryByRole('button', { name: /^Clear/ })).toBeNull();
  });

  it('says how many came since the list was opened, and leaves them out of Clear', async () => {
    const user = userEvent.setup();
    const before = [record('web', 'failed'), record('api', 'failed')];
    const { push } = mount(before);
    await user.click(trigger());
    act(() => {
      push([record('later', 'failed'), ...before]);
    });
    expect(list().getAllByRole('listitem').at(-1)).toHaveTextContent('Restart later');
    expect(list().getByRole('button', { name: '1 new' })).toBeInTheDocument();
    expect(list().getByRole('button', { name: 'Clear 2' })).toBeInTheDocument();
  });

  it('leaves when a later run succeeds, which the bar then names', () => {
    const { push } = mount([
      record('web', 'failed', { createdAt: new Date(Date.now() - 60_000).toISOString() }),
    ]);
    act(() => {
      push([
        record('web', 'failed', { createdAt: new Date(Date.now() - 60_000).toISOString() }),
        { ...record('web', 'succeeded'), id: 'again' },
      ]);
    });
    expect(trigger()).toHaveAccessibleName(
      /^Activity: Restart web north succeeded \d+:\d\d [AP]M$/,
    );
  });

  it('stays, and the window is told, when the host does not keep the clear', async () => {
    const user = userEvent.setup();
    const { clearFailed } = mount([record('web', 'failed'), record('api', 'failed')], false);
    await user.click(trigger());
    await user.click(list().getByRole('button', { name: 'Clear 2' }));
    expect(clearFailed).toHaveBeenCalledExactlyOnceWith(2, 'clear');
    expect(list().getByRole('button', { name: 'Clear 2' })).toBeInTheDocument();
  });
});

describe('what a run that goes on says of itself', () => {
  const said = 'web-1 waits for budget web-budget, +2';
  const waiting = (progress?: ActivityRecordLike['presentation']['progress']) =>
    record('web', 'running', { presentation: { title: 'Restart', message: said, progress } });

  it('is in the bar and in its row where there is no count', async () => {
    mount([waiting()]);
    expect(trigger()).toHaveAccessibleName(`Activity: Restart web north ${said}`);
    await userEvent.setup().click(trigger());
    expect(list().getByText(said)).toHaveAttribute('data-ov-clip');
    expect(list().getByRole('button', { name: /Running, web-1 waits/ })).toBeInTheDocument();
  });

  it('gives way to the count', () => {
    mount([waiting({ kind: 'units', current: '3', total: '5', unit: 'items' })]);
    expect(trigger()).toHaveAccessibleName('Activity: Restart web north 3 of 5 items');
  });
});

it('says nothing of a success after ten minutes', () => {
  mount([
    record('web', 'succeeded', { finishedAt: new Date(Date.now() - 11 * 60_000).toISOString() }),
  ]);
  expect(trigger()).toHaveAccessibleName('Activity');
});

it('goes from row to row with the arrows, and every control is a Tab stop', async () => {
  const user = userEvent.setup();
  mount([record('web', 'failed'), record('api', 'running'), record('db', 'running')]);
  await user.click(trigger());
  await user.tab();
  const at = () => document.activeElement?.closest('li')?.textContent ?? '';
  const first = at();
  await user.keyboard('{End}');
  expect(at()).toContain('Restart web');
  await user.keyboard('{Home}{ArrowDown}{ArrowDown}');
  expect(at()).toContain('Restart web');
  await user.keyboard('{ArrowUp}{ArrowUp}');
  expect(at()).toBe(first);
  expect(
    list()
      .getAllByRole('button')
      .every((button) => button.getAttribute('tabindex') === '0'),
  ).toBe(true);
  await user.keyboard('{Escape}');
  expect(trigger()).toHaveFocus();
});

it('lists eight of 300 and leads to the tool for the rest', async () => {
  const user = userEvent.setup();
  const { panel } = mount(
    Array.from({ length: 300 }, (_, index) =>
      record(`s-${String(index)}`, index < 12 ? 'failed' : 'running'),
    ),
  );
  expect(trigger()).toHaveAccessibleName('Activity: 12 failed, 288 running');
  await user.click(trigger());
  expect(list().getAllByRole('listitem')).toHaveLength(8);
  await user.click(list().getByRole('button', { name: 'Show all · 292 more' }));
  expect(panel.store.getSnapshot()).toMatchObject({ open: true, tool: OPERATIONS_TOOL_ID });
});

// Last: the window keeps what its own work came to for as long as it lives.
const ROW = 40;
/** The list is `rows` rows high, as its style makes it five. jsdom measures nothing. */
const measure = (rows = 5) =>
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function rect(
    this: HTMLElement,
  ) {
    const region = this.closest('ul');
    return this.tagName === 'LI' && region !== null
      ? new DOMRect(0, 300 + [...region.children].indexOf(this) * ROW - region.scrollTop, 100, ROW)
      : new DOMRect(0, 300, 100, rows * ROW);
  });
const failed = (count: number) =>
  Array.from({ length: count }, (_, index) =>
    record(`r${String(index)}`, 'failed', {
      finishedAt: new Date(Date.now() - index * 1000).toISOString(),
    }),
  );
const wait = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

const front = (isInFront: boolean) => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(isInFront);
  fireEvent(window, new Event(isInFront ? 'focus' : 'blur'));
};

describe('what the list has shown', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    measure();
    front(true);
  });

  it('is read after a second in sight, and no row below it is', () => {
    mount(failed(40));
    fireEvent.click(trigger());
    expect(list().getAllByRole('listitem')).toHaveLength(8);
    wait(999);
    expect(trigger()).toHaveTextContent('40 failed');
    wait(1);
    expect(trigger()).toHaveTextContent('35 failed');
    wait(10_000);
    expect(trigger()).toHaveTextContent('35 failed');

    const region = list().getByRole('list');
    region.scrollTop = 3 * ROW;
    fireEvent.scroll(region);
    wait(1000);
    expect(trigger()).toHaveTextContent('32 failed');
  });

  it('leaves a stalled run in the bar, however long it was in sight, and its end unread', () => {
    const stalled = {
      ...record('web', 'running'),
      run: { revision: 1, blocked: true, stalled: true },
    };
    const { push } = mount([stalled]);
    fireEvent.click(trigger());
    wait(10_000);
    expect(trigger()).toHaveTextContent('stalled');
    fireEvent.click(trigger());
    act(() => {
      push([record('web', 'failed', { finishedAt: new Date().toISOString() })]);
    });
    expect(trigger()).toHaveAccessibleName(/failed/u);
  });

  it('is not read by a look of less than a second, nor by several of them', () => {
    mount(failed(1));
    for (let look = 0; look < 3; look += 1) {
      fireEvent.click(trigger());
      wait(600);
      fireEvent.click(trigger());
      wait(600);
    }

    expect(trigger()).toHaveAccessibleName(/^Activity: Restart r0 north failed/);
  });

  it('is not read in a window that is not in front', () => {
    mount(failed(1));
    fireEvent.click(trigger());
    wait(600);
    front(false);
    wait(10_000);
    expect(trigger()).toHaveAccessibleName(/^Activity: Restart r0 north failed/);
    front(true);
    wait(999);
    expect(trigger()).toHaveAccessibleName(/^Activity: Restart r0 north failed/);
    wait(1);
    expect(trigger()).toHaveAccessibleName('Activity');
  });

  it('counts one that came while it was open, until that was in sight for its own second', () => {
    const before = failed(5);
    const { push } = mount(before);
    fireEvent.click(trigger());
    wait(1000);
    act(() => {
      push([
        record('late', 'failed'),
        ...before.map((row) => ({ ...row, visibility: { read: true } })),
      ]);
    });
    wait(5000);
    expect(trigger()).toHaveAccessibleName(/^Activity: Restart late north failed/);
    const region = list().getByRole('list');
    region.scrollTop = ROW;
    fireEvent.scroll(region);
    wait(1000);
    expect(trigger()).toHaveAccessibleName('Activity');
  });
});

it("keeps this window's work visible through its end, ticking only while running details are on screen", async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'performance', 'Date'] });
  installPopover();
  render(<StaticShell registration={{ plugin: { name: 'Acme' } }} />);
  const idle = vi.getTimerCount();
  const task = await act(() => activity.start('Read records', 'c-1'));
  expect(trigger()).toHaveTextContent('Read records');
  expect(vi.getTimerCount()).toBe(idle);
  fireEvent.click(trigger());
  expect(list().getByRole('progressbar', { name: 'Read records' })).not.toHaveAttribute(
    'aria-valuenow',
  );
  act(() => {
    task.update('Scanning', 2, 8);
    vi.advanceTimersByTime(3000);
  });
  expect(trigger()).toHaveAccessibleName('Activity: Read records Scanning · 2 of 8');
  expect(list().getByRole('progressbar')).toHaveAttribute('aria-valuetext', 'Scanning · 2 of 8');
  expect(list().getByText('3 s')).toBeVisible();
  expect(vi.getTimerCount()).toBe(idle + 1);

  act(() => {
    task.finish('failed', 'Connection timed out');
  });
  expect(vi.getTimerCount()).toBe(idle);
  expect(trigger()).toHaveAccessibleName(/^Activity: Read records failed \d+:\d\d [AP]M$/);
  expect(list().getByRole('listitem')).toHaveTextContent(
    /Failed.*Scanning · 2 of 8 · Connection timed out/,
  );
  fireEvent.click(list().getByRole('button', { name: 'Clear Read records' }));
  expect(trigger()).toHaveAccessibleName('Activity');
});

// This window's own work outlives a test, so this one is the last of the file.
it("reads the failures of this window's own work by the same rule", () => {
  vi.useFakeTimers();
  measure();
  front(true);
  mount([]);
  act(() => {
    for (let index = 0; index < 7; index += 1) {
      activity.start(`Read ${String(index)}`, `key-${String(index)}`).finish('failed');
    }
  });
  fireEvent.click(trigger());
  const below = list().getAllByRole('listitem').slice(5);
  expect(trigger()).toHaveTextContent('7 failed');
  wait(1000);
  expect(trigger()).toHaveTextContent(`${String(below.length)} failed`);
  expect(below.length).toBeLessThan(7);
});
