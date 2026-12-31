import type { KindTileTone } from '../KindTile';
import type { ReactNode } from 'react';
import type { DataAttributes } from '../../shared/dataAttributes';
import type { VisualRef } from '../../shared/visualRef';
import type { Severity } from '../../signals/vocabulary';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import type { HoverCardContent } from '../HoverCard';
import type { IconName } from '../Icon';
import type { StatusRole } from '../Status';
import type { GraphEngine } from './engine';

/**
 * What a node says about the thing it stands for. `present` exists in the graph's own time; `removed` is gone (dashed ring, no live action); `last-seen` was seen before a
 * gap and not known since (hatched fill, clock badge); `unknown` is known by name only: it could not be observed, or only a connection names it and nothing was recorded of what it is (dotted ring, "?");
 * `unavailable` is connected but not shown yet (dotted ring, no arrow on its connection); `group` stands for several things that were left out, with a count.
 */
export type GraphNodeState =
  | 'present'
  | 'removed'
  | 'last-seen'
  | 'unknown'
  | 'unavailable'
  | 'group';

/** The form of a node, independent of the state of the thing it represents. */
export type GraphNodeForm = 'card' | 'dot' | 'stack' | 'summary' | 'pill';

/** What a connection says: `present`, `removed` (dashed), `last-seen` (dotted), `unavailable` (dotted, no arrow: it exists but is not shown yet). */
export type GraphEdgeState = 'present' | 'removed' | 'last-seen' | 'unavailable';

/** What a connection means: parent to child, movement of requests or data, a dependency, or membership in a place. */
export type GraphEdgeRole = 'hierarchy' | 'flow' | 'reference' | 'placement';

/** A mark of a comparison, on a node or a connection: `added` (solid, "+"), `removed` (dashed, "−"), `changed` (dotted, "≠"). A mark is a sign and a line style; colour only repeats it. */
export type GraphMark = 'added' | 'removed' | 'changed';

/** When the drawn graph is from: now (`live`), a time in the past (`past`: a thin border in the info colour), or a time inside a gap or before the history starts, where only the last known state is drawn (`gap`: a hatched band in the warning colour round the frame, and no clock on the nodes last seen). */
export type GraphTime = 'live' | 'past' | 'gap';

/** Layout for a graph about a centre: each step sits on a dotted ellipse around it. */
export type GraphLayoutKind = 'rings';

/** The way the ranks of a `flow` graph advance: to the `right` (the default), or `down`. */
export type GraphFlowDirection = 'right' | 'down';

/** A name for a tier of a `flow` graph. */
export type GraphLane = { readonly tier: number; readonly label: string };

/** What a frame or boundary groups its members by. */
export type GraphBoundaryKind = 'scope' | 'placement' | 'network' | 'ownership' | 'custom';

/** A named set of nodes, independent of the frames they sit in. A node may belong to several boundaries. */
export type GraphBoundary = {
  /** Unique among the boundaries. Only the first occurrence is used. */
  readonly id: string;
  /** Shown on each outline and in the toolbar. A set that includes an unknown or unavailable node gets a generic label. */
  readonly label: string;
  readonly kind: GraphBoundaryKind;
  /** Original node ids. Only drawn, observed members get an outline; the list retains membership through a fold. */
  readonly memberIds: readonly string[];
  readonly hue?: DataColor | undefined;
};

