import { parseInstant } from '@omniviewdev/kit';
import type { GraphChangeKind, GraphNeighbourhood, GraphResource, GraphTruncation } from '@omniviewdev/runtime/models';

// What a page that shows the graph as it is now does with the changes the host tells it. The rule: a change is applied to the neighbourhood the page holds only when the result is shown to be what a read would give, and every other change is a read again. A wrong picture is the
// defect; an extra read is not. The hub decides which resources and relationships a neighbourhood holds (its walk, its caps, the names that relationships keep, the links that keys make and the ones only the live index knows), and a change does not carry what that decision needs, so
// no change of what the graph holds is applied here.
//
// WHAT IS APPLIED, and only this: a `modified` change of a resource the graph holds, when the resource is the object that is held (the incarnation is the same, and neither names none), the history holds a state of it, and the page tells every change of keys of its window and says
// none: a modification that changes no key joins the resource to nothing and takes nothing from it. A change tells no fact (labels and attributes are not in it), so there is nothing to replace in what the graph holds: the graph is the one it held, the same object, and what is
// drawn of it is not made again. A graph that carries facts is read again for any change, which the page decides.
//
// WHAT IS NOT APPLIED, and the graph is read again once: every other change that is after the instant the read is complete up to. That is every resource and relationship that came or went, a `modified` relationship, a change of the incarnation, a resource the graph does not hold,
// a name that a relationship holds and a state now exists of, a page that omits the changes of keys (a page of changes that was read, and not a watch's delta), a change of keys, and whatever the host says cannot be trusted: a reset, a cut page, a page that has more, a window that
// reaches before the history or does not cover a connection.
//
// WHAT WAS READ ALREADY. A change that is not after the instant the read is complete up to (`after`, and then the instants that the pages before it say they are complete up to) is in the read: it is not applied again. Without the instant every change is unseen.

/** A change of a resource, as the host tells it in a delta and in a page of changes. */
export type NodeChange = { readonly kind: GraphChangeKind; readonly at: string; readonly resource: GraphResource };

/** A change of a relationship. */
export type EdgeChange = {
  readonly kind: GraphChangeKind;
  readonly at: string;
  readonly source: GraphResource;
  readonly target: GraphResource;
  readonly type: string;
  readonly label: string;
};

/** What a delta of the host's watch and a page of the host's changes have in common. */
export type Changes = {
  readonly nodes: readonly NodeChange[];
  readonly edges: readonly EdgeChange[];
  readonly truncation: GraphTruncation;
  /** The instant the changes are complete up to, when the host says one. */
  readonly settled?: string | undefined;
  /** Set on a delta that says the watcher's picture may be stale: it holds no changes. */
  readonly reset?: unknown;
  /** The cursor of the page after a page of changes, empty on the last: a page that has one holds only some of the changes. */
  readonly next?: string | undefined;
  /** Set on a delta whose window has another page: what it holds is not all of the window. */
  readonly more?: boolean | undefined;
  /** What the page covers: a window that reaches before the history, or one that left out a connection, is missing changes. */
  readonly coverage?: { readonly partial: boolean; readonly beforeHistoryStart: boolean; readonly skipped: readonly unknown[] } | undefined;
  /** The keys that resources began or stopped to carry, which a watch tells and a read of changes does not: absent on a page that omits them, and empty on one that tells there were none. */
  readonly keys?: readonly unknown[] | undefined;
};

export type Applied =
  | { readonly kind: 'applied'; readonly read: GraphNeighbourhood }
  /** The changes cannot be applied: the graph is read again. */
  | { readonly kind: 'again' };

export type ApplyOptions = {
  /** The instant the read is complete up to: what happened at or before it is in the read. */
  readonly after: bigint | undefined;
};

/** Whether a change at `at` is after `floor`, so that the read does not hold it. Without the instant every change is. */
const isUnseen = (at: string, floor: bigint | undefined): boolean => {
  const instant = parseInstant(at);
  return floor === undefined || instant === undefined || instant > floor;
};

/** Whether a page of changes holds more than the read does: a change after the instant the read is complete up to, or what says that the page cannot be trusted (a reset, a cut, more pages). */
export function holdsChange(page: Changes, after: bigint | undefined): boolean {
  return page.reset !== undefined || page.truncation.truncated || (page.next ?? '') !== '' || page.nodes.some(({ at }) => isUnseen(at, after)) || page.edges.some(({ at }) => isUnseen(at, after));
}

/** Whether a page cannot be applied whatever the read holds: the host says it may be stale, or it is not all of its window, or its window is missing changes. */
const untrusted = (page: Changes, read: GraphNeighbourhood): boolean =>
  page.reset !== undefined
  || page.truncation.truncated
  || (page.next ?? '') !== ''
  || page.more === true
  || page.coverage?.beforeHistoryStart === true
  || (page.coverage?.skipped.length ?? 0) > 0
  || (page.coverage?.partial === true && !read.coverage.partial);

const AGAIN: Applied = { kind: 'again' };

/**
 * Applies `changes`, in order, to `read`. The answer is `read` itself when every change after the instant it is complete up to is a modification of a held resource that moves no key, and `again` when the graph has to be read.
 */
export function applyChanges(read: GraphNeighbourhood, changes: readonly Changes[], { after }: ApplyOptions): Applied {
  const held = new Map(read.nodes.map((node) => [node.resource.addressKey, node] as const));
  let upTo = after;

  for (const page of changes) {
    if (untrusted(page, read)) {
      return AGAIN;
    }

    // A page follows the one before it: what is at or before the instant that one is complete up to is in the read, or is told again.
    const floor = upTo;
    const unseenNodes = page.nodes.filter(({ at }) => isUnseen(at, floor));
    if (page.edges.some(({ at }) => isUnseen(at, floor))) {
      return AGAIN;
    }

    // The window tells every change of keys, or the page does not say: a modification may have given the resource a key, and so a link that the changes do not tell.
    if (unseenNodes.length > 0 && (page.keys === undefined || page.keys.length > 0)) {
      return AGAIN;
    }

    for (const change of unseenNodes) {
      const node = held.get(change.resource.addressKey);
      const incarnation = node?.resource.reference.incarnation ?? '';
      const stub = node?.stub !== undefined && node.stub !== null;
      if (change.kind !== 'modified' || node === undefined || node.unresolved || stub || incarnation !== (change.resource.reference.incarnation ?? '')) {
        return AGAIN;
      }
    }

    const settled = parseInstant(page.settled ?? '');
    if (settled !== undefined && (upTo === undefined || settled > upTo)) {
      upTo = settled;
    }
  }

  return { kind: 'applied', read };
}
