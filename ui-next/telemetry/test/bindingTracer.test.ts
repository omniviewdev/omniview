/* oxlint-disable conventions/naming-convention */
/* oxlint-disable typescript/promise-function-async -- the fake Wails call answers a promise with a `cancel` of its own, which an async function would wrap away; and `ByID` is Wails' name */
import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  classifyBindingError,
  opFor,
  wrapBindings,
  type BindingAllowList,
  type BindingTracerOptions,
} from '../bindingTracer';
import { ContextManager, IdGenerator, parseTraceparent } from '../traceContext';
import {
  createRequestScopeTransport,
  createSetNextTransport,
  createTrailingArgTransport,
  OP_HEADER,
  TRACEPARENT_HEADER,
  type FetchHost,
  type TraceTransport,
} from '../traceTransport';
import { ATTR, METRIC, SPAN } from '../registry';
import { FakeTime, RecordingRecorder, seqRandom, tick } from './fakes';

// ---------------------------------------------------------------- a fake of Wails v3's call path

class CancelError extends Error {
  override name = 'CancelError';
}

type Req = {
  url: string;
  headers: Record<string, string>;
  body: { methodID: number; args: unknown[] };
};
type Handler = (args: unknown[], req: Req) => unknown;

/**
 * `$Call.ByID(id, ...args)`: builds the envelope and calls `host.fetch` (read at call time, like the real runtime's global
 * fetch), synchronously unless `asyncFetch`. Returns a promise with `.cancel()`, like CancellablePromise.
 */
function fakeWails(
  host: FetchHost,
  handlers: Record<number, Handler>,
  opts: { asyncFetch?: boolean } = {},
) {
  const requests: Req[] = [];
  host.fetch = (url, init) => {
    const req: Req = {
      url: String(url),
      headers: (init?.headers ?? {}) as Record<string, string>,
      body: JSON.parse(String(init?.body)),
    };
    requests.push(req);
    return req;
  };

  function ByID(methodID: number, ...args: unknown[]) {
    let reject!: (e: unknown) => void;
    let resolve!: (v: unknown) => void;
    const p = new Promise((res, rej) => {
      resolve = res;
      reject = rej;
    }) as Promise<unknown> & { cancel(): void; settle(): void };
    const send = () => {
      const req = host.fetch(new URL('http://wails.localhost/wails/runtime'), {
        method: 'POST',
        headers: { 'x-wails-client-id': 'c1', 'Content-Type': 'application/json' },
        body: JSON.stringify({ methodID, args }),
      }) as Req;
      p.settle = () => {
        try {
          resolve(handlers[methodID](args, req));
        } catch (e) {
          reject(e);
        }
      };
    };

    if (opts.asyncFetch) {
      queueMicrotask(send);
    } else {
      send();
    }

    p.cancel = () => {
      reject(new CancelError('cancelled'));
    };

    return p;
  }

  return { ByID, requests };
}

const ALLOW: BindingAllowList = {
  'ResourceClient.Get': { domain: 'resource', name: 'get' },
  'ResourceClient.List': { domain: 'resource', name: 'list', carrier: true },
};

function setup(
  over: Partial<BindingTracerOptions> & {
    asyncFetch?: boolean;
    handlers?: Record<number, Handler>;
  } = {},
) {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const host: FetchHost = { fetch: () => undefined };
  const handlers = over.handlers ?? { 1: () => ({ ok: true }), 2: () => [1, 2], 3: () => 'x' };
  const wails = fakeWails(host, handlers, { asyncFetch: over.asyncFetch });
  const misses: string[] = [];
  const transport = createRequestScopeTransport((c) => misses.push(c.method));
  const uninstall = transport.installFetchInterceptor(host);
  const contexts = new ContextManager(() => time.now());
  const api = {
    ResourceClient: {
      Get: (id: string) => wails.ByID(1, id),
      List: () => wails.ByID(2),
      Version: '2',
    },
    Mystery: { Thing: () => wails.ByID(3) },
    TelemetryClient: { IngestFrontend: (p: string) => wails.ByID(9, p) },
  };
  let enabled = true;
  const opts: BindingTracerOptions = {
    allow: ALLOW,
    transport,
    contexts,
    ids: new IdGenerator(seqRandom(7)),
    clock: time,
    enabled: () => enabled,
    exclude: ['TelemetryClient'],
    ...over,
  };
  const wrapped = wrapBindings(api, rec, opts);
  return {
    time,
    rec,
    host,
    wails,
    transport,
    misses,
    contexts,
    api,
    wrapped,
    uninstall,
    setEnabled: (v: boolean) => (enabled = v),
  };
}

