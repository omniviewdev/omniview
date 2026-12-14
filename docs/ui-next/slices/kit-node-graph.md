# Kit node graph: proposal (kit wave B, part 4)

Status: proposal, waiting for approval. Nothing is built.

## What the pages need

| View | Shape | Needs |
| --- | --- | --- |
| Network topology (VPC map: internet → gateway → VPC → zones → subnets → NAT / endpoints) | A layered flow with containers: a VPC frame holding zone columns, each holding subnets | No centre; ranks top-down; nested group frames (VPC ⊃ zone); members of a zone kept together in every rank, so zones read as columns; edges that cross frames |
| Trust map (service account → role → service; principal → policy → resource) | Three or four ranked columns, many-to-many | No centre; ranks left-to-right that hold even when a node has no edge (a role nobody assumes); edge words ("assumes", "can read") |

Both need what the kit already has for graphs: kinds with a hue and a glyph, states, selection of a node or an edge, activation, keyboard travel, a list view as the text alternative, pan and zoom, a key, and the loading, empty and failed states.

## What `GraphCanvas` has

`GraphCanvas` (with `GraphControls`, `GraphKey`, `GraphList`, `GraphDefs`, about 7,500 lines) draws a neighbourhood: `centreId` is required and both layouts are built from it (`rings`: steps around the centre; `layers`: the chain through the centre in rows, the outer rings at the sides). It already owns selection (`selectedId`, `selectedEdgeId`), activation, `+N` expansion, keyboard travel by direction (`navigation.ts`, which works on positions, not on the layout), the list view, the viewport (`GraphViewport`, fit key), the key, slots, edge words, undirected edges and a pluggable engine.

What it lacks for these views is a layout without a centre, a direction, explicit ranks, and groups.

## Proposal: extend `GraphCanvas`, no new part

A new part would copy selection, keyboard travel, the list, the viewport, the key and the four states: the parts that make a graph accessible and that took the most review. The two views differ from a neighbourhood only in where nodes go and in frames drawn behind them, so the extension is a third layout and an optional group layer.

### API (additions only; existing callers are unchanged)

```ts
/** `flow`: a layered graph with no centre. */
export type GraphLayoutKind = 'rings' | 'layers' | 'flow';

/** The direction ranks advance in a `flow` graph. */
export type GraphFlowDirection = 'right' | 'down';

/** A frame drawn behind its members: a VPC, a zone, an account. */
export type GraphGroup = {
  /** Unique among the groups. */
  readonly id: string;
  /** Printed at the frame's top-left; read in the list's Group column and in a member's description ("in prod-main, us-east-1a"). */
  readonly label: string;
  readonly sublabel?: string | undefined;
  /** The group this one is inside: a zone inside a VPC. A cycle, or a parent that is not a group, makes it a top-level group. */
  readonly parentId?: string | undefined;
  /** The hue of the frame's label and border, when the group has one elsewhere on the page. Default: neutral. */
  readonly hue?: DataColor | undefined;
};

export type GraphNode = {
  // ...as today, plus:
  /** `flow` only: the group the node is drawn in (the innermost). */
  readonly groupId?: string | undefined;
  /** `flow` only: the rank (column or row) the node is drawn in, from 0. Absent: the longest path from a source. */
  readonly rank?: number | undefined;
};

// GraphCanvasReady becomes a union on `layout`:
//   { layout?: 'rings' | 'layers'; centreId: string }                                  (unchanged)
//   { layout: 'flow'; centreId?: string; direction?: GraphFlowDirection; groups?: readonly GraphGroup[] }
// `centreId` in a flow graph only draws that node's double ring; `steps` and `ringLabels` do not apply.
```

### Layout (`flow.ts`, deterministic for the same input)

1. Ranks: a node's `rank`, else the longest path from a source; cycles are broken by reversing the back edges of a depth-first walk in input order (drawn with their real direction).
2. Edges spanning ranks get bend points, one per rank crossed.
3. Order within a rank: barycentre sweeps (4, down then up), with the constraint that the members of a group are contiguous and groups keep one order in every rank, so a zone is a column through the ranks it spans; ties break by input order.
4. Coordinates: ranks spaced by the widest node and label of the previous rank; within a rank, nodes are placed at the median of their neighbours and then packed apart, groups padded by 16 px and nested frames by 12 px, and a frame's label reserves a row of its own.
5. The picture fits on first size and on the `fit` key, as today; the person's pan and zoom are kept otherwise.

`rings` and `layers` are unchanged; groups are ignored there (typed out).

### Drawing and accessibility

- Frames are drawn under edges and nodes: border-subtle outline, island background, radius island, the label 12/16 secondary (or in the group's hue). Frames are not focusable and take no pointer events, so selection, `+N` and edges keep their targets.
- The list view gains a Group column (the group path); a node's description and a screen reader's reading of it add "in <group path>".
- Keyboard travel stays positional (`navigation.ts`), so it follows the flow; `Home` goes to the first node of rank 0.
- The engine contract (`GraphScene`) gains `groups: readonly GraphSceneGroup[]` (rect, label, hue); an engine that does not draw them reports so and the part draws the graph itself.

### Tests

Layout: ranks respect edges in a DAG; given ranks hold; cycles terminate and keep every node; group members contiguous in every rank and group order stable across ranks; nested frames contain their members and each other; the same input gives the same positions; a fixture of the topology view has no more crossings than a recorded bound. Canvas: frames drawn under nodes, group path in the list and the descriptions, keyboard travel across ranks, axe on the examples, the probe's paint check for frame colours. Examples: `Topology` (VPC with three zones), `TrustMap` (four accounts, six roles, five services), `FlowRight`, `FlowDown`.

### Size

About 400 lines of layout, 150 of drawing and list, 300 of tests; no change to existing behaviour. The pages build on it with their own nodes and kinds; nothing AWS-specific enters the kit.

## Decision wanted

Extend `GraphCanvas` with a `flow` layout and groups (this proposal), or a separate `NodeGraph` part that shares the list and controls. The proposal is the first.