/** A frame drawn behind its members in a `flow` graph: a network, a zone, an account. Groups nest by `parentId`; a node is in the group its `groupId` names, and so in every group round that one. */
export type GraphGroup = {
  /** Unique among the groups. A group whose id was already used is ignored. */
  readonly id: string;
  /** Printed at the frame's top-left, and read with each member: the list's Group column and what a screen reader hears say "in prod-main / zone-1a". */
  readonly label: string;
  /** A muted second word after the label ("10.0.0.0/16"), drawn when the frame has room for both. */
  readonly sublabel?: string | undefined;
  /** The group this one is inside. One that is not a group, or that would make a circle, makes it a group in none. */
  readonly parentId?: string | undefined;
  /** What the frame groups its members by. Default `custom`. */
  readonly kind?: GraphBoundaryKind | undefined;
  /** Show a summary instead of the members. The caller owns this choice; see `onCollapse`. */
  readonly collapsed?: boolean | undefined;
  /** The preferred arrangement: shared ranks across frames, or frames packed as separate units. Only a top-level group's choice is read; a nested frame stays inside its parent. */
  readonly arrange?: 'aligned' | 'packed' | undefined;
  /** The hue of the frame and its label, when the group is drawn in one elsewhere on the page. Default: the colour of a border. */
  readonly hue?: DataColor | undefined;
};

/** What shaping a flow saved. The node counts are net reductions: a stack or summary still takes one place. */
export type GraphReductions = {
  /** Nodes docked on the node that references them. */
  readonly docked: number;
  /** Places saved by stacking siblings. */
  readonly stacked: number;
  /** Places saved by closing groups. */
  readonly collapsed: number;
  /** Parallel connections combined beyond the one drawn for each bundle. Not a node count. */
  readonly merged: number;
  /** Nodes outside the drawing budget, not represented by another node. */
  readonly overBudget: number;
};

/** The graph drawn (`graph`) or the same data as a table (`list`), which is the text alternative. */
export type GraphView = 'graph' | 'list';

/** The look of one kind of node. The part knows no kind: the caller names each, gives its hue from the data palette and its glyph from the registry (the fallback when no visual resolves). */
export type GraphKind = {
  /** The kind's name in the caller's words ("Service"): the list's Kind column and what a screen reader hears before the label. */
  readonly label: string;
  readonly hue: DataColor;
  readonly glyph: IconName;
};

/** One fact on a node card. The text carries the meaning even without the tone or icon. */
export type GraphChip = {
  readonly id: string;
  /** Full text, before the card's 14-character cut. */
  readonly text: string;
  readonly tone?: ChipTone;
  readonly icon?: IconName;
  readonly tip?: string;
};