test('op names come from the allow-list; anything else is other/other', () => {
  assert.deepEqual(opFor(ALLOW, 'ResourceClient', 'Get'), { domain: 'resource', name: 'get' });
  assert.deepEqual(opFor(ALLOW, 'ResourceClient', 'Delete'), { domain: 'other', name: 'other' });
  assert.deepEqual(opFor(ALLOW, 'constructor', 'prototype'), { domain: 'other', name: 'other' });
});

test('wraps functions, passes values through, skips excluded services, never mutates the input', () => {
  const { api, wrapped } = setup();
  assert.notEqual(wrapped.ResourceClient.Get, api.ResourceClient.Get);
  assert.equal(wrapped.ResourceClient.Version, '2');
  assert.equal(wrapped.TelemetryClient, api.TelemetryClient, 'the ingest binding is not traced');
  assert.ok(Object.isFrozen(wrapped) && Object.isFrozen(wrapped.ResourceClient));
  assert.equal(typeof api.ResourceClient.Get, 'function');
});

test('success: duration histogram, span, and traceparent/op headers on the one runtime request', async () => {
  const s = setup();
  const p = s.wrapped.ResourceClient.Get('widget-a') as Promise<unknown> & { settle(): void };
  assert.equal(s.wails.requests.length, 1);
  const req = s.wails.requests[0];
  assert.equal(req.headers['x-wails-client-id'], 'c1', 'Wails headers preserved');
  assert.equal(req.headers[OP_HEADER], 'resource.get');
  const tp = parseTraceparent(req.headers[TRACEPARENT_HEADER])!;
  assert.ok(tp);
  assert.deepEqual(req.body.args, ['widget-a'], 'arguments untouched');
  s.time.advance(12);
  p.settle();
  await p;
  await tick();
  const h = s.rec.hist.find((x) => x.name === METRIC.BINDING_DURATION)!;
  assert.equal(h.value, 12);
  assert.deepEqual(
    h.attrs,
    { [ATTR.OP_DOMAIN]: 'resource', [ATTR.OUTCOME]: 'success' },
    'op.name is never a metric attribute (contract v2)',
  );
  const span = s.rec.spans[0];
  assert.equal(span.attrs[ATTR.OP_NAME], 'get', 'op.name rides the span');
  assert.equal(span.name, SPAN.BINDING);
  assert.equal(span.traceId, tp.traceId);
  assert.equal(span.spanId, tp.spanId, 'Go parents its span on the JS binding span');
  assert.equal(span.attrs[ATTR.PROPAGATION], 'request-scope.root');
  assert.deepEqual(s.transport.stats(), { hits: 1, misses: 0 });
});

test('end to end: interaction → JS binding span → Go server span share one trace', async () => {
  const s = setup();
  const interaction = { traceId: 'ab'.repeat(16), spanId: 'cd'.repeat(8), sampled: true };
  s.contexts.setAmbient(interaction, 1000);
  const p = s.wrapped.ResourceClient.Get('x') as Promise<unknown> & { settle(): void };
  // The Go middleware (go/binding_trace_middleware.go.txt) does exactly this with the request.
  const goParent = parseTraceparent(s.wails.requests[0].headers[TRACEPARENT_HEADER])!;
  p.settle();
  await p;
  await tick();
  const js = s.rec.spans[0];
  assert.equal(js.traceId, interaction.traceId);
  assert.equal(js.parentSpanId, interaction.spanId);
  assert.equal(js.attrs[ATTR.PROPAGATION], 'request-scope.ambient');
  assert.equal(goParent.traceId, interaction.traceId);
  assert.equal(goParent.spanId, js.spanId);
});

