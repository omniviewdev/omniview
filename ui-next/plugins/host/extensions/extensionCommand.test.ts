import { PluginManager } from '@omniviewdev/runtime/api';
import {
  PLACEMENTS,
  type ActionKind,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type { CommandContextV1 } from '@omniviewdev/runtime/ui/extensions/v2';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import {
  ExtensionAuthority,
  type ExtensionDemand,
  type ExtensionSource,
} from './extensionAuthority';
import { commandsOf, noticeTitle, type CommandHost } from './extensionCommand';
import { carryOutCommand, COMMAND_DEADLINE_MS, runExtensionCommand } from './extensionCommandRun';

// The real authority and role loader run over an asset supplied by the test. Only the native consent transport is stubbed; no renderer can answer a question.
const confirmation = vi.hoisted(() => vi.fn());
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  confirmExtensionCommand: confirmation,
}));

const native = vi.fn();
const clipboard = vi.hoisted(() => vi.fn<(text: string) => Promise<boolean>>());
vi.mock('../../../shell/panel/logs/clipboard', () => ({ copyToClipboard: clipboard }));
const reconnect = vi.hoisted(() => ({ listeners: new Set<() => void>() }));
vi.mock('@omniviewdev/runtime/runtime', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  onEventsReconnect: (listener: () => void) => {
    reconnect.listeners.add(listener);
    return () => {
      reconnect.listeners.delete(listener);
    };
  },
}));
const invoke =
  vi.fn<
    (
      name: string,
      input: Readonly<Record<string, unknown>>,
      context: CommandContextV1,
      identity: unknown,
    ) => unknown
  >();
const OFFERS = ['ask', 'run', 'wipe'] as const;
const code = `System.register([], function (publish) { return { execute: function () {
  const identity = {};
  publish({ ${OFFERS.map((name) => `${name}: (input, context) => __roleInvocation('${name}', input, context, identity)`).join(',')} });
} }; });`;
const menu = {
  kind: 'menu',
  protocol: 'owner/menu@1',
  fields: { tag: 'string', other: 'string' },
  optional: ['tag', 'other'],
} as const;
const offers = [
  { ...menu, id: 'run', label: 'Run it', requests: ['tag'], action: { kind: 'command' } },
  {
    ...menu,
    id: 'wipe',
    label: 'Wipe cache',
    requests: ['tag'],
    action: {
      kind: 'command',
      confirm: {
        title: 'Wipe the cache',
        body: 'Everything it holds is lost.',
        verb: 'Wipe',
        destructive: true,
      },
    },
  },
  {
    ...menu,
    id: 'ask',
    label: 'Ask first',
    requests: ['tag'],
    action: {
      kind: 'command',
      confirm: { title: 'Run it now', body: 'It takes a while.', verb: 'Run now' },
    },
  },
];
const note = { ...menu, id: 'note', label: 'About', requests: ['tag'], action: { kind: 'info' } };
const sibling: ExtensionSource = {
  id: 'sibling',
  generation: 'sibling-one',
  ordinaryReady: false,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'sibling',
    points: [],
    offers: [note],
    bindings: [{ offer: 'note', target: 'owner/actions' }],
  }),
};
/** The owner, with its one menu point at `placement`. */
const ownedAt = (placement: Placement): ExtensionSource => ({
  id: 'owner',
  generation: 'owner-one',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    offers: [],
    bindings: [],
    points: [
      {
        ...menu,
        id: 'actions',
        label: 'Actions',
        placement,
        contract: { package: '@unit/points', version: '1.0.0', export: 'actions' },
      },
    ],
  }),
});
const owner = ownedAt('context-menu');
const peer: ExtensionSource = {
  id: 'peer',
  generation: 'peer-one',
  ordinaryReady: false,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'peer',
    points: [],
    offers,
    bindings: offers.map((offer) => ({ offer: offer.id, target: 'owner/actions' })),
  }),
};
/** The contributor, with the label of its `run` offer another one. */
const labelled = (label: string): ExtensionSource => ({
  ...peer,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'peer',
    points: [],
    offers: offers.map((offer) => (offer.id === 'run' ? { ...offer, label } : offer)),
    bindings: offers.map((offer) => ({ offer: offer.id, target: 'owner/actions' })),
  }),
});

function response(source: string): PromiseLike<string> & { readonly cancel: () => Promise<void> } {
  return Object.assign(Promise.resolve(source), { cancel: vi.fn(async () => undefined) });
}

type Harness = Awaited<ReturnType<typeof host>>;
/** The window's authority with the owner and the contributor, one placement of the owner's menu point (a point at `at`), and a surface that says whether its page is still on screen. */
async function host(contributor: ExtensionSource = peer, at: Placement = 'context-menu') {
  const a = new ExtensionAuthority();
  await a.replaceSources([contributor, sibling, at === 'context-menu' ? owner : ownedAt(at)]);
  const holder = {};
  const visit = {}; // One showing of the menu: the owner places other facts in it, as the menu helper's `replace` does.
  const place = (context: Readonly<Record<string, string>>) =>
    a.setPlacement(holder, {
      owner: 'owner',
      point: 'owner/actions',
      placement: at,
      ready: true,
      visible: true,
      visit,
      connection: 'private',
      ...(PLACEMENTS[at].scoped ? { scopeKey: 'opaque' } : {}),
      subject: 'object',
      context,
    })!;
  const placement = place({ tag: 'a', other: 'x' });
  const leave = () => {
    a.setPlacement(holder, undefined);
  };

  const released = vi.fn();
  const page = { standing: true };
  const screen = () => page.standing;
  const demand = (offer: string, plugin = 'peer') =>
    a.beginDemand(
      placement,
      a.eligible(placement, screen).find((binding) => binding.offer === `${plugin}/${offer}`)!,
      screen,
    )!;
  const notices = makeNotices();
  const openPage = vi.fn<CommandHost['openPage']>(() => true);
  const choice = (over: Partial<Parameters<typeof carryOutCommand>[0]> = {}) => ({
    authority: a,
    notices: notices.store,
    host: { name: (id: string) => `${id} plugin`, openPage },
    current: () => page.standing,
    release: released,
    about: '',
    ...over,
  });
  const told = () =>
    notices.store.selectors
      .recent()
      .map((record) => [
        record.source,
        record.title,
        record.text,
        record.severity,
        record.initiator,
      ]);
  const failures = () =>
    [...a.diagnostics.getSnapshot().records.values()].flatMap((record) =>
      record.failure ? [[record.offer, record.failure.stage, record.failure.sentence]] : [],
    );
  return {
    a,
    place,
    leave,
    released,
    page,
    demand,
    choice,
    told,
    failures,
    openPage,
    notices,
    d: undefined as ExtensionDemand | undefined,
  };
}

