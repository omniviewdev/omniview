import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, globSync, readFileSync } from 'node:fs';
import { availableParallelism } from 'node:os';
import { fileURLToPath } from 'node:url';

const eslint = fileURLToPath(new URL('bin/eslint.js', import.meta.resolve('eslint/package.json')));
const targets = ['ui', 'ui-next', 'consent-ui', 'bench', 'packages', 'e2e/tests', 'e2e/playwright.config.ts'];

// ESLint fingerprints rule options, not changes to local rule implementations.
const hash = createHash('sha256').update(process.version);
for (const file of globSync(['pnpm-lock.yaml', '*eslint*.cjs', '.oxlintrc.json', 'packages/*/eslint/*.{mjs,cjs}']).sort()) {
  hash.update(file).update(readFileSync(file));
}
const cache = `node_modules/.cache/ui-lint/eslint-${hash.digest('hex')}`;

// Leave room for Oxlint and cap the number of copies of the parser and plugins.
// A warm cache costs less to read than to distribute among workers.
const workers = Math.min(8, availableParallelism() - 1);
const parallel = workers > 1 && !existsSync(cache);
const result = spawnSync(process.execPath, [
  // Give the short-lived syntax trees room to die before a major collection.
  '--max-semi-space-size=32', eslint, '--max-warnings', '6',
  '--cache', '--cache-strategy', 'content', '--cache-location', cache,
  '--concurrency', parallel ? String(workers) : 'off',
  ...targets,
], { stdio: 'inherit' });
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
