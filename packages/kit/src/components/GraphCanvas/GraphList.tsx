import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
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
const TONES = { blue: 'blue', green: 'green', amber: 'orange', red: 'red', purple: 'purple', cyan: 'teal', gray: 'neutral' } as const satisfies Record<DataColor, KindTileTone>;

export type GraphListProps = {
  /** The name of the table: what the graph is ("Graph, 8 resources and 7 connections, centred on checkout-api"). */
  readonly label: string;
  /** The time of the graph. Only a present node in a live graph shows motion. Default `live`. */
  readonly time?: GraphTime | undefined;
  /** One row for each node of the graph, in reading order (`graphRows`). */
  readonly rows: readonly GraphRow[];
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

/**
 * The text alternative of a graph: every node as a row of a table (its name, its kind, its state in words, and every connection it has, read from it, with the notes of its slots), made from the same rows as the screen
 * reader's sentences. It keeps the originals even when the picture folds nodes or merges lines. A node's name selects it, a connection is a button that selects it, a node that is live has an Open command, and a node with
 * connections left out has a command that asks for them: what the picture does by pointer is here by button. The buttons are one Tab stop (the arrows move between them). Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 */
export function GraphList({ label, time = 'live', rows, kinds, nouns, selectedId, selectedEdgeId, onSelect, onSelectEdge, onActivate, onExpand, ...rest }: GraphListProps) {
  const words = wordsFor(nouns);
  let connections = 0;
  for (const row of rows) {
    for (const connection of row.connections) {
      if (connection.direction === 'out') {
        connections += 1;
      }
    }
  }

  const grouped = rows.some((row) => row.group !== undefined);
  const limit = progressLimit(rows, (row) => row.node);
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="list">
      <p className={styles.summary}>{words.listSummary(rows.length, connections)}</p>
      <RovingGroup label={label} kind="column">
        <table className={styles.table}>
          <thead>
            <tr>
              <th scope="col">{words.listResource}</th>
              <th scope="col">{words.listKind}</th>
              {grouped ? <th scope="col">{words.listGroup}</th> : null}
              <th scope="col">{words.listState}</th>
              <th scope="col">{words.listConnections}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row, index) => {
              const { node } = row;
              const kind = kindOf(kinds, node.kind);
              const fallback = node.visual?.fallback !== undefined && isIconName(node.visual.fallback) ? node.visual.fallback : kind.glyph;
              return (
                <tr key={node.id} data-ov-id={node.id} data-ov-centre={row.centre ? 'true' : undefined}>
                  <th scope="row" className={styles.name} data-ov-reduced={row.reduction === undefined ? undefined : 'true'}>
                    <button
                      type="button"
                      className={styles.select}
                      aria-pressed={node.id === selectedId}
                      onClick={() => {
                        onSelect(node.id);
                      }}
                    >
                      <ResourceGlyph visual={node.visual?.visual} type={node.visual?.type} fallback={fallback} tone={TONES[kind.hue]} size={16} label={node.label} />
                      <span>{node.label}</span>
                    </button>
                    {row.centre ? <span className={styles.note}>{words.centre}</span> : null}
                    {row.reduction === undefined ? null : <span className={styles.detail}>{row.reduction}</span>}
                    {row.context === undefined ? null : <span className={styles.detail}>{row.context}</span>}
                  </th>
                  <td>{row.kind}</td>
                  {grouped ? <td>{row.group ?? ''}</td> : null}
                  <td>
                    {node.activity === undefined ? row.state : (
                      <Status role={node.activity} motion={time === 'live' && node.state === 'present' && index <= limit ? 'auto' : 'still'}>
                        {row.state}
                      </Status>
                    )}
                    {row.mark === undefined ? null : ` · ${row.mark}`}
                  </td>
                  <td>
                    {row.connections.length === 0 && row.slots.length === 0 ? (
                      <span className={styles.note}>{words.noConnections}</span>
                    ) : (
                      <ul className={styles.connections}>
                        {row.connections.map((connection) => (
                          <li key={`${connection.direction}:${connection.edge.id}`} data-ov-edge={connection.edge.id} data-ov-direction={connection.direction}>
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
                        onClick={() => {
                          onExpand(node.id);
                        }}
                      >
                        {words.more(row.hidden)}
                      </button>
                    )}
                    {node.live === true && onActivate !== undefined ? (
                      <button
                        type="button"
                        className={styles.action}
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
