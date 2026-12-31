import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createObject,
  newPress,
  pageCreates,
  type CreateOptions,
  type CreateOutcome,
  type RunView,
} from './createObject';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', async () => ({
  ...(await import('@wailsio/runtime/cancellable')),
  Call: { ByName: transport.call },
  Create: {
    Any: (value: unknown) => value,
    Array: (fn: unknown) => fn,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
  },
}));

const SENT = 'sent-credential-4c1f7a9e';
const options: CreateOptions = {
  route: { connection: 'east' },
  target: {
    provider: 'inventory',
    authority: 'authority-1',
    type: 'widgets',
    scope: [{ dimension: 'site', match: 'oneOf', values: ['one'] }],
  },
  name: 'db-1',
  object: { kind: 'map', value: { secret: { kind: 'string', value: SENT } } },
  press: 'press-aaaaaaaaaaaaaaaaaaaaaaaa',
};
const run: RunView = {
  id: 'run-1',
  open: false,
  outcome: 'succeeded',
  effect: 'all',
  words: 'Created',
  can: [],
};
const UUID = /^[0-9a-f-]{36}$/;

type Sent = {
  readonly plugin: string;
  readonly lane: string;
  readonly payload: Record<string, unknown>;
};
/** What was asked of the host, in order. */
const sent = (): Sent[] =>
  (transport.call.mock.calls as Array<[string, string, string, string]>).map(
    ([method, plugin, lane, payload]) => {
      expect(method).toBe('github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run');
      return { plugin, lane, payload: JSON.parse(payload) as Record<string, unknown> };
    },
  );
const creates = () =>
  sent().filter(({ lane, payload }) => lane === 'create' && payload.known !== true);
const lookups = () => sent().filter(({ payload }) => payload.known === true);
/** A host that answers each create with `outcome`, and knows nothing of a press that is only looked up. */
const hostAnswers =
  (outcome?: CreateOutcome) =>
  async (_method: string, _plugin: string, lane: string, payload: string): Promise<unknown> =>
    Promise.resolve(
      lane !== 'create'
        ? { value: { kind: 'bool', value: true } }
        : {
            create: (JSON.parse(payload) as { known?: boolean }).known
              ? { status: 'unknown-press' }
              : outcome,
          },
    );
const answer = (outcome: CreateOutcome) =>
  transport.call.mockResolvedValueOnce({ create: outcome });
const shown = () => true;

beforeEach(() => {
  transport.call.mockReset().mockImplementation(hostAnswers());
});

describe('createObject of a page', () => {
  it('sends the press, the target, the name and the object to its own plugin, with a name for the call, and starts no connection first', async () => {
    answer({ status: 'run', run });
    expect(await pageCreates('inventory', new AbortController().signal)(options, shown)).toEqual({
      status: 'run',
      run,
    });
    expect(sent()).toEqual([
      { plugin: 'inventory', lane: 'create', payload: { ...options, call: expect.any(String) } },
    ]);
    expect(creates()[0]?.payload.call).toMatch(UUID);
  });

  it.each<CreateOutcome>([
    { status: 'run', run: { ...run, open: true, outcome: undefined, effect: 'unknown' } as never },
    { status: 'run', run: { ...run, outcome: 'unknown', effect: 'unknown', can: ['look'] } },
    { status: 'refused', message: 'Not created', fields: { '/name': 'Taken.' }, code: 'CONFLICT' },
    { status: 'denied' },
    { status: 'denied', code: 'PAUSED', retryAfterSeconds: 24 },
    { status: 'cancelled' },
  ])('answers what the host says: %o', async (outcome) => {
    answer(outcome);
    expect(await pageCreates('inventory', new AbortController().signal)(options, shown)).toEqual(
      outcome,
    );
  });

  it('asks nobody for a page that is not on screen', async () => {
    expect(
      await pageCreates('inventory', new AbortController().signal)(options, () => false),
    ).toEqual({ status: 'denied' });
    expect(creates()).toEqual([]);
  });

  it('outside a page it rejects', async () => {
    await expect(createObject(options)).rejects.toThrow('createObject runs in a page of a plugin.');
  });

  it('makes a press of the form that the host takes, another each time', () => {
    expect(newPress()).toMatch(/^[A-Za-z0-9-]{26,64}$/);
    expect(newPress()).not.toBe(newPress());
  });
});

