import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler, StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { activity } from '../../activity';
import {
  createActivityFeed,
  type ActivityFeed,
  type ActivityRecordLike,
  type TaskState,
} from '../activity';
import type { OpenSubject } from '../subject';
import { createOperations } from './model';
import { OperationsBody } from './OperationsBody';
import { names, other, T0, task, units, type TaskOptions } from './testing';
import type { CancelFailure, OperationRetry, OperationsDeps } from './types';

// The body of the Operations tool (ch16 S122: "an `H.dataView` over the record store"): the empty words, the table, and the cells of one row, against the real model over the real feed. jsdom lays nothing out, so the table's region
// gets the size a browser would give it (rows are in view) and what is asserted of the layout is what the markup and the stylesheet carry; the measured layout is the probe's.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// jsdom has no `showModal` or `close`, which a dialog uses.
const dialog = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.open = true;
};

dialog.close ??= function close(this: HTMLDialogElement) {
  this.open = false;
};

/** The instant the page reads the clock at: 30 seconds after the records of the tests began. */
const NOW = T0 + 30_000;

/** `error` is the sentence of a failed observation of the activity service: what the provider says when it could not read it. */
function mount(
  records: readonly ActivityRecordLike[] = [],
  options: {
    readonly cancel?: ActivityFeed['cancel'];
    readonly retry?: OperationRetry;
    readonly strict?: boolean;
    readonly error?: string;
    readonly showQuestion?: ActivityFeed['showQuestion'];
  } = {},
) {
  const cancel = vi.fn<ActivityFeed['cancel']>(options.cancel ?? (async () => undefined));
  const markRead = vi.fn<(ids: readonly string[]) => Promise<unknown>>(async () => undefined);
  const control = createActivityFeed({
    cancel,
    markRead,
    clear: async () => undefined,
    restore: async () => undefined,
    showQuestion: options.showQuestion,
  });
  const known = names();
  const failures: CancelFailure[] = [];
  const unanswerable = vi.fn<NonNullable<OperationsDeps['unanswerable']>>();
  const operations = createOperations({
    feed: control.feed,
    resolve: known.resolve,
    retry: options.retry,
    fail: (failure) => {
      failures.push(failure);
    },
    unanswerable,
  });
  operations.attach();
  control.push(records, options.error);
  const read = vi.spyOn(operations, 'markRead');
  const open = vi.fn<OpenSubject>();
  const commits = { count: 0, phases: [] as string[] };
  const tree = (opener: OpenSubject) => (
    <Profiler
      id="operations"
      onRender={(_id, phase) => {
        commits.count += 1;
        commits.phases.push(phase);
      }}
    >
      <OperationsBody finding={() => null} operations={operations} open={opener} />
    </Profiler>
  );
  const wrap = (opener: OpenSubject) =>
    options.strict === true ? <StrictMode>{tree(opener)}</StrictMode> : tree(opener);
  const view = render(wrap(open));
  return {
    ...view,
    operations,
    open,
    cancel,
    feedRead: markRead,
    read,
    known,
    failures,
    unanswerable,
    commits,
    /** The host draws the tool again, with another function to open with. */
    redraw: (opener: OpenSubject) => {
      view.rerender(wrap(opener));
    },
    user: userEvent.setup(),
    push: (next: readonly ActivityRecordLike[], error?: string) => {
      act(() => {
        control.push(next, error);
      });
    },
  };
}

const COLUMNS = [
  'operation',
  'state',
  'progress',
  'target',
  'source',
  'started',
  'actions',
] as const;
type Column = (typeof COLUMNS)[number];

const region = (): HTMLElement => screen.getByRole('region', { name: 'Activity' });

/** The rows of the list, its header and its headings left out, as the names they show. */
const titles = (): Array<string | null | undefined> =>
  [...region().querySelectorAll('[data-run] > :first-child')].map((name) => name.textContent);
const headings = (): Array<string | null> =>
  [...region().querySelectorAll('tbody strong')].map(
    (title) => title.parentElement?.textContent ?? null,
  );

function rowOf(title: string): HTMLTableRowElement {
  const row = screen.getAllByText(title)[0]?.closest('tr');
  if (row == null) {
    throw new Error(`no row titled ${title}`);
  }

  return row;
}

function cell(title: string, column: Column): HTMLElement {
  const found = rowOf(title).querySelectorAll('td')[COLUMNS.indexOf(column)];
  if (found === undefined) {
    throw new Error(`the row ${title} has no ${column} cell`);
  }

  return found;
}

/** What the State cell draws: the role the kit's `Status` gives it, the glyph, the word and the tip. */
function stateOf(title: string) {
  const status = cell(title, 'state').querySelector('[data-ov-role]');
  return {
    role: status?.getAttribute('data-ov-role'),
    glyph: status?.querySelector('svg')?.getAttribute('data-ov-glyph'),
    word: status?.textContent,
    tip: status?.getAttribute('data-ov-tip'),
  };
}

