import {
  Avatar,
  Button,
  Chip,
  DataView,
  Icon,
  IconButton,
  KindTile,
  menuTrigger,
  PageHeader,
  SearchField,
  Select,
  StatusMark,
  Text,
  tip,
  WorkspaceToolbar,
  type DataTableColumn,
  type DataTableHandle,
  type DataTableHeading,
  type DataViewState,
} from '@omniviewdev/kit';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { platformOf } from '../../../shell';
import type { HomeBy } from '../../../shell/organization/types';
import { Cancel } from './Cancel';
import { ConnectionName } from './ConnectionName';
import { EnvironmentMark } from './EnvironmentMark';
import { StateOf } from './StateOf';
import type { HomeConnectionRow, HomeProps } from './Home';
import { placesOf, shownIn } from './selection';
import {
  asksEnvironment,
  firstOf,
  firstShown,
  FOLDER_TONES,
  foundIn,
  headingsIn,
  isHeading,
  rowMenuKey,
  rowOfMenu,
  saidOf,
  tableRowsOf,
  type HomeTableRow,
} from './homeRows';
import { detailsWidth, environmentWidth, PartButtons, type HomePart } from './parts';
import { onShowApp } from './showApp';
import { isUnknown } from '../../../shell/doubt';
import styles from './Home.module.css';

// The list of Home: every connection as one line of a table, under the folders or the apps, and the lane above it with the field that finds one. What is typed is this component's, and so is which headings of what was found are open; everything else is the host's.

type HomeListProps = Pick<
  HomeProps,
  | 'connections'
  | 'menu'
  | 'onCancel'
  | 'onLook'
  | 'onNote'
  | 'onOpenConnection'
  | 'onOpenPlugin'
  | 'onRetry'
  | 'onSignIn'
  | 'pageMenu'
  | 'reading'
  | 'selection'
  | 'underWay'
> & {
  readonly model: HomeProps['model'];
  /** How many columns there is no room for: when it was opened, then its app, then its environment, and at last its details. */
  readonly gone: number;
  /** The text size, 1 for 100 %. */
  readonly scale: number;
  /** What the lane has room for (`useRoom`). */
  readonly own: Parameters<typeof PartButtons>[0]['own'];
  readonly snug: boolean;
  /** The parts that have no column. */
  readonly parts: readonly HomePart[];
};

type Column = DataTableColumn<HomeTableRow>;

const FIELD = '[data-page-entry]';
const MAC = platformOf(navigator) === 'mac';

const BY: ReadonlyArray<{ readonly value: HomeBy; readonly label: string }> = [
  { value: 'folder', label: 'Group by folder' },
  { value: 'app', label: 'Group by app' },
  { value: 'environment', label: 'Group by environment' },
  { value: 'account', label: 'Group by account' },
  { value: 'region', label: 'Group by region' },
  { value: 'none', label: 'No groups' },
];

/** A cell of a connection. A heading has none. */
const cell =
  (draw: (row: HomeConnectionRow) => ReactElement | string | null): Column['cell'] =>
  (row) =>
    isHeading(row) ? null : draw(row);
const text =
  (say: (row: HomeConnectionRow) => string): NonNullable<Column['text']> =>
  (row) =>
    isHeading(row) ? '' : say(row);

/** So many characters of a name are given room; a longer one is cut where there is no more than that. */
const NAME_ROOM = 28;

/** A start under way is not started again, and one that cannot be opened now says so in its row. */
const opensNow = (row: HomeConnectionRow): boolean => row.busy !== true && row.closed !== true;

/**
 * The name opens the connection, as the name does in every list. One that cannot be opened now is its words. `withMark`: there is no column for the environment, which then stands beside
 * the name. `withDetails`: there is none for the details either, which are said when the name is pointed at.
 */
