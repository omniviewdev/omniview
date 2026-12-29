import { useEffectEvent, useLayoutEffect, useState, useSyncExternalStore } from 'react';
import type { NamedResource, ReadResource } from '../../graph';
import { compareText } from '../../values';

/** A node of the canvas that is in view, and the resource the graph hub named for it. */
export type GraphSignalSubject = {
  /** The id the canvas draws the node under. Publications are ordered by it. */
  readonly id: string;
  readonly resource: NamedResource<ReadResource>;
};

/** What one publication asks the signals hub for: the subjects in view and the metric ids to collect for them. No metric ids means that the caller asked to discover what is available for these subjects. */
export type GraphSignalDemand = {
  readonly subjects: readonly GraphSignalSubject[];
  readonly measures: readonly string[];
};

// The rules of a table's demand (`signals/demand.ts`): a view that has been still for QUIET_MS publishes, and a view that never is still publishes MAX_WAIT_MS after its first unpublished change.
// A canvas adds a rate: a publication follows the last one by at least MIN_INTERVAL_MS, whatever the changes, because every publication is a change of what the hub collects.
const MAX_SUBJECTS = 256;
const QUIET_MS = 120;
const MAX_WAIT_MS = 250;
const MIN_INTERVAL_MS = 250;
const EMPTY: GraphSignalDemand = Object.freeze({
  subjects: Object.freeze([]),
  measures: Object.freeze([]),
});
const empty = (): GraphSignalDemand => EMPTY;
const visible = (): boolean => !document.hidden && document.visibilityState !== 'hidden';

/** The first 256 distinct host keys of the subjects, not the first 256 occurrences, in id order. Nothing without a subject or, unless discovery was asked for, without a metric id. */
function selection(
  subjects: readonly GraphSignalSubject[],
  measures: readonly string[] | 'catalog',
): GraphSignalDemand {
  let selected = EMPTY.measures;
  if (measures !== 'catalog') {
    const ids = new Set(measures);
    ids.delete('');
    if (!ids.size) {
      return EMPTY;
    }

    selected = [...ids].sort();
  }

  const seen = new Set<string>();
  const members: GraphSignalSubject[] = [];
  for (const subject of subjects) {
    const key = subject.resource.addressKey;
    if (!key || seen.has(key)) {
      continue;
    }

    seen.add(key);
    members.push(subject);
    if (members.length === MAX_SUBJECTS) {
      break;
    }
  }

  if (!members.length) {
    return EMPTY;
  }

  members.sort((a, b) => compareText(a.id, b.id));
  return { subjects: members, measures: selected };
}

function sameDemand(a: GraphSignalDemand, b: GraphSignalDemand): boolean {
  if (a === b) {
    return true;
  }

  if (
    a.subjects.length !== b.subjects.length ||
    a.measures.length !== b.measures.length ||
    !a.measures.every((id, index) => id === b.measures[index])
  ) {
    return false;
  }

  return a.subjects.every(({ id, resource }, index) => {
    const next = b.subjects[index];
    if (!next || next.id !== id) {
      return false;
    }

    const other = next.resource;
    // The opaque host key covers the complete address, but not who can read it, through which connection, or which incarnation holds it now.
    return (
      resource === other ||
      (resource.addressKey === other.addressKey &&
        resource.pluginID === other.pluginID &&
        resource.route.connection === other.route.connection &&
        (resource.reference.incarnation ?? null) === (other.reference.incarnation ?? null))
    );
  });
}

/** One publisher for each hook. Only a bounded pending selection and the last publication survive a render. */
function createPublisher() {
  let published = EMPTY;
  let pending = EMPTY;
  let notify: (() => void) | undefined;
  let timer: number | undefined;
  let deadline = 0;
  let due = 0;
  let nextAllowed = 0;

  function cancel(): void {
    if (timer !== undefined) {
      window.clearTimeout(timer);
    }

    timer = undefined;
    pending = EMPTY;
  }

  function revoke(): void {
    cancel();
    if (published === EMPTY) {
      return;
    }

    published = EMPTY;
    notify?.();
  }

  function flush(): void {
    timer = undefined;
    if (!visible()) {
      revoke();
      return;
    }

    const now = performance.now();
    // Churn moves the quiet time later, never the first change's deadline. One timer stays armed, and the remaining delay is read only when it fires.
    if (now < due) {
      timer = window.setTimeout(flush, Math.ceil(due - now));
      return;
    }

    nextAllowed = now + MIN_INTERVAL_MS;
    published = pending;
    pending = EMPTY;
    notify?.();
  }

  function update(
    subjects: readonly GraphSignalSubject[],
    measures: readonly string[] | 'catalog',
  ): void {
    if (!visible()) {
      revoke();
      return;
    }

    const next = selection(subjects, measures);
    if (next === EMPTY) {
      revoke();
      return;
    }

    // A caller that changes modes and back during a burst never revives the selection of the mode it left.
    if (published !== EMPTY && (published.measures.length === 0) !== (measures === 'catalog')) {
      revoke();
    }

    if (sameDemand(next, pending)) {
      return;
    }

    if (sameDemand(next, published)) {
      cancel();
      return;
    }

    pending = next;
    const now = performance.now();
    if (timer === undefined) {
      deadline = now + MAX_WAIT_MS;
    }

    due = Math.max(nextAllowed, Math.min(deadline, now + QUIET_MS));
    timer ??= window.setTimeout(flush, Math.ceil(due - now));
  }

  return {
    update,
    getSnapshot: (): GraphSignalDemand => published,
    subscribe(listener: () => void) {
      notify = listener;
      return () => {
        notify = undefined;
      };
    },
    detach(): void {
      cancel();
      published = EMPTY;
    },
  };
}

/**
 * Batches the subjects of the nodes of a canvas that are in view, and reads no data. The caller gives the metric ids to collect, `'catalog'` to discover which metrics exist for the subjects, or `[]` for no demand,
 * and enables demand only for the tab that is shown while the setting for signals is on.
 *
 * A publication holds at most 256 subjects, each host key once, and only what the latest call named: a node that left the view is gone from the next publication. It comes 120 ms after the view went quiet, no
 * later than 250 ms after the first change that is not yet published, and at least 250 ms after the one before it. Hiding the tab or turning demand off revokes what was published at once; showing the tab or turning demand on again
 * starts a new quiet period and does not bypass the rate.
 */
export function useGraphSignalDemand(
  subjects: readonly GraphSignalSubject[],
  measures: readonly string[] | 'catalog',
  enabled = false,
): GraphSignalDemand {
  const [publisher] = useState(createPublisher);
  const catalog = measures === 'catalog';
  const active = enabled && subjects.length > 0 && (catalog || measures.length > 0);
  const demand = useSyncExternalStore(
    publisher.subscribe,
    active ? publisher.getSnapshot : empty,
    empty,
  );
  const visibilityChanged = useEffectEvent(() => {
    publisher.update(subjects, measures);
  });

  useLayoutEffect(() => {
    if (!active) {
      return undefined;
    }

    const changed = (): void => {
      visibilityChanged();
    };
    document.addEventListener('visibilitychange', changed);
    return () => {
      document.removeEventListener('visibilitychange', changed);
      publisher.detach();
    };
  }, [active, publisher]);
  useLayoutEffect(() => {
    if (active) {
      publisher.update(subjects, measures);
    }
  }, [active, publisher, subjects, measures]);

  // A render that switches modes comes before the layout effect that retires the old publication.
  return catalog === (demand.measures.length === 0) ? demand : EMPTY;
}