describe('a lost call', () => {
  const lost = () => transport.call.mockRejectedValueOnce(new Error(`dial tcp: ${SENT}`));

  it("rejects with the host's public problem alone, also where the host says that nothing was dispatched by THIS call", async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    lost();
    const failure: unknown = await create(options, shown).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(Error);
    expect(JSON.stringify(failure) + String(failure)).not.toContain(SENT);

    transport.call.mockRejectedValueOnce(
      new Error(
        JSON.stringify({
          type: 'omniview:resource/forbidden',
          title: 'Access denied',
          status: 403,
          code: 'FORBIDDEN',
          detail: 'The operation is not permitted.',
          notDispatched: true,
        }),
      ),
    );
    await expect(create(options, shown)).rejects.toMatchObject({ code: 'FORBIDDEN' });
  });

  it('is asked again with the same press, though the page has left the screen and its signal has ended: it never reads "denied" or "cancelled" unasked', async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    lost();
    await expect(create(options, shown)).rejects.toThrow();
    transport.call.mockImplementation(async (_method, _plugin, lane: string) =>
      Promise.resolve(
        lane === 'create'
          ? { create: { status: 'run', run } }
          : { value: { kind: 'bool', value: false } },
      ),
    );
    expect(await create({ ...options, signal: AbortSignal.abort() }, () => false)).toEqual({
      status: 'run',
      run,
    });
    const [first, second] = creates();
    expect(second?.payload.press).toBe(first?.payload.press);
    expect(second?.payload.call).not.toBe(first?.payload.call);
    // The question that this call could raise is taken back, and only that of this call.
    expect(sent().at(-1)).toEqual({
      plugin: 'inventory',
      lane: 'create-withdraw',
      payload: { press: options.press, call: second?.payload.call },
    });
  });
});

describe('a press that this load of the page does not know', () => {
  const stopped: CreateOutcome = {
    status: 'refused',
    code: 'UNAVAILABLE',
    message: 'The plugin stopped. Nothing was sent.',
  };
  /** Each way in which the page would answer by itself, and what it then says. */
  const ways: ReadonlyArray<
    [
      name: string,
      more: Partial<CreateOptions>,
      onScreen: boolean,
      ended: boolean,
      own: CreateOutcome,
    ]
  > = [
    ['its signal has ended', { signal: AbortSignal.abort() }, true, false, { status: 'cancelled' }],
    ['the page is not on screen', {}, false, false, { status: 'denied' }],
    ['the plugin has stopped', {}, true, true, stopped],
  ];
  const ask = (
    [, more, onScreen, ended]: (typeof ways)[number],
    create = pageCreates('inventory', ended ? AbortSignal.abort() : new AbortController().signal),
  ) => create({ ...options, ...more }, () => onScreen);

  it.each(ways)('is looked up where %s: the run of an earlier load is answered', async (...way) => {
    answer({ status: 'run', run });
    expect(await ask(way)).toEqual({ status: 'run', run });
    expect(sent()).toHaveLength(1);
    expect(lookups()[0]?.payload).toEqual({ ...options, known: true });
  });

  it.each(ways)(
    'and that the host does not know either, where %s: nothing was sent',
    async (...way) => {
      expect(await ask(way)).toEqual(way[4]);
      expect(creates()).toEqual([]);
    },
  );

  it.each(ways)(
    'says nothing of it where the look is lost and %s, and asks nobody later',
    async (...way) => {
      const create = pageCreates(
        'inventory',
        way[3] ? AbortSignal.abort() : new AbortController().signal,
      );
      transport.call.mockRejectedValueOnce(new Error('gone'));
      await expect(ask(way, create)).rejects.toThrow();
      expect(await ask(way, create)).toEqual(way[4]);
      expect(creates()).toEqual([]);
    },
  );

  it('is only looked up by each of two calls at once', async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    await Promise.all([create(options, () => false), create(options, () => false)]);
    expect(lookups()).toHaveLength(2);
    expect(creates()).toEqual([]);
  });

  it('and that was used for other content is named to the next question', async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    answer({ status: 'refused', code: 'PRESS_USED', message: 'Already used.', run });
    await create(options, () => false);
    answer({ status: 'denied' });
    await create({ ...options, press: newPress() }, shown);
    expect(creates()[0]?.payload.after).toBe(run.id);
  });
});

