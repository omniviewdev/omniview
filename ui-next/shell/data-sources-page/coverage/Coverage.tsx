import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Avatar,
  Button,
  EmptyState,
  Icon,
  InspectorPanel,
  isIconName,
  LoadingBody,
  MiddleEllipsis,
  Notice,
  SearchField,
  Stack,
  Text,
  type IconName,
} from '@omniviewdev/kit';
import { Fragment, useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { nameOf, typeOf, type Source } from '../model';
import type { Page } from '../page';
import { takeFocus } from '../parts/focus';
import { useNarrow } from '../parts/narrow';
import { Notices, notRunning } from '../parts/Notices';
import { ProblemPanel } from '../parts/ProblemPanel';
import { Scroller } from '../parts/Scroller';
import { SourceMark } from '../parts/SourceMark';
import type { UsedByActions } from '../parts/UsedBy';
import type { Target } from '../types';
import styles from './Coverage.module.css';
import {
  cellOf,
  groupsOf,
  KINDS,
  kindsOf,
  settled,
  type Cell,
  type Group,
  type Kind,
  type Row,
} from './model';

// The Coverage tab: a row for each connection, a column for each kind of data. It answers another question than the list of sources does, so it is a tab and not a layout.

/** From this many connections on, one is found by its name. */
const SEARCH_FROM = 12;

const UNKNOWN: Readonly<Record<NonNullable<Cell['why']>, string>> = {
  checking: 'Checking',
  unread: 'Could not be read',
  disconnected: 'Not connected',
  unready: 'Not running',
};

const glyph = (kind: Kind): IconName => (isIconName(kind.icon) ? kind.icon : 'box');

/** A source that fails is not offered, and is marked where it is read. */
const failing = (page: Page, source: Source): 'error' | 'attention' | undefined => {
  const { role } = page.standing(source);
  return role === 'error' || role === 'attention' ? role : undefined;
};

/** What a cell says, with its mark: the source that works, where several are read. */
function said(page: Page, cell: Cell) {
  if (cell.level === 'from') {
    const first =
      cell.from.find(({ source }) => source === undefined || failing(page, source) === undefined) ??
      cell.from[0];
    const status = first.source === undefined ? undefined : failing(page, first.source);
    return {
      words: first.name,
      more: cell.from.length - 1,
      status,
      standing: status === undefined ? undefined : page.standing(first.source!).word,
      mark:
        first.source === undefined ? (
          <Icon name="check" />
        ) : (
          <SourceMark icon={page.iconOf(first.source)} size={24} status={status} />
        ),
    };
  }

  const words =
    cell.level === 'own'
      ? 'From the connection'
      : cell.level === 'current'
        ? 'No history'
        : cell.level === 'empty'
          ? 'Nothing yet'
          : cell.level === 'closed'
            ? 'Not available'
            : cell.why === 'checking'
              ? 'Checking'
              : 'Not known';
  const icon =
    cell.level === 'own'
      ? 'check'
      : cell.level === 'current'
        ? 'circle-half'
        : cell.level === 'empty'
          ? 'plus'
          : undefined;
  return {
    words,
    more: 0,
    status: undefined,
    standing: undefined,
    mark: icon === undefined ? null : <Icon name={icon} />,
  };
}

const idOf = (row: Row, kind: Kind): string => `${row.key}\n${kind.label}`;

/** The arrows move over the cells as over a grid; the grid is one stop of Tab. */
function move(event: KeyboardEvent<HTMLTableElement>) {
  const at = (event.target as HTMLElement).closest<HTMLElement>('[data-cell]');
  if (at === null) {
    return;
  }

  const cellsOf = (line: Element | undefined) => [
    ...(line?.querySelectorAll<HTMLElement>('[data-cell]') ?? []),
  ];
  const lines = [...event.currentTarget.querySelectorAll('tbody tr')].filter(
    (line) => line.querySelector('[data-cell]') !== null,
  );
  const line = lines.indexOf(at.closest('tr')!);
  const row = cellsOf(lines[line]);
  const column = row.indexOf(at);
  const next =
    event.key === 'ArrowLeft'
      ? row[column - 1]
      : event.key === 'ArrowRight'
        ? row[column + 1]
        : event.key === 'ArrowUp'
          ? cellsOf(lines[line - 1])[column]
          : event.key === 'ArrowDown'
            ? cellsOf(lines[line + 1])[column]
            : event.key === 'Home'
              ? row[0]
              : event.key === 'End'
                ? row.at(-1)
                : undefined;
  if (next !== undefined) {
    event.preventDefault();
    next.focus();
  }
}

type Props = {
  readonly page: Page;
  readonly actionsFor: (provider: Target, datasource: string) => UsedByActions;
  /** Adds a source that this connection will read. */
  readonly onAdd: (about: Target) => void;
  readonly late: boolean;
  /** Asks the window to load one plugin's connections; answers whether it could. */
  readonly loadConnections: (plugin: string) => Promise<boolean>;
};

/** What the table showed: kept while a plugin is away. */
type Drawn = { readonly groups: readonly Group[]; readonly kinds: readonly Kind[] };

const NOTHING_DRAWN: Drawn = { groups: [], kinds: [] };

const markOf = ({ groups, kinds }: Drawn): string =>
  JSON.stringify([
    kinds.map(({ label }) => label),
    groups.map(({ plugin, name, away, answer, rows }) => [
      plugin,
      name,
      away,
      answer,
      rows.map((row) => [row.key, row.name, row.why]),
    ]),
  ]);

type PanelProps = Omit<Props, 'late' | 'loadConnections'> & {
  readonly cell: Cell;
  readonly row: Row;
  readonly kind: Kind;
  readonly plugin: string;
  readonly onClose: () => void;
  readonly onUse: (source: string) => void;
};

function CellPanel({
  page,
  actionsFor,
  onAdd,
  onUse,
  cell,
  row,
  kind,
  plugin,
  onClose,
}: PanelProps) {
  const title = `${kind.label} for ${row.name}`;
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    takeFocus(panel.current);
  }, [title]);
  const working = page.busy ? 'Working' : undefined;
  const others = cell.offers
    ? page.sources.filter(
        (source) =>
          source.keeper.target.plugin !== row.target.plugin &&
          cell.wants(typeOf(source.form, source.datasource)?.kinds ?? []) &&
          !cell.from.some(({ key }) => key === source.key),
      )
    : [];
  return (
    <section
      ref={panel}
      className={styles.panel}
      aria-label={title}
      tabIndex={-1}
      onKeyDown={(event) => {
        if (event.key === 'Escape' && !event.defaultPrevented) {
          event.preventDefault();
          onClose();
        }
      }}
    >
      <InspectorPanel title={title} icon={glyph(kind)} meta={plugin} onClose={onClose}>
        <Stack gap={12}>
          {page.refused === undefined ? null : (
            <Notice tone="error" live="alert">
              {page.refused}
            </Notice>
          )}
          {cell.level === 'unknown' ? (
            <Text as="p" tone="muted">
              {UNKNOWN[cell.why!]}
            </Text>
          ) : null}
          {cell.level === 'empty' || cell.level === 'closed' ? (
            <Text as="p" tone="muted">
              {said(page, cell).words}
            </Text>
          ) : null}
          {cell.from.length === 0 && cell.own === undefined ? null : (
            <Stack gap={8}>
              <Text as="h3" variant="title">
                Read from
              </Text>
              {cell.from.map(({ key, name, source }) => (
                <div key={key} className={styles.offer}>
                  {source === undefined ? null : (
                    <SourceMark
                      icon={page.iconOf(source)}
                      size={24}
                      status={failing(page, source)}
                    />
                  )}
                  <span className={styles.named}>
                    <bdi>{name}</bdi>
                    {source === undefined ? null : (
                      <Text variant="caption" tone="muted">
                        {page.standing(source).word}
                      </Text>
                    )}
                  </span>
                  {source === undefined ? null : (
                    <Button
                      size="compact"
                      description={name}
                      onClick={() => {
                        page.store.set(() => ({
                          tab: 'sources',
                          view: { kind: 'source', key: source.key },
                        }));
                      }}
                    >
                      Open
                    </Button>
                  )}
                </div>
              ))}
              {cell.own === undefined ? null : (
                <Text as="p">
                  {cell.own === 'current' ? 'The connection, without history' : 'The connection'}
                </Text>
              )}
            </Stack>
          )}
          {others.length === 0 ? null : (
            <Stack gap={8}>
              <Text as="h3" variant="title">
                Your sources
              </Text>
              <Text
                as="p"
                variant="caption"
                tone="muted"
              >{`Using one tells its plugin the names, kinds and scopes of what is in ${nameOf(row.name)}, and has it run the queries of its charts.`}</Text>
              {others.map((source) => {
                const name = nameOf(source.datasource.name);
                return (
                  <div key={source.key} className={styles.offer}>
                    <SourceMark
                      icon={page.iconOf(source)}
                      size={24}
                      status={failing(page, source)}
                    />
                    <span className={styles.named}>
                      <bdi>{name}</bdi>
                    </span>
                    <Button
                      size="compact"
                      description={name}
                      disabledReason={
                        working ??
                        (failing(page, source) === undefined ? undefined : 'It does not work now')
                      }
                      onClick={() => {
                        onUse(source.key);
                        actionsFor(source.keeper.target, source.datasource.id).bind(row.target);
                      }}
                    >
                      Use here
                    </Button>
                  </div>
                );
              })}
            </Stack>
          )}
          {cell.offers ? (
            <div>
              <Button
                icon="plus"
                onClick={() => {
                  onAdd(row.target);
                }}
              >
                Connect a new source
              </Button>
            </div>
          ) : null}
        </Stack>
      </InspectorPanel>
    </section>
  );
}

