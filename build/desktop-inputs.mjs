import { execFileSync } from 'node:child_process';
import { appendFileSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { parseBuildOverrides } from './updater/envelope.mjs';

const repositories = { sdk: 'omniviewdev/plugin-sdk' };

// feature-ui-next is published from reviewed commits only, and the publisher refuses any other SDK after the whole build.
function requireOnMain(url, repository, ref, sha) {
  const dir = mkdtempSync(join(tmpdir(), 'desktop-inputs-'));
  const git = (...args) => execFileSync('git', ['-C', dir, ...args], { stdio: ['ignore', 'ignore', 'inherit'], env: { ...process.env, GIT_TERMINAL_PROMPT: '0' } });
  try {
    git('init', '-q', '--bare');
    git('fetch', '-q', '--filter=tree:0', '--no-tags', url, 'refs/heads/main:refs/heads/main', `${ref}:refs/heads/selected`);
    try { git('merge-base', '--is-ancestor', sha, 'refs/heads/main'); }
    catch { throw new Error(`${sha} is not on main of ${repository}; feature-ui-next takes only merged SDK commits`); }
  } finally { rmSync(dir, { recursive: true, force: true }); }
}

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
    const url = `https://github.com/${repository}.git`;
    const head = execFileSync('git', ['ls-remote', '--exit-code', '--refs', url, ref], {
      encoding: 'utf8', env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
    });
    if (head.trimEnd() !== `${sha}\t${ref}`) {
      throw new Error(`${repository} ${branch} moved from ${sha}; select its current head and build again`);
    }
    if (CHANNEL === 'feature-ui-next') requireOnMain(url, repository, ref, sha);
    outputs.push(`${source}=${sha}\n`);
  }
  appendFileSync(GITHUB_OUTPUT, outputs.join(''));
}

if (process.argv[2] !== 'resolve') throw new Error('Expected resolve');
resolveHeads();
