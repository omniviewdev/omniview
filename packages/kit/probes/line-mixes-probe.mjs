// Every mix of the commands that a page can offer (480), drawn by the header as a whole and as a line in each of its three frames: the same words can be reached in both. The unit suite draws eleven of them
// (src/components/PageHeader/line.test.tsx, "no command is lost"); all of them take 10 to 40 s for each frame, which is for the night. It runs that test itself, so that the two cannot come apart.
//
//   node packages/kit/probes/line-mixes-probe.mjs
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const FRAMES = 3;
const kit = path.join(import.meta.dirname, '..');
const out = mkdtempSync(path.join(tmpdir(), 'line-mixes-'));
const report = path.join(out, 'report.json');
try {
  const { status, signal } = spawnSync(
    process.execPath,
    [
      path.join(kit, 'node_modules/vitest/vitest.mjs'),
      'run',
      '--configLoader',
      'runner',
      'src/components/PageHeader/line.test.tsx',
      '--testNamePattern=no command is lost',
      '--testTimeout=300000',
      '--reporter=default',
      '--reporter=json',
      `--outputFile.json=${report}`,
    ],
    { cwd: kit, env: { ...process.env, EVERY_MIX: '1' }, stdio: 'inherit' },
  );
  if (status !== 0) {
    throw new Error(`the test ended with ${signal ?? String(status)}`);
  }

  // A name that no test has any more is no failure to vitest.
  const { numPassedTests } = JSON.parse(readFileSync(report, 'utf8'));
  if (numPassedTests !== FRAMES) {
    throw new Error(
      `${String(numPassedTests)} tests ran, and there is one for each of ${String(FRAMES)} frames`,
    );
  }
} catch (error) {
  console.error(`line-mixes probe: ${error.message}`);
  process.exitCode = 1;
} finally {
  rmSync(out, { recursive: true, force: true });
}
