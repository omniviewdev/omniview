import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse, parseAllDocuments } from 'yaml';
import {
  APISERVICE,
  compareAvailability,
  compareFacts,
  FACT,
  GROUP,
  GROUP_VERSION,
  MANIFEST,
  REASON,
  recordRequests,
  refusedRequests,
  signalCall,
  SIGNAL_CLOSE,
  VERSION,
} from './unavailable.mjs';

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');

// What the host returns for the connection's facts (`ServiceWrapper.GetConnectionMetadata`: the envelope, then the SDK's snapshot) when the plugin has read a cluster with the one unavailable group.
const NAMED = { groups: [{ groupVersion: GROUP_VERSION, reason: REASON }], count: 1 };
const metadata = (entries, over = {}) => ({
  pluginID: 'kubernetes',
  supported: true,
  transportAvailable: true,
  snapshot: { connectionID: 'kind-ui-next-pods-54c660ecd1', active: true, entries },
  ...over,
});
const named = (value = NAMED, state = 'current') =>
  metadata({
    'kubernetes.server.version': { state: 'current', value: 'v1.35.0' },
    [FACT]: { state, value },
  });
const failure = (status, answered, asked = '') => ({
  status,
  method: 'POST',
  path: '/wails/runtime',
  asked,
  answered,
});
// What a call asks, as the host's Wails server receives it (`asked` is the first 400 characters of the body, which names the method): the page's own aborted list query, and a shell close.
const ENUMERATE =
  '{"object":0,"method":0,"args":{"call-id":"a1","methodName":"github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.Enumerate","args":["kubernetes"]}}';
const asking = (method, service = 'resource') =>
  `{"object":0,"method":0,"args":{"call-id":"a3","methodName":"github.com/omniviewdev/omniview/backend/pkg/plugin/${service}.ServiceWrapper.${method}","args":["kubernetes",{"route":{"connection":"kind-ui-next-pods-54c660ecd1"},"type":"k8s:batch/jobs"}]}}`;
const CLOSE_SHELL =
  '{"object":0,"method":0,"args":{"call-id":"a2","methodName":"github.com/omniviewdev/omniview/backend/pkg/plugin/exec.ServiceWrapper.CloseResourceShell","args":["id","lease"]}}';

// What the host answers a call it refuses with, as the real host wrote them (backend/pkg/apperror: the error as JSON in the `message` of a 422): the admission it refused before plugin #281 (what the demo drew as "Couldn't load Pods"),
// and a call the page itself cancelled.
const ADMISSION =
  '{"message":"{\\"type\\":\\"omniview:connection/failed\\",\\"title\\":\\"Source unavailable\\",\\"status\\":503,\\"detail\\":\\"Connection admission requires complete discovered support.\\",\\"code\\":\\"UNAVAILABLE\\"}"}';
const CANCELLED =
  '{"message":"{\\"type\\":\\"omniview:cancelled\\",\\"title\\":\\"Cancelled\\",\\"status\\":499,\\"detail\\":\\"The operation was cancelled.\\",\\"code\\":\\"CANCELLED\\"}"}';

test('a cluster whose APIService is Available=False because its Service has no endpoints is the cluster the check wants', () => {
  assert.deepEqual(compareAvailability('False/MissingEndpoints'), []);
  assert.deepEqual(compareAvailability('False/MissingEndpoints\n'), []);
});

test('negative control: a cluster that lacks the APIService, or has one that answers or fails for another reason, is reported and never taken for the unavailable group', () => {
  assert.deepEqual(compareAvailability(undefined), [`the cluster has no APIService ${APISERVICE}`]);
  for (const printed of [
    '',
    'True/Passed',
    'False/ServiceNotFound',
    'False/FailedDiscoveryCheck',
    'False',
    'Unknown/',
  ]) {
    assert.deepEqual(compareAvailability(printed), [
      `the APIService ${APISERVICE} is not Available=False because of missing endpoints (its Available condition prints ${JSON.stringify(printed)})`,
    ]);
  }
});

test('a page whose requests all answered made no refused request', () => {
  assert.deepEqual(refusedRequests([]), []);
});

