import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { isPlacementOf, PLACEMENTS, PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v1';
import { describe, expect, it } from 'vitest';

// The placement catalogue (`packages/omniviewdev-runtime/src/ui/extensions/placements.v1.json`) is the one place that says which places the host draws what plugins offer, and with what limits. `scripts/gen-placements.mjs` writes
// the two tables that read it, `placements.ts` for the runtime, the packager and this host, and `placements_gen.go` for Go. A file the generator would write differently, or a table that says other than the JSON, fails here and in
// `backend/pkg/plugin/extplace/placements_test.go`.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
const catalogue = JSON.parse(readFileSync(path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v1.json'), 'utf8')) as {
  readonly placements: ReadonlyArray<{
    readonly placement: string;
    readonly kind: string;
    readonly caps: { readonly surface: number; readonly contributor: number; readonly edgeWindow: number };
    readonly load: string;
    readonly orderable: boolean;
    readonly hideable: boolean;
  }>;
};

describe('the placement catalogue', () => {
  it('has the generated files it would write: a placement added or a cap changed in the JSON without running scripts/gen-placements.mjs is refused', () => {
    const run = spawnSync(process.execPath, [path.join(root, 'scripts/gen-placements.mjs'), '--check'], { cwd: root, encoding: 'utf8' });
    expect({ status: run.status, stderr: run.stderr }).toEqual({ status: 0, stderr: '' });
  });

  it('is the table the runtime and the authority read, entry for entry and in order', () => {
    expect(Object.keys(PLACEMENTS)).toEqual(catalogue.placements.map((entry) => entry.placement));
    for (const entry of catalogue.placements) {
      expect(PLACEMENTS[entry.placement as keyof typeof PLACEMENTS]).toEqual(entry);
    }
  });

  it('lists the placements of each kind the decoder checks a point against, and nothing a kind does not take', () => {
    for (const [kind, placements] of Object.entries(PLACEMENTS_BY_KIND)) {
      expect(placements).toEqual(catalogue.placements.filter((entry) => entry.kind === kind).map((entry) => entry.placement));
    }

    for (const entry of catalogue.placements) {
      for (const kind of Object.keys(PLACEMENTS_BY_KIND) as Array<keyof typeof PLACEMENTS_BY_KIND>) {
        expect(isPlacementOf(kind, entry.placement)).toBe(entry.kind === kind);
      }
    }

    expect(isPlacementOf('view', 'status-bar')).toBe(false);
    expect(isPlacementOf('view', undefined)).toBe(false);
  });
});
