import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  fnv1a64,
  parseComponentNames,
  parseStackFunctions,
  scrubMessage,
  stackFingerprint,
} from '../scrub';
import {
  boundaryReporter,
  BUILTIN_ERROR_TYPES,
  createErrorReporter,
  errorTypeOf,
  installGlobalErrorHandlers,
} from '../errorCapture';
import { ContextManager } from '../traceContext';
import { ATTR, EVENT, LOCAL, METRIC, UI_ERROR_TYPES } from '../registry';
import { FakeEnv, FakeTime, RecordingRecorder } from './fakes';

// ---------------------------------------------------------------- scrubber

const CASES: Array<[string, string]> = [
  ['open /Users/jane/.acme/config: permission denied', 'open <path>: permission denied'],
  ['read C:\\Users\\jane\\AppData\\Roaming\\omniview\\x.json failed', 'read <path> failed'],
  ['stat /home/jane.doe/projects/prod-cluster/values.yaml', 'stat <path>'],
  [
    'GET https://api.prod.acme.com/apis/apps/v1/projects/payments/deployments?watch=1 failed',
    'GET <url> failed',
  ],
  ['contact jane.doe@acme.com for access', 'contact <email> for access'],
  ['widgets "payments-api-7d9f8" not found', 'widgets "<str>" not found'],
  ['Authorization: Bearer abc.def.ghi', 'Authorization: <redacted> <token>'],
  ['token=s3cr3t-value and password: hunter2', 'token=<redacted> and password: <redacted>'],
  ['dial tcp 10.12.0.7:6443: i/o timeout', 'dial tcp <ip>: i/o timeout'],
  ['no such host payments.prod.svc.cluster.local', 'no such host <host>'],
  ['uid 3f2504e0-4f89-11d3-9a0c-0305e82c3301 gone', 'uid <uuid> gone'],
  ['key AKIAIOSFODNN7EXAMPLE leaked', 'key <token> leaked'],
  ['hash 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08', 'hash <token>'],
  [
    "Cannot read properties of undefined (reading 'map')",
    "Cannot read properties of undefined (reading '<str>')",
  ],
  ['this.props is undefined', 'this.props is undefined'],
  ['Maximum call stack size exceeded', 'Maximum call stack size exceeded'],
];

test('scrubber replaces identifiers with placeholders and leaves error shapes alone', () => {
  for (const [input, want] of CASES) {
    assert.equal(scrubMessage(input), want, input);
  }
});

test('scrubber redacts a whole quoted value that holds escaped quotes, also when its closing quote was cut off', () => {
  assert.equal(
    scrubMessage('widgets "a \\"private label\\" b" not found'),
    'widgets "<str>" not found',
  );
  assert.equal(scrubMessage("get 'a \\'private label\\' b' failed"), "get '<str>' failed");
  assert.equal(scrubMessage('{"detail":"widget \\"secret\\" missing"}'), '{"<str>":"<str>"}');
  assert.equal(
    scrubMessage('widgets "demo label" not found'),
    'widgets "<str>" not found',
    'an ordinary value as before',
  );
  assert.equal(
    scrubMessage('foo \\"bar\\" baz "x"'),
    'foo \\"<str>" baz "<str>"',
    'escaped quotes outside a value still pair',
  );
  const cut = scrubMessage(`widgets "a \\"private ${'customer '.repeat(100)}`);
  assert.ok(!cut.includes('private') && !cut.includes('customer'), cut);
  assert.equal(cut, 'widgets "<str>');
});

test('scrubber redacts long quoted values, and one whose closing quote the input bound cut off', () => {
  const long = 'private customer '.repeat(16);
  assert.equal(scrubMessage(`widgets "${long}" not found`), 'widgets "<str>" not found');
  assert.equal(scrubMessage(`widgets '${long}' not found`), "widgets '<str>' not found");
  const cut = scrubMessage(`widgets "${'private customer '.repeat(100)}" not found`);
  assert.ok(!cut.includes('private'), cut);
  assert.equal(cut, 'widgets "<str>');
  const cutSingle = scrubMessage(
    `get 'a' then 'b' then '${'private customer '.repeat(100)}' failed`,
  );
  assert.equal(cutSingle, "get '<str>' then '<str>' then '<str>");
});

test('scrubber bounds length, strips control and bidi characters, tolerates non-strings', () => {
  const long = 'x '.repeat(500);
  const out = scrubMessage(long);
  assert.ok(out.length <= 200 && out.endsWith('…'));
  assert.equal(scrubMessage('a\u0000b\u202ec\nd'), 'a b c d');
  assert.equal(scrubMessage(undefined), '');
  assert.equal(scrubMessage({ toString: () => 'boom' }), '');
});

