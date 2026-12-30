import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The new app writes a resource only through an action the host asks about and records: the host's apply or delete, or a plugin's action. The host's raw
// `resource.ServiceWrapper.Mutate` asks no one and leaves no run, so no source of the app or of the runtime names it.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const runtime = path.resolve(root, '../packages/omniviewdev-runtime/src');

function sources(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      return entry.name === 'node_modules' || entry.name === 'bindings' ? [] : sources(full);
    }

    return /\.tsx?$/.test(entry.name) &&
      !/\.test\.tsx?$/.test(entry.name) &&
      !entry.name.endsWith('.gen.ts')
      ? [full]
      : [];
  });
}

const RAW_WRITE = /\bMutate\b/;

describe('the app and the runtime', () => {
  it('never reach the raw resource write', () => {
    const files = [...sources(root), ...sources(runtime)];
    expect(files.length).toBeGreaterThan(100);
    const naming = files
      .filter((file) => RAW_WRITE.test(readFileSync(file, 'utf8')))
      .map((file) => path.relative(root, file));
    expect(naming).toEqual([]);
  });

  it('would see the raw write where its binding is generated', () => {
    const binding = path.join(
      runtime,
      'bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper.ts',
    );
    expect(RAW_WRITE.test(readFileSync(binding, 'utf8'))).toBe(true);
  });
});