/** A native request held until the test supplies its reply, even if the transport missed cancellation. */
function pendingConsent() {
  const gate = Promise.withResolvers<boolean>();
  const cancel = vi.fn(async () => undefined);
  confirmation.mockReturnValueOnce(Object.assign(gate.promise, { cancel }));
  return { resolve: gate.resolve, cancel };
}

/** The command's code holds at a gate the test opens: `started` is the context it was given once it has the facts. */
function hang() {
  const started = Promise.withResolvers<CommandContextV1>();
  const gate = Promise.withResolvers<unknown>();
  invoke.mockImplementationOnce(async (_name, _input, context) => {
    started.resolve(context);
    return gate.promise;
  });
  return { started: started.promise, gate };
}

beforeAll(() => {
  vi.stubGlobal('__roleInvocation', invoke);
});
afterAll(() => {
  vi.unstubAllGlobals();
});
beforeEach(() => {
  reconnect.listeners.clear();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(native);
  native.mockReset().mockImplementation(() => response(code));
  confirmation
    .mockReset()
    .mockImplementation(async () =>
      Object.assign(Promise.resolve(false), { cancel: async () => undefined }),
    );
  invoke.mockReset().mockImplementation(() => ({ ok: true, message: 'Done' }));
  clipboard.mockReset().mockResolvedValue(true);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('a command whose run is told of by the notice of runs', () => {
  it.each([
    [true, 0],
    [false, 1],
  ] as const)('told: %s, toasts: %i', async (isTold, toasts) => {
    const h = await host();
    invoke.mockReturnValueOnce({ ok: false, reason: 'exit status 1' });
    const tells = vi.fn(async () => isTold);
    await carryOutCommand(
      h.choice({ host: { name: (id) => id, openPage: h.openPage, tells } }),
      h.demand('run'),
    );
    expect(tells).toHaveBeenCalledWith('peer', expect.any(Number));
    expect(h.told()).toHaveLength(toasts);
    expect(h.released).toHaveBeenCalled();
  });
});

describe('a command at each placement of the catalogue', () => {
  const taking = (entry: (typeof PLACEMENTS)[Placement]) =>
    (entry.actions as readonly string[]).includes('command');

  // Where the owner's menu point is placed is the catalogue's to say, and so is whether a command runs there: the same offer, at each placement of the menu kind.
  it.each(
    Object.values(PLACEMENTS).filter((entry) => entry.kind === 'menu' && !('hostPoint' in entry)),
  )(
    'runs the code of a command chosen at $placement exactly where the catalogue lists the command action, and says nothing where it does not',
    async (entry) => {
      const h = await host(peer, entry.placement);
      await carryOutCommand(h.choice(), h.demand('run'));
      expect(invoke).toHaveBeenCalledTimes(taking(entry) ? 1 : 0);
      expect(h.told()).toHaveLength(taking(entry) ? 1 : 0);
    },
  );

  // It is asked before anything else runs: past its gate the first thing it does is ask the authority whether the demand still stands, and this one's answer is that it was asked.
  const WENT_ON = new Error('went on');
  const asked = {
    current: () => {
      throw WENT_ON;
    },
  } as unknown as ExtensionAuthority;
  const SHAPES = {
    info: { kind: 'menu', action: { kind: 'info' } },
    openView: { kind: 'menu', action: { kind: 'openView', point: 'owner/views', offer: 'panel' } },
    command: { kind: 'menu', action: { kind: 'command' } },
    action: { kind: 'menu', action: { kind: 'action', id: 'cache/restart' } },
    openLinked: { kind: 'menu', action: { kind: 'openLinked' } },
  } satisfies Record<ActionKind, unknown>;
  const offers = {
    ...SHAPES,
    card: { kind: 'section' },
    view: { kind: 'view' },
    'command of an item': { kind: 'item', action: { kind: 'command' } },
    'information of an item': { kind: 'item', action: { kind: 'info' } },
    'item with no action': { kind: 'item' },
  };

  it.each(Object.values(PLACEMENTS))(
    'goes past its gate for an offer at $placement exactly where the catalogue lists the command action, whatever the offer is',
    async (entry) => {
      const commandHost: CommandHost = { name: () => 'peer', openPage: () => true };
      for (const [what, declaration] of Object.entries(offers)) {
        const demand = {
          binding: { placement: entry.placement, declaration },
          signal: new AbortController().signal,
        } as unknown as ExtensionDemand;
        const outcome = expect(
          runExtensionCommand(asked, demand, commandHost),
          `${entry.placement}: ${what}`,
        ).rejects;
        await ((what === 'command' || what === 'command of an item') && taking(entry)
          ? outcome.toBe(WENT_ON)
          : outcome.toThrow('Command unavailable'));
      }
    },
  );
});

describe('a command that was chosen', () => {
  it("runs the contributor's code once, with only the facts its offer asked for and the host's three members, and tells what it answered in the contributor's name", async () => {
    const h = await host();
    expect(native).not.toHaveBeenCalled(); // Listing and placing read no code.
    const d = h.demand('run');
    await carryOutCommand(h.choice(), d);
    expect(invoke).toHaveBeenCalledOnce();
    const [name, input, context] = invoke.mock.calls[0];
    expect([name, input]).toEqual(['run', { tag: 'a' }]); // The point declares `other` too, and the offer did not ask for it.
    expect([Object.isFrozen(input), Object.getPrototypeOf(input)]).toEqual([true, null]);
    expect([Object.keys(context).sort(), Object.isFrozen(context)]).toEqual([
      ['copyText', 'openPage', 'signal'],
      true,
    ]);
    expect(native).toHaveBeenCalledExactlyOnceWith('peer', peer.generation, 'features');
    expect(h.told()).toEqual([['peer', 'Run it', 'Done', 'info', 'user']]);
    expect(h.failures()).toEqual([]);
    expect(
      h.a.diagnostics.getSnapshot().records.get('owner/actions|peer/run')?.timings.command,
    ).toEqual(expect.any(Number));
    expect(h.a.current(d)).toBe(false); // The demand ends with the run.
    expect(context.signal.aborted).toBe(true); // A finished run has no continuing authority.
  });

  it.each([
    ['gave no message', { ok: true }],
    ['gave a message that is nothing', { ok: true, message: '' }],
  ])('says "<label> finished." for a command that %s', async (_what, outcome) => {
    const h = await host();
    invoke.mockReturnValueOnce(outcome);
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told()).toEqual([['peer', 'Run it', 'Run it finished.', 'info', 'user']]);
  });

  it("passes what a command says through the text gate, and tells it in full as the notice's details", async () => {
    const h = await host();
    invoke.mockReturnValueOnce({ ok: true, message: 'Done\u202e!\n\u001b[31mred\u001b[0m  now' });
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told()).toEqual([['peer', 'Run it', 'Done! red now', 'info', 'user']]);
    expect(h.notices.store.selectors.recent()[0]?.details).toBe('Done! red now');
  });

  it('tells the reason of a command that failed as an error, and records the failure against its offer, in the words of the plugins', async () => {
    const h = await host();
    invoke.mockReturnValueOnce({ ok: false, reason: 'The cache is locked.\nTry later.' });
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told()).toEqual([
      ['peer', 'Run it', 'The cache is locked. Try later.', 'error', 'user'],
    ]);
    expect(h.failures()).toEqual([
      [
        'peer/run',
        'command',
        'peer › Run it failed in owner › Actions: The cache is locked. Try later.',
      ],
    ]);
    expect(console.error).toHaveBeenCalledWith(
      '[extensions] peer/run at owner/actions',
      expect.any(String),
    );
  });

  it.each([
    [
      'throws',
      () => {
        throw new Error('boom\u202e\u001b[31m red');
      },
      'boom red',
    ],
    ['rejects', async () => Promise.reject(new Error('async boom')), 'async boom'],
    [
      'rejects with a value that is no Error',
      async () => {
        const { promise, reject } = Promise.withResolvers<unknown>();
        reject('plain');
        return promise;
      },
      'It threw a non-Error value.',
    ],
    [
      'throws an Error with no message',
      () => {
        throw new Error('');
      },
      'It threw an Error with no message.',
    ],
  ])(
    'says what a command that %s said, through the text gate and in the words of the plugins, and nothing else of it',
    async (_what, answer, said) => {
      const h = await host();
      invoke.mockImplementationOnce(answer);
      await carryOutCommand(h.choice(), h.demand('run'));
      expect(h.told()).toEqual([['peer', 'Run it', said, 'error', 'user']]);
      expect(h.failures()).toEqual([
        ['peer/run', 'command', `peer › Run it failed in owner › Actions: ${said}`],
      ]);
    },
  );

  describe('judges its answer', () => {
    const touch = vi.fn(() => {
      throw new Error('private');
    });
    it.each([
      ['nothing', () => undefined],
      ['a text', () => 'done'],
      ['a list', () => []],
      ['an outcome that has no ok', () => ({ message: 'x' })],
      ['an ok that is not a boolean', () => ({ ok: 'yes' })],
      ['a member it does not have', () => ({ ok: true, note: 1 })],
      ['a symbol member', () => ({ ok: true, [Symbol('x')]: 1 })],
      ['a message that is not text', () => ({ ok: true, message: 5 })],
      [
        "a message that is undefined, which the author's own project does not allow either",
        () => ({ ok: true, message: undefined }),
      ],
      ['a message of 513 units', () => ({ ok: true, message: 'x'.repeat(513) })],
      ['a failure with no reason', () => ({ ok: false })],
      ['a failure with a blank reason', () => ({ ok: false, reason: ' \n' })],
      ['a reason of 513 units', () => ({ ok: false, reason: 'x'.repeat(513) })],
      ['a failure that has a message besides', () => ({ ok: false, reason: 'no', message: 'x' })],
      ['an ok it inherits', () => Object.create({ ok: true }) as Record<string, unknown>],
      [
        'an object of a class',
        () =>
          new (class {
            ok = true;
          })(),
      ],
      [
        'an ok that is a getter',
        () => Object.defineProperty({}, 'ok', { enumerable: true, get: touch }),
      ],
      [
        'an ok that is not enumerable',
        () => Object.defineProperty({}, 'ok', { value: true, enumerable: false }),
      ],
      [
        'a message that is not enumerable',
        () => Object.defineProperty({ ok: true }, 'message', { value: 'Done', enumerable: false }),
      ],
      ['a reason that is not text', () => ({ ok: false, reason: 5 })],
      [
        'a message that is a getter',
        () => Object.defineProperty({ ok: true }, 'message', { enumerable: true, get: touch }),
      ],
    ])(
      'says it was not an outcome for %s, tells and records that, and runs no code of the answer',
      async (_what, answer) => {
        const h = await host();
        invoke.mockImplementationOnce(answer);
        await carryOutCommand(h.choice(), h.demand('run'));
        expect(h.told()).toEqual([
          ['peer', 'Run it', 'Its answer was not a valid outcome.', 'error', 'user'],
        ]);
        expect(h.failures()).toEqual([
          [
            'peer/run',
            'command',
            'peer › Run it failed in owner › Actions: Its answer was not a valid outcome.',
          ],
        ]);
        expect(touch).not.toHaveBeenCalled();
      },
    );
  });

  it("does not ask an answer that is not a promise for its then, which an author's own project cannot write either", async () => {
    const h = await host();
    const then = vi.fn(() => {
      throw new Error('private');
    });
    invoke.mockReturnValueOnce(
      Object.defineProperty({ ok: true, message: 'Done' }, 'then', { get: then }),
    );
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(then).not.toHaveBeenCalled();
    expect(h.told()).toEqual([
      ['peer', 'Run it', 'Its answer was not a valid outcome.', 'error', 'user'],
    ]);
  });

  it('reads no more of an answer once the choice it answers ended: a trap of its own that withdraws the contributor is the last thing that runs', async () => {
    const h = await host();
    const after = vi.fn();
    invoke.mockReturnValueOnce(
      new Proxy(
        { ok: true, message: 'Done' },
        {
          getOwnPropertyDescriptor(target, key) {
            h.a.retireSource('peer');
            return Reflect.getOwnPropertyDescriptor(target, key);
          },
          get: after,
        },
      ),
    );
    await carryOutCommand(h.choice(), h.demand('run'));
    expect([h.told(), h.failures(), after.mock.calls.length]).toEqual([[], [], 0]);
  });

  it('does not run what is not a command, whatever calls it: an information item has its own way, and nothing of its code is read', async () => {
    const h = await host();
    await expect(
      runExtensionCommand(h.a, h.demand('note', 'sibling'), h.choice().host),
    ).rejects.toThrow('Command unavailable');
    expect([native.mock.calls.length, invoke.mock.calls.length]).toEqual([0, 0]);
  });

  it('does not wait for a command that is not answering: after 60 s it aborts its signal, says that it did not finish, and ignores whatever it answers afterwards', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    const h = await host();
    const run = hang();
    const done = carryOutCommand(h.choice(), h.demand('run'));
    const context = await run.started;
    await vi.advanceTimersByTimeAsync(COMMAND_DEADLINE_MS - 1);
    expect([h.told(), context.signal.aborted]).toEqual([[], false]);
    await vi.advanceTimersByTimeAsync(1);
    await done;
    expect(context.signal.aborted).toBe(true);
    expect(h.told()).toEqual([
      ['peer', 'Run it', 'It did not finish within 60 s.', 'error', 'user'],
    ]);
    expect(h.failures()).toEqual([
      [
        'peer/run',
        'command',
        'peer › Run it failed in owner › Actions: It did not finish within 60 s.',
      ],
    ]);
    run.gate.resolve({ ok: true, message: 'Late' });
    await vi.advanceTimersByTimeAsync(0);
    expect(h.told()).toHaveLength(1);
  });

  it('says that its code could not be loaded when the module is not valid, and records the load once and not again as a failure of the command', async () => {
    const h = await host();
    native.mockReturnValueOnce(response('void 0'));
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told()).toEqual([
      ['peer', 'Run it', 'Its code could not be loaded.', 'error', 'user'],
    ]);
    expect(h.failures()).toEqual([
      [
        'peer/run',
        'load',
        'peer › Run it failed in owner › Actions: Its features module is not valid.',
      ],
    ]);
    expect(invoke).not.toHaveBeenCalled();
  });

  it('asks the surface after the code is loaded and before it is given the facts, and runs nothing when the surface says no, with nothing told or recorded', async () => {
    const order: string[] = [];
    for (const allowed of [true, false]) {
      order.length = 0;
      const h = await host();
      native.mockImplementationOnce(() => {
        order.push('read');
        return response(code);
      });
      invoke.mockImplementationOnce(() => {
        order.push('invoke');
        return { ok: true };
      });
      const authorize = vi.fn(async () => {
        order.push('authorize');
        return allowed;
      });
      await carryOutCommand(h.choice({ authorize }), h.demand('run'));
      expect(order).toEqual(allowed ? ['read', 'authorize', 'invoke'] : ['read', 'authorize']);
      expect([h.told().length, h.failures()]).toEqual([allowed ? 1 : 0, []]);
    }
  });

  it('releases the item once, however the choice ends: it runs, the person cancels, or it is fenced before it starts', async () => {
    const h = await host();
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.released).toHaveBeenCalledTimes(1);
    const consent = pendingConsent();
    const cancelled = carryOutCommand(h.choice(), h.demand('ask'));
    expect(h.released).toHaveBeenCalledTimes(1);
    consent.resolve(false);
    await cancelled;
    expect(h.released).toHaveBeenCalledTimes(2);
    pendingConsent();
    const fenced = carryOutCommand(h.choice(), h.demand('ask'));
    h.a.retireSource('peer');
    await fenced;
    expect(h.released).toHaveBeenCalledTimes(3);
  });

  it('runs a demand once: the same choice cannot start the code twice, while it runs or after', async () => {
    const h = await host();
    const run = hang();
    const d = h.demand('run');
    const first = runExtensionCommand(h.a, d, h.choice().host);
    await run.started;
    await expect(runExtensionCommand(h.a, d, h.choice().host)).rejects.toThrow(
      'Command unavailable',
    );
    run.gate.resolve({ ok: true });
    await expect(first).resolves.toEqual({ ok: true });
    await expect(runExtensionCommand(h.a, d, h.choice().host)).rejects.toThrow(
      'Command unavailable',
    );
    expect(invoke).toHaveBeenCalledOnce();
  });

  it('never starts a command whose offer declares a question that nobody answered, whatever calls the run: it cannot be made to skip it', async () => {
    const h = await host();
    await expect(runExtensionCommand(h.a, h.demand('wipe'), h.choice().host)).rejects.toThrow(
      'Command unavailable',
    );
    expect([native.mock.calls.length, invoke.mock.calls.length]).toEqual([0, 0]);
  });

  it('ends the demand it was chosen with when it starts, and its signal with the run, which it hands over aborted: nothing of the choice outlives the start', async () => {
    const h = await host();
    const d = h.demand('run');
    const run = hang();
    const done = carryOutCommand(h.choice(), d);
    const context = await run.started;
    expect([h.a.current(d), d.signal.aborted, context.signal.aborted]).toEqual([
      false,
      true,
      false,
    ]); // The demand ended at the start; the run goes on.
    run.gate.resolve({ ok: true });
    await done;
    expect(context.signal.aborted).toBe(true);
  });

  it('is rejected, and not resolved to an outcome, when it is fenced while its code is being read', async () => {
    const h = await host();
    const read = Promise.withResolvers<string>();
    native.mockReturnValueOnce(
      Object.assign(read.promise, { cancel: vi.fn(async () => undefined) }),
    );
    const running = runExtensionCommand(h.a, h.demand('run'), h.choice().host);
    await vi.waitFor(() => {
      expect(native).toHaveBeenCalled();
    });
    h.a.retireSource('peer');
    read.resolve(code);
    await expect(running).rejects.toThrow('Command unavailable');
    expect(invoke).not.toHaveBeenCalled();
  });
});

