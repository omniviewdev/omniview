import type { DataColor } from '../../theme/dataColor';
import type { IconName } from '../Icon';
import type { KindTileTone } from '../KindTile';
import type { StatusRole } from '../Status';
import type {
  CanvasEdge,
  CanvasNode,
  GraphEdgeState,
  GraphMark,
  GraphNodeForm,
  GraphNodeState,
  GraphTime,
  GraphViewport,
} from './types';

// The engine seam of `GraphCanvas`. The part draws a graph with a baseline renderer of its own (HTML cards over SVG lines and dots). A host that has a faster drawing engine (a WebGL one for thousands of nodes) hands
// it in through `engine`. The part lays the graph out, owns the pan, zoom, selection and keyboard focus, and gives the engine the same scene it would draw itself; the engine draws it and says when it can't. Whenever there
// is no engine, or the engine reports a failure (a context that was lost, a mount that threw), the part draws the graph itself from then on, from the same state. The kit ships the baseline and this seam, and nothing else:
// no worker, no WebGL and no graph library.

/** A point in the graph's own units (the units of `GraphViewport`: one unit is one pixel at zoom 1). */
export type GraphPoint = { readonly x: number; readonly y: number };

/** A box in the graph's own units. */
export type GraphRect = {
  readonly x0: number;
  readonly y0: number;
  readonly x1: number;
  readonly y1: number;
};

/** The size of the drawing in CSS pixels. */
export type GraphSize = { readonly width: number; readonly height: number };

/** Where a node's label sits: beside the node, above it or below it. The centre's is below it. A label goes where it overlaps nothing, nearest the outside of the picture first. */
export type GraphLabelSide = 'left' | 'right' | 'above' | 'below';

/** What a node draws, resolved: the glyph of the registry, or a picture on the window's own origin (`src`, tinted by `tone` when `mode` is `mask`). */
export type GraphSceneIcon = {
  readonly glyph: IconName;
  readonly src: string | undefined;
  readonly mode: 'mask' | 'image' | undefined;
  readonly tone: KindTileTone | undefined;
};

export type GraphSceneNode = {
  readonly id: string;
  readonly x: number;
  readonly y: number;
  /** The body radius for dots, including the nodes of a ring. */
  readonly radius: number;
  readonly centre: boolean;
  /** A flow always names its form. Rings draw dots without this field. */
  readonly form?: GraphNodeForm | undefined;
  /** The flow footprint, including a dot's label allowance. Absolute graph coordinates, not offsets from the centre. */
  readonly box?: GraphRect | undefined;
  /** The uncut flow name and second line, for tooltips and accessible descriptions. */
  readonly fullLabel?: string | undefined;
  readonly fullSublabel?: string | undefined;
  /** What tells it apart from another of its name (`CanvasNode.identifier`). */
  readonly identifier?: string | undefined;
  /** The caller's `reason`. */
  readonly reason?: string | undefined;
  readonly kindLabel?: string | undefined;
  /** The innermost frame's name, if any. */
  readonly scope?: string | undefined;
  readonly stateLabel?: string | undefined;
  /** The originals represented by a stack or summary, in id order. A stack counts siblings, not their docked leaves. */
  readonly members?: readonly CanvasNode[] | undefined;
  /** A card's original leaves in id order, including those behind the overflow count. */
  readonly docked?: readonly CanvasNode[] | undefined;
  /** Absolute rectangles for the visible leaves in order, then the overflow count when present. */
  readonly dockedBoxes?: readonly GraphRect[] | undefined;
  /** Resolved visuals for just the visible leaves, in the same order. */
  readonly dockedVisuals?:
    | ReadonlyArray<{
        readonly icon: GraphSceneIcon;
        readonly hue: DataColor;
        readonly kindLabel: string;
      }>
    | undefined;
  /** The name and the second line, already cut in the middle if they were long. */
  readonly label: string;
  readonly sublabel: string | undefined;
  readonly labelSide: GraphLabelSide;
  /** Whether the label is drawn at rest. A node that is not is named only while it is selected, focused or hovered (a large graph, or a crowded ring that had no room for the label). */
  readonly labelled: boolean;
  readonly hue: DataColor;
  readonly state: GraphNodeState;
  /** Work or its verdict, separate from the node's state and mark. Motion belongs only to `present` nodes in a `live` frame. */
  readonly activity?: CanvasNode['activity'];
  /** The present node's own word and optional role, separate from the status of its members and descendants. */
  readonly status?: NonNullable<CanvasNode['status']>;
  /** The present flow node's own facts, uncut and in priority order. */
  readonly chips?: CanvasNode['chips'];
  /** The present flow node's own findings, not a roll-up or a status verdict. */
  readonly findings?: CanvasNode['findings'];
  /** A folded stack or summary: the worst role and how many of the original members have a problem (`attention` or `error`). */
  /**
   * The members of a stack or summary: how many need attention or failed (`affected`), how many are in progress (`moving`, given when that is the `role`), and how many are `present` (`observed`), of `total`. There is none unless a member carries a status. `role` is the worst of their roles; it is absent when no member has a role, and when
   * the worst is healthy, running, stopped or info but not every member has a role.
   */
  readonly rollup?: {
    readonly role?: StatusRole;
    readonly affected: number;
    readonly moving?: number;
    readonly observed: number;
    readonly total: number;
  };
  /** The worst failure and the number of failing descendants on this node's spine. */
  readonly failures?: { readonly role: StatusRole; readonly count: number };
  readonly mark: GraphMark | undefined;
  readonly dimmed: boolean;
  /** 0 draws no pill; more draws "+N" at the lower right. */
  readonly hiddenConnections: number;
  readonly icon: GraphSceneIcon;
};

