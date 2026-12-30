import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActivity } from '../../activity';
import { createActivityFeed, type ActivityRecordLike } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { OperationsBody } from '../../panel/operations/OperationsBody';
import { names, task, units } from '../../panel/operations/testing';
import type { OpenSubject } from '../../panel/subject';
import { faceOf, segmentsOf, tally } from '../model';
import type { Route, TabsState } from '../../core/tabs/types';
import { followRunNames, runNameOf } from '../page/route';
import { endedAs, rowsOfPhases, viewOf } from './model';
import type { RunAnswer, RunDetail, RunPhase } from './types';

afterEach(cleanup);

const running = (run: ActivityRecordLike['run']): ActivityRecordLike => ({
  ...task('a', { title: 'Update', source: { pluginID: 'alpha', connectionID: 'c-1' } }),
  run,
});
const thing = {
  address: { provider: 'p', authority: '', type: 'service', id: 'worker-1', scope: [] },
};
const DETAIL: RunDetail = {
  phases: [
    { id: 'apply', title: 'Apply', state: 'failed' },
    { id: 'back', title: 'Roll back', state: 'running' },
  ],
  morePhases: 2,
  groups: [
    { id: 'g1', phase: 'apply', title: 'worker', state: 'done', done: 3, total: 3 },
    {
      id: 'g2',
      phase: 'back',
      title: 'worker',
      state: 'failed',
      reason: 'Crashes',
      message: 'exit status 1',
      done: 1,
      failed: 1,
    },
  ],
  items: [
    { id: 'i1', group: 'g2', title: 'worker-0', state: 'running' },
    {
      id: 'i2',
      group: 'g2',
      title: 'worker-1',
      state: 'failed',
      reason: 'Crashes',
      message: 'exit status 1',
      resource: thing,
    },
  ],
};

function mount(
  first: ActivityRecordLike,
  readRun: (id: string) => Promise<RunAnswer>,
  shows = true,
) {
  const calls = {
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  };
  const control = createActivityFeed({ ...calls, readRun });
  const operations = createOperations({
    feed: control.feed,
    resolve: { ...names().resolve, shows: () => shows },
  });
  operations.attach();
  control.push([first]);
  const open = vi.fn<OpenSubject>();
  render(<OperationsBody finding={() => null} operations={operations} open={open} />);
  return {
    open,
    user: userEvent.setup(),
    push: (record: ActivityRecordLike) => {
      act(() => {
        control.push([record]);
      });
    },
  };
}

describe('the status bar', () => {
  const said = (...records: readonly ActivityRecordLike[]) => {
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push(records);
    return segmentsOf(tally(operations.getSnapshot(), createActivity().getSnapshot())).map(
      ({ text, sub }) => [text, sub].filter((part) => part !== undefined).join(' '),
    );
  };

  const by = (id: string, run: ActivityRecordLike['run']): ActivityRecordLike => ({
    ...running(run),
    id,
    actor: { kind: 'you' },
  });

  it('says first that one needs an answer', () => {
    expect(
      said(by('a', { revision: 1, failed: 1 }), { ...by('b', undefined), asking: true }),
    ).toEqual(['1 needs an answer', '1 failing']);
  });

  it('says the phase of a run, else its own words, and never what its steps are called', () => {
    const at = (run: ActivityRecordLike['run']) => ({
      ...by('a', run),
      presentation: {
        title: 'Update',
        message: 'Checking',
        progress: { kind: 'steps' as const, current: '1', total: '8', label: 'Steps' },
      },
    });
    expect([said(at({ revision: 1, phase: 'Ready' })), said(at({ revision: 1 }))]).toEqual([
      ['Update north Ready'],
      ['Update north Checking'],
    ]);
  });

  it('says what the list says of a run that goes on: 1 failing', () => {
    expect(said(by('a', { revision: 1, failed: 1 }))).toEqual(['Update north 1 failing']);
    expect(
      said(
        by('a', { revision: 1, failed: 3 }),
        by('b', { revision: 1, failed: 1 }),
        by('c', undefined),
      ),
    ).toEqual(['2 need a look', '1 running']);
    expect(
      said(by('a', { revision: 1, blocked: true }), by('b', { revision: 1, blocked: true })),
    ).toEqual(['2 need a look']);
    expect(said(by('a', { revision: 1, blocked: true, stalled: true }))).toEqual([
      'Update north stalled',
    ]);
    expect(
      said(by('a', { revision: 1, blocked: true })),
      'it waits for something that has a name',
    ).toEqual(['Update north blocked']);
    expect(
      said(by('a', { revision: 1, stalled: true }), by('b', { revision: 1, stalled: true })),
    ).toEqual(['2 stalled']);
    expect(
      said(by('a', { revision: 1, failed: 2 }), by('b', { revision: 1, blocked: true })),
      'one fails, the other waits',
    ).toEqual(['2 need a look']);
  });
});

