import { execFileSync } from 'node:child_process';
import { appendFileSync, mkdirSync, readFileSync, realpathSync, statSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { parseBuildOverrides } from './updater/envelope.mjs';

const repositories = { ui: 'omniviewdev/ui', sdk: 'omniviewdev/plugin-sdk' };
const baseUI = '@omniviewdev/base-ui';
const uiDirectory = 'packages/base-ui';
const consumers = [
  ['.', 'dependencies'],
  ['packages/omniviewdev-runtime', 'devDependencies'],
];

function resolveHeads() {
  const { BUILD_OVERRIDES, CHANNEL, GITHUB_EVENT_NAME, GITHUB_REPOSITORY, GITHUB_REF, GITHUB_OUTPUT } = process.env;
  const selected = parseBuildOverrides(BUILD_OVERRIDES, CHANNEL);
  if (!selected.ui && !selected.sdk) return;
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

function stageUI() {
  // Use the host's native workspace, not a pnpm store edit or a symlink that the
  // frontend task's second frozen install would discard. Keep published peers intact.
  const pkg = JSON.parse(readFileSync(join('build-inputs/ui', uiDirectory, 'package.json'), 'utf8'));
  if (pkg.name !== baseUI) throw new Error(`Expected the selected UI to build ${baseUI}`);
  mkdirSync(uiDirectory);
  // No upstream build tools, bins, package manager settings or lifecycle scripts.
  const manifest = { private: true };
  for (const key of ['name', 'version', 'type', 'main', 'module', 'types', 'exports', 'sideEffects',
    'dependencies', 'optionalDependencies', 'peerDependencies', 'peerDependenciesMeta']) {
    if (Object.hasOwn(pkg, key)) manifest[key] = pkg[key];
  }
  writeFileSync(join(uiDirectory, 'package.json'), JSON.stringify(manifest));
  for (const [root, section] of consumers) {
    const filename = join(root, 'package.json');
    const consumer = JSON.parse(readFileSync(filename, 'utf8'));
    if (!consumer[section]?.[baseUI]) throw new Error(`${filename} no longer declares ${baseUI} in ${section}`);
    consumer[section][baseUI] = 'workspace:*';
    writeFileSync(filename, JSON.stringify(consumer));
  }
}

function verifyUI() {
  const target = realpathSync(uiDirectory);
  for (const [root] of consumers) {
    if (realpathSync(join(root, 'node_modules', baseUI)) !== target) {
      throw new Error(`${root} did not resolve the selected ${baseUI} workspace package`);
    }
  }
  const pkg = JSON.parse(readFileSync(join(target, 'package.json'), 'utf8'));
  const exports = pkg.exports;
  for (const entry of [exports?.['.']?.import, exports?.['.']?.types, exports?.['./metrics']?.import,
    exports?.['./metrics']?.types, exports?.['./styles.css']]) {
    if (typeof entry !== 'string' || !/^\.\/dist\/[\w.-]+$/.test(entry) || !statSync(resolve(target, entry)).isFile()) {
      throw new Error(`Missing ${baseUI} build export: ${entry}`);
    }
  }
}

switch (process.argv[2]) {
  case 'resolve': resolveHeads(); break;
  case 'stage-ui': stageUI(); break;
  case 'verify-ui': verifyUI(); break;
  default: throw new Error('Expected resolve, stage-ui or verify-ui');
}