test('returns the original cancellable promise; cancel is outcome=canceled, not an error span', async () => {
  const s = setup({ sample: () => false });
  const p = s.wrapped.ResourceClient.Get('x') as Promise<unknown> & { cancel(): void };
  assert.equal(typeof p.cancel, 'function');
  p.cancel();
  await assert.rejects(p, { name: 'CancelError' });
  await tick();
  assert.equal(s.rec.hist[0].attrs[ATTR.OUTCOME], 'canceled');
  assert.equal(s.rec.hist[0].attrs[ATTR.ERROR_TYPE], 'canceled');
  assert.equal(s.rec.spans.length, 0, 'an unsampled cancel is not kept');
});

test('error classification from app error codes, sync throws are recorded and rethrown', async () => {
  const s = setup({
    sample: () => false,
    handlers: {
      1: () => {
        throw new Error('{"code":"NOT_FOUND","title":"Not found"}');
      },
      2: () => {
        throw Object.assign(new Error('slow'), { code: 'TIMEOUT' });
      },
      3: () => {
        throw new Error('boom');
      },
    },
  });
  for (const fn of [
    s.wrapped.ResourceClient.Get,
    s.wrapped.ResourceClient.List,
    s.wrapped.Mystery.Thing,
  ]) {
    const p = (fn as (x?: string) => Promise<unknown> & { settle(): void })('x');
    p.settle();
    await assert.rejects(p);
  }

  await tick();
  assert.deepEqual(
    s.rec.hist.map((h) => [
      h.attrs[ATTR.OP_DOMAIN],
      h.attrs[ATTR.OUTCOME],
      h.attrs[ATTR.ERROR_TYPE],
    ]),
    [
      ['resource', 'error', 'not_found'],
      ['resource', 'timeout', 'timeout'],
      ['other', 'error', 'unknown'],
    ],
  );
  assert.deepEqual(
    s.rec.spans.map((x) => x.attrs[ATTR.OP_NAME]),
    ['get', 'list', 'other'],
  );
  assert.equal(s.rec.spans.length, 3, 'errors keep a span even when unsampled');
  assert.ok(
    s.rec.spans.every((x) => x.status === 'error' && x.attrs[ATTR.SAMPLING_REASON] === 'error'),
  );

  const thrower = wrapBindings(
    {
      S: {
        F: () => {
          throw new TypeError('sync');
        },
      },
    },
    s.rec,
    {
      allow: {},
      transport: s.transport,
      contexts: s.contexts,
      ids: new IdGenerator(),
      clock: s.time,
      enabled: () => true,
    },
  );
  assert.throws(() => thrower.S.F(), TypeError);
  assert.equal(s.rec.hist.at(-1)!.attrs[ATTR.OUTCOME], 'error');
});

test('a cancelled or declined problem with no code is canceled, not an error span', async () => {
  // apperror.Cancelled() sets only the problem type; Error() is its JSON, which Wails rejects with as the message.
  const cancelled =
    '{"type":"omniview:cancelled","title":"Cancelled","status":499,"detail":"The operation was cancelled by the user."}';
  assert.deepEqual(classifyBindingError(new Error(cancelled)), {
    outcome: 'canceled',
    errorType: 'canceled',
  });
  assert.deepEqual(classifyBindingError({ type: 'omniview:action/declined' }), {
    outcome: 'canceled',
    errorType: 'canceled',
  });
  assert.deepEqual(classifyBindingError({ cause: { type: 'omniview:cancelled' } }), {
    outcome: 'canceled',
    errorType: 'canceled',
  });
  assert.deepEqual(classifyBindingError(new Error('{"type":"omniview:internal","title":"x"}')), {
    outcome: 'error',
    errorType: 'unknown',
  });
  assert.equal(
    classifyBindingError(new Error('{"type":"omniview:cancelled","code":"FORBIDDEN"}')).errorType,
    'forbidden',
    'a code still decides first',
  );

  const s = setup({
    sample: () => false,
    handlers: {
      1: () => {
        throw new Error(cancelled);
      },
    },
  });
  const p = (s.wrapped.ResourceClient.Get as (x: string) => Promise<unknown> & { settle(): void })(
    'x',
  );
  p.settle();
  await assert.rejects(p);
  await tick();
  assert.deepEqual(
    s.rec.hist.map((h) => [h.attrs[ATTR.OUTCOME], h.attrs[ATTR.ERROR_TYPE]]),
    [['canceled', 'canceled']],
  );
  assert.equal(s.rec.spans.length, 0, 'an unsampled cancel keeps no error span');
});