describe('a run whose choice no longer stands', () => {
  const FENCES: ReadonlyArray<
    readonly [string, (h: Harness, d: ExtensionDemand) => Promise<void> | void]
  > = [
    [
      'the contributor withdrawn',
      (h) => {
        h.a.retireSource('peer');
      },
    ],
    [
      'the contributor replaced by another load',
      async (h) => {
        await h.a.replaceSources([{ ...peer, generation: 'peer-two' }, owner]);
      },
    ],
    [
      'its offer turned off',
      (h) => {
        h.a.setSwitches({ enabled: true, disabled: new Set(['peer/run']) });
      },
    ],
    [
      'every extension turned off',
      (h) => {
        h.a.setSwitches({ enabled: false, disabled: new Set() });
      },
    ],
  ];

  it.each(FENCES)(
    'stops waiting for it when it is fenced by %s, and tells nothing and records nothing whatever it answers, and refuses what it asks of the host afterwards',
    async (_what, fence) => {
      const h = await host();
      const run = hang();
      const d = h.demand('run');
      const done = carryOutCommand(h.choice(), d);
      const context = await run.started;
      await fence(h, d);
      await done; // The code has not answered: the host does not wait for it.
      expect(context.signal.aborted).toBe(true);
      run.gate.resolve({ ok: true, message: 'Late' });
      await Promise.resolve();
      expect([h.told(), h.failures()]).toEqual([[], []]);
      expect(() => {
        context.openPage('settings');
      }).toThrow('Command unavailable');
      await expect(context.copyText('text')).rejects.toThrow('Command unavailable');
      expect([h.openPage, clipboard].map((spy) => spy.mock.calls.length)).toEqual([0, 0]);
    },
  );

  it.each([
    [
      'its code is being read',
      (h: Harness, release: () => void) => {
        h.a.retireSource('peer');
        release();
      },
    ],
    [
      'the surface is being asked',
      (h: Harness, release: () => void) => {
        h.page.standing = false;
        h.a.current(h.d!);
        release();
      },
    ],
  ])(
    'runs nothing, and tells and records nothing, when it is fenced while %s',
    async (what, fence) => {
      const h = await host();
      const read = Promise.withResolvers<string>();
      const permission = Promise.withResolvers<boolean>();
      const authorize = vi.fn(async () => permission.promise);
      if (what === 'its code is being read') {
        native.mockReturnValueOnce(
          Object.assign(read.promise, { cancel: vi.fn(async () => undefined) }),
        );
      }

      h.d = h.demand('run');
      const done = carryOutCommand(h.choice({ authorize }), h.d);
      await vi.waitFor(() => {
        expect(native).toHaveBeenCalled();
      });
      if (what === 'its code is being read') {
        fence(h, () => {
          read.resolve(code);
        });
      } else {
        await vi.waitFor(() => {
          expect(authorize).toHaveBeenCalled();
        });
        fence(h, () => {
          permission.resolve(true);
        });
      }

      await done;
      expect([
        invoke.mock.calls.length,
        h.told(),
        h.failures(),
        what === 'its code is being read' ? authorize.mock.calls.length : 1,
      ]).toEqual([0, [], [], what === 'its code is being read' ? 0 : 1]);
    },
  );

  it.each([
    [
      'its contributor withdrawn',
      (h: Harness) => {
        h.a.retireSource('peer');
      },
    ],
    [
      'its offer turned off',
      (h: Harness) => {
        h.a.setSwitches({ enabled: true, disabled: new Set(['peer/run']) });
      },
    ],
  ])(
    'says nothing of a command that throws once it is fenced by %s, as nobody failed',
    async (_what, fence) => {
      const h = await host();
      const run = hang();
      const done = carryOutCommand(h.choice(), h.demand('run'));
      await run.started;
      fence(h);
      await done;
      run.gate.reject(new Error('after the fact'));
      await Promise.resolve();
      await Promise.resolve();
      expect([h.told(), h.failures()]).toEqual([[], []]);
    },
  );

  it('publishes nothing when the cleanup that ends a finished run withdraws its contributor, which a listener of its own signal can do', async () => {
    const h = await host();
    invoke.mockImplementationOnce((_name, _input, context) => {
      context.signal.addEventListener(
        'abort',
        () => {
          h.a.retireSource('peer');
        },
        { once: true },
      );
      return { ok: true, message: 'Done' };
    });
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told()).toEqual([]);
  });

  it('tells that it did not finish when its deadline comes, wherever the person is by then: its page may have left the screen without anyone saying so', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    const h = await host();
    const run = hang();
    const done = carryOutCommand(h.choice(), h.demand('run'));
    await run.started;
    h.page.standing = false;
    await vi.advanceTimersByTimeAsync(COMMAND_DEADLINE_MS);
    await done;
    expect(h.told()).toEqual([
      ['peer', 'Run it', 'It did not finish within 60 s.', 'error', 'user'],
    ]);
  });

  it('is not fenced by facts the command did not ask for, and keeps running', async () => {
    const h = await host();
    const run = hang();
    const done = carryOutCommand(h.choice(), h.demand('run'));
    const context = await run.started;
    h.place({ tag: 'a', other: 'changed' }); // The point declares `other`; the offer asked for `tag` only.
    expect(context.signal.aborted).toBe(false);
    run.gate.resolve({ ok: true, message: 'Still here' });
    await done;
    expect(h.told()).toEqual([['peer', 'Run it', 'Still here', 'info', 'user']]);
  });

  it('rejects a fenced run and does not resolve it to an outcome, so that nothing can be told of it', async () => {
    const h = await host();
    const run = hang();
    const running = runExtensionCommand(h.a, h.demand('run'), h.choice().host);
    await run.started;
    h.a.retireSource('peer');
    await expect(running).rejects.toThrow('Command unavailable');
  });
});

