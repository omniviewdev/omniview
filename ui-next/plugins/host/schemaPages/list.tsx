import {
  CellView,
  IdentityCell,
  MissingValue,
  type Cell,
  type DataTableColumn,
  HiddenValue,
} from '@omniviewdev/kit';
import type {
  ContextV1,
  ContributionV1,
  ListPageV1,
  ListPageViewV1,
  ListSource,
  ScopeDimensionV1,
  ScopeSelectionV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  exactAt,
  listSourceStateOf,
  typeVisualKey,
  useBinding,
  type BindingProjection,
  type ColumnHint,
  type FieldPath,
  type HostRecord,
  type ReadTarget,
  type ResourceType,
  type TypePresentation,
  type TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState, type ReactElement } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { fitsUtf8 } from '../../../shell/core/tabs/json';
import { pointerOf } from '../actions/pointer';
import {
  cellAt,
  hasStatus,
  leavingCell,
  leavingSince,
  leavingWords,
  readWhole,
  statusCell,
  STUCK_LEAVING_MS,
} from './cells';
import { LeavingStatus } from './leaving';
import { claimsDetail, listedByHost } from '../../../shell/plugins-page/claims';
import { schemaObjectTarget } from './routes';
import { nameWords } from './words';
import type { Route } from '../../../shell';
import type { PageFrames } from '../pages/frameLifetime';
import { CatalogRead, MissingType, SchemaState, useSchemaType } from './type';

// The host's list of a type that no page of its plugin claims. It is a list page like a plugin's, made from the plugin's catalog, and drawn by the host's own list machinery, so search, sort, selection, the row menu of the host's catalog and the
// keyboard are those of every list. It reads the catalog, the target of the type and one view of its records that names the fields it draws, and never a schema.
//
// The columns that identify a row are the name, the dimensions that identify an object, the status where the type says how to read one, and the age where it says where its creation time is; the columns the type hints at follow. The view takes of a
// body only what those columns draw, and of a record that its source read only partly the hinted columns draw nothing. A hint is a value the host may stop vouching for, so the columns are those the catalog has of the type: a visit begins from a catalog that is not being read,
// a hint that is withdrawn takes its column away at once, and one that arrives while the list is up adds its column to it.
//
// What a record holds is plugin data. A path is walked over own data members alone (no getter is run, no member of a prototype is found), a value that is no scalar of the kind the column draws is a dash, a long text is cut by the host's rules, and
// every text is drawn as text.

/** From this width of the window on, a column hinted for wide screens is shown; under it the person can still choose it from the Columns command. */
const WIDE_WINDOW = 1440;

/** The most a pointer of a projection holds, and the most the pointers of one hold together: the host refuses a projection over its caps, and with it the list. */
const POINTER_BYTES = 512;
const PROJECTION_BYTES = 15 * 1024;

const FIXED_WIDTHS: Readonly<Partial<Record<ColumnHint['cell'], number>>> = {
  number: 96,
  bool: 88,
  age: 80,
  time: 176,
};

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

const nameOf = ({ displayName, record }: HostRecord): string =>
  clipText(
    displayName === undefined || displayName === '' ? record.reference.address.id : displayName,
    CELL_LIMITS.text,
  );

const scopeOf = (row: HostRecord, dimension: string): string | undefined => {
  const value = row.record.reference.address.scope.find(
    (entry) => entry.dimension === dimension,
  )?.value;
  return value === undefined || value === '' ? undefined : clipText(value, CELL_LIMITS.text);
};

const recordOfRow = (row: HostRecord): HostRecord => row;

/** `leaving` is given for a type that says no status: a list of it has no column to say Deleting in, and marks the name. */
function nameColumn(
  plugin: string,
  connection: string,
  leaving: FieldPath | undefined,
): DataTableColumn<HostRecord> {
  const marks = (row: HostRecord) => {
    const since = leavingOf(row, leaving);
    return since === undefined
      ? undefined
      : [{ icon: 'trash' as const, label: leavingWords(since) }];
  };

  return {
    id: 'name',
    header: 'Name',
    fit: 'id',
    text: nameOf,
    sortKey: nameOf,
    ...(leaving === undefined ? {} : { trail: 16 }),
    cell: (row) => (
      <IdentityCell
        name={nameOf(row)}
        to={{ resource: { plugin, connection, reference: row.record.reference } }}
        marks={marks(row)}
      />
    ),
  };
}

