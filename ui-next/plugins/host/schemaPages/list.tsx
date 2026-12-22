import { CellView, IdentityCell, isStatusRole, MissingValue, type Cell, type DataTableColumn } from '@omniviewdev/kit';
import type { ContextV1, ContributionV1, ListPageV1, ListPageViewV1, ListSource, ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  listSourceStateOf, typeVisualKey, useBinding, useConnectionReadiness, useResolvedResourceTarget, useResourceTypes,
  type BindingProjection, type ColumnHint, type FieldPath, type HostRecord, type ReadTarget, type ResourceType, type TypePresentation, type TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState, type ReactElement } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { useReportSettled } from '../../../shell';
import { fitsUtf8 } from '../../../shell/core/tabs/json';
import { SelectionCleared } from '../pageSelection';
import { PlaceholderPage } from '../PlaceholderPage';
import { listedByHost } from './claims';

// The host's list of a type that no page of its plugin claims. It is a list page like a plugin's, made from the plugin's catalog, and drawn by the host's own list machinery, so search, sort, selection, the row menu of the host's catalog and the
// keyboard are those of every list. It reads the catalog, the target of the type and one view of its records that names the fields it draws, and never a schema.
//
// The columns that identify a row are the name, the dimensions that identify an object and, where the type says where its creation time is, the age; the columns the type hints at follow. The view takes of a body only what those columns draw, and of
// a record that its source read only partly the hinted columns draw nothing. A hint is a value the host may stop vouching for: the set is fixed when the visit begins, from a catalog that is not being read, and a hint that is withdrawn takes its
// column away at once. None is added until the page is visited again.
//
// What a record holds is plugin data. A path is walked over own data members alone (no getter is run, no member of a prototype is found), a value that is no scalar of the kind the column draws is a dash, a long text is cut by the host's rules, and
// every text is drawn as text.

/** From this width of the window on, a column hinted for wide screens is shown; under it the person can still choose it from the Columns command. */
const WIDE_WINDOW = 1440;

/** The most a pointer of a projection holds, and the most the pointers of one hold together: the host refuses a projection over its caps, and with it the list. */
const POINTER_BYTES = 512;
const PROJECTION_BYTES = 15 * 1024;

const FIXED_WIDTHS: Readonly<Partial<Record<ColumnHint['cell'], number>>> = { number: 96, bool: 88, age: 80, time: 176 };

/** A member that is the value's own data: `undefined` for a member of a prototype, for an accessor, which is not run, and for a value that holds none. */
const own = (value: unknown, name: string): unknown => (typeof value === 'object' && value !== null ? Object.getOwnPropertyDescriptor(value, name)?.value : undefined);

function valueAt(body: unknown, path: FieldPath): unknown {
  let at = body;
  for (const name of path) {
    if (own(at, 'kind') !== 'map') {
      return undefined;
    }

    at = own(own(at, 'value'), name);
  }

  return at;
}

/** A scalar of the record as text; nothing for a list, a map, a null, an absent member and an empty text. */
function scalarText(value: unknown): string | undefined {
  const scalar = own(value, 'value');
  switch (own(value, 'kind')) {
    case 'string': case 'int64': case 'uint64': case 'timestamp': return typeof scalar === 'string' && scalar !== '' ? scalar : undefined;
    case 'bool': return typeof scalar === 'boolean' ? String(scalar) : undefined;
    case 'double': return typeof scalar === 'number' && Number.isFinite(scalar) ? String(scalar) : undefined;
    default: return undefined;
  }
}

/** A date and a time of day, as RFC 3339 writes them. `Date.parse` alone reads far more, such as a bare number, as an instant. */
const INSTANT = /^\d{4}-\d{2}-\d{2}T/;