test('secrets embedded in random positions never survive', () => {
  const secrets = [
    '/Users/alice/secret.txt',
    'alice@example.org',
    'https://10.0.0.1/x',
    'eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJlcw',
    '"prod-db-0"',
  ];
  for (let i = 0; i < 200; i++) {
    const s = secrets[i % secrets.length];
    const msg = `failure ${i} at step ${s} while ${i % 3 ? 'syncing' : 'listing'}`;
    const out = scrubMessage(msg);
    for (const fragment of ['alice', 'prod-db-0', '10.0.0.1', 'eyJ']) {
      assert.ok(!out.includes(fragment), `${out} leaks ${fragment}`);
    }
  }
});

// ---------------------------------------------------------------- stacks

const V8 = `TypeError: Cannot read properties of undefined (reading 'items')
    at WidgetTable (http://wails.localhost/assets/index-abc.js:10:5)
    at async loadWidgets (omniview-plugin://acme/assets/widgets-9f.js:3:1)
    at Object.renderWithHooks [as render] (http://wails.localhost/assets/react-dom.js:5:9)
    at http://wails.localhost/assets/index-abc.js:99:1`;
const JSC = `WidgetTable@wails://localhost/assets/index-abc.js:10:5
loadWidgets@omniview-plugin://acme/assets/widgets-9f.js:3:1
@wails://localhost/assets/index-abc.js:99:1
renderWithHooks@wails://localhost/assets/react-dom.js:5:9`;

test('stack parsing keeps function names only (V8 and JavaScriptCore)', () => {
  assert.deepEqual(parseStackFunctions(V8), [
    'WidgetTable',
    'loadWidgets',
    'renderWithHooks',
    '<anonymous>',
  ]);
  assert.deepEqual(parseStackFunctions(JSC), [
    'WidgetTable',
    'loadWidgets',
    '<anonymous>',
    'renderWithHooks',
  ]);
  for (const fn of [...parseStackFunctions(V8), ...parseStackFunctions(JSC)]) {
    assert.doesNotMatch(fn, /[/:]/);
  }

  assert.deepEqual(
    parseComponentNames(
      '\n    at WidgetTable (http://x/a.js:1:1)\n    in Suspense\n    at Placement (x)',
    ),
    ['WidgetTable', 'Suspense', 'Placement'],
  );
});

test('fnv1a64 matches the reference vectors (Go hash/fnv New64a)', () => {
  assert.equal(fnv1a64(''), 'cbf29ce484222325');
  assert.equal(fnv1a64('a'), 'af63dc4c8601ec8c');
  assert.equal(fnv1a64('foobar'), '85944171f73967e8');
});

test('fingerprint: same bug across engines and builds, different bug differs', () => {
  const a = stackFingerprint('TypeError', parseStackFunctions(V8).slice(0, 2));
  const b = stackFingerprint('TypeError', parseStackFunctions(JSC).slice(0, 2));
  assert.equal(a, b);
  assert.notEqual(a, stackFingerprint('RangeError', ['WidgetTable', 'loadWidgets']));
  assert.match(a, /^[0-9a-f]{16}$/);
});

// ---------------------------------------------------------------- reporter

function setup(extra: Partial<Parameters<typeof createErrorReporter>[0]> = {}) {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  const reports: unknown[] = [];
  const reporter = createErrorReporter({
    recorder: rec,
    clock: time,
    getSurface: () => 'logs',
    contexts,
    resolvePlugin: (u) => (u.startsWith('omniview-plugin://acme/') ? 'acme' : undefined),
    onReport: (r) => reports.push(r),
    ...extra,
  });
  const off = installGlobalErrorHandlers(env, reporter);
  return { time, env, rec, contexts, reporter, reports, off };
}

test('window error: upstream fields are classified and scrubbed; raw text only in local fields; plugin from stack', () => {
  const { env, rec } = setup();
  const err = new TypeError('cannot list widgets "payments-7d9" in /Users/jane/.acme/config');
  err.stack = V8;
  env.emit('window', 'error', { error: err, target: 'w', currentTarget: 'w' });
  const ev = rec.events[0];
  assert.equal(ev.name, EVENT.UI_ERROR);
  assert.equal(ev.attrs[ATTR.UI_ERROR_TYPE], 'type_error');
  assert.equal(ev.attrs[ATTR.ERROR_TYPE], undefined, 'error.type stays the host classes');
  assert.equal(ev.attrs[ATTR.ERROR_SOURCE], 'window');
  assert.equal(ev.attrs[ATTR.ATTRIBUTED_PLUGIN], 'acme');
  assert.equal(
    ev.attrs[ATTR.PLUGIN_ID],
    undefined,
    "omniview.plugin.id is for a plugin's own records",
  );
  assert.equal(ev.attrs[ATTR.ERROR_MESSAGE], 'cannot list widgets "<str>" in <path>');
  assert.match(String(ev.attrs[ATTR.ERROR_FINGERPRINT]), /^[0-9a-f]{16}$/);
  const upstream = JSON.stringify(ev.attrs);
  for (const leak of ['jane', 'payments', 'wails.localhost', 'assets', ':10:5']) {
    assert.ok(!upstream.includes(leak), `upstream leaks ${leak}`);
  }

  assert.ok(ev.local![LOCAL.ERROR_RAW_MESSAGE].includes('/Users/jane'), 'raw message kept locally');
  assert.ok(ev.local![LOCAL.ERROR_RAW_STACK].includes('index-abc.js'));
  assert.equal(rec.countOf(METRIC.UI_ERROR_COUNT), 1);
});

