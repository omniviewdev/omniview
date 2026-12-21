import { appendFileSync, mkdtempSync, rmSync, statSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, expect, it, vi } from 'vitest';
import { buildCache } from './buildCache.ts';

const root = path.resolve(import.meta.dirname, '..');
afterEach(() => vi.unstubAllEnvs());

it('never reuses results from a different toolchain or damaged snapshot, and drops removed modules', () => {
  const directory = mkdtempSync(path.join(os.tmpdir(), 'kit-cache-'));
  try {
    vi.stubEnv('OMNIVIEW_VITE_CACHE_DIRECTORY', directory);
    vi.stubEnv('OMNIVIEW_BUILD_OUTPUT_DIRECTORY', path.join(directory, 'stage'));
    const config = path.join(directory, 'config');
    const file = path.join(directory, 'kit-test.cache');
    const open = () => buildCache<string>(root, 'test', [config]);
    appendFileSync(config, 'initial');
    const first = open();
    first?.set('keep', 'current');
    first?.set('remove', 'old');
    first?.save();
    const next = open();
    expect(next?.get('keep')).toBe('current');
    next?.save();
    const before = statSync(file);
    const warm = open();
    expect(warm?.get('remove')).toBeUndefined();
    expect(warm?.get('keep')).toBe('current');
    warm?.save();
    expect(statSync(file).ino).toBe(before.ino);
    appendFileSync(config, 'changed');
    expect(open()?.get('keep')).toBeUndefined();
    const updated = open();
    updated?.set('keep', 'new');
    updated?.save();
    appendFileSync(file, 'damaged');
    expect(open()?.get('keep')).toBeUndefined();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});