describe('the status bar and its list, once a run has ended', () => {
  it('say how it ended, and nothing of what was open in it', () => {
    const record = running({ revision: 1, phase: 'Update', failed: 1, blocked: true });
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push([
      {
        ...record,
        finishedAt: '2026-11-24T10:00:40Z',
        actor: { kind: 'you' },
        task: { ...record.task!, state: 'cancelled' },
      },
    ]);
    const all = tally(operations.getSnapshot(), createActivity().getSnapshot());
    expect(segmentsOf(all)).toMatchObject([{ class: 'ended', sub: 'stopped' }]);
    expect(all.ended.map((row) => faceOf(row).word)).toEqual(['Stopped']);
  });
});

describe('how a run stands', () => {
  it('is said in the list by the fact, with the phase it is in', () => {
    const { push } = mount(
      running({ revision: 1, phase: 'Roll back', failed: 2, blocked: true }),
      async () => ({ revision: 1 }),
    );
    expect(screen.getByText('2 failing')).toBeInTheDocument();
    expect(screen.getByText('Roll back')).toBeInTheDocument();
    push(running({ revision: 2, blocked: true }));
    expect(screen.getByText('Blocked')).toBeInTheDocument();
    push(running({ revision: 3, unknown: true }));
    expect(screen.getByText('Outcome unknown')).toBeInTheDocument();
    push({
      ...running({ revision: 4, failed: 2 }),
      task: { state: 'succeeded', cancellation: 'unsupported' },
    });
    expect(screen.getByText('Succeeded')).toBeInTheDocument();
  });

  it('is what failed first, then the groups by their phase, with counts only where they are known', async () => {
    const { user, open } = mount(running({ revision: 1 }), async () => ({
      revision: 1,
      run: DETAIL,
    }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    const failing = within(await screen.findByRole('list', { name: 'Failing' }));
    expect(failing.getByRole('listitem')).toHaveTextContent('worker-1Crashesexit status 1');
    const groups = within(screen.getByRole('list', { name: 'Groups' })).getAllByRole('listitem');
    expect(groups[0]).toHaveTextContent('workerRoll back1 done');
    expect(groups[1]).toHaveTextContent('workerApply3 of 3');
    expect(
      within(screen.getByRole('list', { name: 'Phases' })).getByText('2 more'),
    ).toBeInTheDocument();
    await user.click(failing.getByRole('button', { name: 'worker-1' }));
    expect(open.mock.calls[0]?.[0]).toEqual({
      kind: 'resource',
      plugin: 'alpha',
      connection: 'c-1',
      address: { provider: 'p', type: 'service', id: 'worker-1', scope: [] },
    });
  });

  it('says what its producer wrote of an item and a group, also where it reads like the text of a connection', async () => {
    const said = 'dial tcp 10.0.0.9:5432: connect: connection refused';
    const { user } = mount(running({ revision: 1 }), async () => ({
      revision: 1,
      run: {
        items: [{ id: 'i', title: 'worker-1', state: 'failed', message: said }],
        groups: [{ id: 'g', title: 'worker', state: 'failed', message: said }],
      },
    }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    expect(await screen.findAllByText(said)).toHaveLength(2);
  });

  describe('once it has ended', () => {
    const open: RunDetail = {
      phases: [
        { id: 'p', title: 'Prepare', state: 'done' },
        { id: 'u', title: 'Update', state: 'running', started: '2026-11-24T10:00:00Z' },
        { id: 'r', title: 'Ready', state: 'waiting' },
      ],
      groups: [{ id: 'g', title: 'worker', state: 'running', done: 1 }],
      items: [{ id: 'i', title: 'worker-1', state: 'waiting' }],
    };
    const ended = (state: 'failed' | 'cancelled' | 'succeeded' | 'unknown'): ActivityRecordLike => {
      const record = running({ revision: 1, phase: 'Update' });
      return { ...record, finishedAt: '2026-11-24T10:00:40Z', task: { ...record.task!, state } };
    };

    const drawn = () => ({
      phases: within(screen.getByRole('list', { name: 'Phases' }))
        .getAllByRole('progressbar')
        .map((track) => track.getAttribute('aria-valuetext')),
      group: within(screen.getByRole('list', { name: 'Groups' }))
        .getAllByRole('img')[0]
        ?.getAttribute('aria-label'),
      parts: [
        ...screen.getByRole('list', { name: 'Phases' }).querySelectorAll('[data-ov-role]'),
      ].map((part) => part.getAttribute('data-ov-role')),
    });

    it.each([
      ['failed', ['Done', 'Failed', 'Not started'], 'Outcome unknown'],
      ['cancelled', ['Done', 'Stopped', 'Not started'], 'Stopped'],
      ['succeeded', ['Done', 'Outcome unknown', 'Not started'], 'Outcome unknown'],
      ['unknown', ['Done', 'Outcome unknown', 'Not started'], 'Outcome unknown'],
    ] as const)('has no part that runs, and its clock stands: %s', async (state, phases, group) => {
      const { user, push } = mount(running({ revision: 1, phase: 'Update' }), async () => ({
        revision: 1,
        run: open,
      }));
      await user.click(screen.getByRole('button', { name: 'Update' }));
      await screen.findByRole('list', { name: 'Phases' });
      expect(drawn()).toMatchObject({ phases: ['Done', 'Running', 'Waiting'], group: 'Running' });
      push(ended(state));
      expect(drawn()).toMatchObject({ phases, group });
      expect(drawn().parts).not.toContain('near');
      expect(screen.getByRole('list', { name: 'Phases' })).toHaveTextContent('Update0:40');
      expect(
        screen.getByRole('list', { name: 'Phases' }).querySelector('[aria-current]'),
      ).toBeNull();
      expect(open.phases?.[1]?.state, 'what came stays as it came').toBe('running');
    });

    it('fails no phase by guess: not beside one that failed, and not one of two that were open', () => {
      const states = (...phases: readonly RunPhase[]) =>
        endedAs({ phases }, 'failed').phases?.map(({ state }) => state);
      const phase = (id: string, state: 'failed' | 'running' | 'blocked') => ({
        id,
        title: id,
        state,
      });
      expect(states(phase('a', 'failed'), phase('b', 'running'))).toEqual(['failed', 'unknown']);
      expect(states(phase('a', 'running'), phase('b', 'blocked'))).toEqual(['unknown', 'unknown']);
      expect(states(phase('a', 'blocked'))).toEqual(['failed']);
    });
  });

  it('says in the list and once in the detail what the run says of itself, where there is no count: before its phase, on one line', async () => {
    const said = 'web-1 waits for budget web-budget, +2';
    const record = running({ revision: 1, phase: 'Update' });
    const { user, push } = mount(
      { ...record, presentation: { ...record.presentation, message: said } },
      async () => ({ revision: 1, run: undefined }),
    );
    expect(screen.getByText(said)).toHaveAttribute('data-ov-clip');
    await user.click(screen.getByRole('button', { name: 'Update' }));
    const detail = within(screen.getByRole('region', { name: 'Update' }));
    expect(detail.getByText(said)).toHaveAttribute('data-ov-clip');
    await user.click(detail.getByRole('button', { name: 'Close' }));
    push({
      ...record,
      presentation: { ...record.presentation, message: said, progress: units('3', '5', 'items') },
    });
    expect(screen.queryByText(said)).toBeNull();
    expect(
      screen.getByText('Update', { selector: '[data-ov-clip]:not([data-run] *)' }),
    ).toBeInTheDocument();
  });

  it('has no link where the window has no page', async () => {
    const { user } = mount(
      running({ revision: 1 }),
      async () => ({ revision: 1, run: DETAIL }),
      false,
    );
    await user.click(screen.getByRole('button', { name: 'Update' }));
    await screen.findByRole('list', { name: 'Failing' });
    expect(screen.queryByRole('button', { name: 'worker-1' })).not.toBeInTheDocument();
  });

  it('is read again with each revision, and an older answer that comes late changes nothing', async () => {
    const answers = new Map<number, (answer: RunAnswer) => void>();
    let asked = 0;
    const { user, push } = mount(
      running({ revision: 1 }),
      async () =>
        new Promise((resolve) => {
          asked += 1;
          answers.set(asked, resolve);
        }),
    );
    await user.click(screen.getByRole('button', { name: 'Update' }));
    push(running({ revision: 2 }));
    const say = async (call: number, revision: number, title: string) =>
      act(async () => {
        answers.get(call)?.({ revision, run: { items: [{ id: 'x', title, state: 'running' }] } });
      });
    await say(2, 2, 'new');
    await say(1, 1, 'old');
    expect(screen.getByRole('list', { name: 'Items' })).toHaveTextContent('new');
    expect(asked).toBe(2);
  });

  it('opens as a page of its own, which its route names', async () => {
    const { user, open } = mount(running(undefined), async () => ({ revision: 0 }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    await user.click(screen.getByRole('button', { name: 'Open as page' }));
    const subject = open.mock.calls[0]?.[0];
    expect(subject).toEqual({ kind: 'host', page: 'operations', params: { id: 'a' } });
  });
});

it('what a run left open when it succeeded is not listed as failing', () => {
  const told: RunDetail = {
    items: [
      { id: '1', title: 'one', state: 'running' },
      { id: '2', title: 'two', state: 'failed' },
    ],
  };
  const view = viewOf(endedAs(told, 'succeeded'), told);
  expect([view.trouble, view.left].map((items) => items.map(({ id }) => id))).toEqual([
    ['2'],
    ['1'],
  ]);
});

it.each([
  [
    'two of two, while an old one is still there',
    { done: 2, old: 1, total: 2 },
    [],
    ['good', 'good'],
  ],
  [
    'one that is done, one that runs, and an old one that runs',
    { done: 1, old: 1, total: 3 },
    [{ state: 'running' }, { state: 'running', old: true }],
    ['good', 'near', null],
  ],
  [
    'more than its total: what failed is seen',
    { done: 2, failed: 1, total: 2 },
    [{ state: 'running' }],
    ['good', 'bad'],
  ],
] as const)(
  'the bar of a group has as many parts as its total: %s',
  async (_, counts, members, roles) => {
    const run: RunDetail = {
      groups: [{ id: 'g', title: 'worker', state: 'running', ...counts }],
      items: members.map((member, index) => ({
        id: String(index),
        group: 'g',
        title: `worker-${String(index)}`,
        ...member,
      })),
    };
    const { user } = mount(running({ revision: 1 }), async () => ({ revision: 1, run }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    const bar = await screen.findByRole('progressbar', { name: 'worker' });
    expect([...bar.children].map((part) => part.getAttribute('data-ov-role'))).toEqual(roles);
  },
);

it('what never began is no trouble, and stands last', () => {
  const told: RunDetail = {
    items: [
      { id: '1', title: 'one', state: 'waiting' },
      { id: '2', title: 'two', state: 'failed' },
      { id: '3', title: 'three', state: 'done' },
    ],
  };
  const view = viewOf(endedAs(told, 'failed'), told);
  expect([view.trouble, view.left, view.rest].map((items) => items.map(({ id }) => id))).toEqual([
    ['2'],
    [],
    ['3', '1'],
  ]);
});

it('what follows the phases has a row of its own, and its name once', () => {
  const phase = (id: string, title: string): RunPhase => ({ id, title, state: 'done' });
  expect(
    rowsOfPhases([
      phase('1', 'Apply'),
      phase('2', 'Ready'),
      phase('3', 'Back: Apply'),
      phase('4', 'Back: Ready'),
    ]).map(({ title, phases }) => [title, phases.map((one) => one.title)]),
  ).toEqual([
    [undefined, ['Apply', 'Ready']],
    ['Back', ['Apply', 'Ready']],
  ]);
});

it('the tab of a run is named by its record, and by nothing once that is gone', () => {
  const route: Route = { plugin: 'host', contribution: 'operations', params: { id: 'a' } };
  const control = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  const refresh = vi.fn(() => true);
  const stop = followRunNames(operations, {
    getSnapshot: () => ({ tabs: { t: { location: { route } } } }) as unknown as TabsState,
    subscribe: () => () => undefined,
    refresh,
  });
  control.push([running(undefined)]);
  expect(runNameOf(route)).toBe('Update');
  control.push([]);
  expect(runNameOf(route)).toBeUndefined();
  expect(refresh).toHaveBeenCalledTimes(2);
  stop();
});

it('an item of a group that was left out is listed all the same', () => {
  const view = viewOf({ items: [{ id: '1', group: 'gone', title: 'one', state: 'running' }] });
  expect(view.rest).toHaveLength(1);
});

describe('how long a run took', () => {
  it('counts from the answer to its question', async () => {
    const { user } = mount(
      {
        ...task('a', { title: 'Update', state: 'failed' }),
        createdAt: '2026-11-24T10:00:00Z',
        answeredAt: '2026-11-24T10:01:00Z',
        finishedAt: '2026-11-24T10:01:02Z',
      },
      async () => ({ revision: 1 }),
    );
    await user.click(screen.getByRole('button', { name: 'Update' }));
    await screen.findByRole('region', { name: 'Update' });
    expect(/Took [\d:]+/u.exec(document.querySelector('[data-run-shown]')!.outerHTML)?.[0]).toBe(
      'Took 0:02',
    );
  });
});
