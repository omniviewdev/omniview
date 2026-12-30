// @vitest-environment node
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { generate, repository, surfaces } from './contract-index.ts';
import {
  approvedRemovals,
  contractSurface,
  type OwnerApprovedRemoval,
  type Snapshot,
} from './surface.ts';

const identity = surfaces.find(({ id }) => id === 'host/ui-runtime@2') as (typeof surfaces)[number];
/** The runtime's surface as the table reads it, with `text` as its API report. */
const runtimeSurface = (
  text: string,
  previous?: Snapshot,
  removals?: readonly OwnerApprovedRemoval[],
): Snapshot =>
  contractSurface(
    identity,
    identity.items({
      ...repository,
      read: (file) =>
        file === 'packages/omniviewdev-runtime/api/ui-v2.api.md' ? text : repository.read(file),
    }),
    previous,
    removals,
  );

function report(declarations: string): string {
  return `## API Report File for "@omniviewdev/runtime"\n\n\`\`\`ts\n${declarations}\n\`\`\`\n`;
}

describe('the published UI runtime contract', () => {
  const api = readFileSync(new URL('../api/ui-v2.api.md', import.meta.url), 'utf8');
  const snapshot = new URL(
    '../../../backend/internal/contractindex/snapshots/host__ui-runtime@2.json',
    import.meta.url,
  );
  const committed: Snapshot = JSON.parse(readFileSync(snapshot, 'utf8'));

  it('regenerates the committed snapshot from the complete API report', () => {
    expect(runtimeSurface(api, committed)).toStrictEqual(committed);
  });

  it('records the approved removal, and refuses every other removal', () => {
    const keys = committed.items.map(({ key }) => key);
    expect(
      keys.filter((key) =>
        /^(?:export|member):(?:useResources|UseResourcesOptions|AcquiredResourcePage)\b/.test(key),
      ),
    ).toStrictEqual([]);
    const gone = {
      ...committed,
      items: [...committed.items, { key: 'export:RemovedLater', since: committed.revision }],
    };
    expect(() => runtimeSurface(api, gone)).toThrow('export:RemovedLater');
  });

  // The snapshot as it was at revision 12, before the removal: the three exports, with a member each, beside names that only share their prefix.
  describe('the approval of the useResources removal against the revision-12 snapshot', () => {
    // An approval applies to the revision it names, so only this one is asked of this snapshot.
    const approval = approvedRemovals.filter(
      ({ surface, revision }) => surface === 'host/ui-runtime@2' && revision === 13,
    );
    const named = ['useResources', 'UseResourcesOptions', 'AcquiredResourcePage'];
    const similar = ['useResourcesX', 'AcquiredResourcePageInfo'];
    const before: Snapshot = {
      ...committed,
      revision: 12,
      items: [
        // Revision 12 held nothing that a later revision added.
        ...committed.items.filter(({ since }) => since <= 12),
        ...[...named, ...similar].flatMap((name) => [
          { key: `export:${name}`, since: 1 },
          { key: `member:${name}.field`, since: 1 },
        ]),
      ],
    };
    // The committed API report plus the declarations that the next report still holds.
    const reportWith = (kept: readonly string[]): string => {
      const close = api.lastIndexOf('\n```');
      return `${api.slice(0, close)}\n${kept.map((name) => `export interface ${name} { field: string }`).join('\n')}${api.slice(close)}`;
    };

    it('permits the three names, with their members, and nothing else', () => {
      const next = runtimeSurface(reportWith(similar), before, approval);
      expect(next.revision).toBe(13);
      const keys = next.items.map(({ key }) => key);
      expect(keys).toStrictEqual(expect.arrayContaining(similar.map((name) => `export:${name}`)));
      expect(
        keys.filter((key) =>
          named.some((name) => key === `export:${name}` || key.startsWith(`member:${name}.`)),
        ),
      ).toStrictEqual([]);
    });

    it.each(similar)('refuses the removal of %s, which the list does not name', (name) => {
      expect(() =>
        runtimeSurface(reportWith(similar.filter((other) => other !== name)), before, approval),
      ).toThrow(`export:${name}`);
    });
  });

  it('exposes the graph helpers, lenses and edge fields', () => {
    const keys = committed.items.map(({ key }) => key);
    expect(keys).toEqual(
      expect.arrayContaining([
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
      ]),
    );
  });
});

