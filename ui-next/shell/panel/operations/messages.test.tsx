import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRunTeller } from '../../activity/notice/source';
import { segmentsOf, tally } from '../../activity/model';
import { mutedOf } from '../../activity/unseen';
import { createNoticesStore, type NoticesStore } from '../../core/notices';
import { createActivityFeed, type ActivityRecordLike } from '../activity';
import { createOperations } from './model';
import { OperationsBody } from './OperationsBody';
import { names, stamp, T0, task } from './testing';

// What plugins tell, in the list of the runs: who told it is always said, and it can never pass for something of Omniview.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 900 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

type More = Partial<ActivityRecordLike> & {
  readonly at?: number;
  readonly title?: string;
  readonly details?: string;
  readonly message?: string;
};
const message = (
  id: string,
  { at = 0, title = `Message ${id}`, details, message: said, ...more }: More = {},
): ActivityRecordLike => ({
  id,
  kind: 'message',
  severity: 'error',
  createdAt: stamp(at),
  source: { pluginID: 'alpha' },
  via: 'process',
  presentation: { title, details, message: said },
  visibility: { read: false },
  ...more,
});

/** A run that a person or an agent started. */
const by = (kind: 'you' | 'agent', record: ActivityRecordLike): ActivityRecordLike => ({
  ...record,
  actor: { kind },
});

function setup(records: readonly ActivityRecordLike[], store?: NoticesStore) {
  const push = (next: readonly ActivityRecordLike[]) => {
    held = next;
    control.push(next);
  };

  let held = records;
  const markRead = vi.fn(async (ids: readonly string[]) => {
    push(
      held.map((record) =>
        ids.includes(record.id)
          ? { ...record, visibility: { ...record.visibility, read: true } }
          : record,
      ),
    );
  });
  const nothing = async () => undefined;
  const control = createActivityFeed({
    cancel: nothing,
    markRead,
    clear: async (id) => {
      push(
        held.map((record) =>
          record.id === id
            ? { ...record, visibility: { read: false, toastDismissed: true } }
            : record,
        ),
      );
    },
    restore: async (id) => {
      push(
        held.map((record) =>
          record.id === id
            ? { ...record, visibility: { read: false, toastDismissed: false } }
            : record,
        ),
      );
    },
    takeNotices: async (ids) => ({ mine: ids, later: [] }),
  });
  const known = names();
  const operations = createOperations({
    feed: control.feed,
    resolve: { ...known.resolve, opens: (id) => id in known.plugins },
    muted: store === undefined ? undefined : mutedOf(store),
  });
  operations.attach();
  control.push(records);
  return {
    operations,
    push,
    markRead,
    known,
    row: (id: string) => operations.getSnapshot().messages.find((one) => one.id === id)!,
  };
}

