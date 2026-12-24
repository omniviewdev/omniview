import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { outputDirectory } from './outputDirectory.ts';

const root = path.resolve('/package/kit');

afterEach(() => {
  vi.unstubAllEnvs();
});

describe('outputDirectory', () => {
  it('is dist of the package when no workspace names a directory', () => {
    vi.stubEnv('OMNIVIEW_BUILD_OUTPUT_DIRECTORY', undefined);

    expect(outputDirectory(root)).toBe(path.join(root, 'dist'));
  });

  it('is dist of the package for a variable that is empty, as the runtime and the Vite plugin read it', () => {
    vi.stubEnv('OMNIVIEW_BUILD_OUTPUT_DIRECTORY', '');

    expect(outputDirectory(root)).toBe(path.join(root, 'dist'));
  });

  it('is the directory the workspace names, wherever it is', () => {
    const staged = path.resolve('/workspace/.omniview-dev/stage/kit');
    vi.stubEnv('OMNIVIEW_BUILD_OUTPUT_DIRECTORY', staged);

    expect(outputDirectory(root)).toBe(staged);
  });

  it('reads a relative directory from the package, as Vite reads its own outDir', () => {
    vi.stubEnv('OMNIVIEW_BUILD_OUTPUT_DIRECTORY', 'out/kit');

    expect(outputDirectory(root)).toBe(path.join(root, 'out/kit'));
  });
});