describe('runtime surface items', () => {
  it('lists public members once and exposes instance members but not static methods on exported values', () => {
    const surface = runtimeSurface(
      report(`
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
    `),
    );
    expect(surface).toStrictEqual({
      id: 'host/ui-runtime@2',
      native: '@omniviewdev/runtime/ui/v2',
      direction: 'provided',
      kind: ['ts', 'shared-module'],
      revision: 0,
      digest: expect.stringMatching(/^sha256:[0-9a-f]{64}$/),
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
        'member:Result.data.value',
        'member:Result.error',
        'member:Result.id',
        'member:Result.ok',
        'member:Store.last_result',
        'member:Store.open',
        'member:current.last_result',
      ].map((key) => ({ key, since: 0 })),
    });
  });

  const original = report(
    'export interface Row { id: string; label?: string; } export const row: Row;',
  );

  it('bumps once per addition batch and preserves every earlier introduction revision', () => {
    const initial = runtimeSurface(report('export interface Row { id: string; }'));
    const expanded = runtimeSurface(original, initial, []);
    expect(expanded.revision).toBe(initial.revision + 1);
    const withSelect = report(
      'export interface Row { id: string; label?: string; select?(): void; } export const row: Row;',
    );
    const latest = runtimeSurface(withSelect, expanded, []);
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
    const reordered = report(
      'export const row: Row; export interface Row { label?: string; id: string; }',
    );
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
    expect(runtimeSurface(formatted, previous, [])).toStrictEqual(previous);
  });

  it.each([
    ['export:row', 'export interface Row { id: string; label?: string; }'],
    [
      'member:Row.label',
      'export interface Row { id: string; name?: string; } export const row: Row;',
    ],
  ])('rejects removal of %s under the same major', (key, declarations) => {
    const previous = runtimeSurface(original);
    expect(() => runtimeSurface(report(declarations), previous, [])).toThrow(key);
  });
});

it('refuses a host-supplied mark that names no type of the surface', () => {
  const marked = { ...identity, direction: 'produced' as const, hostSupplied: ['Gone'] };
  expect(() => contractSurface(marked, identity.items(repository))).toThrow(
    'Gone is marked as host-supplied',
  );
});

describe('every reachable shape', () => {
  const nested = report(`
    interface Hidden { kept: { deep: string }; }
    export function use(options: { wide?: boolean }): Promise<{ rows: readonly { id: string }[]; next(): Hidden }>;
  `);

  it('lists the members of unexported types, parameters, results and objects inside them', () => {
    expect(runtimeSurface(nested).items.map(({ key }) => key)).toStrictEqual([
      'export:use',
      'member:Hidden.kept',
      'member:Hidden.kept.deep',
      'member:use.().next',
      'member:use.().rows',
      'member:use.().rows.id',
      'member:use.(0).wide',
    ]);
  });

  it('lists what a utility type gives, and nothing that it leaves out of its input', () => {
    const projected = report(`
      export type Kept = Pick<{ keep: { deep: string }; drop: { gone: string } }, 'keep'>;
      export type Loose = Partial<{ a: { b: string } }>;
      export type Named = Record<'k', { x: string }>;
      export type Listed = Readonly<ReadonlyArray<{ id: string }>>;
      export type Open = Readonly<Record<string, { y: string }>>;
    `);
    expect(
      runtimeSurface(projected)
        .items.map(({ key }) => key)
        .filter((key) => key.startsWith('member:')),
    ).toStrictEqual([
      'member:Kept.keep',
      'member:Kept.keep.deep',
      'member:Listed.id',
      'member:Loose.a',
      'member:Loose.a.b',
      'member:Named.k',
      'member:Named.k.x',
      'member:Open.y',
    ]);
  });

  it('lists the named keys of a mapped type written inside a member, and the template of one with open keys', () => {
    const mapped = report(`
      export type Inline = { head: { readonly [K in 'name' | 'added']: string } };
      export type Deep = { head: { readonly [K in 'one']?: { x: string } } };
      export type Open = { head: { readonly [K in string]: { y: string } } };
      export type Generic<N extends string> = { head: { readonly [K in N]: { z: string } } };
    `);
    expect(
      runtimeSurface(mapped)
        .items.map(({ key }) => key)
        .filter((key) => key.startsWith('member:')),
    ).toStrictEqual([
      'member:Deep.head',
      'member:Deep.head.one',
      'member:Deep.head.one.x',
      'member:Generic.head',
      'member:Generic.head.z',
      'member:Inline.head',
      'member:Inline.head.added',
      'member:Inline.head.name',
      'member:Open.head',
      'member:Open.head.y',
    ]);
  });

  it.each([
    ['member:Hidden.kept.deep', 'deep: string', 'other?: never'],
    ['member:use.().rows.id', 'id: string', ''],
  ])('rejects the removal of %s', (key, from, to) => {
    expect(() =>
      runtimeSurface(
        report(nested.split('```ts\n')[1].split('\n```')[0].replace(from, to)),
        runtimeSurface(nested),
        [],
      ),
    ).toThrow(key);
  });
});