beforeEach(() => {
  // Only the date is faked: the page's age words are read at a known instant and every other timer is the real one.
  vi.useFakeTimers({ now: NOW, toFake: ['Date'] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('with no operation', () => {
  it('says so, and lists the first one when it comes', () => {
    const { push } = mount();
    expect(screen.getByText('No activity')).toBeInTheDocument();
    push([other('a', 'alert')]);
    expect(screen.getByText('No activity')).toBeInTheDocument();
    push([task('t', { title: 'First' })]);
    expect(screen.queryByText('No activity')).not.toBeInTheDocument();
    expect(titles()).toEqual(['First']);
  });
});

describe('when the activity service cannot be observed', () => {
  const SENTENCE = 'The activity service did not answer.';

  it('says so in place of "No operations" when the tool holds no row: its title and the feed\'s sentence, as an alert, and no table', () => {
    mount([], { error: SENTENCE });
    const alert = screen.getByRole('alert');
    expect(within(alert).getByText("Couldn't read activity")).toBeInTheDocument();
    expect(within(alert).getByText(SENTENCE)).toBeInTheDocument();
    expect(screen.queryByText('No activity')).not.toBeInTheDocument();
    expect(
      screen.queryByText('Operations you start and background work from plugins appear here.'),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('is not an alert while the service can be observed: the empty state is a status', () => {
    mount([]);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('No activity');
  });

  it("says what the feed says, whatever the sentence is: nothing of it is the tool's", () => {
    mount([], { error: 'The host is not running (connection refused).' });
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The host is not running (connection refused).',
    );
  });

  it('comes in place of the empty state when the service fails with no row, and goes back to it when the service can be observed again', () => {
    const { push } = mount([]);
    expect(screen.getByText('No activity')).toBeInTheDocument();
    push([], SENTENCE);
    expect(screen.queryByText('No activity')).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(SENTENCE);
    push([]);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByText('No activity')).toBeInTheDocument();
  });

  it('keeps the rows listed when the service fails after it worked: a failed read is not the end of what the window saw', () => {
    const records = [
      task('a', { title: 'Reindexing the catalogue' }),
      task('b', { title: 'Exporting the report', at: 1, state: 'succeeded' }),
    ];
    const { push } = mount(records);
    push(records, SENTENCE);
    expect(titles()).toEqual(['Reindexing the catalogue', 'Exporting the report']);
    expect(screen.queryByText('No activity')).not.toBeInTheDocument();
  });

  it('lists the rows of a window that mounted after the service failed, when the feed holds some', () => {
    mount([task('a', { title: 'Reindexing the catalogue' })], { error: SENTENCE });
    expect(titles()).toEqual(['Reindexing the catalogue']);
  });

  it('makes no commit for a push that says the same: the sentence is the one it already shows', () => {
    const t = mount([], { error: SENTENCE });
    t.commits.count = 0;
    t.push([], SENTENCE);
    expect(t.commits.count).toBe(0);
  });
});

/** A run of a person on one object. */
const onObject = (id: string, object: string, options: TaskOptions = {}): ActivityRecordLike => ({
  ...task(id, {
    title: 'Restart',
    ...options,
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
            scope: [{ dimension: 'zone', value: 'dock' }],
            id: object,
          },
        },
      },
    },
  }),
  actor: { kind: 'you' },
});

describe('the list', () => {
  const HOUR = 3600;
  it('is in parts by what a person has to do about a run, each the newest first', () => {
    vi.setSystemTime(new Date(2026, 10, 24, 15));
    const at = (hours: number) => (Date.now() - T0) / 1000 - hours * HOUR;
    const ended = (id: string, hours: number): ActivityRecordLike => ({
      ...task(id, { title: id, state: 'failed', read: true, at: at(hours) }),
      finishedAt: new Date(Date.now() - hours * HOUR * 1000).toISOString(),
    });
    mount([
      ended('yesterday', 20),
      ended('noon', 3),
      task('old run', { title: 'old run', at: at(30) }),
      { ...task('question', { title: 'question', state: 'starting', at: at(2) }), asking: true },
      task('new run', { title: 'new run', at: at(1) }),
    ]);
    expect(headings()).toEqual(['Needs an answer1', 'Running2', 'Today1', 'Earlier1']);
    expect(titles()).toEqual(['question', 'new run', 'old run', 'noon', 'yesterday']);
    expect(stateOf('question')).toMatchObject({ role: 'attention', word: 'Needs an answer' });
  });

  it('says what is done to what, where and by which plugin; who started it only when that was not the person', () => {
    mount([
      onObject('a', 'web'),
      {
        ...task('b', { title: 'Sync', source: { pluginID: 'beta' } }),
        actor: { kind: 'agent', sessionLabel: 'deadbeef' },
      },
    ]);
    expect(cell('Restart web', 'operation')).toHaveTextContent(/^Restart web$/);
    expect(cell('Restart web', 'target')).toHaveTextContent('north/ dock');
    expect(cell('Restart web', 'source')).toHaveTextContent('Alpha Cloud');
    expect(within(rowOf('Sync')).getByText('Agent · Session deadbeef')).toBeInTheDocument();
  });

  it.each<readonly [TaskState, string, string, string]>([
    ['starting', 'progress', 'clock', 'Starting'],
    ['running', 'progress', 'loader-circle', 'Running'],
    ['paused', 'stopped', 'circle-minus', 'Paused'],
    ['succeeded', 'healthy', 'status-success', 'Succeeded'],
    ['failed', 'error', 'status-error', 'Failed'],
    ['denied', 'stopped', 'circle-minus', 'Denied'],
    ['cancelled', 'stopped', 'circle-minus', 'Stopped'],
    ['unknown', 'attention', 'status-warning', 'Outcome unknown'],
  ])(
    'says a run that is %s with the %s role, the glyph %s and "%s"',
    (state, role, glyph, word) => {
      mount([task('a', { title: 'The work', state })]);
      expect(stateOf('The work')).toMatchObject({ role, glyph, word });
    },
  );

  it('says why a run ended badly, and that a question was not answered', () => {
    const asked = task('a', { title: 'Asked', state: 'failed' });
    mount([
      {
        ...asked,
        unanswered: true,
        presentation: { ...asked.presentation, details: 'The confirmation expired.' },
      },
      task('b', { title: 'Broken', state: 'failed', message: 'No answer' }),
    ]);
    expect(stateOf('Asked')).toMatchObject({
      role: 'stopped',
      word: 'Not answered',
      tip: 'The confirmation expired.',
    });
    expect(stateOf('Broken').tip).toBe('No answer');
    expect(cell('Broken', 'progress')).toHaveTextContent('No answer');
  });

  it('draws the count of the producer in its words, and says the step by its name', () => {
    mount([
      task('a', { title: 'Copy', progress: units('6', '14', 'files') }),
      task('b', {
        title: 'Build',
        progress: { kind: 'steps', current: '2', total: '5', label: 'Compile' },
      }),
    ]);
    expect(cell('Copy', 'progress')).toHaveTextContent('6 of 14 files');
    expect(
      within(cell('Copy', 'progress')).getByRole('progressbar', { name: 'Copy' }),
    ).toHaveAttribute('aria-valuetext', '6 of 14 files');
    expect(cell('Build', 'progress')).toHaveTextContent('Compile');
  });
});

describe('a run that ended badly', () => {
  const ended = (
    id: string,
    state: TaskState,
    minutes: number,
    read = false,
  ): ActivityRecordLike => ({
    ...task(id, { title: id, state, read, at: -minutes * 60 }),
    finishedAt: new Date(NOW - minutes * 60_000).toISOString(),
  });

  it('stands above what ended later until the tool is opened again, once somebody has looked at it too', () => {
    const { push } = mount([
      ended('later success', 'succeeded', 1),
      ended('seen failure', 'failed', 2, true),
      ended('unseen failure', 'failed', 3),
    ]);
    const order = ['unseen failure', 'later success', 'seen failure'];
    expect(titles()).toEqual(order);
    expect(headings()[0]).toBe('Needs a look1');
    push([
      ended('later success', 'succeeded', 1),
      ended('seen failure', 'failed', 2, true),
      ended('unseen failure', 'failed', 3, true),
    ]);
    expect(titles(), 'to be read moves no row').toEqual(order);
  });

  it('says it in our words in the row, its tip and the detail, where the text it came in is folded', async () => {
    const raw = 'rpc error: code = Unavailable desc = connection error: desc = "transport"';
    const { user } = mount([task('a', { title: 'Copy', state: 'failed', message: raw })]);
    expect(cell('Copy', 'progress')).toHaveTextContent(/^Connection lost$/);
    expect(stateOf('Copy').tip).toBe('Connection lost');
    await user.click(screen.getByRole('button', { name: 'Copy' }));
    const detail = screen.getByRole('region', { name: 'Copy' });
    expect(detail).toHaveTextContent('Connection lost');
    expect(detail).not.toHaveTextContent('rpc error');
    await user.click(within(detail).getByRole('button', { name: 'Details' }));
    expect(detail).toHaveTextContent(raw);
  });

  it('says what was done before it was stopped', async () => {
    const child = (id: string, state: TaskState): ActivityRecordLike => ({
      ...task(id, { title: id, state }),
      parentId: 'p',
      batchChild: true,
    });
    const { user } = mount([
      { ...task('p', { title: 'Move 5', state: 'cancelled' }), batchSize: 5 },
      child('m1', 'succeeded'),
      child('m2', 'succeeded'),
      child('m3', 'succeeded'),
      child('m4', 'cancelled'),
      task('one', { title: 'Copy', state: 'cancelled', progress: units('3', '5', 'files') }),
    ]);
    expect(cell('Move 5', 'progress')).toHaveTextContent('3 of 5 done');
    expect(cell('Copy', 'progress')).toHaveTextContent('3 of 5 files');
    await user.click(screen.getByRole('button', { name: 'Move 5' }));
    expect(screen.getByRole('region', { name: 'Move 5' })).toHaveTextContent('3 of 5 done');
  });
});

describe('a run that needs an answer', () => {
  const asks = (): ActivityRecordLike => ({
    ...task('q', { title: 'Delete the archive', state: 'starting' }),
    asking: true,
  });

  it('has Answer in its row and first in its detail, which brings its question to the front', async () => {
    const showQuestion = vi.fn(async () => ({ shown: true, another: false }));
    const { user, unanswerable } = mount([asks()], { showQuestion });
    await user.click(screen.getByRole('button', { name: 'Answer' }));
    expect(showQuestion).toHaveBeenLastCalledWith('q');
    await user.click(screen.getByRole('button', { name: 'Delete the archive' }));
    const [first] = within(screen.getByRole('region', { name: 'Delete the archive' })).getAllByRole(
      'button',
    );
    expect(first).toHaveTextContent('Answer');
    await user.click(first);
    expect(showQuestion).toHaveBeenCalledTimes(2);
    expect(unanswerable).not.toHaveBeenCalled();
  });

  it('is said when there is no question to show', async () => {
    const { user, unanswerable } = mount([asks()], {
      showQuestion: async () => ({ shown: false, another: false }),
    });
    await user.click(screen.getByRole('button', { name: 'Answer' }));
    await vi.waitFor(() => {
      expect(unanswerable).toHaveBeenCalledExactlyOnceWith('Delete the archive');
    });
  });

  it('never brings up another one: it says that one is open, and offers it by its name', async () => {
    const showQuestion = vi.fn<ActivityFeed['showQuestion']>(async (id) =>
      id === 'q' ? { shown: false, another: true, other: 'p' } : { shown: true, another: false },
    );
    const { user, unanswerable } = mount(
      [asks(), { ...task('p', { title: 'Move the archive', state: 'starting' }), asking: true }],
      { showQuestion },
    );
    const [first] = screen
      .getAllByRole('button', { name: 'Answer' })
      .filter((button) => button.closest('tr')?.querySelector('[data-run="q"]') != null);
    await user.click(first);
    await vi.waitFor(() => {
      expect(unanswerable).toHaveBeenCalledExactlyOnceWith('Delete the archive', {
        title: 'Move the archive',
        answer: expect.any(Function),
      });
    });
    unanswerable.mock.calls[0]?.[1]?.answer?.();
    await vi.waitFor(() => {
      expect(showQuestion).toHaveBeenLastCalledWith('p');
    });
  });

  it('keeps Answer in its row beside the details of another run', async () => {
    const showQuestion = vi.fn(async () => ({ shown: true, another: false }));
    const { user } = mount([asks(), task('b', { title: 'Broken', state: 'failed' })], {
      showQuestion,
    });
    await user.click(screen.getByRole('button', { name: 'Broken' }));
    await user.click(screen.getByRole('button', { name: 'Answer' }));
    expect(showQuestion).toHaveBeenCalledExactlyOnceWith('q');
  });

  it('keeps Answer in its row where the view has no room for the progress', async () => {
    const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!;
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 640,
    });
    try {
      const showQuestion = vi.fn(async () => ({ shown: true, another: false }));
      const { user } = mount([asks()], { showQuestion });
      expect(screen.queryByRole('columnheader', { name: 'Progress' })).toBeNull();
      await user.click(screen.getByRole('button', { name: 'Answer' }));
      expect(showQuestion).toHaveBeenCalledExactlyOnceWith('q');
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', width);
    }
  });
});