describe('what a command may ask of the host', () => {
  /** The context the code is given, from a run that is held open. */
  async function holding() {
    const h = await host();
    const run = hang();
    const done = carryOutCommand(h.choice(), h.demand('run'));
    const context = await run.started;
    return {
      h,
      context,
      finish: async () => {
        run.gate.resolve({ ok: true });
        await done;
      },
    };
  }

  it('opens a page of its own plugin in a new tab, naming the plugin it is from and no other, with the parameters and the connection it gives', async () => {
    const { h, context, finish } = await holding();
    context.openPage('settings', { kind: 'cache' }, 'north');
    context.openPage('home');
    expect(h.openPage.mock.calls).toEqual([
      ['peer', 'settings', { kind: 'cache' }, 'north'],
      ['peer', 'home', {}, undefined],
    ]);
    expect(h.openPage.mock.calls.every(([plugin]) => plugin === 'peer')).toBe(true);
    await finish();
  });

  it('opens at most eight pages for a run: the ninth is refused in its own sentence and opens nothing, and a page that did not open is not counted', async () => {
    const { h, context, finish } = await holding();
    h.openPage.mockReturnValueOnce(false);
    expect(() => {
      context.openPage('missing');
    }).toThrow('peer plugin has no page missing.');
    for (let i = 0; i < 8; i += 1) {
      context.openPage('settings', { n: String(i) });
    }

    expect(() => {
      context.openPage('settings');
    }).toThrow('A command opens at most 8 pages.');
    expect(h.openPage).toHaveBeenCalledTimes(9); // The one that did not open, and eight that did.
    await finish();
  });

  it('copies text once for a run: the second is refused in its own sentence, a copy the clipboard refused counts, and one that was too long does not', async () => {
    const { context, finish } = await holding();
    await expect(context.copyText('a'.repeat(64 * 1024 + 1))).rejects.toThrow(/at most 64 KiB/);
    await context.copyText('first');
    await expect(context.copyText('second')).rejects.toThrow('A command copies text once.');
    expect(clipboard).toHaveBeenCalledExactlyOnceWith('first');
    await finish();
  });

  it('counts a copy that the clipboard refused', async () => {
    const { context, finish } = await holding();
    clipboard.mockResolvedValueOnce(false);
    await expect(context.copyText('text')).rejects.toThrow("The clipboard isn't available here.");
    await expect(context.copyText('again')).rejects.toThrow('A command copies text once.');
    await finish();
  });

  it("says that its plugin has no such page, by the plugin's name and through the text gate, when the window cannot open it", async () => {
    const { h, context, finish } = await holding();
    h.openPage.mockReturnValue(false);
    expect(() => {
      context.openPage('missing\u202e page');
    }).toThrow('peer plugin has no page missing page.');
    await finish();
  });

  it.each([
    ['no name', [''] as const],
    ['a name of 129 characters', ['x'.repeat(129)] as const],
    ['a connection that is not text', ['page', {}, 5] as const],
    [
      '17 parameters',
      [
        'page',
        Object.fromEntries(Array.from({ length: 17 }, (_, i) => [`k${String(i)}`, 'v'])),
      ] as const,
    ],
    ['a parameter that is not text', ['page', { k: 5 }] as const],
    ['a parameter of 1,025 characters', ['page', { k: 'x'.repeat(1025) }] as const],
    ['a parameter name of 1,025 characters', ['page', { ['k'.repeat(1025)]: 'v' }] as const],
    ['a list of parameters', ['page', ['v']] as const],
  ])('refuses %s, and opens nothing', async (_what, args) => {
    const { h, context, finish } = await holding();
    expect(() => {
      (context.openPage as (...given: readonly unknown[]) => void)(...args);
    }).toThrow(TypeError);
    expect(h.openPage).not.toHaveBeenCalled();
    await finish();
  });

  it('does not even measure a text of more than 64 KiB characters, which cannot fit', async () => {
    const { context, finish } = await holding();
    const measured = vi.spyOn(globalThis, 'Blob');
    await expect(context.copyText('a'.repeat(64 * 1024 + 1))).rejects.toThrow(/at most 64 KiB/);
    expect(measured).not.toHaveBeenCalled();
    await finish();
  });

  it("copies text of at most 64 KiB through the host's clipboard", async () => {
    const { context, finish } = await holding();
    await context.copyText('a'.repeat(64 * 1024));
    expect(clipboard).toHaveBeenCalledExactlyOnceWith('a'.repeat(64 * 1024));
    await finish();
  });

  it.each([
    ['65,537 characters', 'a'.repeat(64 * 1024 + 1)],
    ['22,000 characters of three bytes each', '€'.repeat(22_000)],
    ['something that is not text', 5],
  ])('refuses %s, and copies nothing', async (_what, text) => {
    const { context, finish } = await holding();
    await expect((context.copyText as (given: unknown) => Promise<void>)(text)).rejects.toThrow(
      /at most 64 KiB/,
    );
    expect(clipboard).not.toHaveBeenCalled();
    await finish();
  });
});

