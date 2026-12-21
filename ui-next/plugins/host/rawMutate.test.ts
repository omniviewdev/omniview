import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The new app writes a resource only through an action the host asks about and records: the host's apply or delete, or a plugin's action. The runtime's raw
// `Mutate` (the old app's `resource.ServiceWrapper.Mutate`, its `useResource` and `useResourceMutations` hooks) asks no one and leaves no run, so no source
// of the new app names it.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');

function sources(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      return entry.name === 'node_modules' ? [] : sources(full);
    }

    return /\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) && !entry.name.endsWith('.gen.ts') ? [full] : [];
  });
}

const RAW_WRITE = /\bMutate\b|\buseResourceMutations\b|\buseResource\b|hooks\/resource\/useResource\b|\bresource\.ServiceWrapper\b|pkg\/plugin\/resource\/servicewrapper/;

describe('the new app', () => {
  it('never reaches the runtime\'s raw resource write', () => {
    const files = sources(root);
    expect(files.length).toBeGreaterThan(100);
    const naming = files.filter((file) => RAW_WRITE.test(readFileSync(file, 'utf8'))).map((file) => path.relative(root, file));
    expect(naming).toEqual([]);
  });

  it('would see the raw write where the runtime declares it', () => {
    const runtime = path.resolve(root, '../packages/omniviewdev-runtime/src');
    for (const file of ['hooks/resource/useResourceMutations.ts', 'hooks/resource/useResource.ts', 'resource/v2/client.ts']) {
      expect(RAW_WRITE.test(readFileSync(path.join(runtime, file), 'utf8'))).toBe(true);
    }
  });
});
