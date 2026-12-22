import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { decodeExtensionManifest } from '@omniviewdev/runtime/internal/extensions-v1';
import { describe, expect, it } from 'vitest';
import { isManifestShape, parseManifestJson } from '../../../packages/omniviewdev-runtime/src/ui/extensions/json';

// `extensions.v1.schema.json` is the one place that says which members a manifest has, of which types and within which bounds. `scripts/gen-extension-manifest.mjs` writes the table of it that the window's decoder
// reads (`manifest.gen.ts`) and the one the host's reads (`extmanifest/manifest_gen.go`). The cases of `manifest.cases.json` are decided here and by `extmanifest/decode_test.go`, so the two decide alike.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');

type Text = string | ReadonlyArray<string | readonly [string, number]>;
type Case = { readonly name: string; readonly shape: 'accept' | 'reject'; readonly window?: true; readonly manifest: Text };

const cases = JSON.parse(readFileSync(path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/manifest.cases.json'), 'utf8')) as readonly Case[];

function joined(text: Text): string {
  if (typeof text === 'string') {
    return text;
  }

  return text.map((piece) => (typeof piece === 'string' ? piece : Array.from({ length: piece[1] }, (_, index) => piece[0].replaceAll('#', String(index))).join(''))).join('');
}

function hasShape(text: string): boolean {
  let parsed: unknown;
  try {
    parsed = parseManifestJson(text);
  } catch {
    return false;
  }

  return isManifestShape(parsed);
}

function windowAccepts(text: string): boolean {
  try {
    decodeExtensionManifest('acme', text);
    return true;
  } catch {
    return false;
  }
}

describe('the schema of extensions.v1.json', () => {
  it('is what the generated tables of both languages hold', () => {
    const check = spawnSync(process.execPath, ['scripts/gen-extension-manifest.mjs', '--check'], { cwd: root, encoding: 'utf8' });

    expect(check.stderr).toBe('');
    expect(check.status).toBe(0);
  });

  it.each(cases.map((entry) => [entry.name, entry] as const))('decides the shape of %s', (_, entry) => {
    expect(hasShape(joined(entry.manifest))).toBe(entry.shape === 'accept');
  });

  // The host reads by shape what the window reads by every rule: a manifest the window runs has the shape, or the host would refuse what runs.
  it.each(cases.map((entry) => [entry.name, entry] as const))('has the shape of what the window accepts: %s', (_, entry) => {
    const text = joined(entry.manifest);
    const accepted = windowAccepts(text);

    if (entry.window) {
      expect(accepted).toBe(true);
    }

    if (accepted) {
      expect(entry.shape).toBe('accept');
    }
  });
});
