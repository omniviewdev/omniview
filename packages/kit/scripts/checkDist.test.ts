import { spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';

const script = path.resolve(import.meta.dirname, 'check-dist.ts');
let staged = '';

beforeEach(async () => {
  staged = await mkdtemp(path.join(os.tmpdir(), 'kit-check-dist-'));
});

afterEach(async () => {
  await rm(staged, { recursive: true, force: true });
});

describe('check-dist', () => {
  // The negative control of the staged build: a check that ignored the variable would read the package's own dist, which the build before it wrote, and pass.
  it('checks the directory a managed workspace stages the build in: an empty one fails, and it is that one it reads', { timeout: 30_000 }, () => {
    const result = spawnSync(process.execPath, [script], { env: { ...process.env, OMNIVIEW_BUILD_OUTPUT_DIRECTORY: staged }, encoding: 'utf8' });

    expect(result.status).not.toBe(0);
    expect(result.stderr).toContain(staged);
  });
});