/** A segment between two ends, a run of rounded turns, or one cubic Bézier. */
export type GraphPathKind = 'straight' | 'elbow' | 'curve';

/** The complete route in graph units, ready for drawing. `graphPathData` gives the SVG path used by the baseline renderer. */
export type GraphScenePath = {
  readonly kind: GraphPathKind;
  /** In order from source to target: both ends for `straight`; both ends and the corners between them for `elbow`; start, two control points and end for `curve`. */
  readonly points: readonly GraphPoint[];
  /** `elbow` only. Trim each side of a turn by this distance (default 8), at most half of either leg. Join the cuts with a quadratic Bézier controlled by the corner. Zero keeps turns sharp. */
  readonly radius?: number | undefined;
  /** Routes sharing a trunk carry the same id. Each still describes its whole line. */
  readonly trunk?: string | undefined;
  /** Number of connections drawn together on this route; absent for a single connection. */
  readonly count?: number | undefined;
  /** Where the side of a card has no room for a line of each ink, lines of different tones run together. In its own tone, a line is drawn as `own`; as `shared`, always in the ink of a plain line, so that no tone speaks for the others. `points` is still the whole line. */
  readonly split?: GraphPathSplit | undefined;
};

export type GraphPathSplit = {
  readonly own: readonly GraphPoint[];
  readonly shared: readonly GraphPoint[];
  /** The shared stretch is at the arrowhead, which is plain too. */
  readonly head: boolean;
};

