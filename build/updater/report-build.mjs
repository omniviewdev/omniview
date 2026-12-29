// Tells the update service where a desktop build stands: node build/updater/report-build.mjs <state> [failedJob]
// A report must never fail or hold up a release: every path exits 0. The messages carry no text of an error or an answer,
// because either can repeat a token: this log is public.
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

const AUDIENCE = 'https://updates.omniview.dev';
const TRIES = 3;
const TRY_TIMEOUT_MS = 10 * 1000;
const MAX_WAIT_SECONDS = 15;
// The service looks for a new signing key of GitHub at most once a minute. With every wait and timeout of both requests
// the script still ends within the 5 minutes of its job.
const MAX_EXCHANGE_WAIT_SECONDS = 60;

// The branch names the channel when the job that resolves it failed. Same slug rule as publish-plugin-action/resolve-channel.
function channelOf(env) {
  if (env.CHANNEL) return env.CHANNEL;
  const slug = /^refs\/heads\/feature\/([a-z][a-z0-9-]{0,30}[a-z0-9])$/.exec(env.GITHUB_REF)?.[1];
  return slug ? `feature-${slug}` : '';
}

/** Sends one request. `result` is the HTTP status or, without an answer, why there was none. */
async function request(url, { method, token, body }, timeoutMs) {
  try {
    const response = await fetch(url, {
      method,
      redirect: 'manual',
      signal: AbortSignal.timeout(timeoutMs),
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

/** Repeats what got no lasting answer, and gives the last one. */
async function persist(attempt, pause, maxWait) {
  for (let count = 1; ; count++) {
    const answer = await attempt();
    const { result, retryAfter } = answer;
    if (count === TRIES || (typeof result === 'number' && result !== 429 && result < 500))
      return answer;
    await pause(1000 * (/^\d+$/.test(retryAfter) ? Math.min(Number(retryAfter), maxWait) : 1));
  }
}

export const send = (url, token, report, timeoutMs = TRY_TIMEOUT_MS, pause = sleep) =>
  persist(
    () => request(url, { method: 'PUT', token, body: report }, timeoutMs),
    pause,
    MAX_WAIT_SECONDS,
  );

/** Trades the identity of this run for a run token of the update service. */
export function exchange(service, env, pause = sleep) {
  return persist(
    async () => {
      // An identity token works once, also when the answer to it got lost. So every try asks for a new one.
      const identity = await request(
        `${env.ACTIONS_ID_TOKEN_REQUEST_URL}&audience=${encodeURIComponent(AUDIENCE)}`,
        { method: 'GET', token: env.ACTIONS_ID_TOKEN_REQUEST_TOKEN },
        TRY_TIMEOUT_MS,
      );
      if (identity.result !== 200) return { ...identity, by: 'GitHub' };
      return {
        ...(await request(
          `${service}/v1/publish/token`,
          { method: 'POST', body: { token: identity.data?.value } },
          TRY_TIMEOUT_MS,
        )),
        by: 'the update service',
      };
    },
    pause,
    MAX_EXCHANGE_WAIT_SECONDS,
  );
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
  const access = await exchange(service, env);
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