function scopeColumn(dimension: string): DataTableColumn<HostRecord> {
  const header = clipText(nameWords(dimension), CELL_LIMITS.word);
  return {
    id: `scope:${dimension}`,
    header,
    fit: 'flex',
    width: 140,
    text: (row) => scopeOf(row, dimension) ?? '',
    sortKey: (row) => scopeOf(row, dimension),
    cell: (row) => {
      const text = scopeOf(row, dimension);
      return text === undefined ? (
        <MissingValue name={header} />
      ) : (
        <CellView cell={{ kind: 'text', text }} />
      );
    },
  };
}

/** A column of a value of the body: its id, and the cell it draws of a row, which is nothing where the row has no such value. */
type ValueColumn = Pick<ColumnHint, 'title' | 'cell'> & {
  readonly id: string;
  readonly read: (row: HostRecord) => Cell | undefined;
  /** For the column that says the status: when the row's object was asked to go. Such a cell wakes by itself. */
  readonly leaving?: ((row: HostRecord) => number | undefined) | undefined;
};

/** What a column reads of a value the host left out: a cell of no words, so that no search finds it and hidden rows sort together. It is drawn as dots. */
const LEFT_OUT: Cell = Object.freeze({ kind: 'text', text: '' });

function valueColumn(
  { id, title, cell, read, leaving }: ValueColumn,
  defaultHidden: boolean,
): DataTableColumn<HostRecord> {
  const header = clipText(title, CELL_LIMITS.word);
  const width = FIXED_WIDTHS[cell];
  return {
    id,
    header,
    ...(width === undefined
      ? { fit: 'flex', width: 160, text: (row) => wordsOf(read(row)) ?? '' }
      : { fit: 'fixed', width }),
    ...(cell === 'number' ? { align: 'end' } : {}),
    ...(defaultHidden ? { defaultHidden: true } : {}),
    sortKey: (row) => sortKeyOf(read(row)),
    ...(cell === 'number' || cell === 'age' || cell === 'time' ? { sortKind: 'number' } : {}),
    cell: (row) => {
      const since = leaving?.(row);
      if (since !== undefined) {
        return <LeavingStatus since={since} />;
      }

      const drawn = read(row);
      if (drawn === LEFT_OUT) {
        return <HiddenValue label="Hidden: may be secret" />;
      }

      return drawn === undefined ? <MissingValue name={header} /> : <CellView cell={drawn} />;
    },
  };
}

/** How a visit reads the status of a record. */
type Status = Pick<
  TypePresentation,
  'statusField' | 'statusConditions' | 'conditionsField' | 'leavingField'
>;

/** The hints the page draws: those the catalog has of the type now. */
type Visit = {
  readonly hints: readonly ColumnHint[];
  readonly status: Status | undefined;
  readonly created: FieldPath | undefined;
  readonly leaving: FieldPath | undefined;
  /** The hint that is the status of a type that has a leaving field: it keeps its title and place, and says Deleting while an object is leaving. */
  readonly statusHint: string | undefined;
  readonly wide: boolean;
};

const samePath = (a: FieldPath, b: FieldPath): boolean =>
  a.length === b.length && a.every((name, at) => name === b[at]);

const statusOf = (presentation: TypePresentation | undefined): Status | undefined =>
  hasStatus(presentation)
    ? {
        statusField: presentation?.statusField,
        statusConditions: presentation?.statusConditions,
        conditionsField:
          presentation?.statusConditions === undefined ? undefined : presentation.conditionsField,
        leavingField: presentation?.leavingField,
      }
    : undefined;