function cellAt(value: unknown, cell: ColumnHint['cell'], roles: TypePresentation['statusRoles']): Cell | undefined {
  const text = scalarText(value);
  if (text === undefined) {
    return undefined;
  }

  const kind = own(value, 'kind');
  switch (cell) {
    case 'text': return { kind: 'text', text: clipText(text, CELL_LIMITS.text) };
    case 'number': {
      if (kind !== 'int64' && kind !== 'uint64' && kind !== 'double') {
        return undefined;
      }

      // An integer a number cannot hold exactly is said by its digits.
      const amount = Number(text);
      return kind === 'double' || Number.isSafeInteger(amount) ? { kind: 'number', value: amount } : { kind: 'text', text, mono: true };
    }

    case 'bool': return kind === 'bool' ? { kind: 'bool', value: text === 'true' } : undefined;
    case 'age': case 'time': {
      const at = (kind === 'timestamp' || kind === 'string') && INSTANT.test(text) ? Date.parse(text) : Number.NaN;
      return Number.isFinite(at) ? { kind: cell, at } : undefined;
    }

    case 'status': {
      const role = own(roles, text);
      return { kind: 'status', label: clipText(text, CELL_LIMITS.word), role: typeof role === 'string' && isStatusRole(role) ? role : 'info' };
    }
  }
}

/** The words of a cell, for the search, the sort and the measure of a column. An instant has none of its own. */
function wordsOf(cell: Cell | undefined): string | undefined {
  if (cell?.kind === 'text') {
    return cell.text;
  }

  if (cell?.kind === 'status') {
    return cell.label;
  }

  return cell?.kind === 'number' || cell?.kind === 'bool' ? String(cell.value) : undefined;
}

function sortKeyOf(cell: Cell | undefined): string | number | undefined {
  if (cell?.kind === 'number') {
    return cell.value;
  }

  // Ascending by age is the youngest first.
  if (cell?.kind === 'age') {
    return -cell.at;
  }

  return cell?.kind === 'time' ? cell.at : wordsOf(cell);
}

/** Whether the source read the whole of a record; the cut to what the columns draw is beside the point. */
const readWhole = ({ record }: HostRecord): boolean => (record.coverage.projectedFrom ?? record.coverage.kind) === 'complete';

const nameOf = ({ displayName, record }: HostRecord): string =>
  clipText(displayName === undefined || displayName === '' ? record.reference.address.id : displayName, CELL_LIMITS.text);

const scopeOf = (row: HostRecord, dimension: string): string | undefined => {
  const value = row.record.reference.address.scope.find((entry) => entry.dimension === dimension)?.value;
  return value === undefined || value === '' ? undefined : clipText(value, CELL_LIMITS.text);
};

const recordOfRow = (row: HostRecord): HostRecord => row;

function nameColumn(plugin: string, connection: string): DataTableColumn<HostRecord> {
  return {
    id: 'name', header: 'Name', fit: 'id', text: nameOf, sortKey: nameOf,
    cell: (row) => <IdentityCell name={nameOf(row)} to={{ resource: { plugin, connection, reference: row.record.reference } }} />,
  };
}

function scopeColumn(dimension: string): DataTableColumn<HostRecord> {
  const header = clipText(dimension, CELL_LIMITS.word);
  return {
    id: `scope:${dimension}`, header, fit: 'flex', width: 140,
    text: (row) => scopeOf(row, dimension) ?? '', sortKey: (row) => scopeOf(row, dimension),
    cell: (row) => {
      const text = scopeOf(row, dimension);
      return text === undefined ? <MissingValue name={header} /> : <CellView cell={{ kind: 'text', text }} />;
    },
  };
}

/** A column of a value of the body: its id, and the cell it draws of a row, which is nothing where the row has no such value. */
type ValueColumn = Pick<ColumnHint, 'title' | 'cell'> & { readonly id: string; readonly read: (row: HostRecord) => Cell | undefined };

function valueColumn({ id, title, cell, read }: ValueColumn, defaultHidden: boolean): DataTableColumn<HostRecord> {
  const header = clipText(title, CELL_LIMITS.word);
  const width = FIXED_WIDTHS[cell];
  return {
    id, header,
    ...(width === undefined ? { fit: 'flex', width: 160, text: (row) => wordsOf(read(row)) ?? '' } : { fit: 'fixed', width }),
    ...(cell === 'number' ? { align: 'end' } : {}),
    ...(defaultHidden ? { defaultHidden: true } : {}),
    sortKey: (row) => sortKeyOf(read(row)),
    ...(cell === 'number' || cell === 'age' || cell === 'time' ? { sortKind: 'number' } : {}),
    cell: (row) => {
      const drawn = read(row);
      return drawn === undefined ? <MissingValue name={header} /> : <CellView cell={drawn} />;
    },
  };
}