describe('a narrow view', () => {
  it('shows the run in the place of the list, and the list again when the run is closed', async () => {
    const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!;
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 640,
    });
    try {
      const { user, container } = mount([task('a', { title: 'First' })]);
      const split = () => container.querySelector('[data-narrow]');
      expect(split()).toBeNull();
      act(() => {
        screen.getByRole('button', { name: 'First' }).focus();
      });
      await user.keyboard('{Enter}');
      expect(split()).not.toBeNull();
      expect(document.activeElement).toBe(
        within(screen.getByRole('region', { name: 'First' })).getByRole('button', {
          name: 'Close',
        }),
      );
      await user.keyboard('{Enter}');
      expect(split()).toBeNull();
      expect(document.activeElement).toHaveAttribute('data-run', 'a');
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', width);
    }
  });
});

describe('what a person asks for', () => {
  const some = () => [
    onObject('a', 'web', { state: 'failed', message: 'No answer' }),
    onObject('b', 'api'),
    task('c', { title: 'Sync', source: { pluginID: 'beta' } }),
  ];

  it('is a state, a plugin or a connection, and Clear filters takes all back', async () => {
    const { user } = mount(some());
    await user.click(screen.getByRole('radio', { name: 'Failed 1' }));
    expect(titles()).toEqual(['Restart web']);
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(titles()).toHaveLength(3);
    await user.selectOptions(screen.getByRole('combobox', { name: 'Plugin' }), 'Beta Works');
    expect(titles()).toEqual(['Sync']);
    expect(
      screen.queryByRole('radio', { name: /^Failed \d/ }),
      'the counts are of what the other filters leave',
    ).not.toBeInTheDocument();
  });

  it('is every word of the search, in the name, the place or the cause', async () => {
    const { user } = mount(some());
    const field = screen.getByRole('searchbox', { name: 'Search activity' });
    await user.type(field, 'north ANSWER');
    expect(titles()).toEqual(['Restart web']);
    await user.type(field, ' zebra');
    expect(screen.getByText('No match')).toBeInTheDocument();
  });
});

describe('a person in the list', () => {
  const run = (id: string, state: TaskState = 'running', at = 0) =>
    task(id, { title: id, state, at });

  it('keeps every row in its place, each as it is now, and is told how many are new', async () => {
    const { push, user } = mount([
      run('a', 'running', 3),
      run('b', 'running', 2),
      run('c', 'running', 1),
    ]);
    act(() => {
      screen.getByRole('button', { name: 'b' }).focus();
    });
    push([
      run('new', 'running', 9),
      run('a', 'running', 3),
      run('b', 'failed', 2),
      run('c', 'running', 1),
    ]);
    expect(titles()).toEqual(['a', 'b', 'c']);
    expect(stateOf('b').word).toBe('Failed');
    await user.click(screen.getByRole('button', { name: '1 new' }));
    expect(titles()).toEqual(['new', 'a', 'c', 'b']);
    expect(document.activeElement).toHaveAttribute('data-run', 'new');
  });

  it('keeps the rows still through a blur to nothing, and puts them in order a task later unless the focus is back', () => {
    vi.useFakeTimers();
    try {
      const { push } = mount([run('a', 'running', 3), run('b', 'running', 2)]);
      const row = screen.getByRole('button', { name: 'b' });
      act(() => {
        row.focus();
      });
      push([run('new', 'running', 9), run('a', 'running', 3), run('b', 'failed', 2)]);
      act(() => {
        row.blur();
      });
      expect(titles(), 'no row moves in the blur').toEqual(['a', 'b']);
      act(() => {
        row.focus();
        vi.advanceTimersByTime(1);
      });
      expect(titles()).toEqual(['a', 'b']);
      act(() => {
        row.blur();
      });
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(titles()).toEqual(['new', 'a', 'b']);
    } finally {
      vi.useRealTimers();
    }
  });

  it('sees the list in its order again when the pointer has left', async () => {
    const { push, user } = mount([run('a', 'running', 3), run('b', 'running', 2)]);
    await user.hover(rowOf('b'));
    push([run('a', 'failed', 3), run('b', 'failed', 2)]);
    expect(headings(), 'nothing runs any more').toEqual(['Running']);
    push([run('a', 'failed', 3), run('b', 'running', 2)]);
    expect(titles()).toEqual(['a', 'b']);
    await user.unhover(rowOf('b'));
    await user.hover(screen.getByRole('searchbox'));
    expect(titles()).toEqual(['b', 'a']);
  });
});

