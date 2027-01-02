import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { BundleTimeoutError, DevServerError, IncompatibleBundleError, classify } from './failure';
import { clearBundle, devEntryUrl, entryUrl, importBundle, importDevBundle } from './importBundle';
import { SHARED_V1, UI_RUNTIME_V2 } from './shared';
import { providePageTelemetry } from './pageTelemetry';
import { provideNoConnectionGate } from './noConnectionGate';
import {
  APPLY_ACTION,
  providePageApplyGate,
  providePageFront,
  providePageRuns,
  type PageApplyAsk,
  type PageApplyGate,
} from './pageApplyGate';

// The runtime's lane of a page's apply (`runPageApply`, `withdrawPageApply`), as the loader reaches it: what is sent, and nothing else, is observed.
const pageApply = vi.hoisted(() => ({ run: vi.fn(), withdraw: vi.fn(), front: vi.fn() }));
vi.mock('../../../packages/omniviewdev-runtime/src/ui/runAction', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  runPageApply: pageApply.run,
  runFrontAction: pageApply.front,
}));
// The runtime's create for one load of a page: what the loader hands it, and what it says of the page on screen.
const creates = vi.hoisted(() => ({ made: vi.fn(), create: vi.fn() }));
vi.mock('../../../packages/omniviewdev-runtime/src/ui/createObject', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  pageCreates: (plugin: string, load: AbortSignal) => {
    creates.made(plugin, load);
    return creates.create;
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/ui/callAction', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  withdrawPageApply: pageApply.withdraw,
}));
import { pluginOfScript, sourceTelemetryKind } from './attribution';
import {
  createPluginTelemetryFactory,
  type PluginTelemetry,
  type PluginTelemetryManifest,
} from '../../telemetry/pluginAttribution';
import { ATTR, METRIC } from '../../telemetry/registry';
import { FakeTime, RecordingRecorder, seqRandom } from '../../telemetry/test/fakes';
import { ContextManager, IdGenerator } from '../../telemetry/traceContext';

// The loader against the real SystemJS and a faked `fetch`: SystemJS fetches the plugin's file through the hook the loader installs, the host reads what
// the bundle imports, and only then does SystemJS evaluate it. What the Go host serves (the allow-list, `no-store`, status 400 for a file it cannot read)
// is stood in for by a response; the browser check runs the real host.

const ANSWER =
  'System.register(["react"],function(e){var r;return{setters:[function(m){r=m}],execute:function(){e("answer",typeof r.useState)}}});';
const ACTION =
  'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("act",m.callAction)}],execute:function(){}}});';
const actionOptions: Runtime.CallActionOptions = {
  pluginID: 'action-owner',
  request: {
    route: { connection: 'dev' },
    action: 'items.touch.v1',
    input: { kind: 'null' },
    typeTarget: { provider: 'native', authority: 'test', type: 'items', scope: [] },
  },
};
const RUN =
  'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("run",m.runAction)}],execute:function(){}}});';
type ActionPage = { act: typeof Runtime.callAction };
type RunPage = { run: typeof Runtime.runAction };
const touched: Runtime.Value = { kind: 'string', value: 'touched' };
const ran: Runtime.ActionOutcome = { status: 'ok', value: touched };

type Served = { readonly status?: number; readonly body: string } | 'hang';

let files: Record<string, Served> = {};

async function respond(url: string): Promise<Response> {
  const served = files[url];
  if (served === 'hang') {
    return new Promise<Response>(() => undefined);
  }

  if (served === undefined) {
    return Promise.resolve(
      new Response('Could not load file', { status: 400, statusText: 'Bad Request' }),
    );
  }

  return Promise.resolve(
    new Response(served.body, {
      status: served.status ?? 200,
      headers: { 'content-type': 'application/javascript' },
    }),
  );
}