const nameColumn = (
  open: (row: HomeConnectionRow, event: MouseEvent) => void,
  withMark: boolean,
  withDetails: boolean,
): Column => ({
  id: 'name',
  header: 'Name',
  fit: 'id',
  lead: 28,
  // A few names that are very long do not take the room of what stands beside all of them.
  text: text((row) => row.name.slice(0, NAME_ROOM)),
  cell: cell((row) => (
    <span
      className={styles.name}
      data-home-part="connection"
      data-home-plugin={row.plugin}
      data-home-closed={row.closed === true ? '' : undefined}
      aria-busy={row.busy === true ? 'true' : undefined}
    >
      <Avatar identity={row.identity} size={20} />
      {opensNow(row) ? (
        <button
          type="button"
          tabIndex={-1}
          className={`${styles.line} ${styles.opens}`}
          onClick={(event) => {
            open(row, event);
          }}
        >
          <ConnectionName row={row} more={withDetails ? saidOf(row) : undefined} />
        </button>
      ) : (
        <ConnectionName row={row} more={withDetails ? saidOf(row) : undefined} />
      )}
      {withMark && row.environment !== undefined ? (
        <span className={styles.whole}>
          <EnvironmentMark environment={row.environment} isNarrow />
        </span>
      ) : null}
      {row.favourite === true ? (
        <span className={styles.star} role="img" aria-label="Favorite" {...tip('Favorite')}>
          <Icon name="star" />
        </span>
      ) : null}
    </span>
  )),
});
const environmentColumn = (scale: number): Column => ({
  id: 'environment',
  header: 'Environment',
  fit: 'fixed',
  width: environmentWidth(scale),
  cell: cell(({ environment }) =>
    environment === undefined ? null : (
      <span className={styles.mark}>
        <EnvironmentMark environment={environment} />
      </span>
    ),
  ),
});
const APP: Column = {
  id: 'app',
  header: 'App',
  fit: 'fixed',
  width: 112,
  text: text((row) => row.app),
  cell: cell((row) => row.app),
};
const OPENED: Column = {
  id: 'opened',
  header: 'Last opened',
  fit: 'fixed',
  width: 128,
  cell: cell(({ opened }) => (opened === undefined ? null : <Text tone="muted">{opened}</Text>)),
};

const STATE: Column = {
  id: 'state',
  header: 'State',
  fit: 'fixed',
  width: 150,
  cell: cell((row) => (
    <span data-home-part="state">
      <StateOf row={row} />
    </span>
  )),
};