describe('a press', () => {
  const stoppable = (id: string, state: TaskState, at: number) =>
    task(id, {
      title: id,
      state,
      at,
      cancellation: state === 'running' ? 'available' : 'unsupported',
    });
  const press = (name: string) => screen.getByRole('button', { name });
  const settle = async (user: ReturnType<typeof userEvent.setup>) =>
    user.hover(screen.getByRole('searchbox'));

  it('finds every row where it was with a filter on: what no longer fits it stays, says its state, and goes when the pointer has left', async () => {
    const { push, user } = mount([
      stoppable('a', 'running', 3),
      stoppable('b', 'running', 2),
      stoppable('c', 'running', 1),
    ]);
    await user.click(screen.getByRole('radio', { name: 'Running 3' }));
    await user.hover(press('Stop b'));
    push([
      stoppable('n1', 'running', 9),
      stoppable('n2', 'running', 8),
      stoppable('a', 'failed', 3),
      stoppable('b', 'running', 2),
      stoppable('c', 'running', 1),
    ]);
    expect(titles()).toEqual(['a', 'b', 'c']);
    expect(stateOf('a').word).toBe('Failed');
    expect(screen.getByText('2 new')).toBeInTheDocument();
    await settle(user);
    expect(titles()).toEqual(['n1', 'n2', 'b', 'c']);
  });

  it('finds the row of a run the host dropped too, with nothing left to do on it', async () => {
    const { push, user } = mount([stoppable('a', 'running', 3), stoppable('b', 'running', 2)]);
    await user.hover(press('Stop b'));
    push([stoppable('b', 'running', 2)]);
    expect(titles()).toEqual(['a', 'b']);
    expect(
      within(rowOf('a')).queryByRole('button', { name: /^(Stop|Retry|Open)/ }),
    ).not.toBeInTheDocument();
    await settle(user);
    expect(titles()).toEqual(['b']);
  });

  it('that began on one run and ended on another does nothing', async () => {
    const { user } = mount([stoppable('a', 'running', 3), stoppable('b', 'running', 2)]);
    await user.pointer([
      { keys: '[MouseLeft>]', target: press('Stop a') },
      { target: press('Stop b') },
      { keys: '[/MouseLeft]' },
    ]);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'b' })).not.toBeInTheDocument();
  });

  it('does not hold the list once the pointer has left: what failed is under Needs a look', async () => {
    vi.setSystemTime(new Date(2026, 10, 24, 15));
    const ended = (id: string): ActivityRecordLike => ({
      ...stoppable(id, 'failed', 3),
      finishedAt: new Date().toISOString(),
    });
    const { push, user } = mount([stoppable('a', 'running', 3), stoppable('b', 'running', 2)]);
    await user.click(press('a'));
    push([ended('a'), stoppable('b', 'running', 2)]);
    expect(titles(), 'under the pointer').toEqual(['a', 'b']);
    await settle(user);
    expect(headings()).toEqual(['Running1', 'Needs a look1']);
    expect(titles()).toEqual(['b', 'a']);
  });

  it('of Stop is not one of Retry: neither takes the place of the other', async () => {
    const retry: OperationRetry = {
      available: () => true,
      run: async () => true,
      subscribe: () => () => undefined,
    };
    const own = (state: TaskState): ActivityRecordLike => ({
      ...stoppable('a', state, 1),
      actor: { kind: 'you' },
      retryEligible: true,
    });
    const { push, user } = mount([own('running')], { retry });
    await user.click(press('a'));
    const region = within(screen.getByRole('region', { name: 'a' }));
    const stop = region.getByRole('button', { name: 'Stop…' });
    push([own('failed')]);
    // It is not offered, and its place is kept.
    expect(region.queryByRole('button', { name: 'Stop…' })).toBeNull();
    expect(stop).not.toBeInTheDocument();
    expect(region.getByText('Stop…').closest('[aria-hidden="true"]')).not.toBeNull();
    expect(region.getByRole('button', { name: 'Retry' })).toHaveAccessibleDescription('a');
  });

  it('that only ends the watching says so, in the row and beside it, and is one press', async () => {
    const run: ActivityRecordLike = {
      ...stoppable('a', 'running', 1),
      task: { state: 'running', cancellation: 'available', cancelEffect: 'detach' },
    };
    const { push, operations, cancel, user } = mount([run]);
    vi.spyOn(operations, 'askStop').mockResolvedValue(true);
    expect(screen.getByRole('button', { name: 'Stop watching a' })).toBeInTheDocument();
    await user.click(press('a'));
    const region = within(screen.getByRole('region', { name: 'a' }));
    await user.click(region.getByRole('button', { name: 'Stop watching' }));
    await waitFor(() => {
      expect(cancel).toHaveBeenCalledOnce();
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    push([
      {
        ...run,
        unfollowed: true,
        finishedAt: run.createdAt,
        task: { state: 'cancelled', cancellation: 'acknowledged' },
      },
    ]);
    expect(
      region.getByText('Stop watching').closest('[aria-hidden="true"]'),
      'its place is kept as wide',
    ).not.toBeNull();
  });
});

describe('the count of a run that ended', () => {
  const ended = (
    state: TaskState,
    current: string,
    more: Partial<ActivityRecordLike> = {},
  ): ActivityRecordLike => {
    const record = task('a', { title: 'a', state });
    return {
      ...record,
      ...more,
      presentation: {
        ...record.presentation,
        progress: { kind: 'steps', current, total: '16', label: 'Steps' },
      },
    };
  };

  it.each([
    ['failed', '16', undefined, ''],
    ['cancelled', '16', undefined, ''],
    ['failed', '3', undefined, '3 of 16'],
    ['failed', '3', { revision: 1 }, ''],
  ] as const)('%s at %s of 16 (its parts: %o) says "%s"', (state, current, parts, said) => {
    mount([ended(state, current, parts === undefined ? {} : { run: parts })]);
    expect(cell('a', 'progress').textContent).toBe(said);
  });
});