export type GraphSceneEdge = {
  readonly id: string;
  readonly from: string;
  readonly to: string;
  /** Flow only: whether this connection belongs to the chosen spine, including back edges and loops. */
  readonly spine?: boolean | undefined;
  /** Flow only: a reference or placement connection off the spine. It is drawn faintly until an end of it, or the line, is pointed at, focused or selected. */
  readonly quiet?: boolean | undefined;
  /** Draw this path as given: its ends already account for the node shapes. */
  readonly path: GraphScenePath;
  /** The tip at the end of the path and the two base corners, or none for a line without an arrow. */
  readonly arrow: readonly [GraphPoint, GraphPoint, GraphPoint] | undefined;
  readonly label: string | undefined;
  /** Where the word is centred: the middle of the line, or the nearest place along it that is clear of every name, slot and other word. */
  readonly labelAt: GraphPoint;
  /** Whether the word has room at rest. With edge labels enabled, `flow` shows it only on hover or selection of the line; `rings` also shows it for a selected endpoint. */
  readonly labelled: boolean;
  readonly state: GraphEdgeState;
  /** The status to draw on this line, resolved across the original connections when bundled. */
  readonly status?: NonNullable<CanvasEdge['status']>;
  readonly mark: GraphMark | undefined;
  readonly dimmed: boolean;
  /** The connection is `weak` (`CanvasEdge.strength`): an engine draws its line dashed, in the colour it draws any connection of this state and mark in. */
  readonly weak: boolean;
  /** The two ends are equivalent (`CanvasEdge.equivalent`, and for a merged line only when every connection it holds is): an engine draws the line double, two rails of the line's ink and dashes with the canvas between them. */
  readonly equivalent?: boolean;
  /** The ink of the line and its head, under that of a selection, a mark and a failing status, with what it means (`CanvasEdge.tone`, `CanvasEdge.meaning`). Both or neither. */
  readonly tone?: KindTileTone | undefined;
  readonly meaning?: string | undefined;
};

/** A dotted ellipse around the centre: one step. */
export type GraphSceneRing = {
  readonly step: number;
  readonly label: string;
  readonly cx: number;
  readonly cy: number;
  readonly rx: number;
  readonly ry: number;
  readonly labelAt: GraphPoint;
};

/** A pill that says a node has no connections on one side, placed and measured: centred on `(x, y)`, `width` wide and 24 high, dashed, with `label` in it. */
export type GraphSceneSlot = {
  readonly id: string;
  readonly nodeId: string;
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly label: string;
};

/** The frame of a group in a `flow` graph, in the graph's units: drawn under the connections and the nodes, its label at its top-left (`labelAt`, the baseline's start), cut to the frame. */
export type GraphSceneGroup = {
  readonly id: string;
  readonly label: string;
  /** Drawn after the label when the frame has room for both. */
  readonly sublabel: string | undefined;
  readonly hue: GraphSceneNode['hue'] | undefined;
  /** 0 for a group in none, 1 for one inside it, and so on. */
  readonly depth: number;
  readonly box: GraphRect;
  readonly labelAt: GraphPoint;
};

/** The laid-out graph. The same input always gives the same scene, and the part gives the engine the same object until the graph changes, so an engine may tell a changed scene from an unchanged one by identity. */
export type GraphScene = {
  readonly nodes: readonly GraphSceneNode[];
  readonly edges: readonly GraphSceneEdge[];
  readonly rings: readonly GraphSceneRing[];
  readonly slots: readonly GraphSceneSlot[];
  /** `flow` only: the frames of the groups, outer before inner. An engine that does not draw them leaves them out; the list and the descriptions still name each node's groups. */
  readonly groups?: readonly GraphSceneGroup[] | undefined;
  readonly centreId: string | undefined;
  /** Everything the scene draws, in the graph's units. */
  readonly bounds: GraphRect;
  /** What the graph draws without its rings: the nodes with their labels, and the slots. A fit shows this, so that the rings (decoration, larger than the nodes they hold) do not make a graph small. */
  readonly content: GraphRect;
};

/** The colours of the theme the graph is drawn in, as the strings the theme holds (an engine that draws on a canvas or a GPU cannot read a stylesheet). They are read again when the theme changes. */
export type GraphPalette = {
  readonly background: string;
  readonly text: string;
  readonly textMuted: string;
  readonly textSecondary: string;
  readonly accent: string;
  readonly ring: string;
  readonly edge: string;
  readonly edgeWeak: string;
  readonly success: string;
  readonly error: string;
  readonly warning: string;
  readonly successFill: string;
  readonly errorFill: string;
  readonly warningFill: string;
  /** Each status role's glyph and line ink, and the tint for the body of a node. */
  readonly status: Readonly<Record<StatusRole, { readonly ink: string; readonly tint: string }>>;
  /** Each hue of the data palette, as the ink of a ring and glyph and as the tint of a body. */
  readonly hues: Readonly<Record<DataColor, { readonly ink: string; readonly tint: string }>>;
};