const WHILE_ASKED: ReadonlyArray<readonly [string, (h: Harness) => Promise<void> | void]> = [
  [
    'the contributor withdrawn',
    (h) => {
      h.a.retireSource('peer');
    },
  ],
  [
    'its offer turned off',
    (h) => {
      h.a.setSwitches({ enabled: true, disabled: new Set(['peer/ask']) });
    },
  ],
  [
    'the owner placing other facts for it',
    (h) => {
      h.place({ tag: 'b', other: 'x' });
    },
  ],
];

describe('a command requiring native consent', () => {
  it('binds approval to the live offer, generations, target and projected facts before reading contributor code', async () => {
    const h = await host();
    const consent = pendingConsent();
    const done = carryOutCommand(h.choice({ about: 'compile\u202e job' }), h.demand('ask'));
    expect(confirmation).toHaveBeenCalledExactlyOnceWith('peer', {
      point: 'owner/actions',
      offer: 'peer/ask',
      ownerGeneration: owner.generation,
      contributorGeneration: peer.generation,
      target: {
        subject: 'object',
        connection: 'private',
        scopeKey: 'opaque',
        label: 'compile job',
      },
      input: { tag: 'a' },
    });
    expect(native).not.toHaveBeenCalled();
    expect(invoke).not.toHaveBeenCalled();
    consent.resolve(true);
    await done;
    expect(invoke).toHaveBeenCalledOnce();
    expect(h.told()).toEqual([['peer', 'Ask first · compile job', 'Done', 'info', 'user']]);
  });

  it('does not spend the 60 s execution deadline waiting for native consent', async () => {
    const h = await host();
    vi.useFakeTimers();
    const consent = pendingConsent();
    const done = carryOutCommand(h.choice(), h.demand('ask'));
    await vi.advanceTimersByTimeAsync(COMMAND_DEADLINE_MS + 1);
    expect(h.released).not.toHaveBeenCalled();
    expect(native).not.toHaveBeenCalled();
    consent.resolve(true);
    await done;
    expect(h.told()).toEqual([['peer', 'Ask first', 'Done', 'info', 'user']]);
  });

  // A question that could not be asked is not a no of the person's: they are told that nothing ran.
  it.each([
    ['denies', async () => Promise.resolve(false), []],
    [
      'rejects',
      async () => Promise.reject(new Error('Native consent unavailable')),
      ['This was not confirmed, so it did not run.'],
    ],
    ['returns a truthy value other than true', async () => Promise.resolve({ approved: true }), []],
  ] as const)(
    'runs no code and releases the item when native consent %s',
    async (_what, reply, said) => {
      const h = await host();
      const d = h.demand('ask');
      confirmation.mockImplementationOnce(async () =>
        Object.assign(reply(), { cancel: async () => undefined }),
      );
      await carryOutCommand(h.choice(), d);
      expect([
        native.mock.calls.length,
        invoke.mock.calls.length,
        h.told().map((notice) => notice[2]),
        h.failures(),
        h.a.current(d),
      ]).toEqual([0, 0, said, [], false]);
      expect(h.released).toHaveBeenCalledOnce();
    },
  );

  it('allows only one prompt pending in a window without blocking commands that need no consent', async () => {
    const h = await host();
    const consent = pendingConsent();
    const waiting = carryOutCommand(h.choice(), h.demand('ask'));
    await carryOutCommand(h.choice(), h.demand('wipe'));
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(confirmation).toHaveBeenCalledOnce();
    expect(invoke.mock.calls.map(([name]) => name)).toEqual(['run']);
    consent.resolve(false);
    await waiting;
    await carryOutCommand(h.choice(), h.demand('wipe'));
    expect(confirmation).toHaveBeenCalledTimes(2);
  });

  it.each(WHILE_ASKED)(
    'cancels the request when the choice is fenced by %s and ignores a late approval',
    async (_what, fence) => {
      const h = await host();
      const consent = pendingConsent();
      const done = carryOutCommand(h.choice(), h.demand('ask'));
      await fence(h);
      await done;
      expect(consent.cancel).toHaveBeenCalledOnce();
      consent.resolve(true);
      await Promise.resolve();
      expect([native.mock.calls.length, invoke.mock.calls.length, h.told()]).toEqual([0, 0, []]);
    },
  );

  it('ignores approval after the page leaves, even before the authority has heard of the change', async () => {
    const h = await host();
    const consent = pendingConsent();
    let showing = true;
    const done = carryOutCommand(h.choice({ current: () => showing }), h.demand('ask'));
    expect(confirmation).toHaveBeenCalledOnce();
    showing = false;
    consent.resolve(true);
    await done;
    expect([
      native.mock.calls.length,
      invoke.mock.calls.length,
      h.told(),
      h.released.mock.calls.length,
    ]).toEqual([0, 0, [], 1]);
  });
});