beforeEach(() => {
  files = {};
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => respond(url)),
  );
  vi.stubGlobal(
    'AbortSignal',
    new Proxy(AbortSignal, {
      get: (target, key, receiver): unknown =>
        key === 'any' ? undefined : Reflect.get(target, key, receiver),
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  Reflect.deleteProperty(window, '__ran');
});

describe('importBundle', () => {
  it("fetches a plugin's bundle where the Go host serves it and links it to the host's React", async () => {
    files[entryUrl('acme')] = { body: ANSWER };

    const loaded = await importBundle('acme');

    expect(entryUrl('acme')).toBe(`${window.location.origin}/_/plugins/acme/assets/entry.js`);
    expect(loaded).toMatchObject({ answer: 'function' });
  });

  it('binds an installed page chunk to its own call and retires that capability on reload', async () => {
    const id = actionOptions.pluginID;
    const run = vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ callAction: run });
    files[entryUrl(id)] = {
      body: 'System.register(["./action.js"],function(e){return{setters:[function(m){e("act",m.act)}],execute:function(){}}});',
    };
    files[new URL('./action.js', entryUrl(id)).href] = { body: ACTION };
    const owner = new AbortController();
    const added = vi.spyOn(owner.signal, 'addEventListener');
    const removed = vi.spyOn(owner.signal, 'removeEventListener');
    const first = (await importBundle(id, undefined, owner.signal)) as ActionPage;
    await expect(first.act({ ...actionOptions, pluginID: 'other' })).rejects.toMatchObject({
      code: 'FORBIDDEN',
    });
    clearBundle(id);
    expect(added).toHaveBeenCalledWith('abort', expect.any(Function), { once: true });
    expect(removed).toHaveBeenCalledWith('abort', added.mock.calls[0]?.[1]);
    const next = (await importBundle(id)) as ActionPage;
    await expect(first.act(actionOptions)).rejects.toMatchObject({ name: 'AbortError' });
    await expect(next.act(actionOptions)).resolves.toBe(touched);
    clearBundle(id);
  });

  it('binds callAction to the plugin the page belongs to, and refuses another plugin before anything is asked', async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ callAction: run });
    files[entryUrl(pluginID)] = { body: ACTION };
    try {
      const page = (await importBundle(pluginID)) as ActionPage;
      await expect(page.act({ ...actionOptions, pluginID: 'other' })).rejects.toMatchObject({
        code: 'FORBIDDEN',
      });
      expect(run).not.toHaveBeenCalled();
      await expect(page.act(actionOptions)).resolves.toBe(touched);
      expect(run).toHaveBeenCalledOnce();
      expect(run.mock.lastCall?.[0]).toMatchObject({ pluginID, request: actionOptions.request });
    } finally {
      clearBundle(pluginID);
    }
  });

  describe('createObject', () => {
    const CREATE =
      'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("create",m.createObject)}],execute:function(){}}});';
    const { pluginID } = actionOptions;
    const options: Runtime.CreateOptions = {
      route: { connection: 'dev' },
      target: { provider: 'native', authority: 'test', type: 'items', scope: [] },
      name: 'item-1',
      object: { kind: 'null' },
      press: 'press-aaaaaaaaaaaaaaaaaaaaaaaa',
    };
    type Handed = [Runtime.CreateOptions, () => boolean];
    const load = async (owner?: AbortSignal) => {
      vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({});
      files[entryUrl(pluginID)] = { body: CREATE };
      const page = (await importBundle(pluginID, undefined, owner)) as {
        create: typeof Runtime.createObject;
      };
      return page.create;
    };

    beforeEach(() => {
      creates.made.mockReset();
      creates.create.mockReset().mockResolvedValue({ status: 'cancelled' });
    });
    afterEach(() => {
      clearBundle(pluginID);
    });

    it('is made for the plugin the page belongs to, whatever the options name, and hands on what it read once', async () => {
      const create = await load();
      await create({ ...options, pluginID: 'other' } as Runtime.CreateOptions);
      expect(creates.made).toHaveBeenCalledExactlyOnceWith(pluginID, expect.any(AbortSignal));
      const [[handed]] = creates.create.mock.calls as Handed[];
      expect(handed).toEqual({ ...options, after: undefined, signal: undefined });
    });

    it('says that the page is on screen only where the window has it in front, in the connection of the call', async () => {
      const create = await load();
      const said = async (connection: string) => {
        await create({ ...options, route: { connection } });
        return (creates.create.mock.lastCall as Handed)[1]();
      };

      // A loader with no window shows no page.
      expect(await said('dev')).toBe(false);
      const stop = providePageFront((plugin, request) =>
        plugin === pluginID && request.route.connection === 'dev' ? async () => true : undefined,
      );
      try {
        expect(await said('dev')).toBe(true);
        expect(await said('prod')).toBe(false);
      } finally {
        stop();
      }
    });

    it('is watched by the window until it is answered', async () => {
      const create = await load();
      const reply = Promise.withResolvers<Runtime.CreateOutcome>();
      creates.create.mockReturnValue(reply.promise);
      const done = vi.fn();
      const began = vi.fn(() => done);
      const stop = providePageRuns(began);
      try {
        const pending = create(options);
        expect(began).toHaveBeenCalledExactlyOnceWith(pluginID, 'dev');
        expect(done).not.toHaveBeenCalled();
        reply.resolve({ status: 'denied' });
        await pending;
        expect(done).toHaveBeenCalledOnce();
      } finally {
        stop();
      }
    });

    it("hands on the page's own signal, and apart from it the end of its load", async () => {
      const create = await load();
      const { signal } = new AbortController();
      await create({ ...options, signal });
      expect((creates.create.mock.lastCall as Handed)[0].signal).toBe(signal);
      const [[, ending]] = creates.made.mock.calls as Array<[string, AbortSignal]>;
      expect(ending.aborted).toBe(false);
      clearBundle(pluginID);
      expect(ending.aborted).toBe(true);
    });

    it('hands on a call whose signal has ended, since its press may have been sent before', async () => {
      const create = await load();
      await create({ ...options, signal: AbortSignal.abort() });
      expect((creates.create.mock.lastCall as Handed)[0].signal?.aborted).toBe(true);
    });

    it('denies options that are not plain data, and runs no getter', async () => {
      const create = await load();
      const getter = vi.fn(() => options.press);
      const { press: _press, ...rest } = options;
      for (const wrong of [
        undefined,
        rest,
        { ...options, route: undefined },
        { ...options, signal: 'stop' },
        Object.defineProperty({ ...rest }, 'press', { get: getter, enumerable: true }),
      ]) {
        expect(await create(wrong as never)).toEqual({ status: 'denied' });
      }

      expect(getter).not.toHaveBeenCalled();
      expect(creates.create).not.toHaveBeenCalled();
    });
  });

  it('lets a call with no connection go only while the window shows a page of this plugin that declares it is read in none', async () => {
    const { pluginID } = actionOptions;
    const call = vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched);
    const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ callAction: call, runAction: run });
    const request = {
      route: { connection: '' },
      action: 'items.touch.v1',
      input: { kind: 'null' },
    } as const;
    let declares = '';
    const refused = async (page: ActionPage & RunPage) => {
      await expect(page.act({ pluginID, request })).rejects.toMatchObject({ code: 'FORBIDDEN' });
      // Nobody was asked, so it is no decline: a person can leave the page while a run of it goes on, whose next call is refused so.
      await expect(page.run({ pluginID, request })).resolves.toMatchObject({
        status: 'error',
        code: 'FORBIDDEN',
      });
    };

    files[entryUrl(pluginID)] = {
      body: 'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("act",m.callAction);e("run",m.runAction)}],execute:function(){}}});',
    };
    try {
      const page = (await importBundle(pluginID)) as ActionPage & RunPage;
      await refused(page);
      const stop = provideNoConnectionGate((asked) => asked === declares);
      try {
        await refused(page);
        declares = 'other';
        await refused(page);
        expect([call, run].map((lane) => lane.mock.calls.length)).toEqual([0, 0]);
        declares = pluginID;
        await expect(page.act({ pluginID, request })).resolves.toBe(touched);
        await expect(page.run({ pluginID, request })).resolves.toBe(ran);
        expect(run.mock.lastCall?.[0].request).toEqual(request);
      } finally {
        stop();
      }
    } finally {
      clearBundle(pluginID);
    }
  });

  it("binds runAction to the plugin the page belongs to: another plugin's id is a denial, and nothing is asked", async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
    files[entryUrl(pluginID)] = { body: RUN };
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      await expect(page.run({ ...actionOptions, pluginID: 'other' })).resolves.toEqual({
        status: 'denied',
      });
      await expect(page.run({ ...actionOptions, pluginID: `${pluginID}/other` })).resolves.toEqual({
        status: 'denied',
      });
      expect(run).not.toHaveBeenCalled();
      await expect(page.run(actionOptions)).resolves.toBe(ran);
      expect(run).toHaveBeenCalledOnce();
      // The plugin is the one the loader loaded, and the request is the page's own: no member of the call names a flag, an approval or another plugin.
      expect(run.mock.lastCall?.[0]).toEqual({
        pluginID,
        request: actionOptions.request,
        signal: expect.any(AbortSignal),
      });
    } finally {
      clearBundle(pluginID);
    }
  });

  it("runs a page in front on the lane whose question the window draws, and any other on the host's", async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
    pageApply.front.mockResolvedValue(ran);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
    files[entryUrl(pluginID)] = { body: RUN };
    const ask = vi.fn(async () => true);
    let inFront = true;
    const gate = vi.fn(() => (inFront ? ask : undefined));
    const stop = providePageFront(gate);
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      await page.run(actionOptions);
      await page.run({ ...actionOptions, reviewed: true });
      expect(run).not.toHaveBeenCalled();
      expect(
        pageApply.front.mock.calls.map(([options, approval]) => [options.request, approval]),
      ).toEqual([
        [actionOptions.request, { ask, reviewed: false }],
        [actionOptions.request, { ask, reviewed: true }],
      ]);
      expect(gate).toHaveBeenCalledWith(pluginID, actionOptions.request, expect.any(AbortSignal));
      inFront = false;
      await page.run({ ...actionOptions, reviewed: true });
      expect(pageApply.front).toHaveBeenCalledTimes(2);
      expect(run.mock.lastCall?.[0]).toEqual({
        pluginID,
        request: actionOptions.request,
        signal: expect.any(AbortSignal),
      });
    } finally {
      stop();
      clearBundle(pluginID);
    }
  });

  it('tells the window that a run of a page is out, until the host has answered it', async () => {
    const { pluginID } = actionOptions;
    const answer = Promise.withResolvers<Runtime.ActionOutcome>();
    const run = vi.fn<typeof Runtime.runAction>().mockReturnValue(answer.promise);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
    files[entryUrl(pluginID)] = { body: RUN };
    const done = vi.fn();
    const out = vi.fn(() => done);
    const stop = providePageRuns(out);
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      const running = page.run(actionOptions);
      await vi.waitFor(() => {
        expect(run).toHaveBeenCalledOnce();
      });
      expect(out).toHaveBeenCalledWith(pluginID, actionOptions.request.route.connection);
      expect(done).not.toHaveBeenCalled();
      answer.resolve(ran);
      await running;
      expect(done).toHaveBeenCalledOnce();
    } finally {
      stop();
      clearBundle(pluginID);
    }
  });

  describe("a page's apply", () => {
    const { pluginID } = actionOptions;
    const shown: Runtime.ResourceReference = Object.freeze({
      address: Object.freeze({
        provider: 'native',
        authority: 'test',
        type: 'items',
        scope: Object.freeze([]),
        id: 'one',
      }),
      incarnation: 'uid-1',
    });
    const applyRequest = (): Runtime.ActionRequest => ({
      route: { connection: 'dev' },
      action: APPLY_ACTION,
      input: { kind: 'map', value: { expectedRevision: { kind: 'string', value: 'r1' } } },
      reference: {
        address: { provider: 'native', authority: 'test', type: 'items', scope: [], id: 'one' },
        incarnation: 'uid-1',
      },
    });

    /** A window that shows `shown` in `dev` until `move()`: the admission it gives is the host's, made from what it shows. */
    function windowGate() {
      let onScreen = true;
      const listeners = new Set<() => void>();
      const asked: PageApplyAsk[] = [];
      const gate: PageApplyGate = (plugin, ask) => {
        asked.push(ask);
        if (plugin !== pluginID || ask.connection !== 'dev' || !ask.names(shown) || !onScreen) {
          return undefined;
        }

        return {
          request: Object.freeze({
            route: Object.freeze({ connection: 'dev' }),
            action: APPLY_ACTION,
            reference: shown,
            input: ask.input,
          }),
          current: () => onScreen,
          replaced: () => false,
          closed: () => undefined,
          subscribe: (listener) => {
            listeners.add(listener);
            return () => listeners.delete(listener);
          },
        };
      };

      const move = () => {
        onScreen = false;
        for (const listener of [...listeners]) {
          listener();
        }
      };

      return { gate, move, asked, listeners };
    }

    async function load(run: typeof Runtime.runAction) {
      vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
      files[entryUrl(pluginID)] = { body: RUN };
      return (await importBundle(pluginID)) as RunPage;
    }

    beforeEach(() => {
      pageApply.run.mockReset();
      pageApply.withdraw.mockReset();
    });

    it("is denied without a window, and sends the request the window built, never the page's object", async () => {
      const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
      pageApply.run.mockResolvedValue(ran);
      const window = windowGate();
      try {
        const page = await load(run);
        await expect(page.run({ pluginID, request: applyRequest() })).resolves.toEqual({
          status: 'denied',
        });
        const stop = providePageApplyGate(window.gate);
        try {
          const request = applyRequest();
          await expect(page.run({ pluginID, request })).resolves.toBe(ran);
          expect(run).not.toHaveBeenCalled();
          const sent = pageApply.run.mock.lastCall?.[0].request;
          expect(sent).not.toBe(request);
          expect(sent?.reference).toBe(shown);
          expect(Object.isFrozen(sent)).toBe(true);
          // The document is a copy the page holds no reference to.
          expect(sent?.input).toEqual(request.input);
          expect(sent?.input).not.toBe(request.input);
          expect(Object.isFrozen(sent?.input)).toBe(true);
          // Any other action is not the gate's to decide, and goes the page's own way.
          await expect(page.run(actionOptions)).resolves.toBe(ran);
          expect(run).toHaveBeenCalledOnce();
          expect(window.asked).toHaveLength(1);
        } finally {
          stop();
        }
      } finally {
        clearBundle(pluginID);
      }
    });

    it('refuses a request that holds an accessor or an inherited member, and never runs a getter', async () => {
      const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
      const window = windowGate();
      const stop = providePageApplyGate(window.gate);
      const getter = vi.fn(() => APPLY_ACTION);
      try {
        const page = await load(run);
        const withGetter = Object.defineProperty({ ...applyRequest() }, 'action', {
          get: getter,
          enumerable: true,
        });
        const { action: _action, ...rest } = applyRequest();
        const inherited: unknown = Object.assign(
          Object.create({ action: APPLY_ACTION }) as Record<string, unknown>,
          rest,
        );
        const referenceGetter: unknown = {
          ...applyRequest(),
          reference: Object.defineProperty({ incarnation: 'uid-1' }, 'address', {
            get: getter,
            enumerable: true,
          }),
        };
        const optionsGetter = Object.defineProperty({ pluginID }, 'request', {
          get: () => applyRequest(),
          enumerable: true,
        }) as Runtime.RunActionOptions;
        for (const request of [withGetter, inherited, referenceGetter]) {
          await expect(
            page.run({ pluginID, request: request as Runtime.ActionRequest }),
          ).resolves.toEqual({ status: 'denied' });
        }

        await expect(page.run(optionsGetter)).resolves.toEqual({ status: 'denied' });
        expect(getter).not.toHaveBeenCalled();
        expect(run).not.toHaveBeenCalled();
        expect(pageApply.run).not.toHaveBeenCalled();
      } finally {
        stop();
        clearBundle(pluginID);
      }
    });

    it('refuses a request that carries more than the record, its route and its input', async () => {
      const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
      const window = windowGate();
      const stop = providePageApplyGate(window.gate);
      try {
        const page = await load(run);
        for (const extra of [
          { typeTarget: { provider: 'native', authority: 'test', type: 'items', scope: [] } },
          { expectedDescriptor: { id: APPLY_ACTION } },
          { operationId: 'op-1' },
        ]) {
          const request: unknown = { ...applyRequest(), ...extra };
          await expect(
            page.run({ pluginID, request: request as Runtime.ActionRequest }),
          ).resolves.toEqual({ status: 'denied' });
        }

        expect(window.asked).toHaveLength(0);
        expect(run).not.toHaveBeenCalled();
        expect(pageApply.run).not.toHaveBeenCalled();
      } finally {
        stop();
        clearBundle(pluginID);
      }
    });

    class Members {
      a = { kind: 'null' };
    }

    it('refuses, with nothing sent and no page code run, a document it cannot copy as plain data within its bounds', async () => {
      const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
      const window = windowGate();
      const stop = providePageApplyGate(window.gate);
      const getter = vi.fn(() => 'x');
      const thrown = vi.fn(() => {
        throw new Error('page secret 7f3a');
      });
      const deep: Record<string, unknown> = { kind: 'map', value: {} };
      (deep.value as Record<string, unknown>).self = deep;
      // One member more than the copy's bound of 262,144 values (`pageApplyGate.ts`): many times more says nothing further, and takes a loaded machine past the time of a test.
      const wide: Record<string, unknown> = {};
      for (let index = 0; index <= 262_144; index++) {
        wide[`m${String(index)}`] = { kind: 'null' };
      }

      const documents: ReadonlyArray<readonly [string, unknown]> = [
        [
          'a getter three levels down',
          {
            kind: 'map',
            value: {
              a: {
                kind: 'map',
                value: {
                  b: {
                    kind: 'map',
                    value: {
                      c: Object.defineProperty({ kind: 'string' }, 'value', {
                        get: getter,
                        enumerable: true,
                      }),
                    },
                  },
                },
              },
            },
          },
        ],
        [
          'a Proxy that throws',
          {
            kind: 'map',
            value: new Proxy(
              {},
              { ownKeys: thrown, getOwnPropertyDescriptor: thrown, getPrototypeOf: thrown },
            ),
          },
        ],
        ['a typed array', { kind: 'list', value: new Uint8Array([1, 2, 3]) }],
        ['a typed array as a map', { kind: 'map', value: new Uint8Array([1, 2, 3]) }],
        ['an object of a class', { kind: 'map', value: new Members() }],
        ['a cyclic object', deep],
        ['more members than the bound', { kind: 'map', value: wide }],
      ];
      try {
        const page = await load(run);
        for (const [name, input] of documents) {
          const request: unknown = { ...applyRequest(), input };
          await expect(
            page.run({ pluginID, request: request as Runtime.ActionRequest }),
            name,
          ).resolves.toEqual({ status: 'denied' });
        }

        // A Proxy that throws in place of the request itself, or of its options, is a denial too, and its words go nowhere.
        await expect(
          page.run({
            pluginID,
            request: new Proxy(
              {},
              {
                ownKeys: thrown,
                getOwnPropertyDescriptor: thrown,
                has: thrown,
                getPrototypeOf: thrown,
              },
            ) as Runtime.ActionRequest,
          }),
        ).resolves.toEqual({ status: 'denied' });
        await expect(
          page.run(
            new Proxy(
              {},
              { getOwnPropertyDescriptor: thrown, has: thrown },
            ) as Runtime.RunActionOptions,
          ),
        ).resolves.toEqual({ status: 'denied' });
        expect(getter).not.toHaveBeenCalled();
        expect(window.asked).toHaveLength(0);
        expect(run).not.toHaveBeenCalled();
        expect(pageApply.run).not.toHaveBeenCalled();
      } finally {
        stop();
        clearBundle(pluginID);
      }
    });

    it('is classified once: a page that changes its object after the call changes nothing that is sent', async () => {
      const { promise: ready, resolve: readied } = Promise.withResolvers<void>();
      const { promise: called, resolve: call } = Promise.withResolvers<void>();
      const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
      pageApply.run.mockImplementation(async () => {
        call();
        await ready;
        return ran;
      });
      const window = windowGate();
      const stop = providePageApplyGate(window.gate);
      try {
        const page = await load(run);
        const request = applyRequest() as {
          action: string;
          reference: { address: { id: string } };
          input: { kind: string };
        };
        const outcome = page.run({ pluginID, request: request as Runtime.ActionRequest });
        await called;
        request.action = 'omniview/resource.delete.v1';
        request.reference.address.id = 'two';
        request.input.kind = 'null';
        readied();
        await expect(outcome).resolves.toBe(ran);
        const sent = pageApply.run.mock.lastCall?.[0].request;
        expect(sent).toMatchObject({
          action: APPLY_ACTION,
          reference: shown,
          input: { kind: 'map' },
        });
        expect(window.listeners.size).toBe(0);
      } finally {
        stop();
        clearBundle(pluginID);
      }
    });
  });

  it('answers a run whose own signal is already aborted as cancelled and does not reject', async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
    files[entryUrl(pluginID)] = { body: RUN };
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      const stopped = new AbortController();
      stopped.abort(new DOMException('The page moved on', 'AbortError'));
      await expect(page.run({ ...actionOptions, signal: stopped.signal })).resolves.toEqual({
        status: 'cancelled',
        unchanged: true,
      });
      expect(run).not.toHaveBeenCalled();
    } finally {
      clearBundle(pluginID);
    }
  });

  it('answers a run from a page whose load was withdrawn as cancelled, and asks nothing', async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.runAction>().mockResolvedValue(ran);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ runAction: run });
    files[entryUrl(pluginID)] = { body: RUN };
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      clearBundle(pluginID);
      await expect(page.run(actionOptions)).resolves.toEqual({
        status: 'cancelled',
        unchanged: true,
      });
      expect(run).not.toHaveBeenCalled();
    } finally {
      clearBundle(pluginID);
    }
  });

  it('cancels a run in flight when the page is withdrawn', async () => {
    const { pluginID } = actionOptions;
    const started = Promise.withResolvers<AbortSignal | undefined>();
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({
      runAction: async ({ signal }: Runtime.RunActionOptions) => {
        started.resolve(signal);
        const stopped = Promise.withResolvers<void>();
        signal?.addEventListener(
          'abort',
          () => {
            stopped.resolve();
          },
          { once: true },
        );
        await stopped.promise;
        return { status: 'cancelled' } as const;
      },
    });
    files[entryUrl(pluginID)] = { body: RUN };
    try {
      const page = (await importBundle(pluginID)) as RunPage;
      const pending = page.run(actionOptions);
      const signal = await started.promise;
      expect(signal?.aborted).toBe(false);
      clearBundle(pluginID);
      expect(signal?.aborted).toBe(true);
      await expect(pending).resolves.toEqual({ status: 'cancelled' });
    } finally {
      clearBundle(pluginID);
    }
  });

  it('refuses a call from a page whose load was withdrawn, and asks nothing', async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ callAction: run });
    files[entryUrl(pluginID)] = { body: ACTION };
    try {
      const page = (await importBundle(pluginID)) as ActionPage;
      clearBundle(pluginID);
      await expect(page.act(actionOptions)).rejects.toMatchObject({ name: 'AbortError' });
      expect(run).not.toHaveBeenCalled();
    } finally {
      clearBundle(pluginID);
    }
  });

  it.each(['request', 'plugin'] as const)(
    'cancels a call in flight when the %s ends without AbortSignal.any',
    async (source) => {
      const { pluginID } = actionOptions;
      const pending = Promise.withResolvers<void>();
      vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({
        callAction: async ({ signal }: Runtime.CallActionOptions) => {
          await pending.promise;
          signal?.throwIfAborted();
          return touched;
        },
      });
      files[entryUrl(pluginID)] = { body: ACTION };
      const owner = new AbortController();
      const request = new AbortController();
      const reason = new DOMException('Action stopped', 'AbortError');
      try {
        const page = (await importBundle(pluginID, undefined, owner.signal)) as ActionPage;
        const rejected = expect(
          page.act({ ...actionOptions, signal: request.signal }),
        ).rejects.toBe(reason);
        (source === 'request' ? request : owner).abort(reason);
        pending.resolve();
        await rejected;
      } finally {
        clearBundle(pluginID);
      }
    },
  );

  it('detaches both abort sources when the call settles', async () => {
    const { pluginID } = actionOptions;
    const run = vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched);
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({ callAction: run });
    files[entryUrl(pluginID)] = { body: ACTION };
    const owner = new AbortController();
    const request = new AbortController();
    try {
      const page = (await importBundle(pluginID, undefined, owner.signal)) as ActionPage;
      await expect(page.act({ ...actionOptions, signal: request.signal })).resolves.toBe(touched);
      request.abort();
      owner.abort();
      expect(run.mock.lastCall?.[0].signal?.aborted).toBe(false);
    } finally {
      clearBundle(pluginID);
    }
  });

  it('does not link a page to assets in another loaded plugin', async () => {
    const owner = actionOptions.pluginID;
    const neighbor = 'action-neighbor';
    files[entryUrl(owner)] = { body: ACTION };
    files[entryUrl(neighbor)] = { body: ACTION };
    const first = (await importBundle(owner)) as ActionPage;
    const second = (await importBundle(neighbor)) as ActionPage;
    await expect(first.act({ ...actionOptions, pluginID: neighbor })).rejects.toMatchObject({
      code: 'FORBIDDEN',
    });
    await expect(second.act(actionOptions)).rejects.toMatchObject({ code: 'FORBIDDEN' });

    clearBundle(neighbor);
    files[entryUrl(neighbor)] = {
      body: `System.register([${JSON.stringify(entryUrl(owner))}],function(e){return{setters:[function(m){e('act',m.act)}],execute:function(){}}}); window.__ran = true;`,
    };
    await expect(importBundle(neighbor)).rejects.toBeInstanceOf(IncompatibleBundleError);
    expect(Reflect.get(window, '__ran')).toBeUndefined();
    clearBundle(owner);
  });

  it.each([
    ['old-library', '@omniviewdev/base-ui'],
    ['old-runtime', '@omniviewdev/runtime/ui/v1'],
  ])('refuses a bundle importing %s before it runs', async (id, specifier) => {
    files[entryUrl(id)] = {
      body: `System.register([${JSON.stringify(specifier)}],function(){return{execute:function(){window.__ran=true}}});`,
    };

    const failure = await importBundle(id).catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(IncompatibleBundleError);
    expect(failure).toMatchObject({ names: [specifier] });
    expect(Reflect.get(window, '__ran')).toBeUndefined();
    expect(classify(failure).kind).toBe('incompatible');
  });

  it('refuses a bundle whose dependency list cannot be read, before it runs, and says nothing of its text', async () => {
    files[entryUrl('unread')] = {
      body: 'window.__ran=true;System.register(["canary\\u202e"],function(){return{execute:function(){}}});',
    };

    const failure = await importBundle('unread').catch((error: unknown) => error);

    expect(classify(failure)).toMatchObject({
      kind: 'broken',
      detail: "The bundle's dependency list cannot be read.",
    });
    expect(Reflect.get(window, '__ran')).toBeUndefined();
  });

  it.each([
    [
      'banner',
      '/* System.register(["@omniviewdev/base-ui"], fn) */\nSystem.register(["react"],function(e){return{execute:function(){e("answer","ok")}}});',
      {},
    ],
    [
      'ascii-chunk',
      'System.register(["./\\xDCbersicht.js"],function(e){return{setters:[function(m){e("answer",m.answer)}],execute:function(){}}});',
      {
        'assets/%C3%9Cbersicht.js':
          'System.register([],function(e){return{execute:function(){e("answer","ok")}}});',
      },
    ],
    [
      'quoted-chunk',
      "System.register(['./it\\'s.js'],function(e){return{setters:[function(m){e(\"answer\",m.answer)}],execute:function(){}}});",
      {
        "assets/it's.js":
          'System.register([],function(e){return{execute:function(){e("answer","ok")}}});',
      },
    ],
    [
      'template',
      'System.register([`react`],function(e){return{execute:function(){e("answer","ok")}}});',
      {},
    ],
    [
      'identifier',
      'var dependency="react";System.register([dependency],function(e){return{execute:function(){e("answer","ok")}}});',
      {},
    ],
  ])('loads a bundle that loaded before: %s', async (id, body, chunks) => {
    files[entryUrl(id)] = { body };
    for (const [file, chunk] of Object.entries<string>(chunks)) {
      files[`${window.location.origin}/_/plugins/${id}/${file}`] = { body: chunk };
    }

    await expect(importBundle(id)).resolves.toMatchObject({ answer: 'ok' });
  });

  it('refuses the list SystemJS links, not an empty one that a string shows before it', async () => {
    files[entryUrl('hidden')] = {
      body: 'window.__ran=true;var note="System.register([])";System.register(["@omniviewdev/base-ui"],function(){return{}});',
    };

    const failure = await importBundle('hidden').catch((error: unknown) => error);

    expect(failure).toMatchObject({ names: ['@omniviewdev/base-ui'] });
    expect(Reflect.get(window, '__ran')).toBeUndefined();
  });

  // A name that is not written in the list is seen only when SystemJS resolves it, so what SystemJS says of it is cut and escaped there.
  it('cuts and escapes a name that only SystemJS sees', async () => {
    files[entryUrl('computed')] = {
      body: 'var name="a\\u202e"+"x".repeat(5000);System.register([name],function(){return{}});',
    };

    const failure = await importBundle('computed').catch((error: unknown) => error);

    expect(classify(failure)).toMatchObject({
      kind: 'incompatible',
      detail: `It imports a\\u{202e}${'x'.repeat(126)}…, which this version does not serve`,
    });
  });

  it('cuts and escapes a computed name that begins with an apostrophe', async () => {
    files[entryUrl('quoted-name')] = {
      body: 'var name="\'a"+"\\u202e";System.register([name],function(){return{}});',
    };

    const failure = await importBundle('quoted-name').catch((error: unknown) => error);

    expect(classify(failure)).toMatchObject({
      kind: 'incompatible',
      detail: "It imports 'a\\u{202e}, which this version does not serve",
    });
  });

  it('reports a file the host could not read as the status it answered', async () => {
    const failure = await importBundle('absent').catch((error: unknown) => error);

    expect(String(failure)).toContain('400 Bad Request');
    expect(classify(failure).kind).toBe('missing');
  });

  it('reports a bundle that threw when it ran as broken', async () => {
    files[entryUrl('thrower')] = {
      body: 'System.register([],function(){return{execute:function(){throw new Error("exploded at start")}}});',
    };

    const failure = await importBundle('thrower').catch((error: unknown) => error);

    expect(classify(failure)).toMatchObject({ kind: 'broken', detail: 'exploded at start' });
  });

  it('gives up on a bundle that never arrives', async () => {
    files[entryUrl('slow')] = 'hang';

    const failure = await importBundle('slow', 25).catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(BundleTimeoutError);
    expect(classify(failure).kind).toBe('timeout');
  });
});

