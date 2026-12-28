import test from 'node:test';
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { fileURLToPath } from 'node:url';
import { send } from './report-build.mjs';

const cli = fileURLToPath(new URL('./report-build.mjs', import.meta.url));
const token = 'secret-report-token';
const commit = 'a'.repeat(40);

/** A service that gives the answers in turn, the last one for good, and keeps the requests. */
async function serve(t, ...answers) {
  const requests = [];
  const server = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    requests.push({
      method: req.method,
      url: req.url,
      headers: req.headers,
      body: JSON.parse(Buffer.concat(chunks)),
    });
    const answer = answers[Math.min(requests.length, answers.length) - 1];
    // No answer: the request stays open until the client gives up.
    if (answer) res.writeHead(answer.status, answer.headers).end(answer.body);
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
function report(args, env) {
  const run = {
    PATH: process.env.PATH,
    UPDATE_SERVICE_PUBLISH_TOKEN: token,
    GITHUB_RUN_ID: '4242',
    GITHUB_RUN_ATTEMPT: '2',
    GITHUB_RUN_NUMBER: '7',
    GITHUB_SHA: commit,
    GITHUB_REF: 'refs/heads/main',
    ...env,
  };
  return new Promise((resolve) => {
    execFile(process.execPath, [cli, ...args], { env: run }, (error, stdout, stderr) =>
      resolve({ code: error ? error.code : 0, output: stdout + stderr }),
    );
  });
}

test('sends the report of the run attempt with the publish token', async (t) => {
  const { base, requests } = await serve(t, { status: 200, body: '{"tracked":true,"id":"b"}' });
  const version = '0.0.0-nightly.20261228.7.2';
  assert.deepEqual(
    await report(['failed', 'check'], {
      UPDATE_SERVICE_URL: `${base}/`,
      CHANNEL: 'nightly',
      VERSION: version,
    }),
    { code: 0, output: '' },
  );
  assert.equal(requests.length, 1);
  const [request] = requests;
  assert.equal(request.method, 'PUT');
  assert.equal(request.url, '/v1/publish/builds/4242/2');
  assert.equal(request.headers.authorization, `Bearer ${token}`);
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

test('names the channel from the feature branch when the workflow could not', async (t) => {
  const { base, requests } = await serve(t, { status: 200, body: '{"tracked":false}' });
  await report(['failed', 'resolve'], {
    UPDATE_SERVICE_URL: base,
    CHANNEL: '',
    VERSION: '',
    GITHUB_REF: 'refs/heads/feature/ui-next',
  });
  assert.equal(requests[0].body.channel, 'feature-ui-next');
  assert.equal(requests[0].body.version, '');
  for (const ref of [
    'refs/heads/main',
    'refs/heads/feature/Not_A_Channel',
    'refs/tags/feature/ui-next',
  ]) {
    const { code, output } = await report(['failed', 'resolve'], {
      UPDATE_SERVICE_URL: base,
      CHANNEL: '',
      GITHUB_REF: ref,
    });
    assert.equal(code, 0);
    assert.match(output, /^::notice::.*no release channel/);
  }
  assert.equal(requests.length, 1);
});

test('tries again while the service is unavailable', async (t) => {
  const busy = { status: 503, headers: { 'Retry-After': '0' } };
  const { base, requests } = await serve(t, busy, busy, { status: 200, body: '{}' });
  assert.deepEqual(await report(['building'], { UPDATE_SERVICE_URL: base, CHANNEL: 'stable' }), {
    code: 0,
    output: '',
  });
  assert.equal(requests.length, 3);
});

test('no answer fails the job or prints the token', async (t) => {
  const gone = await serve(t, { status: 200 });
  await gone.close();
  // The body repeats the credential, as an error page of a proxy can.
  const answer = (status, headers) => serve(t, { status, headers, body: `Bearer ${token}` });
  const missing = await answer(404);
  const refused = await answer(401);
  const moved = await answer(307, { Location: '/elsewhere' });
  const down = await answer(500, { 'Retry-After': '0' });
  for (const [service, requests, message] of [
    [missing, 1, /^::notice::.*HTTP 404/],
    [refused, 1, /^::warning::.*HTTP 401/],
    [moved, 1, /^::warning::.*HTTP 307/],
    [down, 3, /^::warning::.*HTTP 500/],
    [gone, 0, /^::warning::.*ECONNREFUSED/],
  ]) {
    const { code, output } = await report(['building'], {
      UPDATE_SERVICE_URL: service.base,
      CHANNEL: 'nightly',
    });
    assert.equal(code, 0);
    assert.match(output, message);
    assert.ok(!output.includes(token));
    assert.equal(service.requests.length, requests);
  }
});

test('a wrong configuration does not fail the job or print the token', async () => {
  for (const env of [
    { UPDATE_SERVICE_URL: '' },
    { UPDATE_SERVICE_URL: 'not a url' },
    { UPDATE_SERVICE_URL: 'http://127.0.0.1:1', UPDATE_SERVICE_PUBLISH_TOKEN: '' },
    // fetch names the whole header in the error for a value it cannot send.
    {
      UPDATE_SERVICE_URL: 'http://127.0.0.1:1',
      UPDATE_SERVICE_PUBLISH_TOKEN: `${token}\nsecond line`,
    },
  ]) {
    const { code, output } = await report(['building'], { CHANNEL: 'nightly', ...env });
    assert.equal(code, 0);
    assert.match(output, /^::warning::/);
    assert.ok(!output.includes(token));
  }
});

test('waits as the service asks, but never long', async (t) => {
  const { base } = await serve(
    t,
    { status: 429, headers: { 'Retry-After': '3600' } },
    { status: 503 },
    { status: 200 },
  );
  const pauses = [];
  assert.equal(
    await send(base, token, {}, 10_000, async (ms) => {
      pauses.push(ms);
    }),
    200,
  );
  assert.deepEqual(pauses, [15_000, 1_000]);
});

test('gives up on a service that never answers', async (t) => {
  const { base, requests } = await serve(t, null);
  assert.equal(await send(base, token, {}, 100, async () => {}), 'timeout');
  assert.equal(requests.length, 3);
});
