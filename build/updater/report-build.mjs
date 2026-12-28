// Tells the update service where a desktop build stands: node build/updater/report-build.mjs <state> [failedJob]
// A report must never fail or hold up a release: every path exits 0. The messages carry no text of an error or an answer,
// because either can repeat the token.
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

const TRIES = 3;
const TRY_TIMEOUT_MS = 10 * 1000;
const MAX_WAIT_SECONDS = 15;

// The branch names the channel when the job that resolves it failed. Same slug rule as publish-plugin-action/resolve-channel.
function channelOf(env) {
  if (env.CHANNEL) return env.CHANNEL;
  const slug = /^refs\/heads\/feature\/([a-z][a-z0-9-]{0,30}[a-z0-9])$/.exec(env.GITHUB_REF)?.[1];
  return slug ? `feature-${slug}` : '';
}

/** Sends the report, and answers the last HTTP status or, without an answer, why there was none. */
export async function send(url, token, report, timeoutMs = TRY_TIMEOUT_MS, pause = sleep) {
  for (let attempt = 1; ; attempt++) {
    let result;
    let wait = 1;
    try {
      const response = await fetch(url, {
        method: 'PUT',
        redirect: 'manual',
        signal: AbortSignal.timeout(timeoutMs),
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        body: JSON.stringify(report),
      });
      await response.body?.cancel().catch(() => {});
      result = response.status;
      if (result !== 429 && result < 500) return result;
      const retryAfter = response.headers.get('retry-after');
      if (/^\d+$/.test(retryAfter)) wait = Math.min(Number(retryAfter), MAX_WAIT_SECONDS);
    } catch (error) {
      result = error.name === 'TimeoutError' ? 'timeout' : error.cause?.code || 'network error';
    }
    if (attempt === TRIES) return result;
    await pause(wait * 1000);
  }
}

async function main([state, failedJob = ''], env) {
  const channel = channelOf(env);
  if (!channel) {
    console.log(`::notice::build report (${state}) not sent: the run has no release channel`);
    return;
  }
  const service = env.UPDATE_SERVICE_URL?.replace(/\/$/, '');
  const token = env.UPDATE_SERVICE_PUBLISH_TOKEN;
  if (!service || !token) {
    console.log(
      `::warning::build report (${state}) not sent: UPDATE_SERVICE_URL and UPDATE_SERVICE_PUBLISH_TOKEN are required`,
    );
    return;
  }
  const result = await send(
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
  if (result >= 200 && result < 300) return;
  if (result === 404)
    console.log(
      `::notice::build report (${state}) not taken: HTTP 404, the update service may not know this route yet`,
    );
  else
    console.log(
      `::warning::build report (${state}) did not get through: ${typeof result === 'number' ? `HTTP ${result}` : result}`,
    );
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2), process.env).catch(() =>
    console.log('::warning::build report not sent: unexpected error'),
  );
}