describe('clearBundle', () => {
  const chunk = (id: string) => `${window.location.origin}/_/plugins/${id}/assets/chunk.js`;
  const generation = (value: string) =>
    `System.register([],function(e){return{execute:function(){e("value",${JSON.stringify(value)})}}});`;
  const entry =
    'System.register(["./chunk.js"],function(e){var c;return{setters:[function(m){c=m}],execute:function(){e("read",function(){return c.value})}}});';
  /** What the entry above reads from its chunk, through the loader. */
  const readOf = async (id: string): Promise<{ read: () => string }> => {
    const loaded = await importBundle(id);
    return { read: () => String(Reflect.get(Object(loaded), 'read')()) };
  };

  it("drops a plugin's entry and its chunks, so an upgrade never links a new entry to an old chunk", async () => {
    files[entryUrl('upgrade')] = { body: entry };
    files[chunk('upgrade')] = { body: generation('old') };
    const first = await readOf('upgrade');
    expect(first.read()).toBe('old');

    files[chunk('upgrade')] = { body: generation('new') };
    clearBundle('upgrade');
    const second = await readOf('upgrade');

    expect(second.read()).toBe('new');
  });

  it('lets a plugin that failed once load again: SystemJS keeps a failure until the module is dropped', async () => {
    const failed = await importBundle('flaky').catch((error: unknown) => error);
    expect(classify(failed).kind).toBe('missing');

    files[entryUrl('flaky')] = { body: ANSWER };
    clearBundle('flaky');

    expect(await importBundle('flaky')).toMatchObject({ answer: 'function' });
  });

  it('leaves another plugin alone, including one whose id starts the same', async () => {
    files[entryUrl('keep')] = { body: ANSWER };
    files[entryUrl('keep-too')] = { body: ANSWER };
    await importBundle('keep');
    const other = await importBundle('keep-too');

    clearBundle('keep');

    files[entryUrl('keep')] = {
      body: 'System.register([],function(e){return{execute:function(){e("answer","replaced")}}});',
    };
    await expect(importBundle('keep')).resolves.toMatchObject({ answer: 'replaced' });
    await expect(importBundle('keep-too')).resolves.toBe(other);
  });
});