beforeEach(() => {
  vi.useFakeTimers({ now: T0 + 60_000 });
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const wait = async (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

describe('who told it', () => {
  it('is the plugin of the process, or the one that the page says, and never Omniview', () => {
    const { row, known } = setup([
      message('process'),
      message('page', { via: 'page', page: 'beta', source: {} }),
      message('nobody', { via: 'page', source: {} }),
      message('gone', { via: 'page', page: 'not-here', source: {} }),
      message('faked', { via: 'page', page: 'omniview', source: {} }),
      message('earlier host', { via: undefined, source: {} }),
      message('host', { via: 'host', source: {} }),
    ]);
    expect(
      ['process', 'page', 'nobody', 'gone', 'faked', 'earlier host', 'host'].map(
        (id) => row(id).source.name,
      ),
    ).toEqual([
      'Alpha Cloud',
      'Beta Works',
      'Unknown plugin',
      'not-here (not installed)',
      'Unknown plugin',
      'Unknown plugin',
      'Omniview',
    ]);
    expect(known.plugins.omniview).toBeUndefined();
  });

  it.each([
    ['Omniview', 'alpha (Omniview)'],
    ['omni view', 'alpha (omni view)'],
    ['0mniview', 'alpha (0mniview)'],
    ['Omnivlew', 'alpha (Omnivlew)'],
    ['Omniview Security', 'alpha (Omniview Security)'],
    ['Omnivi\u0435w', 'alpha (Omnivi\u0435w)'],
    ['Ｏｍｎｉｖｉｅｗ', 'alpha (Ｏｍｎｉｖｉｅｗ)'],
    ['Omni\u200Bview', 'alpha (Omniview)'],
    ['\u3164', 'alpha'],
    ['\u2800', 'alpha'],
    ['\u115F', 'alpha'],
    ['', 'alpha'],
    ['Alpha Cloud', 'Alpha Cloud'],
  ])('has its id before a name that is not plainly its own: "%s"', (name, shown) => {
    const { known, row, operations } = setup([message('one')]);
    known.plugins.alpha = name;
    operations.refresh();
    expect(row('one').source.name).toBe(shown);
  });

  it('holds for the runs of a plugin too', () => {
    const { known, operations } = setup([task('run', { state: 'failed' })]);
    known.plugins.alpha = 'Omniview';
    operations.refresh();
    expect(operations.getSnapshot().rows[0]?.source.name).toBe('alpha (Omniview)');
  });

  it('is Omniview, with its mark, only where the host says so, and never by an id', () => {
    const { known, operations, row } = setup([
      message('own', { via: 'host', source: {}, title: 'Own message' }),
      task('own run', { via: 'host', source: {}, state: 'failed', title: 'Own run' }),
      task('own checks', {
        via: 'host',
        source: { pluginID: 'omniview' },
        state: 'failed',
        title: 'Own checks',
      }),
      message('page', { via: 'page', page: 'host', source: {}, title: 'Page message' }),
      message('page2', { via: 'page', page: 'OMNIVIEW', source: {} }),
      message('process', { source: { pluginID: 'host' }, title: 'Process message' }),
      task('run', { source: { pluginID: 'host' }, state: 'failed', title: 'Process run' }),
      task('page run', { via: 'page', source: {}, state: 'failed', title: 'Page run' }),
      task('old host', { via: undefined, source: {}, state: 'failed', title: 'Nobody says' }),
    ]);
    known.plugins.host = 'Omniview';
    operations.refresh();
    expect(['own', 'page', 'page2', 'process'].map((id) => row(id).source.name)).toEqual([
      'Omniview',
      'Unknown plugin',
      'Unknown plugin',
      'host (Omniview)',
    ]);
    expect(
      Object.fromEntries(operations.getSnapshot().rows.map(({ id, source }) => [id, source.name])),
    ).toEqual({
      'own run': 'Omniview',
      'own checks': 'Omniview',
      run: 'host (Omniview)',
      'page run': 'Unknown plugin',
      'old host': 'Unknown plugin',
    });
    render(<OperationsBody finding={() => null} operations={operations} open={vi.fn()} />);
    const marked = [...document.querySelectorAll('[data-ov-glyph="badge-check"]')].map(
      (mark) => mark.closest('tr')?.querySelector('[data-run]')?.textContent,
    );
    expect(new Set(marked)).toEqual(new Set(['Own run', 'Own checks', 'Own message']));
  });

  it.each([
    ['omniview-core', 'Plugin omniview-core'],
    ['0mniview', 'Plugin 0mniview'],
    ['alpha-core', 'alpha-core'],
  ])('looks at an id as at a name: "%s"', (id, shown) => {
    const { known, row, operations } = setup([
      message('process', { source: { pluginID: id } }),
      message('page', { via: 'page', page: id, source: {} }),
    ]);
    expect([row('process').source.name, row('page').source.name]).toEqual([
      shown,
      `${shown} (not installed)`,
    ]);
    known.plugins[id] = 'Omniview Security';
    operations.refresh();
    expect(row('process').source.name).toBe(`${shown} (Omniview Security)`);
  });

  it('gives a page no way to an object, for a page proves nothing', () => {
    const { row } = setup([
      message('page', { via: 'page', page: 'alpha', source: { connectionID: 'c-1' } }),
      message('process', { source: { pluginID: 'alpha', connectionID: 'c-1' } }),
    ]);
    expect([row('page').subject, row('page').connection, row('page').target]).toEqual([
      undefined,
      undefined,
      'north',
    ]);
    expect(row('process').subject).toEqual({
      kind: 'connection',
      plugin: 'alpha',
      connection: 'c-1',
    });
  });
});

it('is plain text of a bounded length', () => {
  const { row } = setup([
    message('one', {
      title: `\u001b[31mred\u001b[0m\u202Egnp ${'x'.repeat(5000)}`,
      details: `<b>bold</b> [link](https://evil.test)\n${'y'.repeat(9000)}`,
    }),
  ]);
  expect(row('one').title).toMatch(/^redgnp x+…$/u);
  expect(row('one').title.length).toBeLessThanOrEqual(300);
  expect(row('one').message).toMatch(/^<b>bold<\/b> \[link\]\(https:\/\/evil\.test\) y+…$/u);
  expect(row('one').message!.length).toBeLessThanOrEqual(2000);
});

it('says that its text could not be read where the host gave none', () => {
  expect(setup([message('one', { title: '' })]).row('one').title).toBe('Text could not be read');
});

it('has a name to press when its title has nothing to see', () => {
  expect(setup([message('one', { title: '\u200B\u200B' })]).row('one').title).toBe('No title');
});

const many = (count: number, more: (index: number) => More = () => ({})) =>
  Array.from({ length: count }, (_, index) =>
    message(`m${String(index)}`, {
      at: 10 + index,
      title: `Noise ${String(index)}`,
      ...more(index),
    }),
  );

describe('in the list', () => {
  const mount = (records: readonly ActivityRecordLike[]) => {
    const made = setup(records);
    const open = vi.fn();
    render(<OperationsBody finding={() => null} operations={made.operations} open={open} />);
    return { ...made, open };
  };

  const region = () => within(screen.getByRole('region', { name: 'Activity' }));
  const rowOf = (title: string) => region().getByText(title).closest('tr')!;

  it('stands with the runs, with its plugin, its state, its text, how often and when', () => {
    mount([
      task('run', { state: 'failed', at: 5, title: 'Upgrade' }),
      message('one', {
        title: 'No answer',
        details: 'The feed gave no answer',
        at: 10,
        count: 12,
        repeatedAt: stamp(50),
      }),
    ]);
    const row = rowOf('No answer');
    expect(within(row).getAllByText('Alpha Cloud')).toHaveLength(1);
    expect(row).toHaveTextContent('×12');
    expect(row).toHaveTextContent('Error');
    expect(row).toHaveTextContent('The feed gave no answer');
    expect(row.querySelector('time')).toHaveAttribute(
      'data-ov-tip',
      expect.stringMatching(/^First /u),
    );
    expect(within(row).queryByRole('button', { name: /Stop|Retry/u })).toBeNull();
    expect(region().getByText('Needs a look').parentElement).toHaveTextContent('Needs a look2');
  });

  it('says its plugin by its name where no column does', () => {
    mount([
      message('one', { title: 'No answer' }),
      message('host', { title: 'Removed', via: 'host', source: {} }),
    ]);
    fireEvent.click(region().getByText('No answer'));
    expect(region().queryByRole('columnheader', { name: 'Plugin' })).toBeNull();
    expect(within(rowOf('No answer')).getByText('Alpha Cloud')).toBeVisible();
    expect(within(rowOf('Removed')).getByText('Omniview')).toBeVisible();
  });

  it('draws no markup and no link of the text', () => {
    mount([
      message('one', {
        title: '<a href="https://evil.test">Click</a>',
        details: '<img src=x onerror=alert(1)>',
      }),
    ]);
    const row = rowOf('<a href="https://evil.test">Click</a>');
    expect([row.querySelector('a'), row.querySelector('img')]).toEqual([null, null]);
    fireEvent.click(within(row).getByText('<a href="https://evil.test">Click</a>'));
    expect(document.querySelector('[data-run-shown] a, [data-run-shown] img')).toBeNull();
    expect(document.querySelector('[data-run-shown]')).toHaveTextContent('Alpha Cloud');
  });

  it('has a filter of its own, and is no run that failed', () => {
    mount([
      task('run', { state: 'failed', title: 'Upgrade' }),
      message('one', { title: 'No answer' }),
      message('two', { title: 'Loaded', severity: 'info' }),
    ]);
    fireEvent.click(screen.getByRole('radio', { name: 'Failed 1' }));
    expect(region().queryByText('No answer')).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'Messages 2' }));
    expect(region().queryByText('Upgrade')).toBeNull();
    expect(region().getByText('No answer')).toBeVisible();
    expect(region().getByText('Loaded')).toBeVisible();
  });

  it('is read once it was in sight for a second', async () => {
    const { markRead, operations } = mount([message('one'), message('info', { severity: 'info' })]);
    expect(operations.getSnapshot().badge).toMatchObject({
      tone: 'error',
      label: '1 unread error',
    });
    await wait(999);
    expect(markRead).not.toHaveBeenCalled();
    await wait(1);
    expect(markRead.mock.calls.map(([ids]) => new Set(ids))).toEqual([new Set(['one', 'info'])]);
    expect(operations.getSnapshot().badge).toBeUndefined();
  });
});