test('rejections, non-errors, resource loads, chunk loads and unhandled app errors are typed', () => {
  const { env, rec } = setup();
  env.emit('window', 'unhandledrejection', { reason: 'just a string' });
  env.emit('window', 'unhandledrejection', {
    reason: new TypeError('Failed to fetch dynamically imported module: x'),
  });
  env.emit('window', 'unhandledrejection', {
    reason: Object.assign(new Error('{"code":"NOT_FOUND"}'), { name: 'RuntimeError' }),
  });
  env.emit('window', 'error', { target: { tagName: 'IMG' }, currentTarget: 'w' });
  assert.deepEqual(
    rec.events.map((e) => [e.attrs[ATTR.ERROR_SOURCE], e.attrs[ATTR.UI_ERROR_TYPE]]),
    [
      ['rejection', 'non_error'],
      ['rejection', 'chunk_load_error'],
      ['rejection', 'not_found'],
      ['resource', 'error'],
    ],
  );
  class MyPluginError extends Error {}
  assert.equal(
    errorTypeOf(new MyPluginError('x')),
    'custom',
    'custom class names do not become attribute values',
  );
  class MyAbortError extends Error {
    override name = 'AbortError';
  }
  assert.equal(
    errorTypeOf(new MyAbortError('x')),
    'custom',
    'a subclass that borrows a listed name stays custom',
  );
});

test('native DOMExceptions are typed by their name', () => {
  assert.equal(errorTypeOf(new DOMException('aborted', 'AbortError')), 'abort_error');
  assert.equal(errorTypeOf(new DOMException('full', 'QuotaExceededError')), 'quota_exceeded_error');
  assert.equal(errorTypeOf(new DOMException('no', 'SecurityError')), 'security_error');
  assert.equal(errorTypeOf({ name: 'AbortError', message: 'plain object' }), 'abort_error');
});

test('dedupe within 1 s counts but does not re-emit; a per-minute cap drops the rest', () => {
  const { time, reporter, rec } = setup({ maxPerMinute: 3 });
  const e = new Error('same');
  e.stack = V8;
  reporter.report(e, 'window');
  reporter.report(e, 'window');
  time.advance(1500);
  reporter.report(e, 'window');
  assert.equal(rec.events.length, 2);
  assert.equal(rec.countOf(METRIC.UI_ERROR_COUNT), 3, 'every occurrence counted');
  for (let i = 0; i < 5; i++) {
    const x = new Error('x' + i);
    x.stack = `f${i}@a:1:1`;
    reporter.report(x, 'window');
  }

  assert.equal(rec.events.length, 3);
  assert.equal(reporter.stats().rateLimited, 4);
  assert.equal(rec.countOf(METRIC.TELEMETRY_DROPPED), 4);
  time.advance(60_000);
  const y = new Error('later');
  y.stack = 'g@a:1:1';
  assert.ok(reporter.report(y, 'window'), 'the window resets');
});

test('dedupe is per plugin and source: the same fingerprint from another plugin or source still reports', () => {
  const { reporter, rec } = setup();
  const shared = (): Error => {
    const e = new Error('shared component failed');
    e.stack = 'Error\n    at SharedTable (http://wails.localhost/assets/index.js:1:1)';
    return e;
  };

  reporter.report(shared(), 'placement', { pluginId: 'acme' });
  reporter.report(shared(), 'placement', { pluginId: 'globex' });
  reporter.report(shared(), 'boundary', { pluginId: 'acme' });
  reporter.report(shared(), 'placement', { pluginId: 'acme' }); // a repeat of the first: deduped
  assert.deepEqual(
    rec.events.map((e) => [e.attrs[ATTR.ATTRIBUTED_PLUGIN], e.attrs[ATTR.ERROR_SOURCE]]),
    [
      ['acme', 'placement'],
      ['globex', 'placement'],
      ['acme', 'boundary'],
    ],
  );
  assert.equal(
    new Set(rec.events.map((e) => e.attrs[ATTR.ERROR_FINGERPRINT])).size,
    1,
    'one fingerprint still groups the bug',
  );
  assert.equal(reporter.stats().deduped, 1);
  assert.equal(rec.countOf(METRIC.UI_ERROR_COUNT), 4);
});

