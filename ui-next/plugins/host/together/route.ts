import type { PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { PROVEN } from './proven';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import type { AreaKey, Route, TabRoute } from '../../../shell/core/tabs';

// The address of a list over several connections: the page of the plugin whose list it is, and in place of a connection the id of a set (`sets.ts`). The members are not in it: they change under a tab that stays where it is.

/** The name is the host's own: no page of a plugin has a parameter that starts so. */
const MEMBER = 'omniview.together';

/** The set that a page is of, also in a window without the new frame: it draws no such list, and keeps the tab for the one that does. */
export function togetherOf(route: TabRoute | undefined): string | undefined {
  if (route === undefined || route.kind !== undefined || route.plugin === HOST_PLUGIN) {
    return undefined;
  }

  const { [MEMBER]: id, connection } = route.params;
  return typeof id === 'string' && connection === undefined ? id : undefined;
}

export const togetherRoute = (plugin: string, page: string, id: string): Route => ({
  plugin,
  contribution: page,
  params: { [MEMBER]: id },
});

export const togetherArea = (id: string): AreaKey => JSON.stringify([MEMBER, id]);

/** What a list page gives the host to draw its list without the page's hook, over any number of connections. It is in no public type: the host reads it where a plugin sends it. */
export type ListRecords<TRow = unknown> = {
  /** Every part of a record's body that a row, its columns and its filters read. */
  readonly reads: readonly string[];
  readonly row: (record: never) => TRow;
  /** The columns that need nothing but the row. */
  readonly columns: readonly string[];
};

const texts = (value: unknown): value is readonly string[] =>
  Array.isArray(value) && value.every((one) => typeof one === 'string');

/** What names a column of the host: a list with a column of a plugin that is called so could say another connection than its own. */
export const HOST_COLUMN = 'omniview.';

/** The records of a page of a plugin, where its list was proven, it has them and they are of the form this host knows: a member that it does not know must be understood, so a page with one has none here. */
export function recordsOf(plugin: string, page: PageV1 | undefined): ListRecords | undefined {
  if (
    page?.kind !== 'filter-list' ||
    page.resourceType?.startsWith(`type:${plugin}/`) !== true ||
    !PROVEN.has(page.resourceType) ||
    page.definition.columns.some(({ id }) => id.startsWith(HOST_COLUMN))
  ) {
    return undefined;
  }

  const records: unknown = Reflect.get(page, 'records');
  if (typeof records !== 'object' || records === null) {
    return undefined;
  }

  const { reads, row, columns, ...others } = records as Record<string, unknown>;
  return texts(reads) &&
    typeof row === 'function' &&
    texts(columns) &&
    Object.keys(others).length === 0
    ? (records as ListRecords)
    : undefined;
}