describe('owner-approved removals', () => {
  const withoutRow = report('export interface Row { id: string; label?: string; }');
  const previous = runtimeSurface(
    report('export interface Row { id: string; label?: string; } export const row: Row;'),
  );
  const approval: OwnerApprovedRemoval = {
    surface: 'host/ui-runtime@2',
    exports: ['row'],
    pr: 1,
    reason: 'The owner chose to remove it in place.',
    revision: previous.revision + 1,
  };

  it('permits the listed export and its members, and moves the revision once', () => {
    const next = runtimeSurface(withoutRow, previous, [approval]);
    expect(next.revision).toBe(approval.revision);
    expect(next.items.map(({ key }) => key)).toStrictEqual([
      'export:Row',
      'member:Row.id',
      'member:Row.label',
    ]);
    expect(runtimeSurface(withoutRow, next, [approval])).toStrictEqual(next);
  });

  it('permits one member of an owner that stays, with what is inside it, and nothing beside it', () => {
    const full = runtimeSurface(
      report('export interface Row { id: string; label?: { text: string }; }'),
    );
    const one: OwnerApprovedRemoval = {
      ...approval,
      exports: ['Row.label'],
      revision: full.revision + 1,
    };
    const next = runtimeSurface(report('export interface Row { id: string; }'), full, [one]);
    expect(next.items.map(({ key }) => key)).toStrictEqual(['export:Row', 'member:Row.id']);
    expect(() =>
      runtimeSurface(report('export interface Row { label?: { text: string }; }'), full, [one]),
    ).toThrow('Row.label');
    expect(() =>
      runtimeSurface(report('export interface Row { x?: number; }'), full, [one]),
    ).toThrow();
    expect(() =>
      runtimeSurface(report('export interface Row { id: string; }'), full, [
        { ...one, exports: ['Row.never'] },
      ]),
    ).toThrow('Row.never');
  });

  it('refuses a removal that is not listed, even beside a listed one', () => {
    expect(() => runtimeSurface(withoutRow, previous, [])).toThrow('export:row');
    expect(() =>
      runtimeSurface(report('export interface Row { id: string; }'), previous, [approval]),
    ).toThrow('member:Row.label');
    const listedOther = report('export interface Row { id: string; label?: string; }');
    expect(() =>
      runtimeSurface(listedOther, previous, [{ ...approval, exports: ['Row'] }]),
    ).toThrow();
  });

  it('refuses an entry that is stale', () => {
    const exists = report(
      'export interface Row { id: string; label?: string; } export const row: Row;',
    );
    expect(() => runtimeSurface(exists, previous, [approval])).toThrow('row');
    expect(() =>
      runtimeSurface(withoutRow, previous, [{ ...approval, exports: ['row', 'never'] }]),
    ).toThrow('never');
    expect(() => generate(repository, [{ ...approval, surface: 'host/other@2' }])).toThrow(
      'host/other@2',
    );
    expect(() =>
      runtimeSurface(withoutRow, previous, [{ ...approval, revision: approval.revision + 1 }]),
    ).toThrow('revision');
    const spent = runtimeSurface(withoutRow, previous, [approval]);
    expect(() => runtimeSurface(exists, spent, [approval])).toThrow('row');
  });

  it('records every entry with the surface, its exports, a pull request and a reason', () => {
    for (const entry of approvedRemovals) {
      expect(surfaces.map(({ id }) => id)).toContain(entry.surface);
      expect(entry.exports.length).toBeGreaterThan(0);
      expect(Number.isSafeInteger(entry.pr) && entry.pr > 0).toBe(true);
      expect(entry.reason).toMatch(/^[^\n]+$/);
    }
  });
});