describe('the focus in the list', () => {
  const run = (id: string, state: TaskState = 'running', at = 0) =>
    task(id, { title: id, state, at });
  const settleByKeys = async (user: ReturnType<typeof userEvent.setup>) => {
    act(() => {
      screen.getByRole('button', { name: 'a' }).focus();
    });
    await user.keyboard('{Shift}');
  };

  it('from the keys holds the rows, and what changed its part can be put right', async () => {
    const { push, user } = mount([run('a', 'running', 3), run('b', 'running', 2)]);
    await settleByKeys(user);
    push([run('a', 'failed', 3), run('b', 'running', 2)]);
    expect(titles()).toEqual(['a', 'b']);
    await user.click(screen.getByRole('button', { name: 'Update list' }));
    expect(titles()).toEqual(['b', 'a']);
  });

  it('does not hold a run that was answered once it is on another one', async () => {
    const asking = (asks: boolean): ActivityRecordLike => ({
      ...run('q', asks ? 'starting' : 'running', 1),
      asking: asks,
    });
    const { push, user } = mount([asking(true), run('a', 'running', 3)]);
    expect(headings()).toEqual(['Needs an answer1', 'Running1']);
    act(() => {
      screen.getByRole('button', { name: 'q' }).focus();
    });
    await user.keyboard('{Shift}');
    push([asking(false), run('a', 'running', 3)]);
    expect(titles()).toEqual(['q', 'a']);
    expect(headings()[0]).toBe('Needs an answer');
    await user.keyboard('{ArrowDown}');
    expect(titles()).toEqual(['a', 'q']);
    expect(headings()).toEqual(['Running2']);
    expect(document.activeElement).toHaveAttribute('data-run', 'a');
  });

  it('does not hold a refused run, nor the next question, when it is on another one', async () => {
    const at = (
      id: string,
      state: TaskState,
      asking: boolean,
      started: number,
    ): ActivityRecordLike => ({ ...run(id, state, started), asking });
    const { push, user } = mount([
      at('q', 'starting', true, 1),
      at('next', 'starting', false, 2),
      run('a', 'running', 3),
    ]);
    await settleByKeys(user);
    // The host says first that the question is closed, then how the run ended, then that the next one is asked.
    push([at('q', 'starting', false, 1), at('next', 'starting', false, 2), run('a', 'running', 3)]);
    push([at('q', 'denied', false, 1), at('next', 'starting', false, 2), run('a', 'running', 3)]);
    push([at('q', 'denied', false, 1), at('next', 'starting', true, 2), run('a', 'running', 3)]);
    expect(titles()).toEqual(['next', 'a', 'q']);
    expect(headings()[0]).toBe('Needs an answer1');
    expect(document.activeElement).toHaveAttribute('data-run', 'a');
  });

  it('is not lost when the run it was on is hidden by a filter', async () => {
    const { user } = mount([run('a', 'running', 3), run('b', 'failed', 2)]);
    await user.click(screen.getByRole('button', { name: 'a' }));
    await user.click(screen.getByRole('radio', { name: 'Failed 1' }));
    await user.click(
      within(screen.getByRole('region', { name: 'a' })).getByRole('button', { name: 'Close' }),
    );
    expect(document.activeElement).toHaveAttribute('data-run', 'b');
  });

  it('is not lost when the run that is shown leaves the history', async () => {
    const { push, user } = mount([run('a', 'running', 3), run('b', 'running', 2)]);
    await user.click(screen.getByRole('button', { name: 'a' }));
    act(() => {
      within(screen.getByRole('region', { name: 'a' }))
        .getByRole('button', { name: 'Close' })
        .focus();
    });
    push([run('b', 'running', 2)]);
    expect(document.activeElement).not.toBe(document.body);
  });

  it('goes to the last run and the first by End and Home', async () => {
    vi.useRealTimers();
    const { user } = mount([run('a', 'running', 3), run('b', 'running', 2), run('c', 'failed', 1)]);
    act(() => {
      screen.getByRole('button', { name: 'a' }).focus();
    });
    await user.keyboard('{End}');
    await vi.waitFor(() => {
      expect(document.activeElement).toHaveAttribute('data-run', 'c');
    });
    await user.keyboard('{Home}');
    await vi.waitFor(() => {
      expect(document.activeElement).toHaveAttribute('data-run', 'a');
    });
  });
});

describe('the focus a person moved', () => {
  it('stays where Tab and Shift-Tab put it, while the rows change', async () => {
    const run = (step: number) => [
      task('a', {
        title: 'a',
        at: 3,
        cancellation: 'available',
        progress: units(String(step), '9', 'files'),
      }),
      task('b', { title: 'b', at: 2 }),
    ];
    const { push, user } = mount(run(1));
    await user.click(screen.getByRole('button', { name: 'a' }));
    act(() => {
      screen.getByRole('button', { name: 'a' }).focus();
    });
    await user.keyboard('{Shift}');
    await user.tab();
    push(run(2));
    const stop = within(screen.getByRole('region', { name: 'a' })).getByRole('button', {
      name: 'Stop…',
    });
    expect(document.activeElement).toBe(stop);
    await user.tab({ shift: true });
    push(run(3));
    expect(document.activeElement).toHaveAttribute('data-run', 'a');
  });

  it('is not taken back when it left the page', async () => {
    const { push, user } = mount([task('a', { title: 'a' })]);
    const name = screen.getByRole('button', { name: 'a' });
    act(() => {
      name.focus();
    });
    await user.keyboard('{Shift}');
    fireEvent.keyDown(name, { key: 'Tab' });
    act(() => {
      name.blur();
    });
    push([task('a', { title: 'a', progress: units('1', '9', 'files') })]);
    expect(document.activeElement).toBe(document.body);
  });
});

