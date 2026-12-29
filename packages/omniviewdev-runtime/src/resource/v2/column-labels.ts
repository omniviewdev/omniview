import { Call } from '@wailsio/runtime';

// The read behind a column that another plugin adds to a list. It is a module of its own, called by name, so that what draws the column reaches this read and nothing else of the resource service.

/** What the host says of one label of a row. `value` is there for the state `value` alone. */
export type ColumnLabel = {
  readonly state: 'value' | 'none' | 'unknown' | 'refused';
  readonly value?: string;
};
/** What the host holds of a row: the incarnation of the object it read, and one label for each asked. */
export type ColumnLabelRow = {
  readonly incarnation?: string;
  readonly labels: readonly ColumnLabel[];
};

/** The labels of rows of a list, as the host holds them: one row for each key and in their order, `null` for a row it does not hold. At most 1,000 rows and 8 labels in a call. */
export async function columnLabels(
  pluginID: string,
  connectionID: string,
  resourceType: string,
  labels: readonly string[],
  keys: readonly string[],
): Promise<ReadonlyArray<ColumnLabelRow | null>> {
  return await (Call.ByName(
    'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.ColumnLabels',
    pluginID,
    connectionID,
    resourceType,
    labels,
    keys,
  ) as Promise<ReadonlyArray<ColumnLabelRow | null>>);
}