export function HomeList({
  model,
  gone,
  scale,
  own,
  snug,
  connections,
  reading,
  selection,
  menu,
  pageMenu,
  parts,
  onCancel,
  onLook,
  onNote,
  onOpenConnection,
  onOpenPlugin,
  onRetry,
  onSignIn,
  underWay,
}: HomeListProps) {
  const [query, setQuery] = useState('');
  const table = useRef<DataTableHandle>(null);
  const { groups, by, offers, untold } = model;
  const total = useMemo(
    () => new Set(groups.flatMap(({ rows }) => rows.map(({ id }) => id))).size,
    [groups],
  );

  const found = useMemo(() => foundIn(model, query), [model, query]);
  // What was found stands in the order that it was found in for as long as the text is the same: what comes later joins below it, and pushes nothing away from under the pointer or the key.
  const [stood, setStood] = useState<{ readonly of: string; readonly ids: readonly string[] }>();
  const rows = useMemo(() => {
    if (found === undefined) {
      return tableRowsOf(model);
    }

    const all = new Map<string, HomeTableRow>(
      [...found.headings, ...found.rows].map((row) => [row.id, row]),
    );
    const before = stood?.of === query ? stood.ids.flatMap((id) => all.get(id) ?? []) : [];
    return [...new Set([...before, ...all.values()])];
  }, [found, model, stood, query]);
  if (
    found !== undefined &&
    (stood?.of !== query ||
      stood.ids.length !== rows.length ||
      rows.some(({ id }, at) => id !== stood.ids[at]))
  ) {
    setStood({ of: query, ids: rows.map(({ id }) => id) });
  }

  /** What Enter in the field opens. */
  const best =
    found === undefined ? undefined : rows.find((row): row is HomeConnectionRow => !isHeading(row));
  /** The headings that were opened among those that were found. Another text finds others. */
  const [opened, setOpened] = useState<{
    readonly of: string;
    readonly keys: ReadonlySet<string>;
  }>();
  const open = useMemo(
    () =>
      found === undefined
        ? new Set(headingsIn(rows).flatMap(({ id, closed }) => (closed ? [] : [id])))
        : opened?.of === query
          ? opened.keys
          : new Set<string>(),
    [found, rows, opened, query],
  );
  const fold = (next: ReadonlySet<string>): void => {
    if (found !== undefined) {
      setOpened({ of: query, keys: next });
      return;
    }

    const folds = headingsIn(rows)
      .filter(({ id }) => next.has(id) !== open.has(id))
      .map(({ id }) => ({ heading: id, closed: !next.has(id) }));
    if (folds.length > 0) {
      onLook({ folds });
    }
  };

  // The rail asks for the connections of an app while Home is on screen: the first of them has the focus, and what it stands in is opened for it.
  const root = useRef<HTMLDivElement>(null);
  const [asked, setAsked] = useState<{ readonly plugin: string }>();
  const done = useRef(asked);
  useEffect(
    () =>
      onShowApp((plugin) => {
        // A page that is kept is drawn too, and is not on screen.
        if (root.current?.closest<HTMLElement>('[data-page-slot]')?.style.display !== 'none') {
          setQuery('');
          setAsked({ plugin });
        }
      }),
    [],
  );
  useLayoutEffect(() => {
    const first =
      asked === undefined || asked === done.current || found !== undefined
        ? undefined
        : firstOf(rows, asked.plugin);
    if (first?.closed === true) {
      onLook({ folds: first.within.map(({ id }) => ({ heading: id, closed: false })) });
    } else if (first !== undefined) {
      table.current?.reveal(first.row.id, { focus: true });
      done.current = asked;
    }
  }, [asked, found, rows, onLook]);

  const activate = (
    row: HomeTableRow,
    event: Parameters<HomeProps['onOpenConnection']>[2],
  ): void => {
    if (!isHeading(row) && opensNow(row)) {
      onOpenConnection(row.plugin, row.key, event);
    }
  };

  const apps = new Set(groups.map(({ plugin }) => plugin)).size;
  /** The button that answers what a connection needs. */
  const answerOf = useCallback(
    (row: HomeConnectionRow): ReactNode => (
      <>
        {row.signIn === undefined || onSignIn === undefined ? null : (
          <Button
            size="row"
            description={row.name}
            onClick={() => {
              onSignIn(row.plugin, row.key);
            }}
          >
            {row.signIn}
          </Button>
        )}
        {row.busy === true && onCancel !== undefined ? (
          <Cancel
            name={row.name}
            onCancel={() => {
              onCancel(row.plugin, row.key);
            }}
          />
        ) : null}
      </>
    ),
    [onSignIn, onCancel],
  );
  /** What tells a connection from another, or why it failed, and then the button that answers it. */
  const details = useMemo(
    (): Column => ({
      id: 'details',
      header: 'Details',
      fit: 'flex',
      text: text((row) => saidOf(row)),
      cell: cell((row) => (
        <span className={styles.details} data-home-part="answer">
          <span className={styles.line} data-home-part="details" data-ov-clip="">
            {row.reason === undefined || row.reason === '' ? (
              <Text tone="muted">{saidOf(row)}</Text>
            ) : (
              saidOf(row)
            )}
          </span>
          {answerOf(row)}
        </span>
      )),
    }),
    [answerOf],
  );
  const isMarked = gone >= 3;
  const isTold = gone >= 4;
  const name = useMemo(
    () =>
      nameColumn(
        (row, event) => {
          onOpenConnection(row.plugin, row.key, event);
        },
        isMarked,
        isTold,
      ),
    [onOpenConnection, isMarked, isTold],
  );
  const columns = useMemo((): readonly Column[] => {
    return [
      ...(!isMarked ? [name, environmentColumn(scale)] : [name]),
      ...(gone < 2 && apps > 1 ? [APP] : []),
      // Here the name gives way, and the details do not.
      ...(gone < 3 ? [details] : []),
      ...(gone === 3 ? [{ ...details, fit: 'fixed' as const, width: detailsWidth(scale) }] : []),
      ...(gone < 1 ? [OPENED] : []),
      gone < 4
        ? STATE
        : {
            ...STATE,
            // The longest word whole, in larger text too: here it does not run on below the menu.
            width: Math.ceil(100 + 72 * scale),
            cell: cell((row) => (
              <span className={styles.details} data-home-part="state">
                {row.signIn === undefined || onSignIn === undefined ? (
                  <span className={styles.line}>
                    <StateOf row={row} />
                  </span>
                ) : (
                  // The button says it: the word and the button have no room together.
                  <span {...tip(row.word)}>
                    <StatusMark role={row.role} />
                    <span className={styles.said}>{row.word}</span>
                  </span>
                )}
                {answerOf(row)}
              </span>
            )),
          },
    ];
  }, [apps, gone, isMarked, scale, name, details, answerOf, onSignIn]);

  const heading = useCallback(
    (row: HomeTableRow): DataTableHeading | undefined => {
      if (!isHeading(row)) {
        return undefined;
      }

      const { name, icon, colour, count, texts, failed, closed, folder, plugin } = row;
      // Its rows say it themselves while they are to be seen.
      const at = closed && failed !== undefined ? texts.indexOf(failed) : -1;
      return {
        name,
        picture:
          icon === undefined ? undefined : (
            <KindTile
              icon={icon}
              tone={colour === undefined ? 'neutral' : FOLDER_TONES[colour]}
              size={20}
            />
          ),
        onOpen:
          plugin === undefined
            ? undefined
            : (event) => {
                onOpenPlugin(plugin, event);
              },
        count,
        countLabel:
          count === undefined
            ? undefined
            : `${String(count)} ${count === 1 ? 'connection' : 'connections'}`,
        text:
          at < 0 ? (
            texts.join(' · ')
          ) : (
            <>
              {[...texts.slice(0, at), ''].join(' · ')}
              <span className={styles.failed}>
                <StatusMark role="error" />
              </span>
              {texts.slice(at).join(' · ')}
            </>
          ),
        commands:
          folder?.ruled !== true && (folder?.noted !== true || onNote === undefined) ? undefined : (
            <>
              {folder.ruled === true ? (
                <Chip size="small" {...tip('A rule adds connections to it')}>
                  Rule
                </Chip>
              ) : null}
              {folder.noted === true && onNote !== undefined ? (
                <IconButton
                  icon="file-text"
                  label={`Note of ${name}`}
                  size="row"
                  variant="ghost"
                  onClick={() => {
                    onNote(folder);
                  }}
                />
              ) : null}
            </>
          ),
      };
    },
    [onNote, onOpenPlugin],
  );

  // What is ticked and is not to be seen, for it is in a closed heading or was not found, stays ticked and is said.
  const visible = useMemo(() => shownIn(rows, open), [rows, open]);
  const chosen = selection?.selected.size ?? 0;
  const onShown = selection?.onShown;
  useLayoutEffect(() => {
    onShown?.(visible);
  }, [onShown, visible]);
  const unseen =
    selection === undefined ? 0 : [...selection.selected].filter((id) => !visible.has(id)).length;
  const isAll = visible.size > 0 && chosen - unseen === visible.size;
  /** The first row takes the focus that a control of the selection leaves with it. */
  const toRows = (): void => {
    if (rows.length > 0) {
      table.current?.reveal(rows[0].id, { focus: true });
    } else {
      root.current?.querySelector<HTMLElement>('[data-page-entry]')?.focus();
    }
  };

  const [said, setSaid] = useState('');
  const onKeys = (event: KeyboardEvent<HTMLElement>): void => {
    if (
      selection === undefined ||
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      !(event.target instanceof Element)
    ) {
      return;
    }

    const { key, altKey, shiftKey } = event;
    const row = event.target.closest('tbody tr');
    if (key === 'Escape' && chosen > 0 && (row !== null || event.target.matches(FIELD))) {
      event.preventDefault();
      selection.onClear();
      return;
    }

    if (row === null) {
      return;
    }

    const isCommand = (MAC ? event.metaKey : event.ctrlKey) && !altKey && !shiftKey;
    if (isCommand && key.toLowerCase() === 'a') {
      event.preventDefault();
      selection.onSelect([...visible], true);
    } else if (
      selection.onTakeOut !== undefined &&
      (MAC ? isCommand && key === 'Backspace' : key === 'Delete' && !event.ctrlKey && !altKey)
    ) {
      event.preventDefault();
      // A key that is held takes out no more than the first press did.
      const { id, folder } = rowOfMenu(row.getAttribute('data-ov-menu-key') ?? '');
      const one = groups.flatMap((group) => group.rows).find((connection) => connection.id === id);
      if (!event.repeat && one !== undefined && folder !== undefined) {
        selection.onTakeOut(one, folder);
      }
    }
  };

  /** The connections whose environment nobody can say, and those that nobody can name: a search by it does not find them. */
  const unknown = useMemo(
    () =>
      groups.reduce(
        (sum, { rows: some, waiting, unlisted }) =>
          sum +
          some.filter(({ id, environment }) => untold.has(id) || isUnknown(environment)).length +
          waiting +
          unlisted,
        0,
      ),
    [groups, untold],
  );
  const shown = found === undefined ? total : found.rows.length;
  const connected = groups.reduce(
    (sum, group) =>
      sum + group.rows.filter((row) => row.role === 'healthy' && row.closed !== true).length,
    0,
  );
  const viewState: DataViewState =
    rows.length > 0
      ? { kind: 'ready' }
      : connections === 'loading' || reading !== undefined
        ? { kind: 'loading' }
        : connections === 'failed'
          ? { kind: 'error', title: 'Connections could not be read.', onRetry }
          : found === undefined
            ? { kind: 'empty', title: 'No connections' }
            : {
                kind: 'empty',
                title: `Nothing matches "${query.trim()}"`,
                hint: unknownWords(unknown),
              };

  const search = (event: KeyboardEvent<HTMLElement>): void => {
    if (event.key === 'ArrowDown' && rows.length > 0 && !event.nativeEvent.isComposing) {
      event.preventDefault();
      table.current?.reveal((firstShown(rows, open) ?? rows[0]).id, { focus: true });
    }
  };

  /** On a row Escape gives the whole list back, as it does in the field. */
  const giveBack = (event: KeyboardEvent<HTMLElement>): void => {
    if (
      event.key === 'Escape' &&
      query !== '' &&
      !event.defaultPrevented &&
      event.target instanceof Element &&
      event.target.closest('tbody') !== null
    ) {
      event.preventDefault();
      setQuery('');
      root.current?.querySelector<HTMLElement>('[data-page-entry]')?.focus();
    }
  };

  return (
    <div
      ref={root}
      className={styles.list}
      data-home-part="list"
      aria-busy={connections === 'loading'}
      onKeyDown={(event) => {
        // The text of a search goes first, and what is ticked with the next one.
        giveBack(event);
        onKeys(event);
      }}
    >
      <DataView<HomeTableRow>
        label="Connections"
        header={<PageHeader title="Home" />}
        toolbarLayout="compact"
        toolbar={
          <WorkspaceToolbar
            label="Find and group connections"
            end={
              pageMenu === undefined ? undefined : (
                <IconButton
                  icon="ellipsis"
                  label="Home actions"
                  variant="ghost"
                  data-home-part="page-menu"
                  {...menuTrigger(pageMenu)}
                />
              )
            }
          >
            <span className={styles.lane} data-home-part="lane">
              <span className={styles.search} data-snug={snug ? '' : undefined} onKeyDown={search}>
                <SearchField
                  label="Search connections"
                  placeholder="Find a connection"
                  value={query}
                  onValueChange={setQuery}
                  onSubmit={() => {
                    if (best !== undefined) {
                      activate(best, undefined);
                    }
                  }}
                  data-home-part="search"
                  data-page-entry=""
                />
              </span>
              <Select
                label="Group by"
                value={by}
                options={BY.filter(
                  ({ value }) =>
                    value === by ||
                    value === 'folder' ||
                    value === 'app' ||
                    value === 'none' ||
                    offers.includes(value),
                )}
                onValueChange={(next) => {
                  onLook({ by: BY.find(({ value }) => value === next)!.value });
                }}
                data-home-part="group-by"
              />
              <PartButtons parts={parts} own={own} />
            </span>
          </WorkspaceToolbar>
        }
        state={viewState}
        footer={{
          shown,
          // No number is said of a list that is not whole for the first time.
          withoutCount: connections === 'loading' || (total === 0 && reading !== undefined),
          total: { kind: 'exact', value: total },
          noun: 'connection',
          plural: 'connections',
          selection:
            selection === undefined
              ? undefined
              : {
                  count: chosen,
                  onClear: () => {
                    selection.onClear();
                    toRows();
                  },
                  onFocusLost: toRows,
                  actions: selection.actions,
                },
          status:
            underWay !== undefined
              ? { text: underWay, busy: true }
              : connections === 'failed'
                ? {
                    text: 'Connections could not be read.',
                    action: { label: 'Retry', onSelect: onRetry },
                  }
                : connections === 'loading'
                  ? { text: 'Reading connections…', busy: true }
                  : reading !== undefined
                    ? {
                        text: `${unseen > 0 ? `${String(unseen)} not shown · ` : ''}Reading connections of ${reading}…`,
                        busy: true,
                      }
                    : found !== undefined &&
                        found.rows.length > 0 &&
                        unknown > 0 &&
                        asksEnvironment(query, groups)
                      ? { text: unknownWords(unknown) ?? '' }
                      : unseen > 0
                        ? { text: `${String(unseen)} not shown` }
                        : connected > 0
                          ? { text: `${String(connected)} connected` }
                          : undefined,
        }}
        table={{
          rows,
          getRowKey: (row) => row.id,
          columns,
          rowsAreImmutable: true,
          rowGlyph: 20,
          current: best?.id,
          selection:
            selection === undefined
              ? undefined
              : {
                  selected: selection.selected,
                  onToggle: (row) => {
                    const on = !selection.selected.has(row.id);
                    const places = placesOf(rows, row.id);
                    setSaid(on && places.length > 0 ? `Also ticked in ${places.join(', ')}` : '');
                    selection.onSelect([row.id], on);
                  },
                  onRange: (some, on) => {
                    selection.onSelect(
                      some.map(({ id }) => id),
                      on,
                    );
                  },
                  view: `${by}\n${query}`,
                  boxes: 'near',
                  keys: 'space',
                  label: (row) => `Select ${row.name}`,
                  all: {
                    state: isAll ? true : chosen > unseen ? 'mixed' : false,
                    label: 'Select all shown',
                    onToggle: () => {
                      selection.onSelect([...visible], !isAll);
                    },
                  },
                },
          handle: table,
          onRowActivate: activate,
          // With nothing to fold no row keeps the room of a chevron.
          nest: rows.some(isHeading)
            ? { children: childrenOf, open, onOpenChange: fold, heading }
            : undefined,
          rowMenu: menu,
          rowMenuKey: menuKeyOf,
          rowMenuLabel: menuLabelOf,
        }}
      />
      <span className={styles.said} role="status">
        {said}
      </span>
    </div>
  );
}

/** What a search says of the connections whose environment nobody can say: that it found none of them does not mean that there is none. */
const unknownWords = (count: number): string | undefined =>
  count === 0
    ? undefined
    : count === 1
      ? "The environment of 1 connection can't be read now."
      : `The environments of ${count.toLocaleString('en-US')} connections can't be read now.`;

const childrenOf = (row: HomeTableRow): readonly HomeTableRow[] | undefined =>
  isHeading(row) ? row.rows : undefined;

/** A row in a folder of the person's can be taken out of it, so its menu is told of the folder. */
const menuKeyOf = (row: HomeTableRow, parent: HomeTableRow | undefined): string =>
  rowMenuKey(
    row.id,
    parent !== undefined &&
      isHeading(parent) &&
      !isHeading(row) &&
      parent.folder?.keeper === undefined
      ? parent.folder?.key
      : undefined,
  );
const menuLabelOf = (row: HomeTableRow, parent: HomeTableRow | undefined): string =>
  parent === undefined || isHeading(row)
    ? `${row.name} actions`
    : `${row.name} actions in ${parent.name}`;