function visitOf({ presentation }: ResourceType, wide: boolean): Visit {
  const hints = presentation?.columns ?? [];
  const created = presentation?.createdField;
  // A hint that draws the creation time is the age, and one that draws the status field alone is the status: neither is drawn twice.
  const hinted =
    created !== undefined &&
    hints.some(
      (hint) => (hint.cell === 'age' || hint.cell === 'time') && samePath(hint.path, created),
    );
  const status = statusOf(presentation);
  const field = status?.conditionsField === undefined ? status?.statusField : undefined;
  const drawn =
    field !== undefined &&
    hints.some((hint) => hint.cell === 'status' && samePath(hint.path, field));
  const leaving = presentation?.leavingField;
  const statusHint =
    drawn && leaving !== undefined
      ? hints.find((hint) => hint.cell === 'status' && samePath(hint.path, field))?.id
      : undefined;
  return {
    hints,
    status: drawn ? undefined : status,
    created: hinted ? undefined : created,
    leaving,
    statusHint,
    wide,
  };
}

/** When the object of a row was asked to go, where the type has a field for that. A record its source read only partly says nothing. */
const leavingOf = (row: HostRecord, path: FieldPath | undefined): number | undefined =>
  path === undefined || !readWhole(row)
    ? undefined
    : leavingSince((at) => exactAt(row.record, at), { leavingField: path });

/** A status that the host left out is said to be hidden: a dash would say the object has none. */
function hiddenStatus(row: HostRecord, { statusField, conditionsField }: Status): Cell | undefined {
  const field = statusField === undefined ? undefined : pointerOf(statusField);
  const conditions =
    conditionsField === undefined ? undefined : `${pointerOf(conditionsField.path)}/`;
  const left =
    row.covered?.some(
      (pointer) =>
        pointer === field || (conditions !== undefined && pointer.startsWith(conditions)),
    ) === true;
  return left ? LEFT_OUT : undefined;
}

