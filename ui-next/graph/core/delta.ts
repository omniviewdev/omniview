import { parseInstant } from '@omniviewdev/kit';
import type { GraphChangeKind, GraphResource, GraphTruncation } from '@omniviewdev/runtime/models';

// What a page that shows the graph as it is now does with the changes the host tells it: nothing but decide whether the graph it holds already covers them. The hub decides which resources and relationships a neighbourhood holds (its walk down and up, its limits, the names that
// relationships keep, the links that keys make and the ones that only the live index knows), and a page of changes carries none of what that decision takes: a modification of one resource can open a relationship beyond the walk, move another resource to a nearer distance by the
// other sweep, or change a mark that the answer carries, and the page tells none of it (`backend/pkg/graphquery/delta_golden_test.go` writes the cases from the hub). A wrong picture is the defect; an extra read is not. So the client applies nothing.
//
// A change is COVERED when it is at or before the instant the read is complete up to (`after`, and then the instants that the pages before it say they are complete up to): the read holds it, and it is skipped. Every other change is a read again, once: a resource or relationship
// that came, went or was modified, a change of keys (which opens no version, and may open a link that only the live index knows), a page that cannot tell the changes of keys (a page of changes that was read) of a window that reaches past what the read holds, and whatever the host says
// cannot be trusted: a reset, a cut page, a page that has more, a window that reaches before the history or does not cover a connection. What is told while a read is in flight is one more read, and no more (the model's lanes).

/** A change of a resource, as the host tells it in a delta and in a page of changes. */
export type NodeChange = {
  readonly kind: GraphChangeKind;
  readonly at: string;
  readonly resource: GraphResource;
};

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
  readonly coverage?:
    | {
        readonly partial: boolean;
        readonly beforeHistoryStart: boolean;
        readonly skipped: readonly unknown[];
      }
    | undefined;
  /** The keys that resources began or stopped to carry, which a watch tells and a read of changes does not: absent on a page that omits them, and empty on one that tells there were none. */
  readonly keys?: readonly unknown[] | undefined;
};

/** Whether a change at `at` is after `floor`, so that the read does not hold it. Without the instant every change is. */
const isUnseen = (at: string, floor: bigint | undefined): boolean => {
  const instant = parseInstant(at);
  return floor === undefined || instant === undefined || instant > floor;
};

/**
 * Whether the graph read as of `after` has to be read again for `pages`, told in order: whether any of them holds more than the read does. A change at or before the instant the read is complete up to, or that the page before says it is complete up to, is covered.
 * A page that tells no change and no key, and says nothing that cannot be trusted, holds nothing more, whatever instant it is complete up to.
 */
export function readsAgain(pages: readonly Changes[], after: bigint | undefined): boolean {
  let upTo = after;

  for (const page of pages) {
    if (
      page.reset !== undefined ||
      page.truncation.truncated ||
      (page.next ?? '') !== '' ||
      page.more === true ||
      page.coverage?.beforeHistoryStart === true ||
      (page.coverage?.skipped.length ?? 0) > 0
    ) {
      return true;
    }

    const floor = upTo;
    // A change of keys opens no version, so it is no change of a resource or a relationship that the page tells. A page that cannot tell them reaches past what the read holds when it is complete up to a later instant, or says none.
    if (
      page.nodes.some(({ at }) => isUnseen(at, floor)) ||
      page.edges.some(({ at }) => isUnseen(at, floor)) ||
      (page.keys === undefined ? isUnseen(page.settled ?? '', floor) : page.keys.length > 0)
    ) {
      return true;
    }

    const settled = parseInstant(page.settled ?? '');
    if (settled !== undefined && (upTo === undefined || settled > upTo)) {
      upTo = settled;
    }
  }

  return false;
}
