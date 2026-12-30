import { createHash, hash, randomUUID } from 'node:crypto';
import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';

// Keep one generation per operation, outside both the checkout and staged dist. Only
// pure, per-file computations belong here, never resolution, linking, or validation.
export function buildCache<T>(root: string, name: string, inputs: string[]) {
  const directory = process.env.OMNIVIEW_VITE_CACHE_DIRECTORY;
  if (!directory || !process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY) {
    return;
  }

  const file = path.join(directory, `kit-${name}.cache`);
  const seed = createHash('sha256').update(
    JSON.stringify([process.version, process.env.NODE_ENV, process.env.BABEL_ENV]),
  );
  for (const input of [
    '../../pnpm-lock.yaml',
    'package.json',
    'scripts/buildCache.ts',
    ...inputs,
  ]) {
    seed.update(hash('sha256', readFileSync(path.resolve(root, input))));
  }

  let previous = new Map<string, T>();
  try {
    const contents = readFileSync(file, 'utf8');
    const payload = contents.slice(64);
    if (seed.copy().update(payload).digest('hex') === contents.slice(0, 64)) {
      previous = new Map(JSON.parse(payload) as Array<[string, T]>);
    }
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') {
      throw error;
    }
  }

  const current = new Map<string, T>();
  let changed = false;
  return {
    get(key: string) {
      const hit = previous.get(key);
      if (hit !== undefined) {
        current.set(key, hit);
      }

      return hit;
    },
    set(key: string, value: T) {
      current.set(key, value);
      changed = true;
    },
    save() {
      if (!changed && current.size === previous.size) {
        return;
      }

      const payload = JSON.stringify([...current]);
      mkdirSync(directory, { recursive: true });
      const temp = `${file}.${randomUUID()}`;
      try {
        writeFileSync(temp, seed.copy().update(payload).digest('hex') + payload, { flag: 'wx' });
        renameSync(temp, file);
      } finally {
        rmSync(temp, { force: true });
      }
    },
  };
}
