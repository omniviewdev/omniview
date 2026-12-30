import { useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import { Button } from '../Button';
import { isIconName } from '../Icon';
import type { KindTileTone } from '../KindTile';
import { ResourceGlyph } from '../ResourceGlyph';
import { RovingGroup } from '../RovingGroup';
import { Status } from '../Status';
import type { GraphRow } from './describe';
import styles from './GraphList.module.css';
import { kindOf, progressLimit } from './scene';
import type { GraphKind, GraphNouns, GraphTime } from './types';
import { wordsFor } from './words';

/** The tone of a glyph in a list that matches the hue of its node: the data palette's names for the brand tones the tile has. */
const TONES = {
  blue: 'blue',
  green: 'green',
  amber: 'orange',
  red: 'red',
  purple: 'purple',
  cyan: 'teal',
  gray: 'neutral',
} as const satisfies Record<DataColor, KindTileTone>;

export type GraphListProps = {
  /** The name of the table: what the graph is ("Graph, 8 resources and 7 connections, centred on checkout-api"). */
  readonly label: string;
  /** The time of the graph. Only a present node in a live graph shows motion. Default `live`. */
  readonly time?: GraphTime | undefined;
  /** One row for each node of the graph, in reading order (`graphRows`). */
  readonly rows: readonly GraphRow[];
  /** When the graph exceeds a drawing limit, explain why and page through all the original rows and connections. */
  readonly pagedReason?: string | undefined;
  /** The original node and connection the keyboard reached, for entering a paged list without a selection. */
  readonly focusedId?: string | undefined;
  readonly focusedEdgeId?: string | undefined;
  /** An original node, and one of its connections, to open the list on ahead of the selection and the keyboard: a request from outside the list, such as the count of what a picture left out. It selects nothing. The list takes it as the person's place, so it may go once the list has opened there. */
  readonly revealId?: string | undefined;
  readonly revealEdgeId?: string | undefined;
  readonly kinds: Readonly<Record<string, GraphKind>>;
  /** What the nodes and the connections are called: the summary line and two of the headings. */
  readonly nouns: GraphNouns;
  readonly selectedId?: string | undefined;
  /** The selected connection: its button in the rows at both of its ends is pressed. */
  readonly selectedEdgeId?: string | undefined;
  /** A node was chosen: its name in the first column is the control. */
  readonly onSelect: (id: string) => void;
  /** A connection was chosen: each connection in the last column is a button. Absent, the list only says them. */
  readonly onSelectEdge?: ((id: string) => void) | undefined;
  /** A node that is `live` asks to be opened: its "Open" command. Absent, the list offers none. */
  readonly onActivate?: ((id: string) => void) | undefined;
  /** A node asks for the connections that were left out: its "+N" command. Absent, the list only says how many. */
  readonly onExpand?: ((id: string) => void) | undefined;
} & DataAttributes;

const PAGE_ROWS = 50;
const PAGE_CONNECTIONS = 200;

type Page = { readonly start: number; readonly end: number; readonly offset: number };

/** Pack whole rows together. Only a row that cannot fit on a page by itself needs a continuation. */
function listPages(rows: readonly GraphRow[]): Page[] {
  const pages: Page[] = [];
  let start = 0;
  let used = 0;
  for (const [index, row] of rows.entries()) {
    const count = row.connections.length;
    if (index > start && (index - start === PAGE_ROWS || used + count > PAGE_CONNECTIONS)) {
      pages.push({ start, end: index, offset: 0 });
      start = index;
      used = 0;
    }

    if (count > PAGE_CONNECTIONS) {
      for (let offset = 0; offset < count; offset += PAGE_CONNECTIONS) {
        pages.push({ start: index, end: index + 1, offset });
      }

      start = index + 1;
    } else {
      used += count;
    }
  }

  if (start < rows.length) {
    pages.push({ start, end: rows.length, offset: 0 });
  }

  return pages;
}

/** Prefer the end the user was reading. An edge selected outside the list may have no known end. */
function pageOf(
  rows: readonly GraphRow[],
  pages: readonly Page[],
  id: string | undefined,
  edgeId: string | undefined,
  offset = 0,
  direction?: GraphRow['connections'][number]['direction'],
): number | undefined {
  let at = id === undefined ? -1 : rows.findIndex((row) => row.node.id === id);
  let index = -1;
  if (edgeId !== undefined) {
    // A loop is listed at both of its ends in one row. Stay with the end that had focus.
    const find = (row: GraphRow) => {
      const end =
        direction === undefined
          ? -1
          : row.connections.findIndex(
              (entry) => entry.edge.id === edgeId && entry.direction === direction,
            );
      return end >= 0 ? end : row.connections.findIndex((entry) => entry.edge.id === edgeId);
    };

    if (at >= 0) {
      index = find(rows.at(at)!);
    }

    if (index < 0) {
      for (const [i, row] of rows.entries()) {
        if (i !== at) {
          index = find(row);
          if (index >= 0) {
            at = i;
            break;
          }
        }
      }
    }
  }

  if (at < 0) {
    return undefined;
  }

  const first = pages.findIndex((page) => page.start <= at && at < page.end);
  const position =
    index >= 0 ? index : Math.min(offset, Math.max(0, rows.at(at)!.connections.length - 1));
  return first + Math.floor(position / PAGE_CONNECTIONS);
}

/** A row's command buttons. The name and the connections are found by their ids. */
type RowAction = 'open' | 'expand';

type Visit = {
  /** The page the control was on. A list of one page has none; it is a page only once it gains a second. */
  readonly page: Page | undefined;
  readonly index: number;
  readonly nodeId: string;
  readonly edgeId: string | undefined;
  readonly direction: GraphRow['connections'][number]['direction'] | undefined;
  readonly action: RowAction | undefined;
  /** Not the person's: a request to reveal the original (`revealId`), whose control is not under their focus yet. */
  readonly asked?: boolean | undefined;
  readonly requestedId: string | undefined;
  readonly requestedEdgeId: string | undefined;
};

function connectionCount(rows: readonly GraphRow[]): number {
  let count = 0;
  for (const row of rows) {
    for (const connection of row.connections) {
      if (connection.direction === 'out') {
        count += 1;
      }
    }
  }

  return count;
}

/**
 * The text alternative of a graph. It keeps every original node and connection, even when the picture folds or merges them. The rows carry status, roll-ups, descendant counts and node details in the same words as the screen reader's
 * sentences. A node's name selects it, a connection is a button that selects it, a node that is live has an Open command, and a node with
 * connections left out has a command that asks for them: what the picture does by pointer is here by button. The buttons are one Tab stop (the arrows move between them). Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 */
export function GraphList({
  label,
  time = 'live',
  rows,
  kinds,
  nouns,
  pagedReason,
  focusedId,
  focusedEdgeId,
  revealId,
  revealEdgeId,
  selectedId,
  selectedEdgeId,
  onSelect,
  onSelectEdge,
  onActivate,
  onExpand,
  ...rest
}: GraphListProps) {
  const words = wordsFor(nouns);
  const prefix = useId();
  const groupHeading = `${prefix}-group`;
  const connections = useMemo(() => connectionCount(rows), [rows]);
  const grouped = useMemo(() => rows.some((row) => row.group !== undefined), [rows]);
  const paged = pagedReason !== undefined;
  // Rows and connections are paged by count even when the graph fits the drawing: a list that fits one page, and has no limit to explain, is a plain table.
  const pages = useMemo(() => {
    const byCount = listPages(rows);
    return paged || byCount.length > 1 ? byCount : [];
  }, [paged, rows]);
  const tracked = pages.length > 0;
  const requestedId = selectedId ?? focusedId;
  const requestedEdgeId = selectedEdgeId ?? (selectedId === undefined ? focusedEdgeId : undefined);
  const [visit, setVisit] = useState<Visit>();

  // A request from outside to open on an original is a visit the person did not make. The list takes it as their place, so that the request may go once it has been seen.
  const request = revealId === undefined ? undefined : JSON.stringify([revealId, revealEdgeId]);
  const [seen, setSeen] = useState<string>();
  if (request !== seen) {
    setSeen(request);
    if (revealId !== undefined) {
      setVisit({
        page: undefined,
        index: 0,
        nodeId: revealId,
        edgeId: revealEdgeId,
        direction: undefined,
        action: undefined,
        asked: true,
        requestedId,
        requestedEdgeId,
      });
    }
  }

  // Paging away from the selection is intentional. Follow a new selection, but don't jump to the
  // opposite end of a link when the user selects the one that already has focus here.
  if (
    visit !== undefined &&
    (visit.requestedId !== requestedId || visit.requestedEdgeId !== requestedEdgeId)
  ) {
    const here =
      requestedEdgeId === undefined
        ? visit.nodeId === requestedId
        : visit.edgeId === requestedEdgeId;
    setVisit(here ? { ...visit, requestedId, requestedEdgeId } : undefined);
  }

  const current = useMemo(() => {
    if (pages.length === 0) {
      return 0;
    }

    const end = selectedEdgeId === undefined ? selectedId : (selectedId ?? focusedId);
    const hinted = () =>
      pageOf(rows, pages, end, selectedEdgeId) ??
      pageOf(rows, pages, focusedId, focusedEdgeId) ??
      0;
    if (visit === undefined) {
      return hinted();
    }

    if (visit.page !== undefined && pages.at(visit.index) === visit.page) {
      return visit.index;
    }

    // Live inserts may move the active control across a page break; stay with its original id. A visit without a page has no place to stay at.
    return (
      pageOf(rows, pages, visit.nodeId, visit.edgeId, visit.page?.offset, visit.direction) ??
      (visit.page === undefined ? hinted() : Math.min(visit.index, pages.length - 1))
    );
  }, [rows, pages, visit, selectedId, selectedEdgeId, focusedId, focusedEdgeId]);
  const page = pages.at(current);
  const visible = useMemo(
    () => (page === undefined ? rows : rows.slice(page.start, page.end)),
    [rows, page],
  );
  const limit = progressLimit(visible, (row) => row.node);
  const goTo = (index: number) => {
    const next = pages.at(index)!;
    setVisit({
      page: next,
      index,
      nodeId: rows.at(next.start)!.node.id,
      edgeId: undefined,
      direction: undefined,
      action: undefined,
      requestedId,
      requestedEdgeId,
    });
  };

  const body = useRef<HTMLTableSectionElement>(null);
  const active = useRef<HTMLElement | null>(null);
  const targetId = visit?.nodeId ?? requestedId;
  const targetEdgeId = visit === undefined ? requestedEdgeId : visit.edgeId;
  const targetAction = visit?.action;
  useLayoutEffect(() => {
    const table = body.current;
    if (page === undefined || table === null) {
      return;
    }

    const previous = active.current;
    const lost =
      previous !== null &&
      !previous.isConnected &&
      table.ownerDocument.activeElement === table.ownerDocument.body;
    if (lost || visit === undefined || visit.asked === true) {
      const target =
        table.querySelector<HTMLElement>('[data-ov-target]') ??
        table.querySelector<HTMLElement>('[aria-pressed="true"]');
      if (lost) {
        const button =
          target?.matches('button') === true ? target : target?.querySelector('button');
        (button ?? table.querySelector('button'))?.focus();
      } else {
        target?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
      }
    }
  }, [page, visit, targetId, targetEdgeId, targetAction]);

  const last = pages.length - 1;
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="list"
      data-ov-paged={paged ? 'true' : undefined}
    >
      {paged ? (
        <p className={styles.limit} role="status" data-ov-part="graph-limit">
          {pagedReason}
        </p>
      ) : null}
      <p className={styles.summary}>{words.listSummary(rows.length, connections)}</p>
      {pages.length > 1 ? (
        <div className={styles.pages}>
          {last > 1 ? (
            <Button
              size="row"
              disabledReason={current === 0 ? words.atStart : undefined}
              onClick={() => {
                goTo(0);
              }}
            >
              {words.firstPage}
            </Button>
          ) : null}
          <Button
            size="row"
            disabledReason={current === 0 ? words.atStart : undefined}
            onClick={() => {
              goTo(current - 1);
            }}
          >
            {words.previousPage}
          </Button>
          <span aria-live="polite" aria-atomic="true">
            {words.listPage(current + 1, pages.length)}
          </span>
          <Button
            size="row"
            disabledReason={current === last ? words.atEnd : undefined}
            onClick={() => {
              goTo(current + 1);
            }}
          >
            {words.nextPage}
          </Button>
          {last > 1 ? (
            <Button
              size="row"
              disabledReason={current === last ? words.atEnd : undefined}
              onClick={() => {
                goTo(last);
              }}
            >
              {words.lastPage}
            </Button>
          ) : null}
        </div>
      ) : null}
      <RovingGroup key={current} label={label} kind="column">
        <table className={styles.table}>
          <thead>
            <tr>
              <th scope="col">{words.listResource}</th>
              <th scope="col">{words.listKind}</th>
              {grouped ? (
                <th scope="col" id={groupHeading}>
                  {words.listGroup}
                </th>
              ) : null}
              <th scope="col">{words.listState}</th>
              <th scope="col">{words.listConnections}</th>
            </tr>
          </thead>
          <tbody
            ref={body}
            // A list of one page is watched too: the control that has focus must still be found when a live insert gives it a second page.
            onFocus={(event) => {
              const nodeId = event.target.closest('tr')?.dataset.ovId;
              if (nodeId !== undefined) {
                active.current = event.target;
                const link = event.target.closest('li');
                const action = event.target.dataset.ovAction as RowAction | undefined;
                setVisit({
                  page,
                  index: current,
                  nodeId,
                  edgeId: link?.dataset.ovEdge,
                  direction: link?.dataset.ovDirection as Visit['direction'],
                  action,
                  requestedId,
                  requestedEdgeId,
                });
              }
            }}
            onBlur={(event) => {
              // The control that had focus lost it while it was in the page: the user left it, so a later update must not take focus back.
              if (event.target === active.current) {
                active.current = null;
              }
            }}
          >
            {visible.map((row, index) => {
              const { node } = row;
              const split = page !== undefined && row.connections.length > PAGE_CONNECTIONS;
              const offset = page?.offset ?? 0;
              const links = split
                ? row.connections.slice(offset, offset + PAGE_CONNECTIONS)
                : row.connections;
              // Roving focus lands on the button, not the table cells. Reference the same visible words in either mode.
              const waitingId =
                row.waiting === true ? `${prefix}-waiting-${String(index)}` : undefined;
              const groupId =
                row.group === undefined ? undefined : `${prefix}-group-${String(index)}`;
              const detailId =
                row.reduction === undefined &&
                row.context === undefined &&
                row.details === undefined
                  ? undefined
                  : `${prefix}-detail-${String(index)}`;
              const description =
                [
                  groupId === undefined ? undefined : `${groupHeading} ${groupId}`,
                  waitingId,
                  detailId,
                ]
                  .filter((id) => id !== undefined)
                  .join(' ') || undefined;
              const kind = kindOf(kinds, node.kind);
              const fallback =
                node.visual?.fallback !== undefined && isIconName(node.visual.fallback)
                  ? node.visual.fallback
                  : kind.glyph;
              const canExpand = row.hidden !== 0 && onExpand !== undefined;
              const canOpen = node.live === true && onActivate !== undefined;
              const state = row.reason === undefined ? row.state : `${row.state} · ${row.reason}`;
              // The focused command if the row still has it; its name otherwise.
              const here = tracked && targetEdgeId === undefined && node.id === targetId;
              const nameTarget =
                here &&
                (targetAction === undefined || (targetAction === 'open' ? !canOpen : !canExpand));
              return (
                <tr
                  key={node.id}
                  data-ov-id={node.id}
                  data-ov-centre={row.centre ? 'true' : undefined}
                  data-ov-waiting={waitingId === undefined ? undefined : 'true'}
                >
                  <th
                    scope="row"
                    className={styles.name}
                    data-ov-reduced={row.reduction === undefined ? undefined : 'true'}
                  >
                    <button
                      type="button"
                      className={styles.select}
                      data-ov-target={nameTarget ? 'true' : undefined}
                      aria-pressed={node.id === selectedId}
                      aria-describedby={description}
                      onClick={() => {
                        onSelect(node.id);
                      }}
                    >
                      <ResourceGlyph
                        visual={node.visual?.visual}
                        type={node.visual?.type}
                        fallback={fallback}
                        tone={TONES[kind.hue]}
                        size={16}
                        label={node.label}
                      />
                      <span>{node.label}</span>
                    </button>
                    {row.centre ? <span className={styles.note}>{words.centre}</span> : null}
                    {waitingId === undefined ? null : (
                      <span id={waitingId} className={styles.note}>
                        {words.listWaiting}
                      </span>
                    )}
                    {detailId === undefined ? null : (
                      <span id={detailId}>
                        {row.reduction === undefined ? null : (
                          <span className={styles.detail}>{row.reduction}</span>
                        )}
                        {row.context === undefined ? null : (
                          <span className={styles.detail}>{row.context}</span>
                        )}
                        {row.details === undefined ? null : (
                          <span className={styles.detail}>{row.details.join(' · ')}</span>
                        )}
                      </span>
                    )}
                  </th>
                  <td>{row.kind}</td>
                  {grouped ? <td id={groupId}>{row.group ?? ''}</td> : null}
                  <td>
                    {node.activity === undefined ? (
                      state
                    ) : (
                      <Status
                        role={node.activity}
                        motion={
                          time === 'live' && node.state === 'present' && index <= limit
                            ? 'auto'
                            : 'still'
                        }
                      >
                        {state}
                      </Status>
                    )}
                    {row.mark === undefined ? null : ` · ${row.mark}`}
                  </td>
                  <td>
                    {split ? (
                      <span className={styles.detail}>
                        {words.listConnections}{' '}
                        {words.listRange(offset + 1, offset + links.length, row.connections.length)}
                      </span>
                    ) : null}
                    {row.connections.length === 0 && row.slots.length === 0 ? (
                      <span className={styles.note}>{words.noConnections}</span>
                    ) : (
                      <ul className={styles.connections}>
                        {links.map((connection) => (
                          <li
                            key={`${connection.direction}:${connection.edge.id}`}
                            data-ov-edge={connection.edge.id}
                            data-ov-direction={connection.direction}
                            data-ov-target={
                              tracked &&
                              connection.edge.id === targetEdgeId &&
                              (visit === undefined ||
                                (node.id === targetId &&
                                  (visit.direction === undefined ||
                                    connection.direction === visit.direction)))
                                ? 'true'
                                : undefined
                            }
                          >
                            {onSelectEdge === undefined ? (
                              connection.text
                            ) : (
                              <button
                                type="button"
                                className={styles.connection}
                                aria-pressed={connection.edge.id === selectedEdgeId}
                                onClick={() => {
                                  onSelectEdge(connection.edge.id);
                                }}
                              >
                                {connection.text}
                              </button>
                            )}
                          </li>
                        ))}
                        {row.slots.map((slot) => (
                          <li key={slot} className={styles.note} data-ov-slot="true">
                            {slot}
                          </li>
                        ))}
                      </ul>
                    )}
                    {row.hidden === 0 ? null : onExpand === undefined ? (
                      <span className={styles.note}>{words.more(row.hidden)}</span>
                    ) : (
                      <button
                        type="button"
                        className={styles.action}
                        data-ov-action="expand"
                        data-ov-target={here && targetAction === 'expand' ? 'true' : undefined}
                        onClick={() => {
                          onExpand(node.id);
                        }}
                      >
                        {words.more(row.hidden)}
                      </button>
                    )}
                    {canOpen ? (
                      <button
                        type="button"
                        className={styles.action}
                        data-ov-action="open"
                        data-ov-target={here && targetAction === 'open' ? 'true' : undefined}
                        aria-label={`${words.open} ${node.label}`}
                        onClick={() => {
                          onActivate(node.id);
                        }}
                      >
                        {words.open}
                      </button>
                    ) : null}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </RovingGroup>
    </div>
  );
}