/** What changed since the last frame is not told: a frame is the whole state, and an engine compares what it keeps. */
export type GraphEngineFrame = {
  readonly scene: GraphScene;
  readonly viewport: GraphViewport;
  readonly size: GraphSize;
  readonly pixelRatio: number;
  readonly selectedId: string | undefined;
  /** The node the keyboard is on. It is drawn with a ring only while `focused` says the canvas has the focus. */
  readonly focusedId: string | undefined;
  readonly focused: boolean;
  readonly hoveredId: string | undefined;
  readonly selectedEdgeId: string | undefined;
  /** The connection the keyboard is on. Its ring is drawn only while `focused` says the canvas has the focus. */
  readonly focusedEdgeId: string | undefined;
  readonly hoveredEdgeId: string | undefined;
  /** `all` draws every label; `emphasised` only those of the centre, the selection, the focus and the hover (a large graph, or far out). */
  readonly labels: 'all' | 'emphasised';
  /** Show connection words. A bundle count greater than one is drawn as ×N even with words off, except at reduced flow detail. */
  readonly edgeLabels: boolean;
  /** The time the canvas shows. In a `gap` the part draws a hatched band round the frame, under the engine, and an engine draws a node `last-seen` without its clock (the frame says it). */
  readonly time: GraphTime;
  readonly palette: GraphPalette;
};

/** What the engine tells the part. Every method is safe to call at any time. */
export type GraphEngineReport = {
  /** Only for an engine that handles the pointer itself (`input: 'engine'`). */
  select(id: string | undefined): void;
  /** Only for an engine that handles the pointer itself (`input: 'engine'`): a connection was picked. */
  selectEdge(id: string | undefined): void;
  activate(id: string): void;
  expand(id: string): void;
  hover(id: string | undefined): void;
  /** The engine panned or zoomed by itself (`input: 'engine'`). */
  viewport(viewport: GraphViewport): void;
  /** The engine cannot go on (a lost context, an unsupported feature). The part tears it down and draws the graph itself. */
  fail(reason: string): void;
};

/** What the part gives an engine when it mounts it. */
export type GraphEngineHost = {
  /** An empty box, positioned, sized to the drawing and kept sized by the part. Draw into it; take nothing outside it. */
  readonly element: HTMLElement;
  readonly report: GraphEngineReport;
};

/** One mounted engine. */
export type GraphEngineInstance = {
  /** Draw this frame. Called whenever anything in it changed. */
  render(frame: GraphEngineFrame): void;
  /** Release the context and every listener. The part empties `element` afterwards. */
  destroy(): void;
};

/**
 * A drawing engine a host may supply. It draws the scene it is given and owns no state of the graph: the layout, the viewport, the selection, the focus, the keyboard and the text alternative stay with the part, so an
 * engine has to learn none of them and a failure loses nothing.
 *
 * By default (`input` absent or `'part'`) the part also handles the pointer over the drawing (pan, wheel, pinch, click, double-click, hover) and tests what is under it with its own geometry, so the engine only draws and
 * may call `report.fail`. An engine that has its own picking and gestures says `input: 'engine'` and reports the same events through `report`; the keyboard is the part's either way.
 */
export type GraphEngine = {
  /** For the host's own logs. */
  readonly name: string;
  readonly input?: 'part' | 'engine' | undefined;
  /** Start drawing into `host.element`. Throwing, or calling `host.report.fail`, hands the drawing back to the part. */
  mount(host: GraphEngineHost): GraphEngineInstance;
};