describe('a plugin that tells much', () => {
  const list = (records: readonly ActivityRecordLike[]) => {
    const made = setup(records);
    render(<OperationsBody finding={() => null} operations={made.operations} open={vi.fn()} />);
    const region = within(screen.getByRole('region', { name: 'Activity' }));
    const names = () =>
      [...document.querySelectorAll<HTMLElement>('[data-run]')].map((name) => name.dataset.run);
    return { ...made, region, names };
  };

  it('takes one line under the runs that failed, which says its newest text and opens to all of them', () => {
    const { names, region } = list([
      by('you', task('mine', { state: 'failed', at: 1 })),
      task('own', { state: 'failed', at: 3 }),
      by('agent', task('agent', { state: 'failed', at: 5 })),
      ...many(100),
      message('other', { at: 500, source: { pluginID: 'beta' } }),
    ]);
    const pile = 'pile:look:alpha|error|process';
    expect(names()).toEqual(['mine', 'agent', 'own', 'other', pile]);
    const line = region.getByRole('button', { name: /×100/u });
    expect(line).toHaveAttribute('aria-expanded', 'false');
    expect(line).toHaveTextContent('Noise 99');
    expect(within(line.closest('tr')!).getByText('Alpha Cloud')).toBeVisible();
    expect(region.getByText('Needs a look').parentElement).toHaveTextContent('Needs a look104');
    fireEvent.click(line);
    expect(names().slice(0, 7)).toEqual(['mine', 'agent', 'own', 'other', pile, 'm99', 'm98']);
    fireEvent.click(region.getByRole('button', { name: /×100/u, expanded: true }));
    expect(names()).toHaveLength(5);
  });

  it('has a line for each message up to three', () => {
    expect(list(many(3)).names()).toEqual(['m2', 'm1', 'm0']);
  });

  it('never has an error in one line with warnings, nor what a page says with what the process told', () => {
    const { names, region } = list([
      message('error', { title: 'Credentials expired' }),
      ...many(5, () => ({ severity: 'warning' })),
      ...Array.from({ length: 3 }, (_, index) =>
        message(`page${String(index)}`, {
          at: 100 + index,
          via: 'page',
          page: 'alpha',
          source: {},
        }),
      ),
    ]);
    expect(names()).toEqual([
      'page2',
      'page1',
      'page0',
      'pile:look:alpha|warning|process',
      'error',
    ]);
    expect(region.getByText('Credentials expired')).toBeVisible();
  });

  it('has a line of its own for each message that was read', () => {
    const { names } = list([
      ...many(5, () => ({ visibility: { read: true } })),
      message('new', { at: 900 }),
    ]);
    expect(names()).toEqual(['new', 'm4', 'm3', 'm2', 'm1', 'm0']);
  });

  it('is not read by the sight of its line, but by that of what it opens to', async () => {
    const { operations, markRead, region } = list([
      ...many(5),
      message('single', { at: 900, source: { pluginID: 'beta' } }),
    ]);
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      top: 10,
      bottom: 20,
    } as DOMRect);
    await wait(2500);
    expect(markRead.mock.calls.flat(2)).toEqual(['single']);
    expect(operations.getSnapshot().badge).toMatchObject({ label: '5 unread errors' });
    fireEvent.click(region.getByRole('button', { name: /×5/u }));
    await wait(2500);
    expect(new Set(markRead.mock.calls.flat(2))).toEqual(
      new Set(['single', 'm0', 'm1', 'm2', 'm3', 'm4']),
    );
    expect(operations.getSnapshot().badge).toBeUndefined();
  });

  it('folds nothing away that stands in the open list: what is new comes on top', async () => {
    const { names, push } = list(many(3));
    push([...many(3), ...many(6).slice(3)]);
    await wait(100);
    expect(names()).toEqual(['m5', 'm4', 'm3', 'm2', 'm1', 'm0']);
  });

  it('gathers what comes while the list is open in one new line, from the fourth on, and moves nothing that stands', async () => {
    const run = by('you', task('mine', { state: 'failed', at: 1 }));
    const { names, push, region } = list([run, ...many(2)]);
    push([run, ...many(60)]);
    await wait(100);
    const line = 'pile:look:new|alpha|error|process';
    expect(names()).toEqual(['mine', line, 'm4', 'm3', 'm2', 'm1', 'm0']);
    expect(region.getByRole('button', { name: /×55/u })).toHaveTextContent('Noise 59');
    push([run, ...many(61)]);
    await wait(100);
    expect(names()).toEqual(['mine', line, 'm4', 'm3', 'm2', 'm1', 'm0']);
    fireEvent.click(region.getByRole('button', { name: /×56/u }));
    expect(names().slice(0, 4)).toEqual(['mine', line, 'm60', 'm59']);
  });

  it('counts every one of them, and says 99+ above 99', () => {
    const { operations, push } = setup(many(3));
    const count = () => [
      operations.getSnapshot().unread.errors,
      operations.getSnapshot().badge?.label,
    ];
    expect(count()).toEqual([3, '3 unread errors']);
    push(many(4));
    expect(count()).toEqual([4, '4 unread errors']);
    push(many(99));
    expect(count()).toEqual([99, '99 unread errors']);
    push(many(100));
    expect(count()).toEqual([100, '99+ unread errors']);
  });
});