test('negative control: the admission the host refused (what the page drew as "Connection admission requires complete discovered support.") is a refused request, with what was asked and what came back', () => {
  const asked =
    '{"args":{"methodID":3276991559,"args":["kubernetes","kind-ui-next-pods-54c660ecd1"]}}';
  assert.deepEqual(refusedRequests([failure(422, ADMISSION, asked)]), [
    `POST /wails/runtime -> 422: asked ${asked} | answered ${ADMISSION}`,
  ]);
});

const SIGNAL_WATCH = 238981985;
const SIGNAL_OPEN = 573237122;
const signal = (methodID, args) =>
  JSON.stringify({ object: 0, method: 0, args: { 'call-id': 'c1', methodID, args } });
const close = (id) => signal(SIGNAL_CLOSE, [id]);
// The request of a watch is long: the session stands after its subjects, past what a refused request is printed with.
const opening = (id, methodID = SIGNAL_WATCH) =>
  signal(methodID, [JSON.stringify({ subjects: ['x'.repeat(600)], session: id })]);
const notFound = (sentence) =>
  JSON.stringify({
    message: JSON.stringify({
      type: 'omniview:resource/not-found',
      status: 404,
      detail: sentence,
      code: 'NOT_FOUND',
    }),
  });
const GONE = notFound('The session was not found.');
const refusal = (asked, answered = GONE) => ({
  ...failure(422, answered, asked),
  call: signalCall(asked),
});

test('a call of a signal session is told by its method, its session and the signal it opens, and no other call is one', () => {
  assert.deepEqual(signalCall(close('a')), { method: 'Close', session: 'a' });
  assert.deepEqual(signalCall(opening('a')), { method: 'Watch', session: 'a' });
  assert.deepEqual(
    signalCall(signal(SIGNAL_OPEN, [JSON.stringify({ signal: 'logs', session: 'a' })])),
    { method: 'Open', session: 'a', signal: 'logs' },
  );
  assert.equal(signalCall(ENUMERATE), undefined);
  assert.equal(signalCall(signal(3276991559, ['a'])), undefined);
  assert.equal(signalCall(''), undefined);
  assert.equal(signalCall(signal(SIGNAL_WATCH, ['not JSON'])), undefined);
});

test("a session that a Close ended may have one Close and one Watch or Open answered that it was not found: the runtime's own race and no refusal", () => {
  const closed = new Set(['a']);
  for (const asked of [close('a'), opening('a'), opening('a', SIGNAL_OPEN)]) {
    assert.deepEqual(refusedRequests([refusal(asked)], closed), [], asked);
  }
  assert.deepEqual(refusedRequests([refusal(close('a')), refusal(opening('a'))], closed), []);
});

test('negative control: a session no Close ended, a second answer of a kind, another sentence, another answer and another call are each reported', () => {
  const closed = new Set(['a']);
  const count = (...failures) => refusedRequests(failures, closed).length;
  for (const asked of [close('b'), opening('b'), opening('b', SIGNAL_OPEN)]) {
    assert.equal(count(refusal(asked)), 1, asked);
  }
  assert.equal(refusedRequests([refusal(close('a'))]).length, 1);
  assert.equal(count(refusal(close('a')), refusal(close('a'))), 1);
  assert.equal(count(refusal(opening('a')), refusal(opening('a', SIGNAL_OPEN))), 1);
  assert.equal(count(refusal(opening('a'), notFound('The resource was not found.'))), 1);
  assert.equal(count(refusal(opening('a'), CANCELLED)), 1);
  assert.equal(count(refusal(close('a'), CANCELLED)), 1);
  assert.equal(count(refusal(signal(3276991559, ['a']))), 1);
});

// A page's network events as Playwright gives them, so that the recorder is held to them with no browser.
function fakePage() {
  const listeners = new Map();
  return {
    on: (event, listener) => listeners.set(event, listener),
    send(asked) {
      const request = { method: () => 'POST', postData: () => asked };
      listeners.get('request')?.(request);
      return {
        answer(status, body = '{}') {
          listeners.get('response')({
            status: () => status,
            url: () => 'http://127.0.0.1:24204/wails/runtime',
            request: () => request,
            text: () => Promise.resolve(body),
          });
        },
        fail: () => listeners.get('requestfailed')?.(request),
      };
    },
  };
}

