import { useId } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { GraphSceneEdge, GraphSceneNode } from './engine';
import { GraphDefs } from './GraphDefs';
import { GraphEdgeShape } from './GraphEdgeShape';
import { GraphNodeShape } from './GraphNodeShape';
import shapes from './GraphShapes.module.css';
import styles from './GraphKey.module.css';
import type { GraphLegend, GraphLegendEntry } from './types';

export type GraphKeyProps = GraphLegend & DataAttributes;

/** A node as a sample in the key draws it: the body and its badge in a hue, at two thirds of the size the graph draws, with no glyph and no label. */
function nodeSample(entry: Extract<GraphLegendEntry, { readonly kind: 'node' }>): GraphSceneNode {
  return {
    id: 'sample',
    x: 0,
    y: 0,
    radius: 15,
    centre: false,
    label: '',
    sublabel: undefined,
    labelSide: 'right',
    labelled: false,
    hue: 'blue',
    state: entry.state,
    mark: entry.mark,
    dimmed: false,
    hiddenConnections: 0,
    icon: { glyph: 'box', src: undefined, mode: undefined, tone: undefined },
  };
}

/** A connection as a sample in the key draws it: a short line and its head, in the state and the mark it stands for. */
function edgeSample(entry: Extract<GraphLegendEntry, { readonly kind: 'edge' }>): GraphSceneEdge {
  return {
    id: 'sample',
    from: 'a',
    to: 'b',
    x1: -13,
    y1: 0,
    x2: entry.state === 'unavailable' ? 13 : 7,
    y2: 0,
    cx: undefined,
    cy: undefined,
    arrow: entry.state === 'unavailable' ? undefined : [{ x: 13, y: 0 }, { x: 6.5, y: -3.2 }, { x: 6.5, y: 3.2 }],
    label: undefined,
    labelAt: { x: 0, y: 0 },
    labelled: false,
    state: entry.state,
    mark: entry.mark,
    dimmed: false,
  };
}

function Sample({ entry, hatchId }: { readonly entry: GraphLegendEntry; readonly hatchId: string }) {
  return (
    <svg className={styles.sample} width={30} height={26} viewBox="-15 -13 30 26" aria-hidden="true" focusable="false">
      {entry.kind === 'node' ? (
        <g transform="scale(0.667)">
          <GraphNodeShape node={nodeSample(entry)} hatchId={hatchId} showLabel={false} bare />
        </g>
      ) : null}
      {entry.kind === 'edge' ? <GraphEdgeShape edge={edgeSample(entry)} /> : null}
      {entry.kind === 'more' ? (
        <g>
          <rect className={shapes.pillBg} x={-12} y={-8} width={24} height={16} rx={8} />
          <text className={shapes.pillText} x={0} y={0.5}>{`+${String(entry.count ?? 3)}`}</text>
        </g>
      ) : null}
    </svg>
  );
}

/**
 * What the rings, badges and lines of a graph mean: a title and one line for each entry, a drawn sample (a node in a state or with a mark, a connection in a state or with a mark, a "+N" pill) and its meaning in the caller's
 * words. It is plain content with no behaviour, so it may sit in a popup or beside the graph; `GraphCanvas` opens it from a button in its corner. The samples are drawn by the same shapes as the graph, so the key cannot say
 * one thing and the graph another. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphKey({ title, entries, ...rest }: GraphKeyProps) {
  const hatchId = `${useId().replaceAll(':', '')}-hatch`;
  return (
    <div {...dataAttributes(rest)} className={styles.root} role="group" aria-label={title}>
      <svg className={styles.defs} width={0} height={0} aria-hidden="true" focusable="false">
        <GraphDefs hatchId={hatchId} />
      </svg>
      <b className={styles.title}>{title}</b>
      <ul className={styles.list}>
        {entries.map((entry, index) => (
          <li key={index} className={styles.entry}>
            <Sample entry={entry} hatchId={hatchId} />
            <span>{entry.label}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