it('is seen as every row is, also where it does not count', async () => {
  const { operations, markRead } = setup([
    message('info', { severity: 'info' }),
    message('done', { severity: 'success' }),
  ]);
  expect([
    operations.getSnapshot().unread.errors,
    operations.getSnapshot().unread.warnings,
    operations.getSnapshot().badge,
  ]).toEqual([0, 0, undefined]);
  render(<OperationsBody finding={() => null} operations={operations} open={vi.fn()} />);
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
    top: 10,
    bottom: 20,
  } as DOMRect);
  await wait(2500);
  expect(new Set(markRead.mock.calls.flat(2))).toEqual(new Set(['info', 'done']));
});

it('marks as many as there are, in calls that the host takes', async () => {
  const { operations, markRead } = setup([]);
  await operations.markRead(Array.from({ length: 2300 }, (_, index) => String(index)));
  expect(markRead.mock.calls.map(([ids]) => ids.length)).toEqual([1000, 1000, 300]);
});

describe('under the bell', () => {
  const follow = (records: readonly ActivityRecordLike[]) => {
    const store = createNoticesStore();
    const made = setup(records, store);
    const detach = createRunTeller({
      operations: made.operations,
      notices: store,
      take: async (ids) => ({ mine: ids, later: [] }),
      inSight: () => false,
      refused: () => undefined,
    }).attach();
    const bar = () =>
      segmentsOf(tally(made.operations.getSnapshot(), { count: 0, running: [], recent: [] })).map(
        ({ text }) => text,
      );
    return { ...made, store, detach, bar };
  };

  it('has every message as a record of its own, so that both count the same', async () => {
    const { operations, store, detach } = follow([
      by('you', task('run', { state: 'failed', at: 1 })),
      ...many(100),
      message('warning', { severity: 'warning' }),
      message('old', { visibility: { read: true } }),
    ]);
    await wait(100);
    const { errors, warnings, label } = store.selectors.bell();
    expect([errors, warnings]).toEqual([101, 1]);
    expect(operations.getSnapshot().unread).toMatchObject({ errors: 101, warnings: 1 });
    expect(label).toBe('Notifications, 99+ unread, 99+ errors, 1 warning');
    store.readAll();
    await wait(100);
    expect([store.selectors.bell().unread, operations.getSnapshot().badge]).toEqual([0, undefined]);
    detach();
  });

  it('counts a batch that nothing of was run in none of the three', async () => {
    const batch = { ...by('you', task('all', { state: 'failed', at: 1 })), batchSize: 2 };
    const skipped = ['a', 'b'].map((id) => ({
      ...task(id, { state: 'cancelled', at: 1 }),
      parentId: 'all',
      batchChild: true,
      batchSkipped: true,
    }));
    const { operations, store, bar, detach } = follow([batch, ...skipped]);
    await wait(100);
    expect([
      operations.getSnapshot().unread.errors,
      operations.getSnapshot().badge,
      store.selectors.bell().errors,
      bar(),
    ]).toEqual([0, undefined, 0, []]);
    detach();
  });

  it('bar, tool and bell leave out what a muted plugin tells and does by itself, and nothing that a person started with it', async () => {
    const { operations, store, bar, detach } = follow([
      message('one'),
      task('own', { state: 'failed', at: 1 }),
      by('you', task('mine', { state: 'failed', at: 2, title: 'Upgrade' })),
      by('you', task('lost', { state: 'unknown', at: 3 })),
    ]);
    const counts = () => [
      operations.getSnapshot().unread.errors,
      operations.getSnapshot().unread.warnings,
      store.selectors.bell().errors,
      store.selectors.bell().warnings,
    ];
    await wait(100);
    expect(counts()).toEqual([3, 1, 3, 1]);
    expect(bar()).toEqual(['2 failed', '1 unknown']);
    store.mute('alpha', Date.now() + 60_000);
    await wait(100);
    expect(counts()).toEqual([1, 1, 1, 1]);
    expect(bar()[0]).toBe('Upgrade');
    await wait(61_000);
    expect(counts()).toEqual([3, 1, 3, 1]);
    detach();
  });

  it('is counted as the list counts it, is read and cleared in both, and has no toast', async () => {
    const { operations } = setup([
      message('one'),
      message('two', { severity: 'warning', at: 1 }),
      message('info', { severity: 'info' }),
    ]);
    const store = createNoticesStore();
    const detach = createRunTeller({
      operations,
      notices: store,
      take: async (ids) => ({ mine: ids, later: [] }),
      inSight: () => false,
      refused: () => undefined,
    }).attach();
    const agree = () => {
      const { errors, warnings } = operations.getSnapshot().unread;
      const bell = store.selectors.bell();
      expect([bell.errors, bell.warnings, bell.unread]).toEqual([
        errors,
        warnings,
        errors + warnings,
      ]);
      return bell.unread;
    };

    await wait(3000);
    expect(agree()).toBe(2);
    expect(store.getSnapshot().toasts.items).toHaveLength(0);
    expect(
      store.getSnapshot().recent.map(({ title, from, source }) => [title, from?.name, source]),
    ).toEqual([
      ['Message two', 'Alpha Cloud', 'alpha'],
      ['Message one', 'Alpha Cloud', 'alpha'],
    ]);
    await operations.markRead(['one']);
    await wait(100);
    expect(agree()).toBe(1);
    store.remove('run:two');
    await wait(100);
    expect(agree()).toBe(0);
    detach();
  });
});