describe('the run beside the list', () => {
  const shown = (name: string) => screen.getByRole('region', { name });

  it('is the one that is pressed, follows the arrows, and gives the focus back when Escape closes it', async () => {
    const { user } = mount([
      task('a', { title: 'First', at: 3 }),
      task('b', { title: 'Second', state: 'failed', message: 'No answer', at: 2 }),
    ]);
    await user.click(screen.getByRole('button', { name: 'First' }));
    expect(shown('First')).toBeInTheDocument();
    await user.keyboard('{ArrowDown}');
    expect(shown('Second')).toHaveTextContent('No answer');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('region', { name: 'Second' })).not.toBeInTheDocument();
    expect(document.activeElement).toHaveAttribute('data-run', 'b');
  });

  it('lists the members of a batch, what failed first and why, which the list does not', async () => {
    const child = (
      object: string,
      state: TaskState,
      more: Partial<ActivityRecordLike> = {},
    ): ActivityRecordLike => ({
      ...onObject(object, object, { state, message: state === 'failed' ? 'Refused' : undefined }),
      parentId: 'p',
      batchChild: true,
      ...more,
    });
    const { user } = mount([
      { ...task('p', { title: 'Restart 6', state: 'failed' }), batchSize: 6 },
      child('fine', 'succeeded'),
      child('off', 'cancelled', { batchSkipped: true }),
      child('bad', 'failed'),
      child('lost', 'unknown'),
    ]);
    expect(titles()).toEqual(['Restart 6']);
    expect(stateOf('Restart 6').word).toBe('Partially succeeded');
    await user.click(screen.getByRole('button', { name: 'Restart 6' }));
    const items = within(shown('Restart 6')).getAllByRole('listitem');
    expect(items.map((item) => item.textContent)).toEqual([
      'badFailedRefused',
      'lostOutcome unknown',
      'fine',
      'offSkipped',
    ]);
    expect(shown('Restart 6')).toHaveTextContent('2 more');
  });

  it('names the members of a batch with their place where they stand in more than one', async () => {
    const child = (id: string, zone: string): ActivityRecordLike => {
      const { source, ...record } = onObject(id, 'web', { state: 'succeeded' });
      const resource = source.resource!;
      return {
        ...record,
        source: {
          ...source,
          resource: {
            ...resource,
            reference: {
              address: {
                ...resource.reference.address,
                scope: [{ dimension: 'zone', value: zone }],
              },
            },
          },
        },
        parentId: 'p',
        batchChild: true,
      };
    };

    const { user } = mount([
      { ...task('p', { title: 'Restart 2', state: 'succeeded' }), batchSize: 2 },
      child('a', 'dock'),
      child('b', 'yard'),
    ]);
    await user.click(screen.getByRole('button', { name: 'Restart 2' }));
    expect(
      within(shown('Restart 2'))
        .getAllByRole('listitem')
        .map((item) => item.textContent)
        .sort(),
    ).toEqual(['web (dock)', 'web (yard)']);
  });

  it('has the text that a member of a batch came in one press away', async () => {
    const { user } = mount([
      { ...task('p', { title: 'Restart 1', state: 'failed' }), batchSize: 1 },
      {
        ...onObject('m', 'web-1', { state: 'failed', message: 'context deadline exceeded' }),
        parentId: 'p',
        batchChild: true,
      },
    ]);
    await user.click(screen.getByRole('button', { name: 'Restart 1' }));
    expect(shown('Restart 1')).toHaveTextContent('No answer in time');
    await user.click(within(shown('Restart 1')).getByRole('button', { name: 'Details' }));
    expect(shown('Restart 1')).toHaveTextContent('web-1: context deadline exceeded');
  });

  it('opens a member of a batch, and the search finds the batch by it', async () => {
    const { user, open } = mount([
      { ...task('p', { title: 'Restart 2' }), batchSize: 2 },
      { ...onObject('m', 'web-1'), parentId: 'p', batchChild: true },
      task('x', { title: 'Sync' }),
    ]);
    await user.type(screen.getByRole('searchbox'), 'web-1');
    expect(titles()).toEqual(['Restart 2']);
    await user.click(screen.getByRole('button', { name: 'Restart 2' }));
    await user.click(within(shown('Restart 2')).getByRole('button', { name: 'web-1' }));
    expect(open).toHaveBeenCalledExactlyOnceWith(
      { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
      expect.anything(),
    );
  });

  it('stays when its run is pressed again', async () => {
    const { user } = mount([task('a', { title: 'First' })]);
    await user.dblClick(screen.getByRole('button', { name: 'First' }));
    expect(shown('First')).toBeInTheDocument();
  });
});

/** The question of Stop comes once the host has answered, and takes the focus after it is drawn. */
async function question(): Promise<HTMLElement> {
  const dialog = await screen.findByRole('dialog', { name: 'Stop “Restart web”?' });
  await waitFor(() => {
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
  });
  return dialog;
}

