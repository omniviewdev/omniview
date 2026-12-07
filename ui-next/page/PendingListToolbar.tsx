import { ListFilterBar, SearchField, type ListFilterBarField } from '@omniviewdev/kit';
import { useMemo } from 'react';
import type { ListFilterCatalog } from './definition';

const NONE = (): undefined => undefined;
const NOTHING = (): null => null;

/**
 * The search and filter lane of a list whose rows are on their way: the lane the loaded page draws, in the same place and at the same size, with the search and the filters
 * unavailable until the list can be searched. A list that is loading has no authority to filter by yet, so nothing here changes a filter or is remembered.
 */
export function PendingListToolbar<TRow>({ title, catalog, pinned }: {
  readonly title: string;
  readonly catalog: ListFilterCatalog<TRow>;
  readonly pinned: readonly string[];
}) {
  const fields = useMemo(() => catalog.fields.map(({ id, label, aliases, visual, description }): ListFilterBarField => ({ id, label, aliases, visual, description })), [catalog]);
  return (
    <ListFilterBar
      label={`Search and filter ${title}`}
      search={<SearchField label={`Search ${title}`} value="" onValueChange={NONE} pending />}
      fields={fields}
      pinned={pinned}
      primary={catalog.primary}
      pending
      onPinnedChange={NONE}
      renderEditor={NOTHING}
      onRemoveField={NONE}
      onClear={NONE}
    />
  );
}