/** One node. The part draws it, never fetches it. */
export type CanvasNode = {
  /** Unique in the graph. A node whose id was already used is ignored. */
  readonly id: string;
  /** A key of the `kinds` record. */
  readonly kind: string;
  /** The name, drawn beside the node and cut in the middle when it is long. The whole text is what a screen reader and the list read. */
  readonly label: string;
  /** A second, muted line ("3 replicas", "Removed Dec 4"). */
  readonly sublabel?: string | undefined;
  /** What tells it apart from another of its name (an ID): in its tip, its row of the list and what a screen reader hears, and never drawn on it. */
  readonly identifier?: string | undefined;
  /** `flow` only: `wide` gives the card 240 units in place of 184, for long names. Give it to every card of a drawing, so that its ranks stay even. */
  readonly width?: 'wide' | undefined;
  /**
   * Why the node is as it is, in the caller's words ("Cannot reach replica"). A flow card's second line starts with it, the list's State column and a screen reader say it. It is not repeated where `stateLabel` or `status` already says the whole of it.
   */
  readonly reason?: string | undefined;
  /**
   * The ring the node is on: 0 is the centre and 1, 2, … are the steps around it. A neighbourhood puts a node at the number of steps it is from the centre; a caller may group by role
   * instead. Only the centre is at 0: another node at 0 is drawn on ring 1.
   */
  readonly step: number;
  readonly state: GraphNodeState;
  /** The state and activity in the caller's words, with the time ("Checking", "Last seen Dec 2, 18:12"): what the list's State column and a screen reader say. Absent, the part uses its own words. */
  readonly stateLabel?: string | undefined;
  /**
   * Work under way (`progress`, not waiting) or its verdict. The arc turns and changes are briefly highlighted only on a `present` node in a `live` graph, unless motion is reduced.
   * The state and comparison mark still draw, and `live` alone controls whether the node can be opened.
   */
  readonly activity?: 'progress' | 'healthy' | 'attention' | 'error' | undefined;
  /** The caller's status word on a present flow node. A role adds its glyph and ink; neither changes reach, activity or placement. */
  readonly status?: { readonly role?: StatusRole; readonly label: string };
  /** A mark of a comparison. It is drawn as a ring, a sign and a colour, and said in words. */
  readonly mark?: GraphMark | undefined;
  /** Drawn faded, for what is not the point right now (a filter did not match it). It stays selectable. */
  readonly dimmed?: boolean | undefined;
  /** How many connections of this node are left out. More than 0 draws the "+N" pill; pressing it asks to show them (`onExpand`). */
  readonly hiddenConnections?: number | undefined;
  /** It exists now, so it may be opened: `onActivate` is called for such a node only. A removed node is never live. */
  readonly live?: boolean | undefined;
  /**
   * What the host resolved for this thing, in the kit's icon terms: the key of its own visual, the key of its type, and a fallback glyph. They are read through the window's `VisualSourceProvider`, as `ResourceGlyph` does,
   * so the picture or glyph a person assigned is drawn, with the type's default under it, then `fallback`, then the glyph of the node's kind. Without a provider the kind's glyph is drawn.
   */
  readonly visual?: VisualRef | undefined;
  /** `flow` only: the group the node is drawn in, the innermost. One the graph does not have leaves the node in none. */
  readonly groupId?: string | undefined;
  /** `flow` only: a rank pin when lanes are present, otherwise an ordering hint. A pin cannot precede or share a rank with a spine predecessor. */
  readonly tier?: number | undefined;
  /** The caller's choice of form instead of the one chosen when shaping a flow. */
  readonly form?: GraphNodeForm | undefined;
  /** `flow` only: how this node may fold before layout. */
  readonly fold?:
    | {
        /** Dock this leaf on its sole reference owner. Default `true`. */
        readonly dock?: boolean;
        /** Stack matching siblings that share this threshold once there are this many. Default 4. */
        readonly stackAt?: number;
        /** Stack this node with matching ones on the same side of the one node that all their connections go to, whatever their number and roles, also when that node is not their parent. Ones whose connections look different (weak, removed) stay apart. Default `false`. */
        readonly stackOnNeighbour?: boolean;
      }
    | undefined;
  /** Facts for a present flow card, in priority order. The card draws as many of the first three as its line has room for, whole, and counts the rest as "+N". */
  readonly chips?: readonly GraphChip[] | undefined;
  /** Open findings on this original: how many, and the highest step of the severity scale among them. Independent of status and activity. */
  readonly findings?: { readonly count: number; readonly severity: Severity } | undefined;
};