// Whether `settled()` has answered by the time everything already on its way has run.
async function watched(requests) {
  const state = { done: false };
  const promise = requests.settled().then(() => {
    state.done = true;
  });
  const turn = () => new Promise((resolve) => setImmediate(resolve));
  await turn();
  return { state, promise, turn };
}

const verdict = (requests) => refusedRequests(requests.failures, requests.closed);

test('the recorder keeps each refused request with what was asked, what was answered and which session it was of, and counts as closed only a Close that the host took', async () => {
  const page = fakePage();
  // Close `a` is refused for good, so the wait ends by its backstop: everything has answered already.
  const requests = recordRequests(page, { graceMs: 1 });
  page.send(ENUMERATE).answer(200);
  page.send(ENUMERATE).answer(422, ADMISSION);
  page.send(close('a')).answer(422, CANCELLED);
  page.send(opening('b')).answer(422, GONE);
  page.send(close('b')).answer(200);
  await requests.settled();
  assert.deepEqual(
    requests.failures.map(({ status, path, answered, call }) => ({ status, path, answered, call })),
    [
      { status: 422, path: '/wails/runtime', answered: ADMISSION.slice(0, 400), call: undefined },
      {
        status: 422,
        path: '/wails/runtime',
        answered: CANCELLED.slice(0, 400),
        call: { method: 'Close', session: 'a' },
      },
      {
        status: 422,
        path: '/wails/runtime',
        answered: GONE,
        call: { method: 'Watch', session: 'b' },
      },
    ],
  );
  assert.equal(requests.failures[0].asked, ENUMERATE);
  assert.deepEqual([...requests.closed], ['b']);
  assert.equal(verdict(requests).length, 2);
});

test('the verdict waits for a Close that is on its way', async () => {
  const page = fakePage();
  const requests = recordRequests(page);
  page.send(close('a')).answer(422, GONE);
  const second = page.send(close('a'));
  const { state, promise } = await watched(requests);
  assert.equal(state.done, false, 'the second Close has no answer yet');
  second.answer(200);
  await promise;
  assert.deepEqual(verdict(requests), []);
});

test('the verdict waits for the Close that the runtime sends once the call that opens the session has answered', async () => {
  const page = fakePage();
  const requests = recordRequests(page);
  const watch = page.send(opening('a'));
  page.send(close('a')).answer(422, GONE);
  const { state, promise, turn } = await watched(requests);
  watch.answer(200);
  await turn();
  assert.equal(state.done, false, 'the Close that ends the session is not yet sent');
  page.send(close('a')).answer(200);
  await promise;
  assert.deepEqual(verdict(requests), []);
});

test('the verdict waits for the body of a refusal that arrives while it reads another', async () => {
  const page = fakePage();
  const requests = recordRequests(page);
  const first = Promise.withResolvers();
  const second = Promise.withResolvers();
  page.send(opening('a')).answer(422, first.promise);
  page.send(close('a')).answer(200);
  const { state, promise, turn } = await watched(requests);
  page.send(close('a')).answer(422, second.promise);
  first.resolve(GONE);
  await turn();
  assert.equal(state.done, false, 'the body of the second refusal is not yet read');
  second.resolve(GONE);
  await promise;
  assert.deepEqual(verdict(requests), []);
});

test('negative control: a Close on its way holds the verdict with nothing refused before it, and one the host then refuses is reported', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const page = fakePage();
  const requests = recordRequests(page);
  const closing = page.send(close('a'));
  const { state, promise } = await watched(requests);
  assert.equal(state.done, false, 'the Close has no answer yet');
  closing.answer(422, notFound('The call is not allowed.').replaceAll('not-found', 'forbidden'));
  t.mock.timers.tick(10_000);
  await promise;
  assert.equal(verdict(requests).length, 1);
});

