import { useId } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { GraphSceneEdge, GraphSceneNode, GraphScenePath } from './engine';
import { GraphDefs } from './GraphDefs';
import { GraphEdgeShape } from './GraphEdgeShape';
import { GraphNodeShape } from './GraphNodeShape';
import shapes from './GraphShapes.module.css';
import styles from './GraphKey.module.css';
import { pathArrow } from './path';
import type { GraphLegend, GraphLegendEntry, GraphTime } from './types';

export type GraphKeyProps = GraphLegend & {
  /** The time of the canvas the key explains. In a gap a node last seen is drawn without its clock, as the canvas draws it. Default `live`. */
  readonly time?: GraphTime | undefined;
} & DataAttributes;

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
    activity: entry.activity,
    mark: entry.mark,
    dimmed: false,
    hiddenConnections: 0,
    icon: { glyph: 'box', src: undefined, mode: undefined, tone: undefined },
  };
}

const SAMPLE_PATH: GraphScenePath = {
  kind: 'straight',
  points: [
    { x: -13, y: 0 },
    { x: 13, y: 0 },
  ],
};
const SAMPLE_ARROW = pathArrow(SAMPLE_PATH);

/** A connection as a sample in the key draws it: a short line and its head, in the state and the mark it stands for. */
function edgeSample(entry: Extract<GraphLegendEntry, { readonly kind: 'edge' }>): GraphSceneEdge {
  return {
    id: 'sample',
    from: 'a',
    to: 'b',
    path: SAMPLE_PATH,
    arrow: entry.state === 'unavailable' || entry.directed === false ? undefined : SAMPLE_ARROW,
    label: undefined,
    labelAt: { x: 0, y: 0 },
    labelled: false,
    state: entry.state,
    mark: entry.mark,
    dimmed: false,
    weak: false,
    ...(entry.tone === undefined ? undefined : { tone: entry.tone, meaning: entry.label }),
  };
}

function Sample({
  entry,
  hatchId,
  frameId,
  inGap,
}: {
  readonly entry: GraphLegendEntry;
  readonly hatchId: string;
  readonly frameId: string;
  readonly inGap: boolean;
}) {
  return (
    <svg
      className={styles.sample}
      width={30}
      height={26}
      viewBox="-15 -13 30 26"
      aria-hidden="true"
      focusable="false"
    >
      {entry.kind === 'node' ? (
        <g transform="scale(0.667)">
          <GraphNodeShape
            node={nodeSample(entry)}
            hatchId={hatchId}
            inGap={inGap}
            showLabel={false}
            bare
          />
        </g>
      ) : null}
      {entry.kind === 'edge' ? <GraphEdgeShape edge={edgeSample(entry)} /> : null}
      {entry.kind === 'frame' ? (
        <g>
          <path
            className={styles.frameBand}
            d="M-13 -9H13V9H-13ZM-9 -5V5H9V-5Z"
            fillRule="evenodd"
            fill={`url(#${frameId})`}
          />
          <rect className={styles.frameEdge} x={-13} y={-9} width={26} height={18} />
        </g>
      ) : null}
      {entry.kind === 'more' ? (
        <g>
          <rect className={shapes.pillBg} x={-12} y={-8} width={24} height={16} rx={8} />
          <text className={shapes.pillText} x={0} y={0.5}>{`+${String(entry.count ?? 3)}`}</text>
        </g>
      ) : null}
    </svg>
  );
}

/** The tones of the lines that are drawn, each with its meaning, in one row on the drawing: what a canvas says of them while no open key does. */
export function LineKey({
  label,
  entries,
}: {
  readonly label: string;
  readonly entries: readonly GraphLegendEntry[];
}) {
  return (
    <ul className={styles.lines} aria-label={label} data-ov-part="line-key">
      {entries.map((entry) => (
        <li
          key={`${entry.kind === 'edge' ? (entry.tone ?? '') : ''} ${entry.label}`}
          className={styles.entry}
        >
          <Sample entry={entry} hatchId="" frameId="" inGap={false} />
          <span>{entry.label}</span>
        </li>
      ))}
    </ul>
  );
}

/**
 * What the rings, badges and lines of a graph mean: a title and one line for each entry, a drawn sample (a node in a state or with a mark, a connection in a state or with a mark, the hatched frame of a time in a gap, a "+N" pill) and its
 * meaning in the caller's words. It is plain content with no behaviour, so it may sit in a popup or beside the graph; `GraphCanvas` opens it from a button in its corner. The samples are drawn by the same shapes as the graph, so the key cannot say
 * one thing and the graph another: `time` is the time of the canvas it explains, and in a gap a node last seen is drawn without its clock, as the canvas draws it. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function GraphKey({ title, entries, time = 'live', ...rest }: GraphKeyProps) {
  const base = useId().replaceAll(':', '');
  const hatchId = `${base}-hatch`;
  const frameId = `${base}-frame`;
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={title}
      data-ov-time={time}
    >
      <svg className={styles.defs} width={0} height={0} aria-hidden="true" focusable="false">
        <GraphDefs hatchId={hatchId} />
        <defs>
          <pattern
            id={frameId}
            width={6}
            height={6}
            patternUnits="userSpaceOnUse"
            patternTransform="rotate(45)"
          >
            <line className={styles.frameLine} x1={0} y1={0} x2={0} y2={6} />
          </pattern>
        </defs>
      </svg>
      <b className={styles.title}>{title}</b>
      <ul className={styles.list}>
        {entries.map((entry, index) => (
          <li key={index} className={styles.entry}>
            <Sample entry={entry} hatchId={hatchId} frameId={frameId} inGap={time === 'gap'} />
            <span>{entry.label}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