describe('a run that has started', () => {
  const MOVES: ReadonlyArray<readonly [string, (h: Harness) => void]> = [
    [
      'the owner placing other facts for it, as a command that flips the very fact that gates its offer does',
      (h) => {
        h.place({ tag: 'b', other: 'x' });
      },
    ],
    [
      'the surface saying that the page it was chosen in left the screen',
      (h) => {
        h.page.standing = false;
      },
    ],
    [
      'the menu it was chosen in ending, with the lease it held',
      (h) => {
        h.leave();
      },
    ],
  ];

  it.each(MOVES)(
    'is not stopped by %s: its signal stays up, its result is told, and its item is released only then',
    async (_what, move) => {
      const h = await host();
      const run = hang();
      const done = carryOutCommand(h.choice(), h.demand('run'));
      const context = await run.started;
      move(h);
      expect(context.signal.aborted).toBe(false);
      expect(h.released).not.toHaveBeenCalled();
      run.gate.resolve({ ok: true, message: 'Still here' });
      await done;
      expect(h.told()).toEqual([['peer', 'Run it', 'Still here', 'info', 'user']]);
      expect(h.released).toHaveBeenCalledOnce();
    },
  );

  it("is stopped by the window's connection to the host being lost, silently, and listens for it only while it runs", async () => {
    const h = await host();
    const run = hang();
    const done = carryOutCommand(h.choice(), h.demand('run'));
    const context = await run.started;
    expect(reconnect.listeners.size).toBe(1);
    reconnect.listeners.forEach((listener) => {
      listener();
    });
    await done;
    expect([context.signal.aborted, h.told(), h.failures(), reconnect.listeners.size]).toEqual([
      true,
      [],
      [],
      0,
    ]);
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(reconnect.listeners.size).toBe(0);
  });

  it('names what it was chosen for in the title of its notice, so that two results with the same words are two notices', async () => {
    const h = await host();
    await carryOutCommand(h.choice({ about: 'alpha' }), h.demand('run'));
    await carryOutCommand(h.choice({ about: 'beta' }), h.demand('run'));
    expect(h.told().map(([, title, text]) => [title, text])).toEqual([
      ['Run it · beta', 'Done'],
      ['Run it · alpha', 'Done'],
    ]);
  });

  it.each([undefined, '\u200b \u202e'])(
    'does not use an opaque key as a subject label in the request or notice when the surface label is %s',
    async (about) => {
      const h = await host();
      const consent = pendingConsent();
      const done = carryOutCommand(h.choice({ about }), h.demand('ask'));
      expect(confirmation.mock.calls[0][1].target).not.toHaveProperty('label');
      consent.resolve(true);
      await done;
      expect(h.told().map(([, title]) => title)).toEqual(['Ask first']);
    },
  );

  it('says in its own words, first, that the clipboard changed, in the result of a command that succeeded and of one that failed', async () => {
    const h = await host();
    invoke.mockImplementationOnce(async (_name, _input, context) => {
      await context.copyText('€'.repeat(5));
      return { ok: true, message: 'Done' };
    });
    await carryOutCommand(h.choice(), h.demand('run'));
    invoke.mockImplementationOnce(async (_name, _input, context) => {
      await context.copyText('abc');
      return { ok: false, reason: 'It broke' };
    });
    await carryOutCommand(h.choice(), h.demand('run'));
    expect(h.told().map(([, , text, severity]) => [text, severity])).toEqual([
      ['Copied 3 characters to the clipboard. It broke', 'error'],
      ['Copied 5 characters to the clipboard. Done', 'info'],
    ]);
  });
});