export function Coverage({ page, actionsFor, onAdd, late, loadConnections }: Props) {
  const { state, store, snapshot, products } = page;
  const { ref, narrow } = useNarrow();
  const [drawn, setDrawn] = useState(NOTHING_DRAWN);
  const groups = groupsOf(snapshot, page.connections, drawn.groups);
  // A column that only an absent plugin's connections have stays with their rows.
  const now = kindsOf(snapshot, groups, products);
  const kinds = groups.some(({ away }) => away)
    ? KINDS.filter((each) => now.includes(each) || drawn.kinds.includes(each))
    : now;
  const next = { groups, kinds };
  if (markOf(next) !== markOf(drawn)) {
    setDrawn(next);
  }

  const answered = (plugin: string, answer: Group['answer']) => {
    setDrawn((last) => ({
      ...last,
      groups: last.groups.map((group) =>
        group.plugin === plugin && group.away ? { ...group, answer } : group,
      ),
    }));
  };

  // A plugin that runs and lists none of those drawn is asked once to load its connections: a list that answers with none is an answer.
  const asked = useRef(new Set<string>());
  useEffect(() => {
    const back = new Set(
      groups
        .filter((group) => group.away && group.rows[0]?.why === 'checking')
        .map((group) => group.plugin),
    );
    for (const plugin of asked.current) {
      if (!back.has(plugin)) {
        asked.current.delete(plugin);
      }
    }

    for (const plugin of back) {
      if (!asked.current.has(plugin)) {
        asked.current.add(plugin);
        void loadConnections(plugin).then((read) => {
          answered(plugin, read ? 'read' : 'failed');
        });
      }
    }
  });

  const count = groups.reduce((sum, group) => sum + group.rows.length, 0);
  const needle = count < SEARCH_FROM ? '' : state.find.trim().toLocaleLowerCase();
  const shown =
    needle === ''
      ? groups
      : groups.flatMap((group) => {
          const rows = group.name.toLocaleLowerCase().includes(needle)
            ? group.rows
            : group.rows.filter((row) => row.name.toLocaleLowerCase().includes(needle));
          return rows.length === 0 ? [] : [{ ...group, rows }];
        });
  const found = shown.reduce((sum, group) => sum + group.rows.length, 0);

  const group = groups.find(({ rows }) => rows.some((row) => row.key === state.cell?.about));
  const row = group?.rows.find((each) => each.key === state.cell?.about);
  const kind = kinds.find((each) => each.label === state.cell?.kind);
  const open =
    row === undefined || kind === undefined ? undefined : { row, kind, plugin: group!.name };

  // The one cell that Tab reaches: the one that had the focus last, else the first that is shown.
  const [active, setActive] = useState<string>();
  const firstRow = shown[0]?.rows[0];
  const tabbable =
    active !== undefined &&
    shown.some(({ rows }) => rows.some((each) => active.startsWith(`${each.key}\n`)))
      ? active
      : firstRow === undefined || kinds[0] === undefined
        ? undefined
        : idOf(firstRow, kinds[0]);
  // The cell takes the focus back when what it opened goes.
  const back = useRef<string | undefined>(undefined);
  useEffect(() => {
    const id = back.current;
    if (id !== undefined && open === undefined) {
      back.current = undefined;
      takeFocus(
        [...(ref.current?.querySelectorAll<HTMLElement>('[data-cell]') ?? [])].find(
          (each) => each.dataset.cell === id,
        ),
      );
    }
  });
  // "Use here" goes with its source once the place reads it, and would take the focus along.
  const taken = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (
      open !== undefined &&
      taken.current !== undefined &&
      cellOf(snapshot, products, open.row, open.kind).from.some(({ key }) => key === taken.current)
    ) {
      taken.current = undefined;
      if (document.activeElement === document.body) {
        const id = idOf(open.row, open.kind);
        // Where the page is narrow the panel stands alone.
        takeFocus(
          [...(ref.current?.querySelectorAll<HTMLElement>('[data-cell]') ?? [])].find(
            (each) => each.dataset.cell === id,
          ) ?? ref.current?.querySelector<HTMLElement>('section'),
        );
      }
    }
  });
  const close = () => {
    back.current = open === undefined ? undefined : idOf(open.row, open.kind);
    store.set(() => ({ cell: undefined }));
  };

  let body;
  if (!settled(snapshot, groups) && !late) {
    body = <LoadingBody label="Loading coverage" columns={3} />;
  } else if (count === 0) {
    // The connections of a plugin that is switched off are not listed, and it may well have some.
    const off = notRunning(page);
    body =
      off === undefined ? (
        <EmptyState
          icon="cable"
          title="No connections"
          hint="No installed plugin has one that reads a source."
        />
      ) : (
        <EmptyState
          icon="cable"
          title={off.title}
          action={
            page.openPlugins === undefined
              ? undefined
              : { label: 'Open Plugins', onSelect: page.openPlugins }
          }
        />
      );
  } else {
    body = (
      <Stack gap={12}>
        <Notices page={page} late={late} />
        {groups
          .filter((each) => each.answer === 'failed')
          .map((each) => (
            <ProblemPanel
              key={each.plugin}
              name={each.name}
              title="connections could not be read"
              actions={
                <Button
                  onClick={() => {
                    answered(each.plugin, undefined);
                  }}
                >
                  Try again
                </Button>
              }
            />
          ))}
        {count < SEARCH_FROM ? null : (
          <div className={styles.search}>
            <SearchField
              label="Search connections"
              value={state.find}
              count={needle === '' ? undefined : `${String(found)} of ${String(count)}`}
              onValueChange={(find) => {
                store.set(() => ({ find }));
              }}
            />
          </div>
        )}
        {needle !== '' && found === 0 ? (
          <Text
            as="p"
            tone="muted"
          >{`No connection matches \u201c${nameOf(state.find.trim())}\u201d.`}</Text>
        ) : (
          <div className={styles.frame}>
            <table className={styles.map} role="grid" aria-label="Coverage" onKeyDown={move}>
              <thead>
                <tr>
                  <th scope="col">Connection</th>
                  {kinds.map((each) => (
                    <th key={each.label} scope="col">
                      <span className={styles.kind}>
                        <Icon name={glyph(each)} />
                        {each.label}
                      </span>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {shown.map(({ plugin, name, rows }) => (
                  <Fragment key={plugin}>
                    <tr>
                      <th className={styles.group} scope="rowgroup" colSpan={kinds.length + 1}>
                        <bdi>{name}</bdi>
                      </th>
                    </tr>
                    {rows.map((each) => (
                      <tr key={each.key}>
                        <th scope="row">
                          <span className={styles.connection}>
                            <Avatar
                              identity={connectionIdentity({
                                plugin,
                                key: each.target.connection,
                                name: each.name,
                              })}
                              size={16}
                            />
                            <span>
                              <bdi>
                                <MiddleEllipsis>{each.name}</MiddleEllipsis>
                              </bdi>
                              {each.why === undefined ? null : <small>{UNKNOWN[each.why]}</small>}
                            </span>
                          </span>
                        </th>
                        {kinds.map((column) => {
                          const cell = cellOf(snapshot, products, each, column);
                          const { words, more, status, standing, mark } = said(page, cell);
                          const id = idOf(each, column);
                          return (
                            <td key={column.label}>
                              <button
                                type="button"
                                className={styles.cell}
                                data-cell={id}
                                data-level={cell.level}
                                data-status={status}
                                tabIndex={id === tabbable ? 0 : -1}
                                aria-label={`${column.label} for ${each.name}: ${words}${more > 0 ? ` and ${String(more)} more` : ''}${standing === undefined ? '' : `, ${standing}`}`}
                                aria-pressed={
                                  open?.row.key === each.key && open.kind.label === column.label
                                }
                                onFocus={() => {
                                  setActive(id);
                                }}
                                onClick={() => {
                                  store.set(() => ({
                                    cell: { about: each.key, kind: column.label },
                                  }));
                                }}
                              >
                                {mark}
                                {cell.level === 'from' ? (
                                  <span className={styles.name}>
                                    <bdi>
                                      <MiddleEllipsis>{words}</MiddleEllipsis>
                                    </bdi>
                                  </span>
                                ) : (
                                  <span className={styles.words} data-ov-clip="">
                                    <bdi>{words}</bdi>
                                  </span>
                                )}
                                {more > 0 ? <small>{`+${String(more)}`}</small> : null}
                              </button>
                            </td>
                          );
                        })}
                      </tr>
                    ))}
                  </Fragment>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Stack>
    );
  }

  return (
    <div ref={ref} className={styles.split}>
      {narrow === undefined || (narrow && open !== undefined) ? null : (
        <Scroller store={store} at="coverage" className={styles.page} scrolls="body">
          {body}
        </Scroller>
      )}
      {narrow === undefined || open === undefined ? null : (
        <div className={narrow ? styles.only : styles.beside}>
          <CellPanel
            page={page}
            actionsFor={actionsFor}
            onAdd={onAdd}
            onUse={(source) => {
              taken.current = source;
            }}
            cell={cellOf(snapshot, products, open.row, open.kind)}
            row={open.row}
            kind={open.kind}
            plugin={open.plugin}
            onClose={close}
          />
        </div>
      )}
    </div>
  );
}
