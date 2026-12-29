import test from 'node:test';
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { fileURLToPath } from 'node:url';
import { exchange, send } from './report-build.mjs';

const cli = fileURLToPath(new URL('./report-build.mjs', import.meta.url));
const staticToken = 'secret-static-token';
const runToken = 'omni_ut_secretRunToken';
const requestToken = 'secret-request-token';
const commit = 'a'.repeat(40);
const busy = { status: 503, headers: { 'Retry-After': '0' } };
const refusal = (status, code) => ({
  status,
  body: JSON.stringify({ code, error: `no: ${runToken}` }),
});

/**
 * GitHub and the update service in one. Each route gives its answers in turn, the last one for good, and keeps its
 * requests. An answer of null leaves the request open until the client gives up.
 */
async function serve(
  t,
  {
    report = [{ status: 200, body: '{"tracked":true,"id":"b"}' }],
    exchange = [{ status: 201, body: JSON.stringify({ token: runToken }) }],
    identity = [{}],
  } = {},
) {
  const answers = { report, exchange, identity };
  const requests = { report: [], exchange: [], identity: [] };
  const server = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const route = req.url.startsWith('/github')
      ? 'identity'
      : req.url === '/v1/publish/token'
        ? 'exchange'
        : 'report';
    const list = requests[route];
    list.push({
      method: req.method,
      url: req.url,
      headers: req.headers,
      body: chunks.length ? JSON.parse(Buffer.concat(chunks)) : undefined,
    });
    const answer = answers[route][Math.min(list.length, answers[route].length) - 1];
    if (answer)
      res
        .writeHead(answer.status ?? 200, answer.headers)
        .end(answer.body ?? JSON.stringify({ value: `identity-${list.length}` }));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const close = () => {
    server.closeAllConnections();
    return new Promise((resolve) => server.close(resolve));
  };
  t.after(close);
  return { base: `http://127.0.0.1:${server.address().port}`, requests, close };
}

/** Runs the script as a workflow step does, and answers its exit code and everything it printed. */
function report(args, base, env) {
  const run = {
    PATH: process.env.PATH,
    UPDATE_SERVICE_URL: base,
    CHANNEL: 'nightly',
    ACTIONS_ID_TOKEN_REQUEST_URL: `${base}/github?api-version=2.0`,
    ACTIONS_ID_TOKEN_REQUEST_TOKEN: requestToken,
    GITHUB_RUN_ID: '4242',
    GITHUB_RUN_ATTEMPT: '2',
    GITHUB_RUN_NUMBER: '7',
    GITHUB_SHA: commit,
    GITHUB_REF: 'refs/heads/main',
    ...env,
  };
  return new Promise((resolve) => {
    execFile(process.execPath, [cli, ...args], { env: run }, (error, stdout, stderr) => {
      const output = stdout + stderr;
      assert.ok(!/secret|identity-/.test(output), output);
      resolve({ code: error ? error.code : 0, output });
    });
  });
}

test('trades the identity of the run and sends the report with the run token', async (t) => {
  const { base, requests } = await serve(t);
  const version = '0.0.0-nightly.20261228.7.2';
  assert.deepEqual(
    await report(['failed', 'check'], base, {
      UPDATE_SERVICE_URL: `${base}/`,
      VERSION: version,
      UPDATE_SERVICE_PUBLISH_TOKEN: staticToken,
    }),
    { code: 0, output: '' },
  );
  const [identity] = requests.identity;
  assert.deepEqual(
    [identity.method, identity.url, identity.headers.authorization],
    [
      'GET',
      '/github?api-version=2.0&audience=https%3A%2F%2Fupdates.omniview.dev',
      `Bearer ${requestToken}`,
    ],
  );
  const [exchange] = requests.exchange;
  assert.deepEqual(
    [exchange.method, exchange.headers.authorization, exchange.body],
    ['POST', undefined, { token: 'identity-1' }],
  );
  assert.equal(requests.report.length, 1);
  const [request] = requests.report;
  assert.deepEqual(
    [request.method, request.url, request.headers.authorization],
    ['PUT', '/v1/publish/builds/4242/2', `Bearer ${runToken}`],
  );
  assert.equal(request.headers['content-type'], 'application/json');
  assert.deepEqual(request.body, {
    channel: 'nightly',
    version,
    commit,
    runNumber: 7,
    state: 'failed',
    failedJob: 'check',
  });
});

