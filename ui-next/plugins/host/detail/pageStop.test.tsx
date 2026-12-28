import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createActivityFeed,
  type ActivityRecordLike,
  type StopAsked,
} from '../../../shell/panel/activity';
import { createOperations } from '../../../shell/panel/operations/model';
import { names, task } from '../../../shell/panel/operations/testing';
import { createPageStops, PageStopQuestion } from './pageStop';

// The test environment has no `showModal`.
const modal = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

// A page's `stopRun`, over the host's own records and question: which run it may name, who says yes, and what the page hears.

const reference = (id: string, authority = 'a1'): ResourceReference => ({
  address: {
    provider: 'alpha',
    authority,
    type: 'releases',
    scope: [{ dimension: 'folder', value: 'shop' }],
    id,
  },
});
const HERE = { plugin: 'alpha', connection: 'c-1' };

function run(
  id: string,
  patch: Partial<ActivityRecordLike> = {},
  options: Parameters<typeof task>[1] = {},
): ActivityRecordLike {
  return {
    ...task(id, {
      cancellation: 'available',
      source: {
        pluginID: 'alpha',
        connectionID: 'c-1',
        resource: { route: { connection: 'c-1' }, reference: reference('web') },
      },
      ...options,
    }),
    ...patch,
  };
}

let press = 1;
const cancel = vi.fn<(id: string, question?: string) => Promise<ActivityRecordLike | undefined>>();
const askStop = vi.fn<(id: string) => Promise<StopAsked>>();
const fail = vi.fn();

function drawn(...records: readonly ActivityRecordLike[]) {
  const { feed, push } = createActivityFeed({
    askStop,
    cancel,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
    readRun: undefined,
  });
  push(records);
  const operations = createOperations({ feed, resolve: names().resolve, fail });
  const stops = createPageStops(feed, operations, () => press);
  render(<PageStopQuestion stops={stops} operations={operations} />);
  return {
    push,
    ask: async (activityId?: string, at = reference('web'), place = HERE) =>
      stops.ask(place, { reference: at, activityId }),
  };
}

beforeEach(() => {
  press = 1;
  askStop.mockResolvedValue({ id: 'q-1' });
  cancel.mockImplementation(async (id) => run(id, {}, { cancellation: 'requested' }));
});
afterEach(() => {
  vi.resetAllMocks();
});

const yes = async (user: ReturnType<typeof userEvent.setup>) =>
  user.click(await screen.findByRole('button', { name: 'Stop' }));