describe('a press that the host has answered', () => {
  const make = () => pageCreates('inventory', new AbortController().signal);

  it('with a refusal is a new one: it is asked only for the page on screen, and not at all where its signal has ended', async () => {
    const create = make();
    answer({ status: 'refused', message: 'Choose one.', code: 'INVALID_INPUT' });
    await create(options, shown);
    expect(await create(options, () => false)).toEqual({ status: 'denied' });
    expect(await create({ ...options, signal: AbortSignal.abort() }, shown)).toEqual({
      status: 'cancelled',
    });
    expect(creates()).toHaveLength(1);
    answer({ status: 'run', run });
    expect(await create(options, shown)).toEqual({ status: 'run', run });
  });

  it('as used is asked about again, wherever the page is: its first run may exist', async () => {
    const create = make();
    const used = { status: 'refused', message: 'Already used.', code: 'PRESS_USED' } as const;
    answer(used);
    await create(options, shown);
    transport.call.mockImplementation(hostAnswers(used));
    expect(await create(options, () => false)).toEqual(used);
  });

  it.each<CreateOutcome>([
    { status: 'refused', message: 'Omniview cannot read its folder.', code: 'UNAVAILABLE' },
    { status: 'cancelled' },
    { status: 'denied' },
  ])(
    'after a call of it was lost is still asked about: %o does not say what became of that one',
    async (outcome) => {
      const create = make();
      transport.call.mockRejectedValueOnce(new Error('gone'));
      await expect(create(options, shown)).rejects.toThrow();
      answer(outcome);
      await create(options, shown);
      transport.call.mockImplementation(hostAnswers({ status: 'run', run }));
      expect(await create({ ...options, signal: AbortSignal.abort() }, () => false)).toEqual({
        status: 'run',
        run,
      });
    },
  );

  describe('while two calls of it are out', () => {
    const refusal = { status: 'refused', message: 'Choose one.', code: 'INVALID_INPUT' } as const;
    const twoOut = () => {
      const create = make();
      const calls = [0, 1].map(() => {
        const reply = Promise.withResolvers<{ create: CreateOutcome }>();
        transport.call.mockReturnValueOnce(reply.promise);
        const answered = create(options, shown);
        return async (outcome: CreateOutcome) => {
          reply.resolve({ create: outcome });
          expect(await answered).toEqual(outcome);
        };
      });
      const [one, two] = calls as [(typeof calls)[0], (typeof calls)[0]];
      /** A call that this side alone would answer "denied" or "cancelled". */
      const asksAgain = async () => {
        transport.call.mockImplementation(hostAnswers({ status: 'run', run }));
        for (const [signal, onScreen] of [
          [undefined, false],
          [AbortSignal.abort(), true],
        ] as const) {
          expect(await create({ ...options, signal }, () => onScreen)).toEqual({
            status: 'run',
            run,
          });
        }
      };

      return { create, one, two, asksAgain };
    };

    it('a late refusal of the first does not forget it', async () => {
      const { one, asksAgain } = twoOut();
      await one(refusal);
      await asksAgain();
    });

    it.each(['the refusal first', 'the run first'])(
      'and one is sent, it is asked about again: %s',
      async (order) => {
        const { one, two, asksAgain } = twoOut();
        if (order === 'the refusal first') {
          await one(refusal);
          await two({ status: 'run', run });
        } else {
          await two({ status: 'run', run });
          await one(refusal);
        }

        await asksAgain();
      },
    );

    it('and both are refused, it is a new one again', async () => {
      const { create, one, two } = twoOut();
      await two(refusal);
      await one(refusal);
      expect(await create(options, () => false)).toEqual({ status: 'denied' });
      expect(creates()).toHaveLength(2);
    });
  });

  it('in one call and lost in another is asked about again: the lost one may have been sent', async () => {
    const create = make();
    const first = Promise.withResolvers<{ create: CreateOutcome }>();
    transport.call.mockReturnValueOnce(first.promise);
    const lost = create(options, shown);
    answer({ status: 'cancelled' });
    await create(options, shown);
    first.reject(new Error('gone'));
    await expect(lost).rejects.toThrow();
    transport.call.mockImplementation(hostAnswers({ status: 'run', run }));
    expect(await create(options, () => false)).toEqual({ status: 'run', run });
  });
});