test('negative control: a Close that fails, and a session no Close ends, do not hold the verdict for good and stay refused', async () => {
  const page = fakePage();
  const requests = recordRequests(page, { graceMs: 1 });
  page.send(close('a')).fail();
  page.send(close('b')).answer(422, GONE);
  await requests.settled();
  assert.equal(verdict(requests).length, 1);
});

test('negative control: a cancelled answer is a refused request whatever call it answers, and so is any other 4xx or 5xx: the page hangs up on what it cancels, so one that arrives is not its own', () => {
  for (const asked of [
    ENUMERATE,
    asking('ResolveTarget'),
    CLOSE_SHELL,
    '{"args":{"methodID":1}}',
    '',
  ]) {
    assert.equal(refusedRequests([failure(422, CANCELLED, asked)]).length, 1, asked);
  }
  assert.equal(
    refusedRequests([
      failure(400, '', ENUMERATE),
      failure(404, '', ENUMERATE),
      failure(500, CANCELLED, ENUMERATE),
    ]).length,
    3,
  );
  assert.deepEqual(
    refusedRequests([failure(422, CANCELLED, ENUMERATE), failure(422, ADMISSION)]).length,
    2,
    'a cancelled query in a list hides nothing',
  );
});

test('the facts that name the one unavailable group, as the host hands them over, agree (an object, or the text of one)', () => {
  assert.deepEqual(compareFacts(named()), []);
  assert.deepEqual(compareFacts(named(JSON.stringify(NAMED))), []);
});

test('negative control: no metadata, a plugin without the trait, and a snapshot with no facts are each reported and never pass', () => {
  assert.deepEqual(compareFacts(undefined), ['the host returned no connection metadata']);
  assert.deepEqual(compareFacts(null), ['the host returned no connection metadata']);
  assert.match(
    compareFacts({ ...named(), supported: false }).join('\n'),
    /does not support connection metadata/,
  );
  assert.match(
    compareFacts({ ...named(), snapshot: undefined }).join('\n'),
    /carries no facts \(transportAvailable true\)/,
  );
  assert.match(
    compareFacts({ ...named(), transportAvailable: false, snapshot: { entries: null } }).join('\n'),
    /carries no facts \(transportAvailable false\)/,
  );
});

test('negative control: the plugin that names no unavailable group (the fact is absent, as it is when every group answers, and as it was before #281) is reported with the facts it does have', () => {
  assert.deepEqual(
    compareFacts(metadata({ 'kubernetes.server.version': { state: 'current', value: 'v1.35.0' } })),
    [
      `the connection has no fact ${FACT}: the plugin named no unavailable group (the facts it has: kubernetes.server.version)`,
    ],
  );
  assert.match(compareFacts(metadata({}))[0], /the facts it has: none/);
});

test('negative control: a fact that is not current, a value that is not {count, groups}, and text that is not JSON are each reported', () => {
  assert.match(
    compareFacts(named(NAMED, 'unavailable')).join('\n'),
    /is "unavailable", not current/,
  );
  assert.match(compareFacts(named('not json')).join('\n'), /is not \{count, groups\}: "not json"/);
  assert.match(compareFacts(named(42)).join('\n'), /is not \{count, groups\}: 42/);
  assert.match(compareFacts(named({ count: 1 })).join('\n'), /is not \{count, groups\}/);
  assert.match(compareFacts(named(null)).join('\n'), /is not \{count, groups\}: null/);
});

test('negative control: the wrong group, a second group, no group, another reason and a wrong count are each reported, each with what the fact says', () => {
  const group = (groupVersion, reason = REASON) => ({ groupVersion, reason });
  const says = (groups, count = groups.length) => compareFacts(named({ groups, count })).join('\n');
  assert.equal(
    says([group('metrics.k8s.io/v1beta1')]),
    `the fact ${FACT} names metrics.k8s.io/v1beta1 (stale); the cluster's one unavailable group is ${GROUP_VERSION} (stale)`,
  );
  assert.match(
    says([group(GROUP_VERSION), group('metrics.k8s.io/v1beta1')]),
    new RegExp(
      `names ${GROUP_VERSION.replaceAll('.', '\\.')} \\(stale\\), metrics\\.k8s\\.io/v1beta1 \\(stale\\);`,
    ),
  );
  assert.match(says([]), /names no group/);
  assert.match(
    says([group(GROUP_VERSION, 'timeout')]),
    /\(timeout\); the cluster's one unavailable group is .+ \(stale\)/,
  );
  assert.match(says([group(GROUP_VERSION, 'failed')]), /\(failed\)/);
  assert.match(
    says([group(GROUP_VERSION)], 2),
    /counts 2 unavailable group versions; the cluster has 1/,
  );
  assert.match(
    compareFacts(named({ groups: NAMED.groups })).join('\n'),
    /counts undefined unavailable group versions/,
  );
});

