import React from 'react';
import type { LinkedRowV2 } from '../ui/extensions/v2';
import type { QueryScope } from '../resource/v2/domain';
import type { HostRecord } from '../resource/v2/host';
import type { BindingProjection, HandleBinding, LentBinding } from './binding';
import { LentReaderContext, type LentPage } from './lentReader';
import { ReadsDoubleContext, type ReadsDouble } from './readsDouble';
import { failedState } from './state';
import { useRead, type BindingResult } from './useBinding';

// What a contributed view reads of the plugin whose page it is on. The view names a type, or a row it was given, and never a plugin, a connection or an address: `lent.ts` makes the read of them.

/**
 * The types of other plugins that `requires` of `plugin.yaml` asks for, by the operation that reads them. `ui/src/requires.gen.ts`, which is written from that file, adds its `get` and `enumerate`; without it there is none to list.
 */
export interface Requires {}

/** One type of another plugin, as `requires.gen.ts` has it: `useObjects(kubernetes.nodes)`. */
export type TypeValue = {
  readonly owner: string;
  readonly provider: string;
  readonly type: string;
};

type Readable<Operation extends string> = Requires extends Record<Operation, infer T> ? T : never;

/** A row to open: one of `linked`, or one that `useObjects` listed. */
export type ObjectRow = LinkedRowV2 | HostRecord;

/** How [useObjects] lists: what [useBinding] takes of the records it delivers, the dimensions it is narrowed to, and whether it follows the source. */
export type ObjectsOptions = BindingProjection & {
  readonly scope?: QueryScope;
  readonly updates?: 'ifSupported' | 'none';
};

const refusal = (message: string): BindingResult<undefined> => ({
  data: undefined,
  state: Object.freeze(failedState('UNSUPPORTED', undefined, message)),
  generation: 0,
  refresh: async () => undefined,
});

const elsewhere = refusal(
  "The hooks of a page read in a view that another plugin's page draws, and this is none.",
);
const group = Object.freeze({
  ...refusal('A group of types is not read: name one type of it.'),
  data: Object.freeze([]) as readonly HostRecord[],
});
const elsewhereList = Object.freeze({ ...elsewhere, data: group.data });
const unopened = Object.freeze(
  refusal(
    'This record says nothing of where it is: open a row of linked, or one that useObjects listed.',
  ),
);

/** The host's answer of a read. */
const useHost: ReadsDouble = (read, projection) => useRead(read, projection, true);

/** The read a hook asks for, answered by the host, or by the double of a test. */
function useLent(
  read: LentBinding | HandleBinding | undefined,
  projection: BindingProjection | undefined,
  stopped: BindingResult<unknown> | undefined,
): BindingResult<unknown> {
  // A double is there for a whole test tree or not at all, so the hooks of one draw keep their order.
  const useAnswer = React.useContext(ReadsDoubleContext) ?? useHost;
  const answered = useAnswer(stopped ? undefined : read, projection);
  // A result of its own for each call: the constant is every view's, and a plugin's copy of the runtime wraps what it is handed.
  return stopped ? { ...stopped } : answered;
}

const pageOf = (page: string | undefined): LentPage | undefined =>
  page === undefined ? undefined : (JSON.parse(page) as LentPage);

/** The object of the page that the view is on. Refused, never empty, on a view that is on no object. */
export function usePageObject(
  projection?: BindingProjection,
): BindingResult<HostRecord | undefined> {
  const reader = React.useContext(LentReaderContext);
  const page = pageOf(reader?.page);
  // With no connection the plugin's name says nothing, and the read says why: one is written that no plugin has.
  return useLent(
    { of: page?.plugin ?? '-', source: 'object' },
    projection,
    reader ? undefined : elsewhere,
  ) as BindingResult<HostRecord | undefined>;
}

/** The whole object of one row, of `linked` or of a list. With no row nothing is read, and the state is `idle`. */
export function useObject(
  row: ObjectRow | null | undefined,
  projection?: BindingProjection,
): BindingResult<HostRecord | undefined> {
  const reader = React.useContext(LentReaderContext);
  const page = pageOf(reader?.page);
  // Each member of the row is read once: what decides whose row it is is what is read.
  const linked = row && 'handle' in row ? { plugin: row.plugin, handle: row.handle } : undefined;
  const handle = linked ? linked.handle : row ? (row as HostRecord).target?.linked : undefined;
  // A linked row may be of the view's own plugin: that one is read as its own, by its handle. A listed row is always of the page's.
  const read: LentBinding | HandleBinding | undefined =
    handle === undefined
      ? undefined
      : linked && linked.plugin === reader?.contributor
        ? { source: 'object', plugin: reader.contributor, handle }
        : { of: linked ? linked.plugin : (page?.plugin ?? '-'), source: 'object', handle };
  const stopped = row && handle === undefined ? unopened : row && !reader ? elsewhere : undefined;
  return useLent(read, projection, stopped) as BindingResult<HostRecord | undefined>;
}

/** The objects of one type in the page's connection. The type is one that `requires` asks `enumerate` for. */
export function useObjects<const T extends TypeValue>(
  // A type that `plugin.yaml` asks no `enumerate` for is refused in words that say so.
  type: T &
    (T extends Readable<'enumerate'>
      ? unknown
      : 'requires of plugin.yaml asks no enumerate for this type') &
    (T extends { readonly type: `${string}*${string}` } ? never : unknown),
  options?: ObjectsOptions,
): BindingResult<readonly HostRecord[]> {
  const reader = React.useContext(LentReaderContext);
  const asked = type as TypeValue;
  const { scope, updates, ...projection } = options ?? {};
  const stopped = asked.type.includes('*') ? group : reader ? undefined : elsewhereList;
  return useLent(
    {
      of: asked.owner,
      source: 'resources',
      type: asked.type,
      ...(scope === undefined ? {} : { scope }),
      ...(updates === undefined ? {} : { updates }),
    },
    Object.keys(projection).length === 0 ? undefined : projection,
    stopped,
  ) as BindingResult<readonly HostRecord[]>;
}
