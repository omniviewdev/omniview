import { parseInstant, type TagItem, type VisualRef } from '@omniviewdev/kit';
import type { GraphHistoryEndReason, GraphHistoryNodeState, GraphHistoryVersion } from '@omniviewdev/runtime/models';
import { visualOf, type Scene, type SceneEdge, type SceneNode } from './scene';

// What the inspector says of the node or the relationship that is selected, as data: the facts of its identity, its labels, the details the history recorded with the version that was current at the instant shown, and the relationships it
// has in what is drawn. The views draw it with the kit's parts; the words are in `words.ts`. Pure.

/** A line of the inspector: its name, its value, and whether the value is an identifier. A value that is `undefined` was recorded as nothing. `items`: the value is a list of scalars, drawn as its items (`value` holds the same list as one line of text); `moreItems`: how many it holds past the ones listed. */
export type Fact = { readonly id: string; readonly label: string; readonly value: string | undefined; readonly mono: boolean; readonly items?: readonly string[]; readonly moreItems?: number };

/** The resource at the other end of a relationship. */
export type Other = { readonly id: string; readonly name: string; readonly type: string; readonly state: GraphHistoryNodeState; readonly visual: VisualRef };

/** A relationship of the selected node: which way it reads from the node (`out`: the node is its source; `up`: its target), and the other end. */
export type Relation = { readonly id: string; readonly direction: 'out' | 'up'; readonly type: string; readonly other: Other };

/** When a version began or ended, as far as the history knows: the instant the host noticed it and, when it noticed it only after a gap in what it observed, the start of that gap (`after`): it happened some time after `after` and no later than `at`. `after` is empty when the host saw it happen. */
export type When = { readonly at: string; readonly after: string };

/** What the history recorded of the node in the version that was current at the instant: its labels, its details, and when the version began and ended. */
export type Recorded = {
  readonly labels: readonly TagItem[];
  /** The labels the node carries and whose values the history does not hold (secret, personal or volatile ones), by key alone: they are the node's, recorded by name only, and are never to be drawn as absent or empty. */
  readonly withheldLabels: readonly TagItem[];
  /** `undefined`: no details are recorded of it. */
  readonly attributes: readonly Fact[] | undefined;
  /** The details past the ones listed. */
  readonly moreAttributes: number;
  readonly began: When;
  /** When the version ended and why; absent while it is current. */
  readonly ended: { readonly when: When; readonly reason: GraphHistoryEndReason } | undefined;
};

/** When a resource that is gone ended, as far as the history knows, and why: the end of its newest version. */
export type Gone = { readonly when: When; readonly reason: GraphHistoryEndReason };

/** The end of the newest version of a resource, when it has ended. A version that is current ended nowhere. */
export const goneOf = (newest: GraphHistoryVersion | undefined): Gone | undefined => (newest !== undefined && newest.to !== '' ? { when: { at: newest.to, after: newest.toGap }, reason: newest.endReason } : undefined);

/** The versions a read of the node brought, and what they say. `scanCut`: a read named the bound on its work (`scan`), so a version with no gap mark may still have been found after a gap, and a time here may be when a change was found and not when it happened. */
export type Details =
  | { readonly kind: 'loading' }
  | { readonly kind: 'failed' }
  /** No version covers the instant: the history has none of this resource then. */
  | { readonly kind: 'absent' }
  | { readonly kind: 'ready'; readonly recorded: Recorded; readonly removed: Gone | undefined; readonly scanCut: boolean };

export type NodeInspector = {
  readonly kind: 'node';
  readonly node: SceneNode;
  readonly visual: VisualRef;
  readonly relations: readonly Relation[];
};

export type EdgeInspector = {
  readonly kind: 'edge';
  readonly edge: SceneEdge;
  readonly source: Other;
  readonly target: Other;
};

const otherOf = (node: SceneNode): Other => ({ id: node.id, name: node.resource.reference.address.id, type: node.resource.reference.address.type, state: node.state, visual: visualOf(node.resource) });

/** The node the canvas has selected, with the relationships it has in the scene. A node the scene does not hold is no selection. */
export function inspectNode(scene: Scene, id: string): NodeInspector | undefined {
  const node = scene.byId.get(id);
  if (node === undefined) {
    return undefined;
  }

  const relations: Relation[] = [];
  for (const edge of scene.edgeById.values()) {
    const other = scene.byId.get(edge.source === id ? edge.target : edge.source);
    if ((edge.source === id || edge.target === id) && other !== undefined) {
      relations.push({ id: edge.id, direction: edge.source === id ? 'out' : 'up', type: edge.edge.type, other: otherOf(other) });
    }
  }

  relations.sort((a, b) => (a.direction === b.direction ? 0 : a.direction === 'up' ? -1 : 1) || a.type.localeCompare(b.type) || a.other.name.localeCompare(b.other.name));
  return { kind: 'node', node, visual: visualOf(node.resource), relations };
}

