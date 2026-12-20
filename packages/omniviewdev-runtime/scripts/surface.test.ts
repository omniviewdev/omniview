// @vitest-environment node
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { runtimeSurface, type RuntimeSurface } from './surface.ts';

function report(declarations: string): string {
  return `## API Report File for "@omniviewdev/runtime"\n\n\`\`\`ts\n${declarations}\n\`\`\`\n`;
}

describe('the published UI runtime contract', () => {
  const api = readFileSync(new URL('../api/ui-v2.api.md', import.meta.url), 'utf8');
  const snapshot = new URL('../contract/snapshots/host-ui-runtime@2.json', import.meta.url);
  const committed: RuntimeSurface = JSON.parse(readFileSync(snapshot, 'utf8'));

  it('regenerates the committed snapshot from the complete API report', () => {
    expect(runtimeSurface(api, committed)).toStrictEqual(committed);
  });

  it('exposes the graph helpers, lenses and edge fields', () => {
    const keys = committed.items.map(({ key }) => key);
    expect(keys).toEqual(expect.arrayContaining([
      'export:sceneOf',
      'export:sameNeighbourhood',
      'export:settledMillis',
      'export:graphAttributes',
      'export:graphLenses',
      'export:GraphLens',
      'export:GraphGroupBy',
      'member:GraphLens.spine',
      'member:GraphGroupBy.dimension',
      'member:SceneOptions.lens',
      'member:ReadEdge.sense',
      'member:ReadEdge.origin',
      'member:ReadEdge.via',
    ]));
  });
});

describe('runtime surface items', () => {
  it('lists public members once and exposes instance members but not static methods on exported values', () => {
    const surface = runtimeSurface(report(`
      import type { Input } from 'external';
      interface Internal { secret: string; }
      export interface Reader { read(input: Input): Result; readonly id?: string; }
      export type Result = { id: string } & ({ ok: true; data: { value: string } } | { ok: false; error: string });
      export class Store {
        private cache: Internal;
        "last_result"?: Result;
        static open(): Store;
      }
      export enum Mode { Live = 'live', Saved = 'saved' }
      export function lookup(key: string): Reader;
      export function lookup(key: number): Reader;
      export const current: Store;
    `));
    expect(surface).toStrictEqual({
      id: 'host/ui-runtime@2',
      native: '@omniviewdev/runtime/ui/v2',
      direction: 'provided',
      kind: ['ts'],
      revision: 0,
      items: [
        'export:Mode',
        'export:Reader',
        'export:Result',
        'export:Store',
        'export:current',
        'export:lookup',
        'member:Mode.Live',
        'member:Mode.Saved',
        'member:Reader.id',
        'member:Reader.read',
        'member:Result.data',
        'member:Result.error',
        'member:Result.id',
        'member:Result.ok',
        'member:Store.last_result',
        'member:Store.open',
        'member:current.last_result',
      ].map((key) => ({ key, since: 0 })),
    });
  });

  const original = report('export interface Row { id: string; label?: string; } export const row: Row;');

  it('bumps once per addition batch and preserves every earlier introduction revision', () => {
    const initial = runtimeSurface(report('export interface Row { id: string; }'));
    const expanded = runtimeSurface(original, initial);
    expect(expanded.revision).toBe(initial.revision + 1);
    const withSelect = report('export interface Row { id: string; label?: string; select?(): void; } export const row: Row;');
    const latest = runtimeSurface(withSelect, expanded);
    expect(latest.revision).toBe(expanded.revision + 1);
    expect(latest.items).toStrictEqual([
      { key: 'export:Row', since: initial.revision },
      { key: 'export:row', since: expanded.revision },
      { key: 'member:Row.id', since: initial.revision },
      { key: 'member:Row.label', since: expanded.revision },
      { key: 'member:Row.select', since: latest.revision },
      { key: 'member:row.id', since: expanded.revision },
      { key: 'member:row.label', since: expanded.revision },
      { key: 'member:row.select', since: latest.revision },
    ]);
  });

  it('orders keys independently of declaration and member order', () => {
    const reordered = report('export const row: Row; export interface Row { label?: string; id: string; }');
    expect(runtimeSurface(reordered)).toStrictEqual(runtimeSurface(original));
  });

  it('does not advance the revision for whitespace, comments or line endings', () => {
    const formatted = report(`
      // @public
      export interface Row {
        id: string;
        // (undocumented)
        label?: string;
      }
      export const row: Row;
    `).replaceAll('\n', '\r\n');
    const previous = runtimeSurface(original);
    expect(runtimeSurface(formatted, previous)).toStrictEqual(previous);
  });

  it.each([
    ['export:row', 'export interface Row { id: string; label?: string; }'],
    ['member:Row.label', 'export interface Row { id: string; name?: string; } export const row: Row;'],
  ])('rejects removal of %s under the same major', (key, declarations) => {
    const previous = runtimeSurface(original);
    expect(() => runtimeSurface(report(declarations), previous)).toThrow(key);
  });
});
