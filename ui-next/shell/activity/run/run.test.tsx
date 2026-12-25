import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActivity } from '../../activity';
import { createActivityFeed, type ActivityRecordLike } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { OperationsBody } from '../../panel/operations/OperationsBody';
import { names, task } from '../../panel/operations/testing';
import type { OpenSubject } from '../../panel/subject';
import { segmentsOf, tally } from '../model';
import { runNameOf, runOf } from '../page/route';
import { viewOf } from './model';
import type { RunAnswer, RunDetail } from './types';

afterEach(cleanup);

const running = (run: ActivityRecordLike['run']): ActivityRecordLike => ({ ...task('a', { title: 'Update', source: { pluginID: 'alpha', connectionID: 'c-1' } }), run });
const thing = { address: { provider: 'p', authority: '', type: 'service', id: 'worker-1', scope: [] } };
const DETAIL: RunDetail = {
  phases: [{ id: 'apply', title: 'Apply', state: 'failed' }, { id: 'back', title: 'Roll back', state: 'running' }],
  morePhases: 2,
  groups: [
    { id: 'g1', phase: 'apply', title: 'worker', state: 'done', done: 3, total: 3 },
    { id: 'g2', phase: 'back', title: 'worker', state: 'failed', reason: 'Crashes', message: 'exit status 1', done: 1, failed: 1 },
  ],
  items: [{ id: 'i1', group: 'g2', title: 'worker-0', state: 'running' }, { id: 'i2', group: 'g2', title: 'worker-1', state: 'failed', reason: 'Crashes', message: 'exit status 1', resource: thing }],
};

function mount(first: ActivityRecordLike, readRun: (id: string) => Promise<RunAnswer>, shows = true) {
  const calls = { cancel: async () => undefined, markRead: async () => undefined, clear: async () => undefined, restore: async () => undefined };
  const control = createActivityFeed({ ...calls, readRun });
  const operations = createOperations({ feed: control.feed, resolve: { ...names().resolve, shows: () => shows } });
  operations.attach();
  control.push([first]);
  const open = vi.fn<OpenSubject>();
  render(<OperationsBody operations={operations} open={open} />);
  return { open, user: userEvent.setup(), push: (record: ActivityRecordLike) => {
    act(() => {
      control.push([record]);
    });
  } };
}

describe('the status bar', () => {
  const said = (...records: readonly ActivityRecordLike[]) => {
    const control = createActivityFeed({ cancel: async () => undefined, markRead: async () => undefined, clear: async () => undefined, restore: async () => undefined });
    const operations = createOperations({ feed: control.feed, resolve: names().resolve });
    operations.attach();
    control.push(records);
    return segmentsOf(tally(operations.getSnapshot(), createActivity().getSnapshot())).map(({ text, sub }) => [text, sub].filter((part) => part !== undefined).join(' '));
  };

  const by = (id: string, run: ActivityRecordLike['run']): ActivityRecordLike => ({ ...running(run), id, actor: { kind: 'you' } });

  it('says what the list says of a run that goes on: 1 failing', () => {
    expect(said(by('a', { revision: 1, failed: 1 }))).toEqual(['Update north 1 failing']);
    expect(said(by('a', { revision: 1, failed: 3 }), by('b', { revision: 1, failed: 1 }), by('c', undefined))).toEqual(['2 failing', '1 running']);
    expect(said(by('a', { revision: 1, blocked: true }), by('b', { revision: 1, blocked: true }))).toEqual(['2 blocked']);
  });
});

describe('how a run stands', () => {
  it('is said in the list by the fact, with the phase it is in', () => {
    const { push } = mount(running({ revision: 1, phase: 'Roll back', failed: 2, blocked: true }), async () => ({ revision: 1 }));
    expect(screen.getByText('2 failing')).toBeInTheDocument();
    expect(screen.getByText('Roll back')).toBeInTheDocument();
    push(running({ revision: 2, blocked: true }));
    expect(screen.getByText('Blocked')).toBeInTheDocument();
    push(running({ revision: 3, unknown: true }));
    expect(screen.getByText('Outcome unknown')).toBeInTheDocument();
    push({ ...running({ revision: 4, failed: 2 }), task: { state: 'succeeded', cancellation: 'unsupported' } });
    expect(screen.getByText('Succeeded')).toBeInTheDocument();
  });

  it('is what failed first, then the groups by their phase, with counts only where they are known', async () => {
    const { user, open } = mount(running({ revision: 1 }), async () => ({ revision: 1, run: DETAIL }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    const failing = within(await screen.findByRole('list', { name: 'Failing' }));
    expect(failing.getByRole('listitem')).toHaveTextContent('worker-1Crashesexit status 1');
    const groups = within(screen.getByRole('list', { name: 'Groups' })).getAllByRole('listitem');
    expect(groups[0]).toHaveTextContent('workerRoll back1 done');
    expect(groups[1]).toHaveTextContent('workerApply3 of 3');
    expect(within(screen.getByRole('list', { name: 'Phases' })).getByText('2 more')).toBeInTheDocument();
    await user.click(failing.getByRole('button', { name: 'worker-1' }));
    expect(open.mock.calls[0]?.[0]).toEqual({ kind: 'resource', plugin: 'alpha', connection: 'c-1', address: { provider: 'p', type: 'service', id: 'worker-1', scope: [] } });
  });

  it('says what its producer wrote of an item and a group, also where it reads like the text of a connection', async () => {
    const said = 'dial tcp 10.0.0.9:5432: connect: connection refused';
    const { user } = mount(running({ revision: 1 }), async () => ({ revision: 1, run: { items: [{ id: 'i', title: 'worker-1', state: 'failed', message: said }], groups: [{ id: 'g', title: 'worker', state: 'failed', message: said }] } }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    expect(await screen.findAllByText(said)).toHaveLength(2);
  });

  it('has no link where the window has no page', async () => {
    const { user } = mount(running({ revision: 1 }), async () => ({ revision: 1, run: DETAIL }), false);
    await user.click(screen.getByRole('button', { name: 'Update' }));
    await screen.findByRole('list', { name: 'Failing' });
    expect(screen.queryByRole('button', { name: 'worker-1' })).not.toBeInTheDocument();
  });

  it('is read again with each revision, and an older answer that comes late changes nothing', async () => {
    const answers = new Map<number, (answer: RunAnswer) => void>();
    let asked = 0;
    const { user, push } = mount(running({ revision: 1 }), async () => new Promise((resolve) => {
      asked += 1;
      answers.set(asked, resolve);
    }));
    await user.click(screen.getByRole('button', { name: 'Update' }));
    push(running({ revision: 2 }));
    const say = async (call: number, revision: number, title: string) => act(async () => {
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
    expect(subject).toEqual({ kind: 'host', page: 'operations', params: { id: 'a', name: 'Update' } });
    const route = { plugin: 'host', contribution: 'operations', params: { id: 'a', name: 'Update' } };
    expect([runOf(route), runNameOf(route), runOf({ ...route, params: {} })]).toEqual(['a', 'Update', undefined]);
  });
});

it('an item of a group that was left out is listed all the same', () => {
  const view = viewOf({ items: [{ id: '1', group: 'gone', title: 'one', state: 'running' }] });
  expect(view.rest).toHaveLength(1);
});