describe('signal', () => {
  it('that has ended before the send asks nothing', async () => {
    expect(
      await pageCreates('inventory', new AbortController().signal)(
        { ...options, signal: AbortSignal.abort() },
        shown,
      ),
    ).toEqual({ status: 'cancelled' });
    expect(creates()).toEqual([]);
  });

  it.each<[string, CreateOutcome]>([
    ['while the question stands: the host takes it back', { status: 'cancelled' }],
    ['after the yes: the page gets the run', { status: 'run', run }],
  ])('%s', async (_name, outcome) => {
    const reply = Promise.withResolvers<{ create: CreateOutcome }>();
    transport.call.mockReturnValueOnce(reply.promise);
    transport.call.mockResolvedValueOnce({ value: { kind: 'bool', value: true } });
    const stop = new AbortController();
    const settled = vi.fn();
    const pending = pageCreates('inventory', new AbortController().signal)(
      { ...options, signal: stop.signal },
      shown,
    );
    void pending.then(settled);

    stop.abort();
    await Promise.resolve();
    // The call goes on until the host says what became of it.
    expect(settled).not.toHaveBeenCalled();
    const [first, back] = sent();
    expect(back).toEqual({
      plugin: 'inventory',
      lane: 'create-withdraw',
      payload: { press: options.press, call: first?.payload.call },
    });

    reply.resolve({ create: outcome });
    expect(await pending).toEqual(outcome);
  });

  describe('of the load, which ends when the plugin stops', () => {
    const stopped = {
      status: 'refused',
      code: 'UNAVAILABLE',
      message: 'The plugin stopped. Nothing was sent.',
    };
    /** A create whose question stands, and what ends it. */
    const asking = () => {
      const reply = Promise.withResolvers<{ create: CreateOutcome }>();
      transport.call.mockReturnValueOnce(reply.promise);
      transport.call.mockResolvedValue({ value: { kind: 'bool', value: true } });
      const load = new AbortController();
      const page = new AbortController();
      const pending = pageCreates('inventory', load.signal)(
        { ...options, signal: page.signal },
        shown,
      );
      return { load, page, pending, reply };
    };

    it('takes the question back, and the page reads that the plugin stopped', async () => {
      const { load, page, pending, reply } = asking();
      load.abort();
      // A page that goes with its plugin ends its own signal as well.
      page.abort();
      expect(sent().map(({ lane }) => lane)).toEqual(['create', 'create-withdraw']);
      reply.resolve({ create: { status: 'cancelled' } });
      expect(await pending).toEqual(stopped);
    });

    it('after the page gave up changes nothing: that is the cancel of the page', async () => {
      const { load, page, pending, reply } = asking();
      page.abort();
      load.abort();
      expect(sent().map(({ lane }) => lane)).toEqual(['create', 'create-withdraw']);
      reply.resolve({ create: { status: 'cancelled' } });
      expect(await pending).toEqual({ status: 'cancelled' });
    });

    it('hides no run that was sent, and no refusal of the host', async () => {
      for (const outcome of [
        { status: 'run', run },
        { status: 'refused', message: 'Not created' },
      ] as const) {
        const { load, pending, reply } = asking();
        load.abort();
        reply.resolve({ create: outcome });
        expect(await pending).toEqual(outcome);
      }
    });

    it('that has ended before the call asks nothing', async () => {
      const create = pageCreates('inventory', AbortSignal.abort());
      expect(await create(options, shown)).toEqual(stopped);
      expect(creates()).toEqual([]);
    });
  });

  it('after the answer does nothing', async () => {
    answer({ status: 'run', run });
    const stop = new AbortController();
    await pageCreates('inventory', new AbortController().signal)(
      { ...options, signal: stop.signal },
      shown,
    );
    stop.abort();
    expect(transport.call).toHaveBeenCalledOnce();
  });
});

describe('a press that was used for other content', () => {
  const used: CreateOutcome = {
    status: 'refused',
    code: 'PRESS_USED',
    message: 'Already used for db-0. Nothing more was sent.',
    run: { ...run, id: 'run-0' },
  };

  it('is named to the next questions of the same type and connection, until one is sent', async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    answer(used);
    await create(options, shown);
    answer({ status: 'run', run });
    await create({ ...options, press: newPress(), route: { connection: 'west' } }, shown);
    answer({ status: 'denied' });
    await create({ ...options, press: newPress() }, shown);
    answer({ status: 'run', run });
    await create({ ...options, press: newPress() }, shown);
    answer({ status: 'run', run });
    await create({ ...options, press: newPress() }, shown);
    expect(creates().map(({ payload }) => payload.after)).toEqual([
      undefined,
      undefined,
      'run-0',
      'run-0',
      undefined,
    ]);
  });

  it("never takes the place of the page's own `after`, and is still named afterwards", async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    answer(used);
    await create(options, shown);
    for (const after of ['run-9', undefined]) {
      answer({ status: 'run', run });
      await create({ ...options, press: newPress(), after }, shown);
    }

    expect(creates().map(({ payload }) => payload.after)).toEqual([undefined, 'run-9', 'run-0']);
  });

  it('without a run that can be read names none', async () => {
    const create = pageCreates('inventory', new AbortController().signal);
    answer({ status: 'refused', code: 'PRESS_USED', message: 'Omniview cannot read it.' });
    await create(options, shown);
    answer({ status: 'run', run });
    await create({ ...options, press: newPress() }, shown);
    expect(creates()[1]?.payload.after).toBeUndefined();
  });
});