test('unsampled calls keep a span only when slow', async () => {
  const s = setup({ sample: () => false, slowMs: 100 });
  const fast = s.wrapped.ResourceClient.Get('a') as Promise<unknown> & { settle(): void };
  s.time.advance(5);
  fast.settle();
  await fast;
  await tick(); // the duration is read when the promise settles, as in the page
  const slow = s.wrapped.ResourceClient.Get('b') as Promise<unknown> & { settle(): void };
  s.time.advance(150);
  slow.settle();
  await slow;
  await tick();
  assert.equal(s.rec.hist.length, 2, 'metrics are never sampled');
  assert.equal(s.rec.spans.length, 1);
  assert.equal(s.rec.spans[0].attrs[ATTR.SAMPLING_REASON], 'slow');
  // Only the call whose span is kept can be an exemplar: the fast, unsampled one names no trace.
  assert.equal(s.rec.hist[0].exemplar, undefined);
  assert.deepEqual(s.rec.hist[1].exemplar, {
    traceId: s.rec.spans[0].traceId,
    spanId: s.rec.spans[0].spanId,
  });
  assert.ok(
    s.wails.requests.every((r) => r.headers[TRACEPARENT_HEADER].endsWith('-00')),
    'unsampled flag reaches Go',
  );
});

test('level off: straight call, no recording, no headers', async () => {
  const s = setup();
  s.setEnabled(false);
  const p = s.wrapped.ResourceClient.Get('a') as Promise<unknown> & { settle(): void };
  p.settle();
  await p;
  await tick();
  assert.equal(s.rec.hist.length + s.rec.spans.length, 0);
  assert.equal(s.wails.requests[0].headers[TRACEPARENT_HEADER], undefined);
  assert.deepEqual(s.transport.stats(), { hits: 0, misses: 0 });
});

test('request-scope: a fetch that is not synchronous is a counted miss, never a wrong parent', async () => {
  const s = setup({ asyncFetch: true });
  const p = s.wrapped.ResourceClient.Get('a') as Promise<unknown> & { settle(): void };
  const q = s.wrapped.ResourceClient.List() as Promise<unknown> & { settle(): void };
  await tick();
  assert.equal(s.wails.requests.length, 2);
  assert.ok(s.wails.requests.every((r) => r.headers[TRACEPARENT_HEADER] === undefined));
  assert.deepEqual(s.misses, ['Get', 'List']);
  assert.deepEqual(s.transport.stats(), { hits: 0, misses: 2 });
  p.settle();
  q.settle();
  await Promise.all([p, q]);
});

test('request-scope: a throwing miss observer replaces neither the result nor the exception, and the miss is counted', () => {
  const t = createRequestScopeTransport(() => {
    throw new Error('observer');
  });
  const call = {
    service: 'S',
    method: 'M',
    op: { domain: 'resource' as const, name: 'get' },
    traceparent: '00-' + 'a'.repeat(32) + '-' + 'b'.repeat(16) + '-01',
  };
  assert.equal(
    t.invoke(call, () => 42, []),
    42,
  );
  assert.throws(
    () =>
      t.invoke(call, () => {
        throw new RangeError('binding');
      }, []),
    RangeError,
  );
  assert.equal(t.stats().misses, 2);
});