test('each try of the exchange takes a new identity', async (t) => {
  const { base, requests } = await serve(t, {
    // GitHub's second answer holds no token.
    identity: [busy, { body: '{"message":"secret"}' }, {}],
    exchange: [busy, { status: 201, body: JSON.stringify({ token: runToken }) }],
  });
  // Three tries: GitHub twice without a token, then the service.
  assert.deepEqual(
    await report(['building'], base, { UPDATE_SERVICE_PUBLISH_TOKEN: staticToken }),
    {
      code: 0,
      output:
        '::warning::build report (building) not sent: the update service gave the run no token: HTTP 503\n',
    },
  );
  assert.deepEqual(
    requests.exchange.map(({ body }) => body.token),
    ['identity-3'],
  );
  assert.deepEqual(await report(['building'], base), { code: 0, output: '' });
  assert.deepEqual(
    requests.exchange.map(({ body }) => body.token),
    ['identity-3', 'identity-4'],
  );
});

test('uses the static token only while the service refuses the run', async (t) => {
  for (const [exchange, code] of [
    [refusal(403, 'trust_not_matched'), 'HTTP 403 trust_not_matched'],
    [refusal(403, 'trust_disabled'), 'HTTP 403 trust_disabled'],
    [{ status: 404, body: 'not found' }, 'HTTP 404'],
  ]) {
    const { base, requests } = await serve(t, { exchange: [exchange] });
    const sent = await report(['building'], base, { UPDATE_SERVICE_PUBLISH_TOKEN: staticToken });
    assert.deepEqual(sent, {
      code: 0,
      output: `::notice::build report (building) goes out with the static publish token: the update service gave the run no token: ${code}\n`,
    });
    assert.equal(requests.exchange.length, 1);
    assert.equal(requests.report[0].headers.authorization, `Bearer ${staticToken}`);

    const without = await report(['building'], base, { UPDATE_SERVICE_PUBLISH_TOKEN: '' });
    assert.deepEqual(without, {
      code: 0,
      output: `::warning::build report (building) not sent: the update service gave the run no token: ${code}\n`,
    });
    assert.equal(requests.report.length, 1);
  }
  for (const [answers, message] of [
    [{ exchange: [busy] }, /^::warning::.*the update service gave the run no token: HTTP 503\n$/],
    [
      { exchange: [{ status: 201, body: '{}' }] },
      /^::warning::.*the update service gave the run no token: HTTP 201\n$/,
    ],
    [
      { identity: [{ status: 403, body: requestToken }] },
      /^::warning::.*GitHub gave the run no token: HTTP 403\n$/,
    ],
    [
      { identity: [{ body: '{}' }] },
      /^::warning::.*GitHub gave the run no token: an answer without a token\n$/,
    ],
    [
      { report: [refusal(403, 'run_channel_not_allowed')] },
      /^::warning::.*did not get through: HTTP 403 run_channel_not_allowed\n$/,
    ],
  ]) {
    const { base, requests } = await serve(t, answers);
    const { code, output } = await report(['building'], base, {
      UPDATE_SERVICE_PUBLISH_TOKEN: staticToken,
    });
    assert.equal(code, 0);
    assert.match(output, message);
    assert.ok(
      requests.report.every(({ headers }) => headers.authorization === `Bearer ${runToken}`),
    );
  }
});

test('names the channel from the feature branch when the workflow could not', async (t) => {
  const { base, requests } = await serve(t);
  await report(['failed', 'resolve'], base, {
    CHANNEL: '',
    VERSION: '',
    GITHUB_REF: 'refs/heads/feature/ui-next',
  });
  assert.equal(requests.report[0].body.channel, 'feature-ui-next');
  assert.equal(requests.report[0].body.version, '');
  for (const ref of [
    'refs/heads/main',
    'refs/heads/feature/Not_A_Channel',
    'refs/tags/feature/ui-next',
  ]) {
    const { code, output } = await report(['failed', 'resolve'], base, {
      CHANNEL: '',
      GITHUB_REF: ref,
    });
    assert.equal(code, 0);
    assert.match(output, /^::notice::.*no release channel/);
  }
  assert.equal(requests.identity.length, 1);
});

