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

// A warm cache costs less to read than to distribute among worker processes.
const result = spawnSync(process.execPath, [eslint, '--max-warnings', '6',
  '--cache', '--cache-strategy', 'content', '--cache-location', cache,
  '--concurrency', existsSync(cache) ? 'off' : String(Math.min(3, availableParallelism())),
  ...targets,
], { stdio: 'inherit' });
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
