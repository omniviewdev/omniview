import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';
import { parseBuildOverrides } from './updater/envelope.mjs';

const repositories = { sdk: 'omniviewdev/plugin-sdk' };

function resolveHeads() {
  const { BUILD_OVERRIDES, CHANNEL, GITHUB_EVENT_NAME, GITHUB_REPOSITORY, GITHUB_REF, GITHUB_OUTPUT } = process.env;
  const selected = parseBuildOverrides(BUILD_OVERRIDES, CHANNEL);
  if (selected.ui) throw new Error('The ui build override built only the removed window; select sdk only');
  if (!selected.sdk) return;
  if (GITHUB_EVENT_NAME !== 'workflow_dispatch' || GITHUB_REPOSITORY !== 'omniviewdev/omniview'
    || GITHUB_REF !== `refs/heads/${CHANNEL.replace(/^feature-/, 'feature/')}`) {
    throw new Error('Build overrides require a manual dispatch on the matching Omniview feature branch');
  }

  const outputs = [];
  for (const [source, { branch, sha }] of Object.entries(selected)) {
    const repository = repositories[source];
    const ref = `refs/heads/${branch}`;
    const head = execFileSync('git', ['ls-remote', '--exit-code', '--refs', `https://github.com/${repository}.git`, ref], {
      encoding: 'utf8', env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
    });
    if (head.trimEnd() !== `${sha}\t${ref}`) {
      throw new Error(`${repository} ${branch} moved from ${sha}; select its current head and build again`);
    }
    outputs.push(`${source}=${sha}\n`);
  }
  appendFileSync(GITHUB_OUTPUT, outputs.join(''));
}

if (process.argv[2] !== 'resolve') throw new Error('Expected resolve');
resolveHeads();