test('no answer to a report fails the job or prints a token', async (t) => {
  // The body repeats the credential, as an error page of a proxy can.
  const answer = (status, headers) =>
    serve(t, { report: [{ status, headers, body: `Bearer ${runToken}` }] });
  for (const [service, tries, message] of [
    [await answer(404), 1, /^::notice::.*HTTP 404/],
    [await answer(401), 1, /^::warning::.*HTTP 401/],
    [await answer(307, { Location: '/elsewhere' }), 1, /^::warning::.*HTTP 307/],
    [await answer(500, { 'Retry-After': '0' }), 3, /^::warning::.*HTTP 500/],
  ]) {
    const { code, output } = await report(['building'], service.base);
    assert.equal(code, 0);
    assert.match(output, message);
    assert.equal(service.requests.report.length, tries);
  }
  const gone = await serve(t);
  await gone.close();
  const { code, output } = await report(['building'], gone.base);
  assert.equal(code, 0);
  assert.match(output, /^::warning::.*ECONNREFUSED/);
});

test('a wrong configuration does not fail the job or print a token', async (t) => {
  const { base } = await serve(t, { exchange: [refusal(403, 'trust_not_matched')] });
  for (const env of [
    { UPDATE_SERVICE_URL: '' },
    { UPDATE_SERVICE_URL: 'not a url' },
    // The job lacks id-token: write.
    { ACTIONS_ID_TOKEN_REQUEST_URL: undefined, ACTIONS_ID_TOKEN_REQUEST_TOKEN: undefined },
    // fetch names the whole header in the error for a value it cannot send.
    { ACTIONS_ID_TOKEN_REQUEST_TOKEN: `${requestToken}\nsecond line` },
    { UPDATE_SERVICE_PUBLISH_TOKEN: `${staticToken}\nsecond line` },
  ]) {
    const { code, output } = await report(['building'], base, env);
    assert.equal(code, 0);
    assert.match(output, /^::warning::/m);
  }
});

/** The time a script has, on a clock that only its pauses move. */
function clock(seconds, tryMs = 10_000) {
  const pauses = [];
  const time = {
    end: Date.now() + seconds * 1000,
    tryMs,
    pause: async (ms) => {
      pauses.push(ms);
      time.end -= ms;
    },
  };
  return { time, pauses };
}
const later = (seconds) => ({ status: 503, headers: { 'Retry-After': seconds } });

test('waits as the service asks, but not past the time of the script', async (t) => {
  const { base, requests } = await serve(t, {
    report: [later('20'), { status: 503 }, { status: 200 }, later('3600')],
  });
  const { time, pauses } = clock(90);
  assert.equal((await send(base, runToken, {}, time)).result, 200);
  assert.deepEqual(pauses, [20_000, 1_000]);
  assert.equal((await send(base, runToken, {}, time)).result, 503);
  assert.equal(requests.report.length, 4);
});

test('one exchange can wait a minute for a new signing key, and two cannot', async (t) => {
  const granted = { status: 201, body: JSON.stringify({ token: runToken }) };
  const { base } = await serve(t, { exchange: [later('60'), granted, later('42'), later('60')] });
  const env = {
    ACTIONS_ID_TOKEN_REQUEST_URL: `${base}/github?api-version=2.0`,
    ACTIONS_ID_TOKEN_REQUEST_TOKEN: requestToken,
  };
  const first = clock(90);
  assert.equal((await exchange(base, env, first.time)).data.token, runToken);
  assert.deepEqual(first.pauses, [60_000]);
  const second = clock(90);
  assert.equal((await exchange(base, env, second.time)).result, 503);
  assert.deepEqual(second.pauses, [42_000]);
});

test('gives up on a service that never answers', async (t) => {
  const { base, requests } = await serve(t, { report: [null] });
  assert.equal((await send(base, runToken, {}, clock(90, 100).time)).result, 'timeout');
  assert.equal(requests.report.length, 3);
  // The last request gets only what is left of the time.
  const start = Date.now();
  assert.equal((await send(base, runToken, {}, clock(0.2).time)).result, 'timeout');
  assert.ok(Date.now() - start < 2000);
  assert.equal(requests.report.length, 4);
});