test('the manifest is the one the check names: a Service that selects no Pod of the fixture, and the APIService of that group and version that points at it', () => {
  const documents = parseAllDocuments(readFileSync(MANIFEST, 'utf8')).map((document) =>
    document.toJS(),
  );
  assert.equal(documents.length, 2, 'a Service and an APIService');
  const [service, apiService] = documents;
  assert.equal(service.kind, 'Service');
  assert.equal(apiService.kind, 'APIService');
  assert.equal(apiService.metadata.name, APISERVICE);
  assert.equal(apiService.metadata.name, `${VERSION}.${GROUP}`);
  assert.equal(apiService.spec.group, GROUP);
  assert.equal(apiService.spec.version, VERSION);
  assert.deepEqual(apiService.spec.service, {
    name: service.metadata.name,
    namespace: service.metadata.namespace,
    port: service.spec.ports[0].port,
  });
  assert.equal(Object.keys(service.spec.selector).length, 1, 'one label');
  const label = Object.values(service.spec.selector)[0];
  assert.ok(
    !readFileSync(
      path.join(repo, 'docs/ui-next/slices/1a-pods-list/fixture.yaml'),
      'utf8',
    ).includes(label),
    `no Pod of the fixture carries the Service's selector (${label}): the Service has no endpoints`,
  );
});

// The order is the proof that the plugin connects AFTER the group is registered: the control runs on the cluster as the earlier steps left it (no such group), the group is registered and seen to be unavailable, and only then does
// the host that connects start; the check that reads its page and its facts is the step after that. The host the earlier checks used started before, and has nothing to do with it.
test('the workflow registers the manifest and waits for the APIService to be unavailable before it starts the host that connects, and runs the control before it registers anything', () => {
  const steps = parse(readFileSync(path.join(repo, '.github/workflows/ui-next-pods.yml'), 'utf8'))
    .jobs['pods-cluster'].steps;
  const at = (name) => {
    const index = steps.findIndex((step) => step.name === name);
    assert.notEqual(index, -1, `the workflow has no step "${name}"`);
    return index;
  };
  const control = at('Negative control, a cluster without the unavailable API group');
  const register = at('Register an API group that cannot answer');
  const start = at('Start a host for the cluster with the unavailable API group');
  const check = at('Check that the connection starts with an unavailable API group');
  assert.ok(
    at('Check that the page and kubectl agree') < control &&
      control < register &&
      register < start &&
      start < check,
    'control, register, start, check, in that order after the main check',
  );
  assert.match(
    steps[register].run,
    /kubectl apply -f scripts\/ui-next-pods\/unavailable-group\.yaml/,
  );
  assert.ok(
    steps[register].run.includes(
      `kubectl wait --for=condition=Available=false apiservice/${APISERVICE} `,
    ),
    'the step waits for the APIService it registered to be Available=False',
  );
  assert.equal(steps[control].env.OMNIVIEW_CHECK_MODE, 'control-group-absent');
  assert.equal(steps[check].env.OMNIVIEW_CHECK_MODE, 'unavailable-group');
  assert.match(steps[start].run, /host\.sh start unavailable-group 24204 /);
  assert.equal(
    steps[check].env.OMNIVIEW_CHECK_BASE_URL,
    'http://127.0.0.1:24204',
    'the check reads the host that started after the group was registered',
  );
  assert.equal(
    steps[control].env.OMNIVIEW_CHECK_BASE_URL,
    'http://127.0.0.1:24201',
    'the control reads the host of the main check, on the cluster that has no such group',
  );
});