test('a report the rate limit dropped does not dedupe its repeat once the window resets', () => {
  const { time, reporter, rec } = setup({ maxPerMinute: 1 });
  const first = new Error('first');
  first.stack = 'f@a:1:1';
  reporter.report(first, 'window');
  time.advance(59_500);
  const e = new Error('dropped');
  e.stack = 'g@a:1:1';
  assert.equal(reporter.report(e, 'window'), undefined, 'over the cap: dropped');
  time.advance(300);
  assert.equal(reporter.report(e, 'window'), undefined, 'still over the cap');
  time.advance(300); // the window resets, under a second after the first drop
  assert.ok(
    reporter.report(e, 'window'),
    'reported with the new allowance, not deduped against a dropped report',
  );
  assert.deepEqual(
    rec.events.map((x) => x.attrs[ATTR.ERROR_MESSAGE]),
    ['first', 'dropped'],
  );
  assert.equal(reporter.stats().deduped, 0);
  assert.equal(reporter.stats().rateLimited, 2);
});

test('boundary reporter: host-supplied plugin id, component names as fingerprint input, trace context attached', () => {
  const { reporter, rec, contexts } = setup();
  const ctx = { traceId: 'f'.repeat(32), spanId: 'e'.repeat(16), sampled: true };
  contexts.setAmbient(ctx, 1000);
  const onError = boundaryReporter(reporter, { pluginId: 'acme' });
  const thrown = { name: 'Error', message: 'render failed' }; // no stack (some engines, thrown objects)
  onError(thrown, { componentStack: '\n    at AppList (x)\n    at Placement (y)' });
  const ev = rec.events[0];
  assert.equal(ev.attrs[ATTR.ATTRIBUTED_PLUGIN], 'acme');
  assert.equal(ev.attrs[ATTR.ERROR_SOURCE], 'boundary');
  assert.equal(
    ev.attrs[ATTR.ERROR_FINGERPRINT],
    stackFingerprint('error', ['AppList', 'Placement']),
  );
  assert.deepEqual(ev.ctx, { traceId: ctx.traceId, spanId: ctx.spanId });
  assert.ok(ev.local![LOCAL.ERROR_COMPONENT_STACK].includes('AppList'));
});

test('boundary reporter: the boundary names its source; a plugin id the host would refuse is dropped, the error kept', () => {
  const { reporter, rec } = setup();
  // Thrown objects with no stack: the component stacks set the fingerprints apart, so none is deduped.
  boundaryReporter(reporter, { source: 'root_boundary' })(
    { name: 'Error', message: 'root' },
    { componentStack: '\n    at Shell (x)' },
  );
  boundaryReporter(reporter, { source: 'placement', pluginId: 'acme' })(
    { name: 'Error', message: 'placement' },
    { componentStack: '\n    at Widgets (x)' },
  );
  boundaryReporter(reporter, { source: 'placement', pluginId: 'Not A Plugin/../x' })(
    { name: 'Error', message: 'odd' },
    { componentStack: '\n    at Odd (x)' },
  );
  assert.deepEqual(
    rec.events.map((e) => [e.attrs[ATTR.ERROR_SOURCE], e.attrs[ATTR.ATTRIBUTED_PLUGIN]]),
    [
      ['root_boundary', undefined],
      ['placement', 'acme'],
      ['placement', undefined],
    ],
  );
});

test('every built-in error name maps onto a declared omniview.ui.error.type value', () => {
  for (const [name, value] of Object.entries(BUILTIN_ERROR_TYPES)) {
    assert.ok((UI_ERROR_TYPES as readonly string[]).includes(value), `${name} → ${value}`);
  }

  for (const value of ['custom', 'non_error', 'unknown']) {
    assert.ok((UI_ERROR_TYPES as readonly string[]).includes(value), value);
  }
});

test('a throwing listener or a re-entrant report cannot loop', () => {
  let inner: unknown = 'unset';
  const holder: { r?: ReturnType<typeof createErrorReporter> } = {};
  const { reporter } = setup({
    onReport: () => {
      inner = holder.r!.report(new Error('inner'), 'window');
      throw new Error('listener bug');
    },
  });
  holder.r = reporter;
  assert.ok(reporter.report(new Error('outer'), 'window'));
  assert.equal(inner, undefined, 're-entrant report ignored');
});

test('uninstall removes the handlers', () => {
  const { env, off } = setup();
  off();
  assert.equal(env.listenerCount(), 0);
});