/** One connection, drawn from `from` to `to` with an arrow at `to` unless `directed` is `false`. Missing endpoints are ignored. A flow keeps self-loops for ranking and the list; rings ignore them. */
export type CanvasEdge = {
  /** Unique in the graph. */
  readonly id: string;
  readonly from: string;
  readonly to: string;
  /** The word on the line ("owns", "uses"). It is the caller's. The list reads it with the nodes it joins. */
  readonly label?: string | undefined;
  /** How the connection participates in shaping a flow. Default `reference`; never inferred from the label. */
  readonly role?: GraphEdgeRole | undefined;
  /** The two ends are one thing seen from two places: the line is drawn double. A bundle uses it only when every connection does. */
  readonly equivalent?: boolean | undefined;
  readonly state: GraphEdgeState;
  /** Status of this connection, independent of its relationship and strength. A merged line shows the worst eligible role. */
  readonly status?: { readonly role: StatusRole };
  readonly mark?: GraphMark | undefined;
  /**
   * One more fact of the connection, said by the ink of its line and its head, and by nothing else of them: the dashes and the width keep their own meaning. Selection, a comparison mark and a failing `status` take the ink before it. A line has it only with `meaning`, for a
   * colour alone says nothing: the canvas lists the tones it draws with what they mean (in the key while that is open, else on the drawing), and the list and a screen reader say it. A merged line has it only when every connection in it has the same tone and meaning.
   */
  readonly tone?: KindTileTone | undefined;
  /** What `tone` means, in the caller's words ("Weighted"). */
  readonly meaning?: string | undefined;
  readonly dimmed?: boolean | undefined;
  /**
   * Whether the connection reads from `from` to `to`. Default `true`: an arrowhead at `to`. `false` says the sense of the connection is not known: it is drawn as a line with no head, and the list and the text alternative read it from either end ("Connected to Release, owns"),
   * never as if it ran one way. Say it only of what is not known: a connection whose sense is known keeps its head.
   */
  readonly directed?: boolean | undefined;
  /**
   * How firmly the connection holds. Absent is `strong`, and so is any value the part does not know. A `weak` connection is one that something inferred and nothing declared: it is drawn dashed, in the colour its state and mark give any connection, and the
   * list and what a screen reader hears say "weak". A connection that is removed, last seen or not shown yet, or that is marked removed or changed, keeps the line style of that state or mark: the words still say "weak".
   */
  readonly strength?: 'strong' | 'weak' | undefined;
};

/**
 * A pan and zoom: a point of the graph at `(wx, wy)` is drawn at `(x + k * wx, y + k * wy)` pixels from the top-left of the drawing. Plain numbers, so a host can keep one, restore it and compare it. The part keeps
 * `k` between 0.05 and 4.
 */
export type GraphViewport = { readonly x: number; readonly y: number; readonly k: number };

/** What one kind of thing is called, once and for several, in the caller's words and in lower case ("resource", "resources"): the part puts it in the middle of a sentence and capitalises it where a heading needs it. */
export type GraphNoun = { readonly noun: string; readonly plural: string };

/**
 * What the things of a graph are called. The part says how many there are, how many are left out and what the columns of its list are, and what those things are is the caller's to say: a graph of resources and their
 * connections says "resource" and "connection", and another page's says its own.
 */
export type GraphNouns = { readonly node: GraphNoun; readonly edge: GraphNoun };

/**
 * One line of the key: a drawn sample and what it means, in the caller's words. A `frame` is the hatched band round the canvas that shows a time in a gap (`time="gap"`). A node `last-seen` in the key is drawn as the canvas draws it for its time: with the clock,
 * except in a gap.
 */
export type GraphLegendEntry =
  | {
      readonly kind: 'node';
      readonly state: GraphNodeState;
      readonly activity?: CanvasNode['activity'];
      readonly mark?: GraphMark | undefined;
      readonly label: string;
    }
  | {
      readonly kind: 'edge';
      readonly state: GraphEdgeState;
      readonly mark?: GraphMark | undefined;
      readonly directed?: boolean | undefined;
      readonly tone?: KindTileTone | undefined;
      readonly label: string;
    }
  | { readonly kind: 'frame'; readonly label: string }
  | { readonly kind: 'more'; readonly label: string; readonly count?: number | undefined };

/** The key: what the rings, badges and lines mean. It opens from a button in the corner of the canvas. */
export type GraphLegend = {
  /** The button's name and the key's heading ("Key", "Compared"). */
  readonly title: string;
  readonly entries: readonly GraphLegendEntry[];
  /** Start with the key open. Default closed. */
  readonly defaultOpen?: boolean | undefined;
};

/** Where banners drawn over the canvas sit: along its top (the default) or its bottom. */
export type GraphOverlayAt = 'top' | 'bottom';

/** Which side of its node a slot sits on. */
export type GraphSlotSide = 'above' | 'below' | 'left' | 'right';