describe('what the window knows of the commands it runs', () => {
  it('has one record for each authority, which a contribution is given no way to reach', async () => {
    const [one, other] = [new ExtensionAuthority(), new ExtensionAuthority()];
    expect(commandsOf(one)).toBe(commandsOf(one));
    expect(commandsOf(one)).not.toBe(commandsOf(other));
  });

  it('runs one item once at a time: a second choice of it is ignored, another item runs beside it, and it runs again once it ends, the end being once however often it is called', () => {
    const commands = commandsOf(new ExtensionAuthority());
    const end = commands.begin('item');
    expect([commands.running('item'), commands.begin('item')]).toEqual([true, undefined]);
    const beside = commands.begin('other item');
    expect(beside).toBeDefined();
    end!();
    end!();
    expect([commands.running('item'), commands.running('other item')]).toEqual([false, true]);
    const again = commands.begin('item');
    expect(again).toBeDefined();
    end!(); // The stale end of an earlier run does not end the new run.
    expect(commands.running('item')).toBe(true);
  });

  it('tells its listeners of each change in what runs, and of nothing else, and a listener that throws costs the others nothing', () => {
    const commands = commandsOf(new ExtensionAuthority());
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const heard: string[] = [];
    const stop = commands.subscribe(() => {
      heard.push('first');
    });
    commands.subscribe(() => {
      throw new Error('a listener of a menu');
    });
    commands.subscribe(() => {
      heard.push('last');
    });
    const end = commands.begin('item')!;
    commands.begin('item'); // Ignored: nothing changed.
    end();
    end();
    expect(heard).toEqual(['first', 'last', 'first', 'last']);
    stop();
    commands.begin('another');
    expect(heard).toHaveLength(4 + 1);
  });
});