/** What the view takes of each record: the name, and of the body the pointers to what the columns draw, or none of it. A path the host would refuse is left out, and its column shows dashes. */
function projectionOf({ hints, status, created, leaving }: Visit): BindingProjection {
  const fields = new Set<string>();
  let bytes = 0;
  const identifying = [status?.statusField, status?.conditionsField?.path, created, leaving].filter(
    (path) => path !== undefined,
  );
  for (const path of [...identifying, ...hints.map((hint) => hint.path)]) {
    const pointer = pointerOf(path);
    const size = JSON.stringify(pointer).length;
    // The host refuses a pointer that holds a control character.
    if (
      !fields.has(pointer) &&
      fitsUtf8(pointer, POINTER_BYTES) &&
      !/[\u0000-\u001f\u007f]/.test(pointer) &&
      bytes + size <= PROJECTION_BYTES
    ) {
      fields.add(pointer);
      bytes += size;
    }
  }

  // The host covers what may be secret before it sends it: it judges by the whole record, of which the view is told these fields alone.
  return {
    noBody: true,
    displayName: true,
    ...(fields.size === 0 ? {} : { fields: [...fields], conceal: true }),
  };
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
  const {
    plugin,
    connection,
    type,
    title,
    target,
    dimension,
    projection,
    path,
    connectionName,
    deletes,
  } = spec;
  // Only the dimension the lane shows narrows the list: a choice the page does not say must not take rows away.
  const narrowed = context.scope?.find(
    (one): one is Narrowed => one.match === 'oneOf' && one.dimension === dimension?.dimension,
  );
  const { data, state, refresh } = useBinding(
    {
      source: 'resources',
      plugin,
      connection,
      type,
      ...(narrowed === undefined ? {} : { scope: [narrowed] }),
    },
    projection,
  );
  // The rows last read of this narrowing: drawn while a view of the same records opens again, as when the fields of its columns are known. Rows of a list that is still read are not kept: the host may take them back.
  const [last, setLast] = useState<{
    readonly narrowed: Narrowed | undefined;
    readonly rows: readonly HostRecord[];
  }>();
  const some = state.phase === 'loading' && state.coverage === 'partial';
  if (data.length > 0 && !some && (last?.rows !== data || last.narrowed !== narrowed)) {
    setLast({ narrowed, rows: data });
  }

  const source = useMemo<ListSource<HostRecord>>(() => {
    // A refresh that failed is told by the state; the promise of the page's Refresh never rejects.
    const again = async (): Promise<void> => refresh().catch(() => undefined);
    const listed = listSourceStateOf(state, () => {
      again().catch(() => undefined);
    });
    const rows =
      data.length === 0 &&
      listed.kind === 'loading' &&
      last !== undefined &&
      last.narrowed === narrowed
        ? last.rows
        : data;
    const reading = listed.kind === 'loading' && rows.length > 0;
    return {
      state: reading ? { kind: 'ready' } : listed,
      rows,
      complete: state.phase === 'ready' && state.coverage === 'complete',
      refreshing: reading,
      refresh: again,
    };
  }, [data, state, refresh, last, narrowed]);
  const typeTarget = useMemo<TypeActionTarget>(
    () => ({
      provider: target.provider,
      authority: target.authority,
      type,
      scope: target.scope.map((one) => (one.dimension === narrowed?.dimension ? narrowed : one)),
    }),
    [target, type, narrowed],
  );
  const frame = useMemo<ListPageViewV1<HostRecord>['frame']>(
    () => ({
      tab: { title, icon: 'box', visual: typeVisualKey(target.provider, type) },
      path,
      scope: [
        {
          label: 'Connection',
          role: 'connection',
          icon: 'server',
          text: connectionName ?? 'Choose connection',
        },
        ...(dimension === undefined
          ? []
          : [
              {
                label: dimension.label,
                icon: dimension.icon,
                text: dimension.words.all,
                dimension: dimension.dimension,
              },
            ]),
      ],
    }),
    [title, target, type, path, connectionName, dimension],
  );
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

function SchemaListPage({
  plugin,
  contribution,
  connection,
  connectionName,
  type,
  target,
  children,
}: SchemaListPageProps) {
  // The width is the one the visit began in. The columns follow the catalog, and are made again only when what they draw is another.
  const [wide] = useState(() => window.innerWidth >= WIDE_WINDOW);
  const next = visitOf(type, wide);
  const [visit, setVisit] = useState(next);
  if (JSON.stringify(visit) !== JSON.stringify(next)) {
    setVisit(next);
  }

  const title = clipText(type.displayName || type.type, CELL_LIMITS.word);
  const roles = type.presentation?.statusRoles;
  const definition = useMemo<ListPageV1<HostRecord>['definition']>(() => {
    const { status, created, leaving, statusHint } = visit;
    // A list with no column to say Deleting in marks the name instead.
    const marked = status === undefined && statusHint === undefined ? leaving : undefined;
    const identifying: readonly ValueColumn[] = [
      ...(status === undefined
        ? []
        : [
            {
              id: 'status',
              title: 'Status',
              cell: 'status',
              read: (row: HostRecord) =>
                readWhole(row)
                  ? (statusCell((path) => exactAt(row.record, path), {
                      ...status,
                      statusRoles: roles,
                    }) ?? hiddenStatus(row, status))
                  : undefined,
              leaving: (row: HostRecord) => leavingOf(row, leaving),
            } as const,
          ]),
      ...(created === undefined
        ? []
        : [
            {
              id: 'age',
              title: 'Age',
              cell: 'age',
              read: (row: HostRecord) => cellAt(exactAt(row.record, created), 'age', roles),
            } as const,
          ]),
    ];
    const hinted: ReadonlyArray<ValueColumn & { readonly hidden: boolean }> = visit.hints.map(
      ({ id, title: header, path, cell, priority }) => {
        // Made once for the column: a cell is read for every row that is drawn, searched or sorted.
        const pointer = pointerOf(path);
        const leavingAt =
          id === statusHint ? (row: HostRecord) => leavingOf(row, leaving) : undefined;
        return {
          id: `field:${id}`,
          title: header,
          cell,
          hidden: priority === 1 && !visit.wide && id !== statusHint,
          leaving: leavingAt,
          read: (row) => {
            if (!readWhole(row)) {
              return undefined;
            }

            const since = leavingAt?.(row);
            if (since !== undefined) {
              return leavingCell(Date.now() - since >= STUCK_LEAVING_MS);
            }

            // The value is not here to draw, copy, search or sort by: it is read on the object's page, where a person can reveal it.
            return row.covered?.includes(pointer) === true
              ? LEFT_OUT
              : cellAt(exactAt(row.record, path), cell, roles);
          },
        };
      },
    );
    return {
      title,
      // A type gives no plural and the host guesses none: several are counted as `2 × <name>`.
      nouns: { one: title, other: `× ${title}` },
      tile: { icon: 'box', type: typeVisualKey(target.provider, type.type) },
      columns: [
        nameColumn(plugin, connection, marked),
        ...type.identityDimensions.map(({ name }) => scopeColumn(name)),
        ...identifying.map((column) => valueColumn(column, false)),
        ...hinted.map((column) => valueColumn(column, column.hidden)),
      ],
      defaultSort: { column: 'name', direction: 'ascending' },
      lines: 1,
      getRowKey: (row) => row.key,
      rowLabel: nameOf,
      // Where the row's own page is, for an item of its menu that opens a tab there: the host's page of the object, or none for a type whose objects a page of the plugin shows.
      ...(claimsDetail(contribution.pages, typeVisualKey(target.provider, type.type))
        ? {}
        : { rowDetail: (row: HostRecord) => schemaObjectTarget(row.record.reference.address) }),
      searchText: (row) =>
        [
          nameOf(row),
          ...type.identityDimensions.map(({ name }) => scopeOf(row, name)),
          ...identifying.filter(({ id }) => id === 'status').map(({ read }) => wordsOf(read(row))),
          ...hinted.map(({ read }) => wordsOf(read(row))),
          leavingOf(row, marked) === undefined ? undefined : 'Deleting',
        ]
          .filter((word) => word !== undefined)
          .join(' ')
          .toLowerCase(),
    };
  }, [visit, title, roles, plugin, contribution, connection, type, target]);

  const page = useMemo<ListPageV1<HostRecord>>(() => {
    const spec: ListSpec = {
      plugin,
      connection,
      type: type.type,
      title,
      target,
      connectionName,
      dimension: contribution.scopes?.find(({ dimension }) =>
        type.queryDimensions.some((declared) => declared.name === dimension),
      ),
      projection: projectionOf(visit),
      path: [
        contribution.plugin.name,
        ...(connectionName === undefined ? [] : [connectionName]),
        title,
      ],
      deletes: type.capabilities.some((capability) => capability.operation === 'delete'),
    };
    return {
      kind: 'list',
      resourceType: typeVisualKey(target.provider, type.type),
      definition,
      usePage: (context) => useSchemaRows(spec, context),
    };
  }, [plugin, contribution, connection, connectionName, type, target, title, visit, definition]);

  return children(page);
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
  /** The window's published faces, and the route this list is at: what titles the tab of a type that is gone. */
  readonly frames: PageFrames;
  readonly route: Route;
  /** Draws the list page that the host made for the type. */
  readonly children: (page: ListPageV1<HostRecord>) => ReactElement;
};

/** The list the host serves for a type of a plugin's catalog, or what the host says where it serves none. */
export function SchemaList({
  plugin,
  contribution,
  type: name,
  connection,
  connectionName,
  frames,
  route,
  children,
}: SchemaListProps) {
  const read = useSchemaType(plugin, connection, name);
  const unavailable = (
    <SchemaState title={name} state={{ kind: 'failed', message: 'This list is not available.' }} />
  );
  if (!read.found) {
    return read.state === undefined ? (
      <MissingType name={name} frames={frames} route={route} />
    ) : (
      <SchemaState title={name} state={read.state} />
    );
  }

  const { type, target, reading } = read;
  // A route with no connection finds no type.
  return connection !== undefined && listedByHost(contribution.pages, target.provider, type) ? (
    <CatalogRead key={`${connection}/${name}`} reading={reading} title={name}>
      <SchemaListPage
        plugin={plugin}
        contribution={contribution}
        connection={connection}
        connectionName={connectionName}
        type={type}
        target={target}
      >
        {children}
      </SchemaListPage>
    </CatalogRead>
  ) : (
    unavailable
  );
}