/**
 * A pill that says a node has no connections on one side ("No dependants"): a dashed outline with the caller's words, placed on that side of the node. It is part of the picture (the fit includes it), of the list (a note in the
 * node's row) and of the node's description. Above and below suit a node whose label is at its side or below it; left and right suit the centre.
 */
export type GraphSlot = {
  readonly id: string;
  readonly nodeId: string;
  readonly side: GraphSlotSide;
  readonly label: string;
};

type GraphCanvasShared = {
  /**
   * The accessible name of the graph, in the caller's words: what is drawn, how much, around what, and when ("Graph, 8 resources and 7 connections, centred on checkout-api. 2 steps. Showing now."). Required in every state:
   * the canvas is a group with this name, and it is one Tab stop.
   */
  readonly label: string;
  /**
   * Default `live`. `past` and `gap` give the canvas the inline background and a thin border in the info colour, and a banner outside the part says why. `gap` (a time nobody observed, or before the history starts) takes one more signal, a hatched band of
   * about 10 px in the warning colour round the frame, with the inside left plain so that the labels stay readable; the caller draws what stands as `last-seen`, and a node last seen carries no clock there (it would be on every node). A node whose state
   * differs from the others (removed, not observed) keeps its badge. The key's samples follow the same rule.
   */
  readonly time?: GraphTime | undefined;
  /** Banners and chips drawn over the canvas, along its top or bottom edge (`overlayAt`). The part adds nothing to them and owns no state of them. */
  readonly overlay?: ReactNode;
  readonly overlayAt?: GraphOverlayAt | undefined;
} & DataAttributes;