test('request-scope: ignores non-runtime fetches, merges Headers/array forms, uninstalls cleanly', () => {
  const t = createRequestScopeTransport();
  const seen: unknown[] = [];
  const host: FetchHost = { fetch: (_u, init) => seen.push(init?.headers) };
  const off = t.installFetchInterceptor(host);
  const call = {
    service: 'S',
    method: 'M',
    op: { domain: 'resource' as const, name: 'get' },
    traceparent: '00-' + 'a'.repeat(32) + '-' + 'b'.repeat(16) + '-01',
  };
  t.invoke(call, () => {
    host.fetch('https://example.invalid/data', { headers: { a: '1' } });
    host.fetch('/wails/runtime', { headers: new Headers({ 'x-wails-client-id': 'c' }) });
    host.fetch('/wails/runtime', { headers: [['k', 'v']] });
  }, []);
  assert.deepEqual(seen[0], { a: '1' }, 'other origins untouched');
  assert.equal((seen[1] as Record<string, string>)[TRACEPARENT_HEADER], call.traceparent);
  assert.equal((seen[1] as Record<string, string>)['x-wails-client-id'], 'c');
  assert.deepEqual(
    seen[2],
    [['k', 'v']],
    'only the first runtime request of the call carries the context',
  );
  off();
  host.fetch('/wails/runtime', {});
  assert.equal(seen.length, 4);
});

test('request-scope: a chunked runtime request is a miss, and its chunks carry no context', () => {
  const misses: string[] = [];
  const t = createRequestScopeTransport((c) => misses.push(c.method));
  const seen: unknown[] = [];
  const host: FetchHost = { fetch: (_u, init) => seen.push(init?.headers) };
  t.installFetchInterceptor(host);
  const call = {
    service: 'S',
    method: 'Big',
    op: { domain: 'resource' as const, name: 'get' },
    traceparent: '00-' + 'a'.repeat(32) + '-' + 'b'.repeat(16) + '-01',
  };
  // Wails 3.1 sends the first chunk synchronously; the rest, and the dispatching last chunk, after awaits.
  const chunk = (i: number) => ({
    'x-wails-client-id': 'c',
    'x-wails-chunk-id': 'n1',
    'x-wails-chunk-index': String(i),
    'x-wails-chunk-total': '2',
  });
  t.invoke(call, () => {
    host.fetch('/wails/runtime', { headers: chunk(0) });
  }, []);
  host.fetch('/wails/runtime', { headers: chunk(1) });
  assert.deepEqual(seen, [chunk(0), chunk(1)], 'no chunk carries the context');
  assert.deepEqual(t.stats(), { hits: 0, misses: 1 });
  assert.deepEqual(misses, ['Big']);
  t.invoke(
    { ...call, method: 'Small' },
    () => {
      host.fetch('/wails/runtime', { headers: { 'x-wails-client-id': 'c' } });
    },
    [],
  );
  assert.equal(
    (seen[2] as Record<string, string>)[TRACEPARENT_HEADER],
    call.traceparent,
    'an unchunked call is unchanged',
  );
  assert.deepEqual(t.stats(), { hits: 1, misses: 1 });
});

test('(a) trailing-arg: only carrier-capable methods get the extra argument', async () => {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const calls: unknown[][] = [];
  // Go's BoundMethod.Call rejects an argument count mismatch; model that.
  const goArity: Record<string, number> = { Get: 1, List: 1 /* (carrier) */ };
  const mk =
    (name: string) =>
    (...args: unknown[]) => {
      calls.push(args);
      return args.length === goArity[name]
        ? Promise.resolve('ok')
        : Promise.reject(new Error('expected ' + goArity[name] + ' args'));
    };

  const w = wrapBindings({ ResourceClient: { Get: mk('Get'), List: mk('List') } }, rec, {
    allow: ALLOW,
    transport: createTrailingArgTransport(),
    contexts: new ContextManager(() => time.now()),
    ids: new IdGenerator(),
    clock: time,
    enabled: () => true,
  });
  await w.ResourceClient.Get('widget');
  await w.ResourceClient.List();
  assert.deepEqual(calls[0], ['widget']);
  assert.ok(parseTraceparent((calls[1][0] as { traceparent: string }).traceparent));
});