describe('importDevBundle', () => {
  // SystemJS keeps what it loaded by URL: each test is served by a dev server of its own, as a plugin whose dev server moved would be.
  let port = 24100;
  const leased = () => {
    port += 1;
    const origin = `http://127.0.0.1:${String(port)}`;
    return {
      origin,
      entry: devEntryUrl(origin),
      chunk: `${origin}/__omniview/page/v1/assets/chunk.js`,
    };
  };

  const refusal = (status: number, body: string) => ({ status, body });

  it("links the bundle its dev server builds to the host's React, as it does an installed one", async () => {
    const { origin, entry } = leased();
    files[entry] = { body: ANSWER };

    expect(await importDevBundle('acme', origin)).toMatchObject({ answer: 'function' });
    expect(entry).toBe(`${origin}/__omniview/page/v1/assets/entry.js`);
  });

  it('withdraws the dev page call with the plugin load, before its files are cleared', async () => {
    const { origin, entry } = leased();
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({
      callAction: vi.fn<typeof Runtime.callAction>().mockResolvedValue(touched),
    });
    files[entry] = {
      body: 'System.register([],function(e,c){return{execute:async function(){e("act",(await c.import("@omniviewdev/runtime/ui/v2")).callAction)}}});',
    };
    const lifetime = new AbortController();
    const page = (await importDevBundle(
      actionOptions.pluginID,
      origin,
      undefined,
      lifetime.signal,
    )) as ActionPage;
    await expect(page.act({ ...actionOptions, pluginID: 'other' })).rejects.toMatchObject({
      code: 'FORBIDDEN',
    });
    lifetime.abort();
    await expect(page.act(actionOptions)).rejects.toMatchObject({ name: 'AbortError' });
    clearBundle(actionOptions.pluginID);
  });

  it('refuses a bundle that imports what the host does not serve, and runs none of it: the rule of an installed bundle', async () => {
    const { origin, entry } = leased();
    files[entry] = {
      body: 'System.register(["@omniviewdev/base-ui"],function(){return{execute:function(){window.__ran=true}}});',
    };

    const failure = await importDevBundle('old', origin).catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(IncompatibleBundleError);
    expect(Reflect.get(window, '__ran')).toBeUndefined();
  });

  it.each([
    'http://localhost:24101',
    'http://127.0.0.2:24101',
    'http://127.0.0.1',
    'https://127.0.0.1:24101',
    'http://127.0.0.1:24101/x',
    'http://evil.example:80',
  ])('is never read from %s: only the loopback address of a leased port', async (elsewhere) => {
    const failure = await importDevBundle('acme', elsewhere).catch((error: unknown) => error);

    expect(failure).toBeInstanceOf(DevServerError);
    expect(vi.mocked(fetch)).not.toHaveBeenCalled();
  });

  it.each([
    [
      500,
      JSON.stringify({
        error: 'The page failed to build: Unexpected end of file (src/helper.ts:1:42)',
      }),
      'The page failed to build: Unexpected end of file (src/helper.ts:1:42)',
    ],
    [
      500,
      JSON.stringify({
        error:
          'The extension files failed to build: src/views.tsx:5:23: TS1109: Expression expected.',
      }),
      'The extension files failed to build: src/views.tsx:5:23: TS1109: Expression expected.',
    ],
    [503, 'building', "The plugin's page is still building."],
    [
      404,
      'Not found',
      "The plugin's dev server does not serve its page: add omniviewBundleV1() to its vite.config.",
    ],
  ])(
    "says what a dev server that answers %i means, in a development failure: the build's own words, or that it is not ready or lacks the preset",
    async (status, body, words) => {
      const { origin, entry } = leased();
      files[entry] = refusal(status, body);

      const failure = await importDevBundle('acme', origin).catch((error: unknown) => error);

      expect(failure).toBeInstanceOf(DevServerError);
      expect(classify(failure)).toMatchObject({ kind: 'development', message: words });
    },
  );

  it("drops the entry and the chunks of a plugin imported from its dev server, and no other plugin's", async () => {
    const { origin, entry, chunk } = leased();
    files[entry] = {
      body: 'System.register(["./chunk.js"],function(e){return{setters:[function(m){e("answer",m.answer)}],execute:function(){}}});',
    };
    files[chunk] = {
      body: 'System.register([],function(e){return{execute:function(){e("answer","old")}}});',
    };
    files[entryUrl('keep')] = { body: ANSWER };
    await expect(importDevBundle('acme', origin)).resolves.toMatchObject({ answer: 'old' });
    const keep = await importBundle('keep');

    clearBundle('acme');

    files[chunk] = {
      body: 'System.register([],function(e){return{execute:function(){e("answer","new")}}});',
    };
    await expect(importDevBundle('acme', origin)).resolves.toMatchObject({ answer: 'new' });
    await expect(importBundle('keep')).resolves.toBe(keep);
  });

  it('replaces a generation without waiting for its old fetch at the same URL', async () => {
    const { origin, entry } = leased();
    const pending = Promise.withResolvers<Response>();
    const started = Promise.withResolvers<void>();
    vi.mocked(fetch).mockImplementationOnce(async () => {
      started.resolve();
      return pending.promise;
    });
    const stale = expect(importDevBundle('generation', origin, 500)).rejects.toMatchObject({
      name: 'AbortError',
    });
    await started.promise;
    clearBundle('generation');
    files[entry] = { body: ANSWER };
    try {
      await expect(importDevBundle('generation', origin, 500)).resolves.toMatchObject({
        answer: 'function',
      });
      await stale;
    } finally {
      const retired = new Response('window.__ran = true;', {
        headers: { 'content-type': 'text/javascript' },
      });
      const read = vi.spyOn(retired, 'text');
      pending.resolve(retired);
      await pending.promise;
      expect(read).not.toHaveBeenCalled();
      clearBundle('generation');
    }
  });
});