/** The relationship the canvas has selected, with its two ends. One whose ends the scene does not hold is no selection. */
export function inspectEdge(scene: Scene, id: string): EdgeInspector | undefined {
  const edge = scene.edgeById.get(id);
  const source = edge === undefined ? undefined : scene.byId.get(edge.source);
  const target = edge === undefined ? undefined : scene.byId.get(edge.target);
  return edge === undefined || source === undefined || target === undefined ? undefined : { kind: 'edge', edge, source: otherOf(source), target: otherOf(target) };
}

/** The version of a resource that was current at an instant (`at`, or now when `undefined`): the newest whose interval holds it. */
export function versionAt(versions: readonly GraphHistoryVersion[], at: string | undefined): GraphHistoryVersion | undefined {
  const point = at === undefined ? undefined : parseInstant(at);
  return versions.find((version) => {
    const from = parseInstant(version.from);
    if (from === undefined) {
      return false;
    }

    if (point === undefined) {
      return version.to === '';
    }

    const to = version.to === '' ? undefined : parseInstant(version.to);
    return from <= point && (to === undefined || point < to);
  });
}

/** The most details listed: the history records up to 256 KiB for a version, and a panel is not the place to read them all. */
export const MOST_DETAILS = 40;
const LONGEST_VALUE = 240;

/** The most items of a list that are listed in a line of details. */
export const MOST_ITEMS = 12;

const cut = (text: string): string => (text.length > LONGEST_VALUE ? `${text.slice(0, LONGEST_VALUE - 1)}…` : text);

const scalarText = (value: unknown): string | undefined => (typeof value === 'string' ? value : typeof value === 'number' || typeof value === 'boolean' ? String(value) : undefined);

/** The items of a list of scalars (strings, numbers, booleans), each cut as a value is, and at most `MOST_ITEMS`; nothing for anything else: an empty list, or a list with a list or an object in it, which stay text. */
function listItems(value: unknown): { readonly items: readonly string[]; readonly more: number } | undefined {
  if (!Array.isArray(value) || value.length === 0) {
    return undefined;
  }

  const texts = value.map(scalarText);
  if (texts.some((text) => text === undefined)) {
    return undefined;
  }

  return { items: texts.slice(0, MOST_ITEMS).map((text) => cut(text ?? '')), more: Math.max(0, texts.length - MOST_ITEMS) };
}

function valueText(value: unknown): string | undefined {
  if (value === null || value === undefined) {
    return undefined;
  }

  return cut(scalarText(value) ?? JSON.stringify(value));
}

/** The details of a version: one line for each key of the object the host recorded, in the order it gave them. Nothing, when the version has no object. */
export function attributeFacts(attributes: unknown): { readonly facts: readonly Fact[]; readonly more: number } | undefined {
  if (typeof attributes !== 'object' || attributes === null || Array.isArray(attributes)) {
    return undefined;
  }

  const entries = Object.entries(attributes);
  return {
    facts: entries.slice(0, MOST_DETAILS).map(([key, value]) => {
      const list = listItems(value);
      return list === undefined
        ? { id: key, label: key, value: valueText(value), mono: typeof value === 'string' && value !== '' }
        : { id: key, label: key, value: list.items.join(', '), mono: true, items: list.items, moreItems: list.more };
    }),
    more: Math.max(0, entries.length - MOST_DETAILS),
  };
}

/** The labels of a version, in order of key. A label with no value is a key alone. */
export const labelsOf = (labels: Readonly<Record<string, string>>): readonly TagItem[] => Object.entries(labels).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([key, value]) => ({ key, value }));

/** What the history recorded in one version of a resource: its labels (the ones it holds, and the keys of the ones it holds by name only), its details, and when the version began and ended. */
export function recordedOfVersion(version: GraphHistoryVersion): Recorded {
  const details = attributeFacts(version.attributes);
  return {
    labels: labelsOf(version.labels),
    withheldLabels: version.withheldLabels.map((key) => ({ key })),
    attributes: details?.facts,
    moreAttributes: details?.more ?? 0,
    began: { at: version.from, after: version.fromGap },
    ended: version.to === '' ? undefined : { when: { at: version.to, after: version.toGap }, reason: version.endReason },
  };
}

/**
 * What the history says of a node at an instant, from the versions read around it: the version current then, and, for a node that is not live now, the end of its newest version, which is when it was removed or replaced. A read that
 * brought no version for the instant says `absent`, which is not an empty node. `scanCut`: a read named the bound on its work (see `Details`).
 */
export function detailsOf(at: string | undefined, versions: readonly GraphHistoryVersion[], newest: GraphHistoryVersion | undefined, scanCut = false): Details {
  const version = versionAt(versions, at);
  return version === undefined ? { kind: 'absent' } : { kind: 'ready', removed: goneOf(newest), scanCut, recorded: recordedOfVersion(version) };
}