test("(b) set-next: two IPCs per call, and concurrent calls read each other's context", async () => {
  // Fake Go: one per-window "next" slot; Wails runs every request on its own goroutine, so a valid schedule is
  // "both SetNext requests first, then both calls".
  const ipc: Array<{
    kind: 'set' | 'call';
    tp?: string;
    resolve?: (tp: string | undefined) => void;
  }> = [];
  let slot: string | undefined;
  const setNext = (tp: string) => {
    ipc.push({ kind: 'set', tp });
    return Promise.resolve();
  };

  const goCall = () =>
    new Promise<string | undefined>((resolve) => ipc.push({ kind: 'call', resolve }));
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const w = wrapBindings({ ResourceClient: { Get: goCall } }, rec, {
    allow: ALLOW,
    transport: createSetNextTransport(setNext),
    contexts: new ContextManager(() => time.now()),
    ids: new IdGenerator(seqRandom(3)),
    clock: time,
    enabled: () => true,
  });
  const a = w.ResourceClient.Get();
  const b = w.ResourceClient.Get();
  assert.equal(ipc.length, 4, 'two round trips per binding call');
  const sets = ipc.filter((m) => m.kind === 'set');
  for (const m of sets) {
    slot = m.tp;
  } // goroutines for both SetNext run first

  for (const m of ipc.filter((x) => x.kind === 'call')) {
    m.resolve!(slot);
  }

  const [seenA, seenB] = await Promise.all([a, b]);
  assert.equal(seenA, sets[1].tp, "call A ran under call B's context: mis-parented");
  assert.equal(seenB, sets[1].tp);
});

test('classifier tolerates hostile errors', () => {
  const hostile = new Proxy(
    {},
    {
      get() {
        throw new Error('trap');
      },
    },
  );
  assert.deepEqual(classifyBindingError(hostile), { outcome: 'error', errorType: 'unknown' });
  assert.deepEqual(classifyBindingError(null), { outcome: 'error', errorType: 'unknown' });
  assert.equal(classifyBindingError({ name: 'AbortError' }).outcome, 'canceled');
  assert.equal(classifyBindingError({ cause: { code: 'FORBIDDEN' } }).errorType, 'forbidden');
});

test('transport interface: a custom transport sees op and traceparent', () => {
  const seen: string[] = [];
  const custom: TraceTransport = {
    name: 'none',
    invoke: (c, fn, args) => (
      seen.push(`${c.op.domain}.${c.op.name} ${c.traceparent.length}`),
      fn(...args)
    ),
  };
  const time = new FakeTime();
  const w = wrapBindings({ ResourceClient: { Get: () => 1 } }, new RecordingRecorder(), {
    allow: ALLOW,
    transport: custom,
    contexts: new ContextManager(() => time.now()),
    ids: new IdGenerator(),
    clock: time,
    enabled: () => true,
  });
  assert.equal(w.ResourceClient.Get(), 1, 'non-promise results pass through');
  assert.deepEqual(seen, ['resource.get 55']);
});

test('wrapCallByID: one choke point traces every generated binding by method id', async () => {
  const s = setup();
  const { wrapCallByID } = await import('../bindingTracer');
  const names = { 1: 'ResourceClient.Get', 9: 'TelemetryClient.IngestFrontend' }; // id 3 is not in the table
  const traced = wrapCallByID(s.wails.ByID, names, s.rec, {
    allow: ALLOW,
    transport: s.transport,
    contexts: s.contexts,
    ids: new IdGenerator(seqRandom(9)),
    clock: s.time,
    enabled: () => true,
    exclude: ['TelemetryClient'],
  });
  const a = traced(1, 'widget') as Promise<unknown> & { settle(): void };
  const b = traced(9, '{}') as Promise<unknown> & { settle(): void };
  const c = traced(3) as Promise<unknown> & { settle(): void };
  assert.equal(s.wails.requests[0].headers[OP_HEADER], 'resource.get');
  assert.equal(
    s.wails.requests[1].headers[TRACEPARENT_HEADER],
    undefined,
    'excluded service is not traced',
  );
  assert.equal(
    s.wails.requests[2].headers[OP_HEADER],
    'other.other',
    'unknown id still traced, as other',
  );
  a.settle();
  c.settle();
  await Promise.all([a, c]);
  await tick();
  assert.deepEqual(
    s.rec.hist.map((h) => h.attrs[ATTR.OP_DOMAIN]),
    ['resource', 'other'],
  );
  assert.deepEqual(
    s.rec.spans.map((x) => x.attrs[ATTR.OP_NAME]),
    ['get', 'other'],
  );
  assert.deepEqual(s.wails.requests[0].body.args, ['widget']);
});