describe('source telemetry kinds', () => {
  const id = 'paper-shop';
  const manifest = (...values: string[]): PluginTelemetryManifest => ({
    spans: [
      {
        name: 'source_view.sync',
        attributes: [{ key: 'plugin.resource.kind', type: 'enum', values }],
      },
    ],
  });
  function serve(record: string) {
    files[entryUrl(id)] = {
      body: `System.register([],function(e){return{execute:function(){e("resourceTelemetryKinds",${record});e("ready",true)}}});`,
    };
  }

  afterEach(() => {
    clearBundle(id);
  });

  it('attributes exact keys only for the owning load and never forwards an unknown key', async () => {
    serve('Object.freeze({"Paper 42":"sheet"})');
    const owner = new AbortController();
    await importBundle(id, undefined, owner.signal, Promise.resolve(manifest('sheet', 'other')));
    expect(sourceTelemetryKind(id, 'Paper 42')).toBe('sheet');
    expect(sourceTelemetryKind(id, 'paper 42')).toBe('other');
    expect(sourceTelemetryKind(id, 'constructor')).toBe('other');
    expect(sourceTelemetryKind('neighbor', 'Paper 42')).toBeUndefined();
    owner.abort();
    expect(sourceTelemetryKind(id, 'Paper 42')).toBeUndefined();
  });

  it('ignores a late declaration from a withdrawn generation and requires an explicit fallback', async () => {
    const pending = Promise.withResolvers<PluginTelemetryManifest>();
    serve('Object.freeze({paper:"old"})');
    await importBundle(id, undefined, undefined, pending.promise);
    clearBundle(id);
    serve('Object.freeze({paper:"sheet"})');
    await importBundle(id, undefined, undefined, Promise.resolve(manifest('sheet')));
    pending.resolve(manifest('old', 'other'));
    await importBundle(id);
    expect(sourceTelemetryKind(id, 'paper')).toBe('sheet');
    expect(sourceTelemetryKind(id, 'private')).toBeUndefined();
    clearBundle(id);
    expect(sourceTelemetryKind(id, 'paper')).toBeUndefined();
  });

  it.each([
    'Object.freeze({paper:"sheet",bad:"private"})',
    '{paper:"sheet"}',
    'Object.freeze({})',
    'Object.freeze({get paper(){window.__ran=true;return "sheet"}})',
    'Object.freeze(Object.fromEntries(Array.from({length:1025},(_,i)=>[i,"sheet"])))',
    'new Proxy({}, {ownKeys(){throw Error()}})',
  ])('discards invalid mappings without interrupting load: %s', async (record) => {
    serve(record);
    await expect(
      importBundle(id, undefined, undefined, Promise.resolve(manifest('sheet', 'other'))),
    ).resolves.toMatchObject({ ready: true });
    expect(sourceTelemetryKind(id, 'paper')).toBeUndefined();
    expect(Reflect.has(window, '__ran')).toBe(false);
  });
});

