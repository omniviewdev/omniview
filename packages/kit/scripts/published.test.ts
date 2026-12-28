import { readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { checkPublished, type PublishedManifest } from './published.ts';

// The guard that keeps the examples out of the tarball, tested on its own: it has to see a shipped example for the build check that uses it to mean anything.

const manifest = JSON.parse(
  readFileSync(path.resolve(import.meta.dirname, '../package.json'), 'utf8'),
) as PublishedManifest;

describe('checkPublished', () => {
  it('accepts the package manifest as it is', () => {
    expect(checkPublished(manifest)).toEqual([]);
  });

  it('names an examples entry restored in publishConfig.exports (the negative control)', () => {
    const shipped = {
      ...manifest,
      publishConfig: {
        exports: {
          ...manifest.publishConfig.exports,
          './examples': manifest.exports['./examples'],
        },
      },
    };

    expect(checkPublished(shipped)).toEqual([
      'publishConfig.exports must be exports without "./examples"',
    ]);
  });

  it('names a public entry missing from publishConfig.exports: it would vanish from the tarball', () => {
    const { './theme': _theme, ...without } = manifest.publishConfig.exports;

    expect(checkPublished({ ...manifest, publishConfig: { exports: without } })).toEqual([
      'publishConfig.exports must be exports without "./examples"',
    ]);
  });

  it('names an examples exclusion removed from files (the negative control)', () => {
    const files = manifest.files.filter(
      (entry) => entry !== '!dist/types/src/components/**/*.examples.d.ts',
    );

    expect(checkPublished({ ...manifest, files })).toEqual([
      'files must exclude dist/types/src/components/**/*.examples.d.ts: examples are development-only',
    ]);
  });
});