/** The hints a visit of the page draws: fixed when it begins, and only ever fewer. */
type Visit = { readonly hints: readonly ColumnHint[]; readonly created: FieldPath | undefined; readonly wide: boolean };

const samePath = (a: FieldPath, b: FieldPath): boolean => a.length === b.length && a.every((name, at) => name === b[at]);

function visitOf(presentation: TypePresentation | undefined, wide: boolean): Visit {
  const hints = presentation?.columns ?? [];
  const created = presentation?.createdField;
  // A hint that draws the creation time is the age: it is not drawn twice.
  const hinted = created !== undefined && hints.some((hint) => (hint.cell === 'age' || hint.cell === 'time') && samePath(hint.path, created));
  return { hints, created: hinted ? undefined : created, wide };
}

/** The visit without the hints that the catalog no longer has; the same object when it has them all. */
function stillHeld(visit: Visit, presentation: TypePresentation | undefined): Visit {
  const hints = visit.hints.filter((hint) => presentation?.columns?.some((now) => now.id === hint.id && now.cell === hint.cell && samePath(now.path, hint.path)) === true);
  const created = visit.created !== undefined && presentation?.createdField !== undefined && samePath(visit.created, presentation.createdField) ? visit.created : undefined;
  return hints.length === visit.hints.length && created === visit.created ? visit : { hints, created, wide: visit.wide };
}

/** What the view takes of each record: the name, and of the body the pointers to what the columns draw, or none of it. A path the host would refuse is left out, and its column shows dashes. */
function projectionOf({ hints, created }: Visit): BindingProjection {
  const fields = new Set<string>();
  let bytes = 0;
  for (const path of created === undefined ? hints.map((hint) => hint.path) : [created, ...hints.map((hint) => hint.path)]) {
    const pointer = path.map((name) => `/${name.replaceAll('~', '~0').replaceAll('/', '~1')}`).join('');
    const size = JSON.stringify(pointer).length;
    // The host refuses a pointer that holds a control character.
    if (!fields.has(pointer) && fitsUtf8(pointer, POINTER_BYTES) && !/[\u0000-\u001f\u007f]/.test(pointer) && bytes + size <= PROJECTION_BYTES) {
      fields.add(pointer);
      bytes += size;
    }
  }

  return fields.size === 0 ? { noBody: true, displayName: true } : { fields: [...fields], displayName: true };
}

/** What the data hook of the page is made of. */
type ListSpec = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly title: string;
  readonly target: ReadTarget;
  readonly dimension: ScopeDimensionV1 | undefined;
  readonly projection: BindingProjection;
  readonly path: readonly string[];
  readonly connectionName: string | undefined;
  readonly deletes: boolean;
};

type Narrowed = Extract<ScopeSelectionV1, { readonly match: 'oneOf' }>;

function useSchemaRows(spec: ListSpec, context: ContextV1): ListPageViewV1<HostRecord> {
  const { plugin, connection, type, title, target, dimension, projection, path, connectionName, deletes } = spec;
  // Only the dimension the lane shows narrows the list: a choice the page does not say must not take rows away.
  const narrowed = context.scope?.find((one): one is Narrowed => one.match === 'oneOf' && one.dimension === dimension?.dimension);
  const { data, state, refresh } = useBinding({ source: 'resources', plugin, connection, type, ...(narrowed === undefined ? {} : { scope: [narrowed] }) }, projection);
  const source = useMemo<ListSource<HostRecord>>(() => {
    // A refresh that failed is told by the state; the promise of the page's Refresh never rejects.
    const again = async (): Promise<void> => refresh().catch(() => undefined);
    const listed = listSourceStateOf(state, () => {
      again().catch(() => undefined);
    });
    const reading = listed.kind === 'loading' && data.length > 0;
    return { state: reading ? { kind: 'ready' } : listed, rows: data, complete: state.phase === 'ready' && state.coverage === 'complete', refreshing: reading, refresh: again };
  }, [data, state, refresh]);
  const typeTarget = useMemo<TypeActionTarget>(
    () => ({ provider: target.provider, authority: target.authority, type, scope: target.scope.map((one) => (one.dimension === narrowed?.dimension ? narrowed : one)) }),
    [target, type, narrowed],
  );
  const frame = useMemo<ListPageViewV1<HostRecord>['frame']>(() => ({
    tab: { title, icon: 'box', visual: typeVisualKey(target.provider, type) },
    path,
    scope: [
      { label: 'Connection', role: 'connection', icon: 'server', text: connectionName ?? 'Choose connection' },
      ...(dimension === undefined ? [] : [{ label: dimension.label, icon: dimension.icon, text: dimension.words.all, dimension: dimension.dimension }]),
    ],
  }), [title, target, type, path, connectionName, dimension]);
  return { frame, source, record: recordOfRow, typeTarget, ...(deletes ? { delete: true } : {}) };
}