describe('a page that stops a run', () => {
  it("stops it on the person's yes to the host's question, and says that the plugin has it", async () => {
    const user = userEvent.setup();
    const { ask } = drawn(run('r-1'));
    const answer = ask();
    expect(cancel).not.toHaveBeenCalled();
    await yes(user);
    expect(await answer).toBe('reached');
    expect(cancel).toHaveBeenCalledExactlyOnceWith('r-1', 'q-1');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('says that it is asked, and not stopped, while the plugin has not heard of it', async () => {
    const user = userEvent.setup();
    cancel.mockResolvedValue(run('r-1', { stopPending: true }, { cancellation: 'requested' }));
    const { ask } = drawn(run('r-1'));
    const answer = ask();
    await yes(user);
    expect(await answer).toBe('asked');
  });

  it('stops nothing on a no', async () => {
    const user = userEvent.setup();
    const answer = drawn(run('r-1')).ask();
    await screen.findByRole('button', { name: 'Stop' });
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await answer).toBe('cancelled');
    expect(cancel).not.toHaveBeenCalled();
  });

  it("hears a no that was said in a window of the host's", async () => {
    askStop.mockResolvedValue({ id: 'q-1', apart: true });
    cancel.mockResolvedValue(undefined);
    expect(await drawn(run('r-1')).ask()).toBe('cancelled');
  });

  it('hears that it failed, and the person is told by the window', async () => {
    const user = userEvent.setup();
    cancel.mockRejectedValue(new Error('refused'));
    const answer = drawn(run('r-1')).ask();
    await yes(user);
    expect(await answer).toBe('failed');
    expect(fail).toHaveBeenCalledOnce();
  });

  it.each<[string, readonly ActivityRecordLike[]]>([
    [
      'another plugin',
      [
        run(
          'r-1',
          {},
          {
            source: {
              pluginID: 'beta',
              connectionID: 'c-1',
              resource: { route: { connection: 'c-1' }, reference: reference('web') },
            },
          },
        ),
      ],
    ],
    [
      'another connection',
      [
        run(
          'r-1',
          {},
          {
            source: {
              pluginID: 'alpha',
              connectionID: 'c-2',
              resource: { route: { connection: 'c-2' }, reference: reference('web') },
            },
          },
        ),
      ],
    ],
    [
      'another object',
      [
        run(
          'r-1',
          {},
          {
            source: {
              pluginID: 'alpha',
              connectionID: 'c-1',
              resource: { route: { connection: 'c-1' }, reference: reference('api') },
            },
          },
        ),
      ],
    ],
    [
      'the object under another authority',
      [
        run(
          'r-1',
          {},
          {
            source: {
              pluginID: 'alpha',
              connectionID: 'c-1',
              resource: { route: { connection: 'c-1' }, reference: reference('web', 'a2') },
            },
          },
        ),
      ],
    ],
    ['no object', [run('r-1', {}, { source: { pluginID: 'alpha', connectionID: 'c-1' } })]],
    ['a run that cannot be stopped', [run('r-1', {}, { cancellation: 'unsupported' })]],
    ['a member of a batch', [run('r-1', { batchChild: true })]],
    ['a run that has ended', [run('r-1', {}, { state: 'succeeded' })]],
    ['nothing', []],
  ])(
    'finds none for %s, named or not, but for one that it names and that has ended',
    async (what, records) => {
      const { ask } = drawn(...records);
      expect(await ask()).toBe('none');
      expect(await ask('r-1')).toBe(what === 'a run that has ended' ? 'ended' : 'none');
      expect(askStop).not.toHaveBeenCalled();
    },
  );

  it('never takes one of several: the page names it', async () => {
    const user = userEvent.setup();
    const { ask } = drawn(run('r-1'), run('r-2'));
    expect(await ask()).toBe('several');
    expect(askStop).not.toHaveBeenCalled();
    const answer = ask('r-1');
    await yes(user);
    expect(await answer).toBe('reached');
    expect(cancel).toHaveBeenCalledExactlyOnceWith('r-1', 'q-1');
  });

  it.each([
    [true, 'asked'],
    [false, 'reached'],
  ] as const)(
    'asks no second question for a stop that is asked already (kept: %s)',
    async (stopPending, heard) => {
      expect(await drawn(run('r-1', { stopPending }, { cancellation: 'requested' })).ask()).toBe(
        heard,
      );
      expect(askStop).not.toHaveBeenCalled();
    },
  );

  // Such a stop ends only the watching: the work goes on, and a page must not start it again.
  it.each<[string, ActivityRecordLike]>([
    [
      'is asked for',
      {
        ...run('r-1', {}, { cancellation: 'requested' }),
        task: { state: 'running', cancellation: 'requested', cancelEffect: 'detach' },
      },
    ],
    ['was made', { ...run('r-1', {}, { state: 'cancelled' }), unfollowed: true }],
  ])(
    'says that a run whose work goes on is not followed any more, once that %s',
    async (_, record) => {
      expect(await drawn(record).ask('r-1')).toBe('unfollowed');
    },
  );

  it.each([undefined, {}, { reference: null }, { reference: {} }])(
    'never rejects: %j is a failure',
    async (target) => {
      const { feed, push } = createActivityFeed({
        askStop,
        cancel,
        markRead: async () => undefined,
        clear: async () => undefined,
        restore: async () => undefined,
        readRun: undefined,
      });
      push([run('r-1')]);
      expect(
        await createPageStops(
          feed,
          createOperations({ feed, resolve: names().resolve }),
          () => press,
        ).ask(HERE, target as never),
      ).toBe('failed');
    },
  );

  describe('that was started on a type, as an install is', () => {
    const typeTarget = {
      provider: 'alpha',
      authority: 'a1',
      type: 'releases',
      scope: [{ dimension: 'folder', match: 'oneOf' as const, values: ['shop'] }],
    };
    const install = (
      id: string,
      patch: Partial<ActivityRecordLike> = {},
      source = { pluginID: 'alpha', connectionID: 'c-1' },
    ) => run(id, { typeTarget, ...patch }, { source });
    const asked = async (records: readonly ActivityRecordLike[], target: unknown) => {
      const { feed, push } = createActivityFeed({
        askStop,
        cancel,
        markRead: async () => undefined,
        clear: async () => undefined,
        restore: async () => undefined,
        readRun: undefined,
      });
      push(records);
      return createPageStops(
        feed,
        createOperations({ feed, resolve: names().resolve }),
        () => press,
      ).ask(HERE, target as never);
    };

    it('stops the one that the page names by its id, on the same question', async () => {
      const user = userEvent.setup();
      const { feed, push } = createActivityFeed({
        askStop,
        cancel,
        markRead: async () => undefined,
        clear: async () => undefined,
        restore: async () => undefined,
        readRun: undefined,
      });
      push([install('i-1'), install('i-2')]);
      const operations = createOperations({ feed, resolve: names().resolve, fail });
      const stops = createPageStops(feed, operations, () => press);
      render(<PageStopQuestion stops={stops} operations={operations} />);
      const answer = stops.ask(HERE, { typeTarget, activityId: 'i-2' });
      await yes(user);
      expect(await answer).toBe('reached');
      expect(cancel).toHaveBeenCalledExactlyOnceWith('i-2', 'q-1');
    });

    it.each<[string, unknown]>([
      ['no id', { typeTarget }],
      ['an empty id', { typeTarget, activityId: '' }],
    ])('never takes one by its type alone: %s', async (_, target) => {
      expect(await asked([install('i-1')], target)).toBe('failed');
      expect(askStop).not.toHaveBeenCalled();
    });

    it.each<[string, ActivityRecordLike, unknown]>([
      [
        'another type',
        install('i-1'),
        { typeTarget: { ...typeTarget, type: 'charts' }, activityId: 'i-1' },
      ],
      [
        'another authority',
        install('i-1'),
        { typeTarget: { ...typeTarget, authority: 'a2' }, activityId: 'i-1' },
      ],
      [
        'another scope',
        install('i-1'),
        {
          typeTarget: { ...typeTarget, scope: [{ dimension: 'folder', match: 'any' }] },
          activityId: 'i-1',
        },
      ],
      [
        'another plugin',
        install('i-1', {}, { pluginID: 'beta', connectionID: 'c-1' }),
        { typeTarget, activityId: 'i-1' },
      ],
      [
        'another connection',
        install('i-1', {}, { pluginID: 'alpha', connectionID: 'c-2' }),
        { typeTarget, activityId: 'i-1' },
      ],
      ['a run on an object', run('i-1'), { typeTarget, activityId: 'i-1' }],
      [
        'a member of a batch',
        install('i-1', { batchChild: true }),
        { typeTarget, activityId: 'i-1' },
      ],
      [
        'one of a type, asked for as an object',
        install('i-1'),
        { reference: reference('web'), activityId: 'i-1' },
      ],
    ])('finds none for %s', async (_, record, target) => {
      expect(await asked([record], target)).toBe('none');
      expect(askStop).not.toHaveBeenCalled();
    });
  });

  it('asks also where Activity would not: of a stop that ends only the watching', async () => {
    const user = userEvent.setup();
    askStop.mockResolvedValue({ id: '', none: true });
    const watched = (cancellation: 'available' | 'requested'): ActivityRecordLike => ({
      ...run('r-1'),
      task: { state: 'running', cancellation, cancelEffect: 'detach' },
    });
    cancel.mockResolvedValue(watched('requested'));
    const answer = drawn(watched('available')).ask();
    expect(await screen.findByText('What has begun goes on.')).toBeInTheDocument();
    expect(cancel).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: /^Stop/ }));
    expect(await answer).toBe('unfollowed');
  });

  it('asks nothing before the first press of the window: a page does not ask as it opens', async () => {
    press = 0;
    expect(await drawn(run('r-1')).ask()).toBe('failed');
    expect(askStop).not.toHaveBeenCalled();
  });

  it('asks once for a press: a page that heard a no does not ask again by itself', async () => {
    const user = userEvent.setup();
    const { ask } = drawn(run('r-1'));
    const answer = ask();
    const no = await screen.findByRole('button', { name: 'Cancel' });
    press += 1; // The no is a press too, and not one for the page.
    await user.click(no);
    expect(await answer).toBe('cancelled');
    expect(await ask()).toBe('failed');
    expect(askStop).toHaveBeenCalledOnce();
    press += 1;
    const next = ask();
    await yes(user);
    expect(await next).toBe('reached');
  });

  it('has one question open: a second press for it waits for the same answer, and one for another run fails', async () => {
    const user = userEvent.setup();
    const { ask } = drawn(run('r-1'), run('r-2'));
    const answers = [ask('r-1'), ask('r-1')];
    expect(await ask('r-2')).toBe('failed');
    await yes(user);
    expect(await Promise.all(answers)).toEqual(['reached', 'reached']);
    expect(cancel).toHaveBeenCalledOnce();
  });

  it('hears that the run ended while the question was open', async () => {
    const user = userEvent.setup();
    const { ask, push } = drawn(run('r-1'));
    const answer = ask();
    await screen.findByRole('button', { name: 'Stop' });
    act(() => {
      push([run('r-1', {}, { state: 'succeeded' })]);
    });
    expect(await screen.findByText('It has ended.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(await answer).toBe('ended');
    expect(cancel).not.toHaveBeenCalled();
  });
});