describe('page telemetry', () => {
  const TELEMETRY =
    'System.register(["@omniviewdev/runtime/ui/v2"],function(e){return{setters:[function(m){e("telemetry",m.telemetry())}],execute:function(){}}});';
  const UI: PluginTelemetryManifest = {
    events: [{ name: 'watch.reset' }],
    spans: [{ name: 'logs.search' }],
  };
  type TelemetryPage = { telemetry: PluginTelemetry };

  let rec: RecordingRecorder;
  let asked: string[];
  let stop: () => void;

  beforeEach(() => {
    vi.spyOn(SHARED_V1, UI_RUNTIME_V2).mockResolvedValue({
      callAction: vi.fn<typeof Runtime.callAction>(),
    });
    const time = new FakeTime();
    rec = new RecordingRecorder();
    asked = [];
    const factory = createPluginTelemetryFactory({
      recorder: rec,
      clock: time,
      contexts: new ContextManager(() => time.now()),
      ids: new IdGenerator(seqRandom(5)),
      enabled: () => true,
      defineMetric: () => undefined,
    });
    stop = providePageTelemetry((id, manifest) => {
      asked.push(id);
      return factory.forPlugin(id, manifest);
    });
  });

  afterEach(() => {
    stop();
  });

  it('gives a page telemetry for the plugin the loader loaded, from the block its manifest declares', async () => {
    files[entryUrl('logs-viewer')] = { body: TELEMETRY };
    try {
      const page = (await importBundle(
        'logs-viewer',
        undefined,
        undefined,
        Promise.resolve(UI),
      )) as TelemetryPage;
      page.telemetry.event('watch.reset');
      page.telemetry.event('not.declared');
      expect(asked).toEqual(['logs-viewer']);
      expect(page.telemetry.pluginId).toBe('logs-viewer');
      expect(rec.events.map((e) => [e.name, e.attrs[ATTR.PLUGIN_ID]])).toEqual([
        ['plugin.logs-viewer.watch.reset', 'logs-viewer'],
      ]);
      expect(
        rec.countOf(METRIC.PLUGIN_REJECTED, (a) => a[ATTR.TELEMETRY_REASON] === 'undeclared'),
      ).toBe(1);
    } finally {
      clearBundle('logs-viewer');
    }
  });

  it('rejects an undeclared span a page records through the telemetry export of the entry', async () => {
    files[entryUrl('logs-viewer')] = { body: TELEMETRY };
    try {
      const page = (await importBundle(
        'logs-viewer',
        undefined,
        undefined,
        Promise.resolve(UI),
      )) as TelemetryPage;
      page.telemetry.startSpan('not.declared').end();
      page.telemetry.startSpan('logs.search').end();
      expect(rec.spans.map((s) => s.name)).toEqual(['plugin.logs-viewer.logs.search']);
      expect(
        rec.countOf(METRIC.PLUGIN_REJECTED, (a) => a[ATTR.TELEMETRY_REASON] === 'undeclared'),
      ).toBe(1);
    } finally {
      clearBundle('logs-viewer');
    }
  });

  it('attributes a script to the plugin while its page is loaded, from its installed or dev address', async () => {
    files[entryUrl('logs-viewer')] = { body: TELEMETRY };
    files[devEntryUrl('http://127.0.0.1:5173')] = { body: TELEMETRY };
    const installed = `${window.location.origin}/_/plugins/logs-viewer/assets/entry.js`;
    const dev = 'http://127.0.0.1:5173/__omniview/page/v1/assets/entry.js';
    expect(pluginOfScript(installed)).toBeUndefined();
    await importBundle('logs-viewer', undefined, undefined, Promise.resolve(UI));
    expect(pluginOfScript(installed)).toBe('logs-viewer');
    clearBundle('logs-viewer');
    expect(pluginOfScript(installed)).toBeUndefined();
    await importDevBundle(
      'logs-viewer',
      'http://127.0.0.1:5173',
      undefined,
      undefined,
      Promise.resolve(UI),
    );
    expect(pluginOfScript(dev)).toBe('logs-viewer');
    clearBundle('logs-viewer');
    expect(pluginOfScript(dev)).toBeUndefined();
  });

  it('stops the handle of a page whose plugin was cleared', async () => {
    files[entryUrl('logs-viewer')] = { body: TELEMETRY };
    const page = (await importBundle(
      'logs-viewer',
      undefined,
      undefined,
      Promise.resolve(UI),
    )) as TelemetryPage;
    const span = page.telemetry.startSpan('logs.search');
    clearBundle('logs-viewer');
    span.end();
    page.telemetry.event('watch.reset');
    expect(rec.spans).toHaveLength(0);
    expect(rec.events).toHaveLength(0);
  });

  it('loads the page when the manifest could not be read or declares nothing, with telemetry that records only rejections', async () => {
    files[entryUrl('logs-viewer')] = { body: TELEMETRY };
    files[devEntryUrl('http://127.0.0.1:5173')] = { body: TELEMETRY };
    try {
      const unread = (await importBundle(
        'logs-viewer',
        undefined,
        undefined,
        Promise.reject(new Error('no meta')),
      )) as TelemetryPage;
      unread.telemetry.event('watch.reset');
      clearBundle('logs-viewer');
      const bare = (await importDevBundle(
        'logs-viewer',
        'http://127.0.0.1:5173',
        undefined,
        undefined,
        Promise.resolve(undefined),
      )) as TelemetryPage;
      bare.telemetry.event('watch.reset');
      clearBundle('logs-viewer');
      const unasked = (await importBundle('logs-viewer')) as TelemetryPage;
      unasked.telemetry.event('watch.reset');
      expect(rec.events).toHaveLength(0);
      expect(rec.counts.length).toBeGreaterThan(0);
      expect(asked).toEqual(['logs-viewer', 'logs-viewer', 'logs-viewer']);
    } finally {
      clearBundle('logs-viewer');
    }
  });
});
