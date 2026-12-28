#!/usr/bin/env node
// Evaluates a script in the profiled Omniview page through the native Inspector bridge and prints what it returns. The same wrapper the recorder's
// `--script` uses (an async function body, top-level `await`), for trying a workload against a live app before a recording. Not a recorder: no Timeline, no marks of its own.
//
//   node bench/table/native/evalpage.mjs <endpoint-file> <script.js>
//   node bench/table/native/evalpage.mjs <endpoint-file> -e 'return document.title'
//
// The app must have been launched with OMNIVIEW_WKPERF_INSPECTOR_ENDPOINT_FILE=<absent absolute path> and OMNIVIEW_WKPERF_INSPECTOR_ALLOW_SCRIPT=1 (run.sh --hold does it);
// the file holds the private ws:// capability, so it is never printed. The bridge accepts one client at a time: do not run it while a recorder is attached.
// A return value is JSON-encoded in the page, so return plain data. A thrown error prints its description and exits 1.
import { readFileSync } from 'node:fs';

const [endpointFile, ...rest] = process.argv.slice(2);
if (!endpointFile || rest.length === 0) {
  console.error('usage: evalpage.mjs <endpoint-file> <script.js | -e js>');
  process.exit(2);
}
const body = rest[0] === '-e' ? rest.slice(1).join(' ') : readFileSync(rest[0], 'utf8');
const url = readFileSync(endpointFile, 'utf8').trim();
const timeoutMs = Number(process.env.EVAL_TIMEOUT_MS ?? 120000);

const ws = new WebSocket(url);
let nextId = 0;
let target;
const waiting = new Map();
const fail = (error) => {
  console.error(error instanceof Error ? error.message : String(error));
  process.exit(1);
};
const timer = setTimeout(() => fail(new Error(`no answer in ${String(timeoutMs)} ms`)), timeoutMs);

const send = (method, params) =>
  new Promise((resolve, reject) => {
    const inner = ++nextId;
    const outer = ++nextId;
    waiting.set(inner, { resolve, reject });
    ws.send(
      JSON.stringify({
        id: outer,
        method: 'Target.sendMessageToTarget',
        params: { targetId: target, message: JSON.stringify({ id: inner, method, params }) },
      }),
    );
  });

ws.addEventListener('error', () =>
  fail(
    new Error(
      'cannot connect to the inspector endpoint (is a recorder attached, or the app gone?)',
    ),
  ),
);
ws.addEventListener('close', () => {
  if (waiting.size > 0) fail(new Error('the inspector closed before the answer'));
});
ws.addEventListener('message', async (event) => {
  const message = JSON.parse(String(event.data));
  if (message.method === 'Target.targetCreated') {
    const info = message.params.targetInfo;
    if (info.type === 'page' && !info.isProvisional && target === undefined) {
      target = info.targetId;
      try {
        const evaluated = await send('Runtime.evaluate', {
          expression: `(async () => {\n${body}\n})()`,
          doNotPauseOnExceptionsAndMuteConsole: true,
        });
        if (evaluated.wasThrown) throw new Error(evaluated.result?.description ?? 'threw');
        const settled = await send('Runtime.awaitPromise', {
          promiseObjectId: evaluated.result.objectId,
          returnByValue: true,
        });
        if (settled.wasThrown) throw new Error(settled.result?.description ?? 'threw');
        const value = settled.result?.value;
        console.log(typeof value === 'string' ? value : JSON.stringify(value, null, 2));
        clearTimeout(timer);
        ws.close();
        process.exit(0);
      } catch (error) {
        fail(error);
      }
    }
  } else if (message.method === 'Target.dispatchMessageFromTarget') {
    const inner = JSON.parse(message.params.message);
    const pending = waiting.get(inner.id);
    if (pending !== undefined) {
      waiting.delete(inner.id);
      if (inner.error) pending.reject(new Error(`${inner.error.message ?? 'protocol error'}`));
      else pending.resolve(inner.result);
    }
  }
});
