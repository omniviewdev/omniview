import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  decodeExtensionManifest,
  loadOutletTests,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import { parseManifestJson } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/json';
import { isManifestShape } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/newer';
import type { RawManifest } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/manifest.gen';

// `extensions.v2.schema.json` is the one place that says which members a manifest has, of which types and within which bounds. `scripts/gen-extension-manifest.mjs` writes the table of it that the window's decoder
// reads (`manifest.gen.ts`) and the one the host's reads (`extmanifest/manifest_gen.go`). The cases of `manifest.cases.json` are decided here and by `extmanifest/decode_test.go`, so the two decide alike.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');

type Text = string | ReadonlyArray<string | readonly [string, number]>;
type Written = {
  readonly name: string;
  readonly shape: 'accept' | 'reject';
  readonly window?: boolean;
  readonly manifest?: Text;
  readonly base?: string;
  readonly replace?: readonly [Text, Text];
};
type Case = {
  readonly name: string;
  readonly shape: 'accept' | 'reject';
  readonly window?: boolean;
  readonly text: string;
};

const written = JSON.parse(
  readFileSync(
    path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/manifest.cases.json'),
    'utf8',
  ),
) as readonly Written[];

function joined(text: Text): string {
  if (typeof text === 'string') {
    return text;
  }

  return text
    .map((piece) =>
      typeof piece === 'string'
        ? piece
        : Array.from({ length: piece[1] }, (_, index) =>
            piece[0].replaceAll('#', String(index)),
          ).join(''),
    )
    .join('');
}

/** Every case with its text: its own, or that of the earlier case it names as its `base` with one text `replace`d, wherever it stands. */
function read(): readonly Case[] {
  const named = new Map<string, string>();
  return written.map(({ name, shape, window, manifest, base, replace }) => {
    let text = joined(manifest ?? '');
    if (base !== undefined && replace !== undefined) {
      const held = named.get(base) ?? '';
      const old = joined(replace[0]);
      if (!held.includes(old)) {
        throw new Error(`${name}: ${base} does not hold what it replaces`);
      }

      text = held.replaceAll(old, () => joined(replace[1]));
    }

    named.set(name, text);
    return { name, shape, window, text };
  });
}

const cases = read();
const outlet = await loadOutletTests();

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
    decodeExtensionManifest('acme', text, outlet);
    return true;
  } catch {
    return false;
  }
}

describe('the schema of extensions.v2.json', () => {
  it('is what the generated tables of both languages hold', () => {
    const check = spawnSync(process.execPath, ['scripts/gen-extension-manifest.mjs', '--check'], {
      cwd: root,
      encoding: 'utf8',
    });

    expect(check.stderr).toBe('');
    expect(check.status).toBe(0);
  });

  it.each(cases.map((entry) => [entry.name, entry] as const))(
    'decides the shape of %s',
    (_, entry) => {
      expect(hasShape(entry.text)).toBe(entry.shape === 'accept');
    },
  );

  // The shape holds types and bounds and requires no member, and so does the type it narrows to (the type check holds the second half).
  it('narrows to a type that requires no member either', () => {
    const nothing: RawManifest = {};

    expect(isManifestShape(nothing)).toBe(true);
  });

  // The host reads by shape what the window reads by every rule: a manifest the window runs has the shape, or the host would refuse what runs. A case that says
  // whether the window takes it is a whole manifest with at most one thing over a rule, so that the rule alone decides it.
  it.each(cases.map((entry) => [entry.name, entry] as const))(
    'has the shape of what the window accepts: %s',
    (_, entry) => {
      const accepted = windowAccepts(entry.text);

      if (entry.window !== undefined) {
        expect(accepted).toBe(entry.window);
      }

      if (accepted) {
        expect(entry.shape).toBe('accept');
      }
    },
  );
});