describe('the title of the notice that tells what a chosen item came to', () => {
  const LONG = 'Describe everything the contributor knows about this one thing, in full detail';

  it('is the item alone when nothing says what it was chosen for or the words are nothing once cleaned, and the item and its subject when they fit', () => {
    expect(noticeTitle('Describe', undefined)).toBe('Describe');
    expect(noticeTitle('Describe', '\u200b\u202e ')).toBe('Describe');
    expect(noticeTitle('Describe', 'alpha')).toBe('Describe · alpha');
    expect(noticeTitle('x'.repeat(100), undefined)).toBe(`${'x'.repeat(79)}…`);
    expect(noticeTitle('A'.repeat(30), 'b'.repeat(44))).toBe(
      `${'A'.repeat(30)} · ${'b'.repeat(44)}`,
    );
  });

  it('keeps the subject when the label leaves no room for it: the item is cut, and two subjects of one long label are two titles', () => {
    expect(LONG).toHaveLength(78);
    expect(noticeTitle(LONG, 'web')).toBe(
      'Describe everything the contributor knows about this one thing, in full… · web',
    );
    expect(noticeTitle(LONG, 'api')).toBe(
      'Describe everything the contributor knows about this one thing, in full… · api',
    );
  });

  it('gives a subject up to 40 characters and the rest of the room to the item when both are long, and the subject what the item leaves when the item is short', () => {
    expect(noticeTitle(LONG, 'b'.repeat(60))).toBe(
      `Describe everything the contributor… · ${'b'.repeat(39)}…`,
    );
    expect(noticeTitle(LONG, 'b'.repeat(40))).toBe(
      `Describe everything the contributor… · ${'b'.repeat(40)}`,
    );
    expect(noticeTitle('Describe', 'b'.repeat(120))).toBe(`Describe · ${'b'.repeat(68)}…`);
    expect(noticeTitle('Describe', 'b'.repeat(60))).toBe(`Describe · ${'b'.repeat(60)}`);
  });

  it('never exceeds 80 characters and always shows the start of the subject, whatever the lengths of the two', () => {
    for (const item of [1, 8, 37, 38, 60, 77, 78, 79, 80, 200]) {
      for (const subject of [1, 3, 24, 39, 40, 41, 69, 70, 80, 300]) {
        const title = noticeTitle('a'.repeat(item), 'b'.repeat(subject));
        expect(title.length, `${String(item)} and ${String(subject)}`).toBeLessThanOrEqual(80);
        expect(title.includes(' · b'), `${String(item)} and ${String(subject)}`).toBe(true);
      }
    }
  });
});