describe('what a person can do', () => {
  it('is to go to the connection of a run', async () => {
    const { user, open } = mount([onObject('a', 'web')]);
    await user.click(within(cell('Restart web', 'target')).getByRole('button', { name: 'north' }));
    expect(open).toHaveBeenCalledExactlyOnceWith(
      { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
      expect.anything(),
    );
    expect(screen.queryByRole('region', { name: 'Restart web' })).not.toBeInTheDocument();
  });

  it('is to leave the question of Stop by Escape, which keeps the run that is shown', async () => {
    const { user } = mount([onObject('a', 'web', { cancellation: 'available' })]);
    await user.click(screen.getByRole('button', { name: 'Restart web' }));
    await user.click(screen.getByRole('button', { name: 'Stop…' }));
    const asked = await question();
    expect(
      fireEvent.keyDown(within(asked).getByRole('button', { name: 'Cancel' }), { key: 'Escape' }),
      "the key is the question's",
    ).toBe(true);
    expect(screen.getByRole('region', { name: 'Restart web' })).toBeInTheDocument();
  });

  it.each(['{Escape}', '{Tab}{Enter}'])(
    'is to come back from the question of Stop to the run it was about: %s',
    async (keys) => {
      const { user, push } = mount([
        onObject('a', 'web', { cancellation: 'available', at: 1 }),
        onObject('b', 'api', { cancellation: 'available', at: 2 }),
      ]);
      await user.click(screen.getByRole('button', { name: 'Restart web' }));
      const detail = screen.getByRole('region', { name: 'Restart web' });
      act(() => {
        within(detail).getByRole('button', { name: 'Stop…' }).focus();
      });
      await user.keyboard('{Enter}');
      await question();
      if (keys === '{Escape}') {
        // jsdom has no close request of its own.
        fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
      } else {
        await user.keyboard(keys);
      }

      push([
        onObject('a', 'web', { cancellation: 'requested', at: 1 }),
        onObject('b', 'api', { cancellation: 'available', at: 2 }),
      ]);
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(detail).toContainElement(document.activeElement as HTMLElement);
    },
  );

  it('is nothing more once the run ended while Stop asked', async () => {
    const { user, push, cancel } = mount([onObject('a', 'web', { cancellation: 'available' })]);
    await user.click(screen.getByRole('button', { name: 'Stop Restart web' }));
    await question();
    push([onObject('a', 'web', { state: 'succeeded' })]);
    expect(screen.getByRole('dialog')).toHaveTextContent('It has ended.');
    expect(
      within(screen.getByRole('dialog')).queryByRole('button', { name: 'Stop' }),
    ).not.toBeInTheDocument();
    expect(cancel).not.toHaveBeenCalled();
  });

  it('is to stop a run, once it was asked and answered', async () => {
    const answer = Promise.withResolvers<ActivityRecordLike | undefined>();
    const { user, cancel } = mount([onObject('a', 'web', { cancellation: 'available' })], {
      cancel: async () => answer.promise,
    });
    await user.click(screen.getByRole('button', { name: 'Stop Restart web' }));
    expect(await question()).toHaveTextContent(
      // The connection once, on a line of its own.
      /^((?!north).)*dock((?!north).)*north((?!north).)*$/,
    );
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(cancel).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Stop Restart web' }));
    await user.click(within(await question()).getByRole('button', { name: 'Stop' }));
    expect(cancel).toHaveBeenCalledExactlyOnceWith('a');
    expect(stateOf('Restart web').word).toBe('Stopping…');
    expect(screen.getByRole('button', { name: 'Stop Restart web' })).toHaveAccessibleDescription(
      'Stopping…',
    );
    await act(async () => {
      answer.reject(new Error('no'));
    });
    expect(stateOf('Restart web').word).toBe('Running');
  });

  it('is to retry one, which keeps its row and says which attempt it is', async () => {
    const started = Promise.withResolvers<boolean>();
    const again = vi.fn<OperationRetry['run']>(async () => started.promise);
    const first: ActivityRecordLike = {
      ...task('root', { title: 'Sync inventory', state: 'cancelled' }),
      actor: { kind: 'you' },
      retryRootId: 'root',
      attempt: 1,
      retryEligible: true,
    };
    const { push, user } = mount([first], {
      retry: { available: () => true, run: again, subscribe: () => () => undefined },
    });
    await user.click(screen.getByRole('button', { name: 'Retry Sync inventory' }));
    expect(again).toHaveBeenCalledTimes(1);
    expect(
      screen.getByRole('button', { name: 'Retry Sync inventory' }),
    ).toHaveAccessibleDescription('Opening retry…');
    push([
      first,
      {
        ...first,
        id: 'attempt-2',
        attempt: 2,
        task: { state: 'unknown', cancellation: 'unsupported' },
      },
    ]);
    expect(within(rowOf('Sync inventory')).getByText('Attempt 2')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Retry Sync inventory' })).not.toBeInTheDocument();
    await act(async () => {
      started.resolve(true);
    });
  });

  it('is to open what it is about, in the way the click says, from the row and from the run', async () => {
    const { user, open } = mount([
      task('a', { title: 'Sync', source: { pluginID: 'alpha', connectionID: 'c-1' } }),
      task('own', { title: 'Own work', source: {} }),
    ]);
    fireEvent.click(screen.getByRole('button', { name: 'Open north' }), { metaKey: true });
    expect(open.mock.calls[0]).toEqual([
      { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
      expect.objectContaining({ metaKey: true }),
    ]);
    expect(
      within(rowOf('Own work')).queryByRole('button', { name: /^Open/ }),
    ).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Sync' }));
    await user.click(screen.getByRole('button', { name: 'Open north' }));
    expect(open).toHaveBeenCalledTimes(2);
  });
});

describe('when 200 rows arrive together', () => {
  const many = (count: number): ActivityRecordLike[] =>
    Array.from({ length: count }, (_, index) =>
      task(`t${String(index).padStart(3, '0')}`, {
        title: `Work ${String(index)}`,
        at: index,
        state: index % 4 === 0 ? 'failed' : 'running',
        progress: units(String(index), '200', 'files'),
      }),
    );

  it("is the body's one commit, and the kit table's own first measurement of itself, when the tool was empty", () => {
    const t = mount([]);
    t.commits.count = 0;
    t.commits.phases.length = 0;
    t.push(many(200));
    // A table that mounts measures itself once after it is in the document (a bare kit table mounts in 'mount' and 'nested-update'): the body adds nothing to that, and the 200 rows are in the first commit.
    expect(t.commits.phases).toEqual(['update', 'nested-update']);
    expect(titles()[0]).toBe('Work 199');
  });

  it('is one commit when the tool had a row, and the rows in view are the newest of them', () => {
    const t = mount([task('first', { title: 'The first one', at: -1000 })]);
    t.commits.count = 0;
    t.push([task('first', { title: 'The first one', at: -1000 }), ...many(200)]);
    expect(t.commits.count).toBe(1);
    // Active first, newest first: the newest running one is Work 199 (index 199 is not a failure).
    expect(titles()[0]).toBe('Work 199');
  });

  it('is one commit for a change of one record in view, and none are made for a change that says nothing', () => {
    const records = many(200);
    const t = mount(records);
    t.commits.count = 0;
    t.push([...records]);
    expect(t.commits.count).toBe(0);
    const next = [...records];
    next[199] = {
      ...next[199],
      presentation: { title: 'Work 199', progress: units('150', '200', 'files') },
    };
    t.push(next);
    expect(t.commits.count).toBe(1);
  });
});

describe('marking read: only what a person could see', () => {
  beforeEach(() => {
    vi.useRealTimers();
    vi.useFakeTimers({ now: NOW });
  });
  const advance = (ms: number) => {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  };

  it('leaves a failure that the filter hides unread, until it has been in the list for a second', () => {
    const { read } = mount([task('a', { state: 'failed' }), task('b')]);
    fireEvent.click(screen.getByRole('radio', { name: 'Running 1' }));
    advance(5000);
    expect(read).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('radio', { name: 'All' }));
    advance(1000);
    expect(read).toHaveBeenCalledExactlyOnceWith(['a']);
  });

  it('leaves one below the fold unread, until it is scrolled to', () => {
    const tall = vi
      .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
      .mockImplementation(function rect(this: HTMLElement) {
        const run = this.dataset.run;
        return run === undefined
          ? new DOMRect(0, 0, 100, this.tagName === 'TH' ? 25 : 100)
          : new DOMRect(0, run === 'low' ? 400 - region().scrollTop : 40, 100, 24);
      });
    // The tool was empty when it was opened.
    const { read, push } = mount([]);
    push([task('high', { state: 'failed', at: 2 }), task('low', { state: 'failed', at: 1 })]);
    advance(3000);
    expect(read.mock.calls).toEqual([[['high']]]);
    region().scrollTop = 360;
    fireEvent.scroll(region());
    advance(1000);
    expect(read.mock.calls).toEqual([[['high']], [['low']]]);
    tall.mockRestore();
  });

  it('reads a member with its batch, whose row counts it', () => {
    const { read } = mount([
      { ...task('p', { state: 'failed' }), batchSize: 1 },
      { ...onObject('m', 'web', { state: 'failed' }), parentId: 'p', batchChild: true },
    ]);
    advance(1000);
    expect(read.mock.calls[0]?.[0]).toEqual(expect.arrayContaining(['p', 'm']));
  });
});

describe('marking read: what the tool has shown for a second (S81)', () => {
  beforeEach(() => {
    vi.useRealTimers();
    vi.useFakeTimers({ now: NOW });
  });

  const advance = (ms: number) => {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  };

  it('marks the unread ones when the tool has been on screen for a second, and not before', () => {
    const { read } = mount([
      task('a', { state: 'failed', at: 0 }),
      task('b', { state: 'unknown', at: 1 }),
      task('c', { state: 'succeeded', at: 2 }),
    ]);
    advance(999);
    expect(read).not.toHaveBeenCalled();
    advance(1);
    expect(read).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledWith(['b', 'a']);
  });

  it('asks the feed for those ids, through the model', () => {
    const { feedRead } = mount([
      task('a', { state: 'failed', at: 0 }),
      task('b', { state: 'failed', at: 1 }),
    ]);
    advance(1000);
    expect(feedRead.mock.calls).toEqual([[['b', 'a']]]);
  });

  it('gives a new failed attempt its own second even though the same operation row remains', () => {
    const first = { ...task('first', { state: 'failed' }), retryRootId: 'first', attempt: 1 };
    const { push, feedRead } = mount([first]);
    advance(500);
    push([first, { ...first, id: 'second', attempt: 2 }]);
    advance(999);
    expect(feedRead).not.toHaveBeenCalled();
    advance(1);
    expect(feedRead).toHaveBeenCalledExactlyOnceWith(['second']);
  });

  it('arms nothing while nothing is unread: running work is never unread, and what finished well needs no look', () => {
    const { read } = mount([
      task('a', { severity: 'error' }),
      task('b', { state: 'succeeded', at: 1 }),
      task('c', { state: 'failed', read: true, at: 2 }),
    ]);
    advance(10_000);
    expect(read).not.toHaveBeenCalled();
  });

  it("asks once for the ids it was armed for, and not again while they are the same: the host's answer comes back through the feed", () => {
    const { read } = mount([task('a', { state: 'failed' })]);
    advance(10_000);
    expect(read).toHaveBeenCalledTimes(1);
  });

  it('does not mark anything after the tool left the screen: the host unmounts the body, and the timer goes with it', () => {
    const { read, unmount } = mount([task('a', { state: 'failed' })]);
    advance(500);
    unmount();
    advance(10_000);
    expect(read).not.toHaveBeenCalled();
  });

  // Each failure has ITS OWN second, from the moment the tool listed it: one that arrives later neither starts an older one's second again nor is read before its own is over.
  const marked = (read: {
    readonly mock: { readonly calls: ReadonlyArray<readonly [readonly string[]]> };
  }) => read.mock.calls.map(([ids]) => ids);

  it("keeps the second of each failure from when the tool listed it: one that arrives 600 ms later does not start the older one's again", () => {
    const a = task('a', { state: 'failed', at: 0 });
    const b = task('b', { state: 'failed', at: 1 });
    const { read, push } = mount([a]);
    advance(600);
    push([a, b]);
    // t = 999: a has been listed for 999 ms, b for 399.
    advance(399);
    expect(read).not.toHaveBeenCalled();
    // t = 1000: a's second is over, and only a is asked for.
    advance(1);
    expect(marked(read)).toEqual([['a']]);
    // t = 1599: b has been listed for 999 ms.
    advance(599);
    expect(marked(read)).toEqual([['a']]);
    // t = 1600: b's second is over.
    advance(1);
    expect(marked(read)).toEqual([['a'], ['b']]);
  });

  it('marks each failure of a stream at its own second when one arrives every 600 ms: none waits for the stream to stop', () => {
    const failure = (index: number) => task(`f${String(index)}`, { state: 'failed', at: index });
    const records = [failure(0)];
    const { read, push } = mount(records);
    // f1 arrives at 600 ms, f2 at 1200, f3 at 1800, f4 at 2400 and f5 at 3000: each one's second ends 1000 ms after it arrived.
    for (let index = 1; index <= 5; index++) {
      advance(600);
      records.push(failure(index));
      push([...records]);
    }

    expect(marked(read)).toEqual([['f0'], ['f1'], ['f2'], ['f3']]);
    advance(400);
    expect(marked(read)).toEqual([['f0'], ['f1'], ['f2'], ['f3'], ['f4']]);
    advance(600);
    expect(marked(read)).toEqual([['f0'], ['f1'], ['f2'], ['f3'], ['f4'], ['f5']]);
  });

  it('asks for an id once while it stays unread: a failure that arrives after its mark was asked for, and before the host answered, does not ask for it again', () => {
    const a = task('a', { state: 'failed', at: 0 });
    const { read, push } = mount([a]);
    advance(1000);
    expect(marked(read)).toEqual([['a']]);
    // The host has not answered: the record is still unread when b arrives.
    push([a, task('b', { state: 'failed', at: 1 })]);
    advance(1000);
    expect(marked(read)).toEqual([['a'], ['b']]);
  });

  it('asks for the failures that arrive together in one call, at their second, in one call: those that are drawn, and not the 200 there are', async () => {
    const failures = Array.from({ length: 200 }, (_, index) =>
      task(`t${String(index).padStart(3, '0')}`, { state: 'failed', at: index }),
    );
    const { read } = mount(failures);
    // The table draws its rows once it has measured itself.
    await act(async () => undefined);
    advance(999);
    expect(read).not.toHaveBeenCalled();
    advance(1);
    expect(read).toHaveBeenCalledTimes(1);
    expect(marked(read)[0]).toHaveLength(titles().length);
    expect(titles().length).toBeLessThan(200);
  });

  it("begins a new second for an id that was read from another window and is unread again: the second its first listing had is not the new one's", () => {
    const failed = task('a', { state: 'failed' });
    const { read, push } = mount([failed]);
    advance(400);
    push([{ ...failed, visibility: { read: true } }]);
    advance(100);
    push([failed]);
    // t = 1000: the first listing's second is over, and the id is not that listing's any more.
    advance(500);
    expect(read).not.toHaveBeenCalled();
    // t = 1500: the second listing's.
    advance(500);
    expect(marked(read)).toEqual([['a']]);
  });

  it('runs no second after the tool left the screen, whichever failure it was for, and leaves no timer behind: each had its own', () => {
    const a = task('a', { state: 'failed', at: 0 });
    const { read, push, unmount } = mount([a]);
    advance(600);
    push([a, task('b', { state: 'failed', at: 1 })]);
    advance(100);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
    advance(10_000);
    expect(read).not.toHaveBeenCalled();
  });

  it('stops when what it was armed for is read before the second is over: the host marked it from another window', () => {
    const failed = task('a', { state: 'failed' });
    const { read, push } = mount([failed]);
    advance(600);
    push([{ ...failed, visibility: { read: true } }]);
    advance(10_000);
    expect(read).not.toHaveBeenCalled();
  });

  it('is not asked twice by a body that was mounted twice in a row (a development mount runs its effects twice)', () => {
    const { read } = mount([task('a', { state: 'failed' })], { strict: true });
    advance(1000);
    expect(read).toHaveBeenCalledTimes(1);
  });

  it('is told of the records that were read, and then arms nothing: the badge went with them', async () => {
    const t = mount([task('a', { state: 'failed' })]);
    advance(1000);
    expect(t.operations.getSnapshot().badge).toBeDefined();
    t.push([task('a', { state: 'failed', read: true })]);
    expect(t.operations.getSnapshot().badge).toBeUndefined();
    advance(10_000);
    expect(t.read).toHaveBeenCalledTimes(1);
  });
});

// Last: the window keeps what ended.
describe('work of the window itself', () => {
  it('is under Background alone, until it fails', async () => {
    const own = activity.start('Read the map', 'one');
    try {
      const { user } = mount([task('a', { title: 'a' })]);
      expect(titles()).toEqual(['a']);
      await user.click(screen.getByRole('radio', { name: 'Background 1' }));
      expect(titles()).toEqual(['Read the map']);
      await user.click(screen.getByRole('radio', { name: 'All' }));
      act(() => {
        own.finish('failed', 'No answer');
      });
      expect(titles()).toContain('Read the map');
    } finally {
      own.finish('failed');
    }
  });
});

describe('an operation that a fix of a finding made', () => {
  const origin = {
    kind: 'fix' as const,
    checkID: 'fixture/check',
    checkVersion: '1',
    findingID: 'f-1',
    fixID: 'scale',
  };
  const of = (id: string, kind: 'fix' | 'rollback') => ({
    ...task(id, { source: { pluginID: 'alpha', connectionID: 'c-1' } }),
    origin: { ...origin, kind },
  });
  const feed = (records: readonly ActivityRecordLike[]) => {
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push(records);
    return operations;
  };

  it('is marked in the list, and opens the finding from its run by the plugin, connection and id that the host recorded', async () => {
    const finding = vi.fn((_of: { id: string }, close: () => void) => (
      <button type="button" onClick={close}>
        Close the sheet
      </button>
    ));
    const open = vi.fn<OpenSubject>();
    render(
      <OperationsBody
        operations={feed([of('a', 'fix'), of('b', 'rollback'), task('c')])}
        open={open}
        finding={finding}
      />,
    );
    const user = userEvent.setup();

    const listed = screen.getByRole('button', { name: /Task a.*Fix/ });
    expect(screen.getByRole('button', { name: /Task b.*Rollback/ })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /finding/ })).toBeNull();
    await user.click(listed);
    const opener = screen.getByRole('button', { name: 'Fix for a finding: Task a' });
    await user.click(opener);

    expect(finding).toHaveBeenCalledWith(
      { plugin: 'alpha', connection: 'c-1', id: 'f-1' },
      expect.any(Function),
    );
    expect(open).not.toHaveBeenCalled();
    expect(opener).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'Close the sheet' }));
    expect(screen.queryByRole('button', { name: 'Close the sheet' })).toBeNull();
    // The run stays shown behind the sheet.
    expect(opener).toBeInTheDocument();
  });
});
