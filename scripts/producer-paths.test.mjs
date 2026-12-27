import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

const scripts = path.dirname(fileURLToPath(import.meta.url));
function run(script, cwd, environment, ...args) {
  const child = spawnSync(process.execPath, [path.join(scripts, script), ...args], {
    cwd, env: { ...process.env, ...environment }, encoding: 'utf8',
  });
  assert.ifError(child.error);
  assert.equal(child.status, 0, child.stderr);
}