type SchemaListPageProps = {
  readonly plugin: string;
  readonly contribution: ContributionV1;
  readonly connection: string;
  readonly connectionName: string | undefined;
  readonly type: ResourceType;
  readonly target: ReadTarget;
  readonly children: (page: ListPageV1<HostRecord>) => ReactElement;
};

function SchemaListPage({ plugin, contribution, connection, connectionName, type, target, children }: SchemaListPageProps) {
  const [began, setVisit] = useState(() => visitOf(type.presentation, window.innerWidth >= WIDE_WINDOW));
  const visit = stillHeld(began, type.presentation);
  if (visit !== began) {
    setVisit(visit);
  }

  const title = clipText(type.displayName || type.type, CELL_LIMITS.word);
  const roles = type.presentation?.statusRoles;
  const definition = useMemo<ListPageV1<HostRecord>['definition']>(() => {
    const { created } = visit;
    const age: readonly ValueColumn[] = created === undefined ? [] : [{ id: 'age', title: 'Age', cell: 'age', read: (row) => cellAt(valueAt(row.record.body, created), 'age', roles) }];
    const hinted: ReadonlyArray<ValueColumn & { readonly hidden: boolean }> = visit.hints.map(({ id, title: header, path, cell, priority }) => ({
      id: `field:${id}`, title: header, cell, hidden: priority === 1 && !visit.wide,
      read: (row) => (readWhole(row) ? cellAt(valueAt(row.record.body, path), cell, roles) : undefined),
    }));
    return {
      title,
      nouns: { one: title, other: `${title} items` },
      tile: { icon: 'box', type: typeVisualKey(target.provider, type.type) },
      columns: [
        nameColumn(plugin, connection),
        ...type.identityDimensions.map(({ name }) => scopeColumn(name)),
        ...age.map((column) => valueColumn(column, false)),
        ...hinted.map((column) => valueColumn(column, column.hidden)),
      ],
      defaultSort: { column: 'name', direction: 'ascending' },
      lines: 1,
      getRowKey: (row) => row.key,
      rowLabel: nameOf,
      searchText: (row) => [
        nameOf(row),
        ...type.identityDimensions.map(({ name }) => scopeOf(row, name)),
        ...hinted.map(({ read }) => wordsOf(read(row))),
      ].filter((word) => word !== undefined).join(' ').toLowerCase(),
    };
  }, [visit, title, roles, plugin, connection, type, target]);

  const page = useMemo<ListPageV1<HostRecord>>(() => {
    const spec: ListSpec = {
      plugin, connection, type: type.type, title, target, connectionName,
      dimension: contribution.scopes?.find(({ dimension }) => type.queryDimensions.some((declared) => declared.name === dimension)),
      projection: projectionOf(visit),
      path: [contribution.plugin.name, ...(connectionName === undefined ? [] : [connectionName]), title],
      deletes: type.capabilities.some((capability) => capability.operation === 'delete'),
    };
    return { kind: 'list', resourceType: typeVisualKey(target.provider, type.type), definition, usePage: (context) => useSchemaRows(spec, context) };
  }, [plugin, contribution, connection, connectionName, type, target, title, visit, definition]);

  return children(page);
}