/** The graph, ready to draw. */
export type GraphCanvasReady = {
  readonly state: 'ready';
  /** Embedded flows use compact controls and kind-tinted cards. Hover and selection omit relationship words on the paths. The caller shows the selected relationship beside the drawing; the list keeps the full labels. */
  readonly presentation?: 'panel' | undefined;
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  /** The kinds the nodes name, by key. */
  readonly kinds: Readonly<Record<string, GraphKind>>;
  /** What the nodes and the connections are called: the counts and headings of the list, and the "3 more connections" a screen reader hears. */
  readonly nouns: GraphNouns;
  /**
   * The node the graph is about, drawn with a double ring and a bold label. In `rings` it sits in the middle and defaults to the node on the lowest ring. A `flow` has no centre by default; a named one stays where its rank puts it.
   */
  readonly centreId?: string | undefined;
  /** The selected node: an accent halo. One at a time. */
  readonly selectedId?: string | undefined;
  /**
   * The selected connection: its line takes the accent. A node or a connection is selected, not both: selecting one asks the caller to clear the other (`onSelectEdge(undefined)` or `onSelect(undefined)`).
   */
  readonly selectedEdgeId?: string | undefined;
  /** Pills that say a node has no connections on one side. */
  readonly slots?: readonly GraphSlot[] | undefined;
  /**
   * How the nodes are placed. Default `rings`. A graph drawn for the first time gets the same positions for the same input. A `rings` graph that then changes keeps what it has: the nodes that stay keep their places, new ones go beside the node they hang from, and nodes that left leave a gap; it is
   * laid out whole again when its centre, layout, steps or `fit` key change, and when the person presses the fit tool (which tidies as well as fits). A `flow` has ranks that advance in a
   * `direction`, with the members of each frame kept together. It uses the initial viewport aspect to pack frames and wrap wide runs of siblings. Live changes keep surviving nodes in place. Nodes without room wait in the list.
   * Tidy makes room and closes holes in the current order; Re-arrange lays out the flow again. Neither changes the camera. Fit shows the current drawing without rearranging it.
   */
  readonly layout?: GraphLayoutKind | 'flow' | undefined;
  /** `flow` only: the way the ranks advance. Default `right`. */
  readonly direction?: GraphFlowDirection | undefined;
  /** `flow` only: the frames that hold nodes and other frames. */
  readonly groups?: readonly GraphGroup[] | undefined;
  /** `flow` only: names for the tiers. A nonempty set enables tier pins. */
  readonly lanes?: readonly GraphLane[] | undefined;
  /** `flow` only: connection roles that set ranks. Default `hierarchy` and `flow`. */
  readonly spine?: readonly GraphEdgeRole[] | undefined;
  /** `flow` only: sets of nodes that can overlap or cross frames without changing placement. The built-in drawing starts with the first three drawable sets by id. The toolbar lets the person hide one and show another. */
  readonly boundaries?: readonly GraphBoundary[] | undefined;
  /** How many steps around the centre the graph shows: that many dotted rings are drawn (0 draws none). Default 2. */
  readonly steps?: number | undefined;
  /**
   * Change this key to start a new drawing, for example when switching to a different lens or grouping. The part fits a drawing when it first has a size and starts a new one when the centre or layout changes.
   * A flow also starts anew for a different direction, spine, lane configuration or frame arrangement. A resize, live changes and opening or closing a frame never refit it.
   * Rings fit again when the steps change while the person has not moved the view (a fit by the tool counts as not moved). A supplied `viewport` always takes precedence.
   */
  readonly fit?: string | undefined;
  /**
   * `flow` only: how a new drawing is first shown, and again when its box changes size while the person has not moved the view. `whole` (the default) shows all of it, however small that makes the cards. `readable` never draws the cards
   * below 80% of their size: a drawing that does not fit at that scale starts at its centre (`centreId`, else its first rank), with no empty room past its edges, and the person pans to the rest. The Fit tool still shows the whole.
   */
  readonly firstFit?: 'whole' | 'readable' | undefined;
  /** The label of each ring, by step, in the caller's words. Without one the ring says "1 step", "2 steps". */
  readonly ringLabels?: Readonly<Record<number, string>> | undefined;
  readonly legend?: GraphLegend | undefined;
  /** `graph` (default) draws the picture; `list` draws the same nodes and connections as a table. The toolbar and `L` ask the caller to change it. */
  readonly view?: GraphView | undefined;
  /** Where to show Graph and List. Default `canvas`. Use `external` when the caller supplies a `GraphViewToggle` with the same `view` and `onViewChange`. `L` still works, and a flow that owns its view keeps its own switch. */
  readonly viewToggle?: 'canvas' | 'external' | undefined;
  /** Pan and zoom, when the caller keeps them. Without it the part keeps them (see `fit` for when it fits the graph again) and reports them when a gesture is done. */
  readonly viewport?: GraphViewport | undefined;
  /**
   * Lets a change of the graph and a fit move what is drawn instead of replacing it. A fit glides the camera. A live flow plays each batch of changes as one short sequence of at most 600 ms: what leaves fades out, Tidy, Re-arrange and
   * closing or opening a frame or a stack move the cards that stay (a live update never does), what arrives fades in and its line draws in, and a status cross-fades, with one pulse of the border for a card that turns to error or
   * attention. A glyph in progress turns only while its card is in view and for 30 seconds after its last change. Rings, a past time and a host engine play none of it. Nothing plays when the window's motion setting says reduced or,
   * unless it says normal, when the system asks for reduced motion. Default off: the caller turns it on.
   */
  readonly animate?: boolean | undefined;
  /** What the canvas says politely when it changes, for a screen reader ("Showing 250 of at least 612 resources"). */
  readonly status?: string | undefined;
  /** A toolbar command that opens this graph somewhere else ("Open in Graph"). */
  readonly openElsewhere?: { readonly label: string; readonly onOpen: () => void } | undefined;
  /** Another drawing engine (see `GraphEngine`). Absent, or after it reports a failure, the part draws the graph itself. */
  readonly engine?: GraphEngine | undefined;
  /** A node was selected (a node, or `undefined` for none): click, Enter on the focused node, Escape, or a choice in the list. */
  readonly onSelect: (id: string | undefined) => void;
  /**
   * A connection was selected, or none (`undefined`): a click on its line or its word, `Enter` on the connection the keyboard is on (`C` moves it along the focused node's connections), or its button in the list. Without it
   * connections cannot be selected: presses pass through and `C` is available only for a flow with `renderEdgeHover`.
   */
  readonly onSelectEdge?: ((id: string | undefined) => void) | undefined;
  /** A node that is `live` was activated: double-click, Enter on the node that is already selected, or "Open" in the list. */
  readonly onActivate?: ((id: string) => void) | undefined;
  /** The "+N" pill of a node was pressed (or `+` on the focused node, or its button in the list): show what was left out. */
  readonly onExpand?: ((id: string) => void) | undefined;
  /** `flow` only: offer controls on frames and summaries. A press requests a change; set the group's `collapsed` to the requested value to accept it. */
  readonly onCollapse?: ((groupId: string, collapsed: boolean) => void) | undefined;
  /** Offer the choice of rings or flow in the toolbar. The caller sets `layout` to the requested value. */
  readonly onLayoutChange?: ((layout: GraphLayoutKind | 'flow') => void) | undefined;
  /** Offer the choice of right or down in the toolbar of a `flow` graph. The caller sets `direction` to the requested value. */
  readonly onDirectionChange?: ((direction: GraphFlowDirection) => void) | undefined;
  /** The person asked for the other view in the toolbar or with `L`. */
  readonly onViewChange?: ((view: GraphView) => void) | undefined;
  /** The pan or zoom changed, once a gesture or a key is done. */
  readonly onViewportChange?: ((viewport: GraphViewport) => void) | undefined;
  /**
   * Present originals with cards in the live flow viewport, in id order, while cards draw their facts (full detail: below it no card draws a chip, so the list is empty). Excludes folded members, docked leaves and overscan.
   * An empty list releases the previous set.
   */
  readonly onVisibleNodes?: ((ids: readonly string[]) => void) | undefined;
  /**
   * Preview of a present original on pointer rest or keyboard focus in a flow. Return `undefined` when no preview is available. A card's second line has no tip of its own where there is a preview, and it may be cut:
   * the preview has to say the whole of the node's `reason`, scope and `sublabel`.
   */
  readonly renderNodeHover?: ((id: string) => HoverCardContent | undefined) | undefined;
  /** Preview of an individual flow connection on pointer rest or keyboard focus. A merged line never picks an arbitrary original. */
  readonly renderEdgeHover?: ((id: string) => HoverCardContent | undefined) | undefined;
  /** The engine failed (or could not start) and the part draws the graph itself from now on, with the reason. */
  readonly onEngineFailure?: ((reason: string) => void) | undefined;
};

/**
 * The part is in one of four states, and says so: the graph is being read (`loading`), has nothing to show (`empty`, said only when coverage is complete), could not be read (`failed`, which replaces the canvas), or is ready.
 * No state keeps the previous graph under it. An empty or failed canvas is a glyph, a title and at most one action: the sentence of each (`hint`, `message`) is optional, and a surface that carries no prose leaves it out. `icon`
 * picks the glyph of an empty canvas, so that two empty canvases are told apart by what they draw (the default is the graph's own), and `action` is the one way out of it ("Go to start").
 */
export type GraphCanvasProps =
  | (GraphCanvasShared & { readonly state: 'loading' })
  | (GraphCanvasShared & {
      readonly state: 'empty';
      readonly title: string;
      readonly hint?: string | undefined;
      readonly icon?: IconName | undefined;
      readonly action?: { readonly label: string; readonly onSelect: () => void } | undefined;
    })
  | (GraphCanvasShared & {
      readonly state: 'failed';
      readonly title?: string | undefined;
      readonly message?: string | undefined;
      readonly onRetry: () => void;
    })
  | (GraphCanvasShared & GraphCanvasReady);
