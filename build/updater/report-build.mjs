// Tells the update service where a desktop build stands: node build/updater/report-build.mjs <state> [failedJob]
// A report must never fail or hold up a release: every path exits 0. The messages carry no text of an error or an answer,
// because either can repeat a token: this log is public.
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

const AUDIENCE = 'https://updates.omniview.dev';
const TRIES = 3;
const TRY_MS = 10 * 1000;
// For the whole script. The service can ask for a wait of one minute, until it may look for a new signing key of GitHub.
// The next build of the branch waits for the end of this one, so there is no time for a second such wait.
const TOTAL_MS = 90 * 1000;

// The branch names the channel when the job that resolves it failed. Same slug rule as publish-plugin-action/resolve-channel.
function channelOf(env) {
  if (env.CHANNEL) return env.CHANNEL;
  const slug = /^refs\/heads\/feature\/([a-z][a-z0-9-]{0,30}[a-z0-9])$/.exec(env.GITHUB_REF)?.[1];
  return slug ? `feature-${slug}` : '';
}

/** Sends one request. `result` is the HTTP status or, without an answer, why there was none. */
async function request(url, { method, token, body }, { end, tryMs }) {
  try {
    const response = await fetch(url, {
      method,
      redirect: 'manual',
      signal: AbortSignal.timeout(Math.min(tryMs, Math.max(1, end - Date.now()))),
      headers: {
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...(body ? { 'Content-Type': 'application/json' } : {}),
      },
      body: body && JSON.stringify(body),
    });
    const text = await response.text();
    let data;
    try {
      data = JSON.parse(text);
    } catch {
      /* a page of a proxy */
    }
    return { result: response.status, data, retryAfter: response.headers.get('retry-after') };
  } catch (error) {
    return {
      result: error.name === 'TimeoutError' ? 'timeout' : error.cause?.code || 'network error',
    };
  }
}

/** Repeats what got no lasting answer while there is time, and gives the last one. */
async function persist(attempt, time) {
  for (let count = 1; ; count++) {
    const answer = await attempt();
    const { result, retryAfter } = answer;
    if (count === TRIES || (typeof result === 'number' && result !== 429 && result < 500))
      return answer;
    const wait = 1000 * (/^\d+$/.test(retryAfter) ? Number(retryAfter) : 1);
    if (Date.now() + wait >= time.end) return answer;
    await time.pause(wait);
  }
}

export const send = (url, token, report, time) =>
  persist(() => request(url, { method: 'PUT', token, body: report }, time), time);

/** Trades the identity of this run for a run token of the update service. */
export function exchange(service, env, time) {
  return persist(async () => {
    // An identity token works once, also when the answer to it got lost. So every try asks for a new one.
    const identity = await request(
      `${env.ACTIONS_ID_TOKEN_REQUEST_URL}&audience=${encodeURIComponent(AUDIENCE)}`,
      { method: 'GET', token: env.ACTIONS_ID_TOKEN_REQUEST_TOKEN },
      time,
    );
    if (identity.result !== 200) return { ...identity, by: 'GitHub' };
    const token = identity.data?.value;
    if (!token) return { result: 'an answer without a token', by: 'GitHub' };
    return {
      ...(await request(`${service}/v1/publish/token`, { method: 'POST', body: { token } }, time)),
      by: 'the update service',
    };
  }, time);
}

/** The status and, where the service gives one, its word for the reason. */
function reason({ result, data }) {
  const code =
    typeof data?.code === 'string' && /^[a-z_]{1,64}$/.test(data.code) ? ` ${data.code}` : '';
  return typeof result === 'number' ? `HTTP ${result}${code}` : result;
}

async function main([state, failedJob = ''], env) {
  const channel = channelOf(env);
  if (!channel) {
    console.log(`::notice::build report (${state}) not sent: the run has no release channel`);
    return;
  }
  const service = env.UPDATE_SERVICE_URL?.replace(/\/$/, '');
  if (!service || !env.ACTIONS_ID_TOKEN_REQUEST_URL) {
    console.log(
      `::warning::build report (${state}) not sent: UPDATE_SERVICE_URL and the permission id-token: write are required`,
    );
    return;
  }
  const time = { end: Date.now() + TOTAL_MS, tryMs: TRY_MS, pause: sleep };
  const access = await exchange(service, env, time);
  let token = access.result === 201 && access.data?.token;
  if (!token) {
    const why = `${access.by} gave the run no token: ${reason(access)}`;
    // Until the service trusts this workflow. The secret goes away once it does.
    const refused = access.by !== 'GitHub' && access.result >= 400 && access.result < 500;
    token = refused && env.UPDATE_SERVICE_PUBLISH_TOKEN;
    if (!token) {
      console.log(`::warning::build report (${state}) not sent: ${why}`);
      return;
    }
    console.log(`::notice::build report (${state}) goes out with the static publish token: ${why}`);
  }
  const answer = await send(
    `${service}/v1/publish/builds/${env.GITHUB_RUN_ID}/${env.GITHUB_RUN_ATTEMPT}`,
    token,
    {
      channel,
      version: env.VERSION || '',
      commit: env.GITHUB_SHA,
      runNumber: Number(env.GITHUB_RUN_NUMBER),
      state,
      failedJob,
    },
    time,
  );
  if (answer.result >= 200 && answer.result < 300) return;
  if (answer.result === 404)
    console.log(
      `::notice::build report (${state}) not taken: HTTP 404, the update service may not know this route yet`,
    );
  else console.log(`::warning::build report (${state}) did not get through: ${reason(answer)}`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2), process.env).catch(() =>
    console.log('::warning::build report not sent: unexpected error'),
  );
}