/**
 * Holds a visit back until the catalog is not being read: a revisit holds the catalog of the last visit until the new one answers, and the columns of the visit are fixed from what it answers. A read that fails leaves the one held.
 */
function CatalogRead({ reading, title, children }: { readonly reading: boolean; readonly title: string; readonly children: ReactElement }) {
  const [read, setRead] = useState(!reading);
  if (!read && !reading) {
    setRead(true);
  }

  return read ? children : <SchemaState title={title} state={{ kind: 'loading' }} />;
}

/** A schema page with nothing to draw: the state the host says of it. */
function SchemaState({ title, state }: Parameters<typeof PlaceholderPage>[0]) {
  useReportSettled(state.kind !== 'loading');
  return (
    <>
      <SelectionCleared />
      <PlaceholderPage title={clipText(title, CELL_LIMITS.word)} state={state} />
    </>
  );
}

/** The page of one object of a type, which the host does not draw yet. */
export function SchemaObject({ type }: { readonly type: string }) {
  return <SchemaState title={type} state={{ kind: 'failed', message: 'A detail page for this type is not available.' }} />;
}

export type SchemaListProps = {
  /** The plugin whose type is listed: its id, and its contribution, whose pages say what it claims. */
  readonly plugin: string;
  readonly contribution: ContributionV1;
  /** The type the route names. */
  readonly type: string;
  /** The connection the page is read in, and the name the host says it by. */
  readonly connection: string | undefined;
  readonly connectionName: string | undefined;
  /** Draws the list page that the host made for the type. */
  readonly children: (page: ListPageV1<HostRecord>) => ReactElement;
};

/** The list the host serves for a type of a plugin's catalog, or what the host says where it serves none. */
export function SchemaList({ plugin, contribution, type: name, connection, connectionName, children }: SchemaListProps) {
  const route = { connection: connection ?? '' };
  // A connection that is not there is said, and not waited for: the catalog is read only while it is connected.
  const { phase, retry } = useConnectionReadiness({ pluginID: plugin, connectionID: route.connection, enabled: connection !== undefined });
  const { resourceTypes } = useResourceTypes({ pluginID: plugin, route, enabled: connection !== undefined });
  const type = resourceTypes.data?.find((candidate) => candidate.type === name);
  // The catalog's types do not say the provider they are of: the target of the type does.
  const resolved = useResolvedResourceTarget({ pluginID: plugin, route, type: name, enabled: type !== undefined });
  // Only the target the host answers for this connection as it is now claims or binds anything: none is held over a replaced connection or a resolution that failed.
  const target = resolved.data?.target;
  const unavailable = <SchemaState title={name} state={{ kind: 'failed', message: 'This list is not available.' }} />;
  if (connection === undefined) {
    return <SchemaState title={name} state={{ kind: 'failed', message: 'No connection' }} />;
  }

  const failed = resourceTypes.data === undefined && resourceTypes.isError ? resourceTypes : target === undefined && resolved.isError ? resolved : undefined;
  if (failed !== undefined) {
    const again = (): void => {
      failed.refetch().catch(() => undefined);
    };

    return <SchemaState title={name} state={{ kind: 'failed', message: 'The type could not be read.', retry: again }} />;
  }

  if (resourceTypes.data !== undefined && type === undefined) {
    return unavailable;
  }

  if (type === undefined || target === undefined) {
    return phase === 'checking' || phase === 'connecting' || phase === 'connected'
      ? <SchemaState title={name} state={{ kind: 'loading' }} />
      : <SchemaState title={name} state={{ kind: 'failed', message: 'The connection is not available.', retry: () => {
        retry().catch(() => undefined);
      } }} />;
  }

  return listedByHost(contribution.pages, target.provider, type) ? (
    <CatalogRead key={`${connection}/${name}`} reading={resourceTypes.isFetching} title={name}>
      <SchemaListPage plugin={plugin} contribution={contribution} connection={connection} connectionName={connectionName} type={type} target={target}>
        {children}
      </SchemaListPage>
    </CatalogRead>
  ) : unavailable;
}
