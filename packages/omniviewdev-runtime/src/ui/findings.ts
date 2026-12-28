import { useCallback, useMemo, useSyncExternalStore } from 'react';
import type { GraphResourceTarget } from './graphHost';

// What a plugin's page reads of what its own checks found (`ContextV1.findings`), on one of its own objects or on a whole connection: the open findings, and whether an empty list means anything. It reads and never writes, and holds no evidence. The
// host's own views can still show findings of a person's or another plugin's checks.

/** One open finding of a check of the plugin on the object. */
export type FindingV1 = {
  readonly id: string;
  /** The id of the check that made it. */
  readonly check: string;
  readonly severity: 'info' | 'warning' | 'error' | 'fatal';
  /** What the finding says, in one line. */
  readonly sentence: string;
  /** The finding holds and is not confirmed: what it says may be old. */
  readonly stale: boolean;
  /** The part of the object that a check with parts judged. */
  readonly part?: { readonly kind: string; readonly name: string } | undefined;
  readonly firstSeen: string;
  readonly lastSeen: string;
};

/**
 * What is known of the findings of the plugin's own checks on one object. The Findings section can still show findings of a person's or another plugin's checks.
 *
 * - `loading`: not read yet.
 * - `unavailable`: not known, because the host did not answer, has no checks or does not serve this object to this plugin. It never means that nothing is wrong.
 * - `ready` with `checked: false`: an empty list does not mean that nothing is wrong, and `why` says why. `no-check`: no check of the plugin targets the type, or only ones that ship off. `not-yet`: a check has not judged the type yet. `could-not-judge`: no check could judge the object.
 *   `off`: checks are off for the connection. `turned-off`: every check of the type is off, one of them by the person's choice. Otherwise the word for why the type is not read: `waiting`, `unsupported`, `denied`, `unavailable`, `over-limit`, `incomplete` (only part of it was listed),
 *   `no-body`, `withheld-labels`, and words that a later host adds. The findings the host holds all the same are listed.
 * - `ready` with `checked: true`: the findings, none of them meaning that no check of the plugin that judged the object found anything. `couldNotJudge` counts the checks that are known not to have judged it.
 */
export type FindingsV1 =
  | { readonly state: 'loading' }
  | { readonly state: 'unavailable' }
  | {
      readonly state: 'ready';
      readonly checked: true;
      readonly couldNotJudge: number;
      readonly findings: readonly FindingV1[];
    }
  | {
      readonly state: 'ready';
      readonly checked: false;
      readonly why: string;
      readonly findings: readonly FindingV1[];
    };

/** What the host gives a page to read findings through (`ContextV1.findings`), one for each plugin. It answers for the plugin's own resources alone, named as `ctx.graph` is asked about one. A page reads it with `useFindings`. */
export type FindingsHostV1 = {
  /** Reads the resource's findings and follows their changes until the function it answers is called; `listener` is called after each change. Readers of one resource share one read. */
  readonly subscribe: (target: GraphResourceTarget, listener: () => void) => () => void;
  /** What is known now, the same object until another is known; `undefined` before anything is. */
  readonly getSnapshot: (target: GraphResourceTarget) => FindingsV1 | undefined;
  /** The same of a whole connection, read with `useConnectionFindings`. Absent on a host that predates it. */
  readonly connection?: {
    readonly subscribe: (of: ConnectionFindingsOfV1, listener: () => void) => () => void;
    readonly getSnapshot: (of: ConnectionFindingsOfV1) => ConnectionFindingsV1 | undefined;
  };
};

/**
 * A connection of the plugin, or a part of it: what is in one of 1 to 64 values of one scope dimension, as its namespaces are. What has no such dimension is then left out. A `scope` with no value or with more than 64 is refused: the answer is
 * not checked, `why` is `bad-scope`, and it holds nothing.
 */
export type ConnectionFindingsOfV1 = {
  readonly connection: string;
  readonly scope?: { readonly dimension: string; readonly values: readonly string[] } | undefined;
};

/** One row of the findings on a connection, folded as the list of Problems folds them: what one check says of one object, or of the objects of one owner. */
export type ConnectionFindingV1 = {
  /** Names the row, to key it by: no two rows of one answer have the same. */
  readonly id: string;
  readonly check: string;
  /** The title of the check. */
  readonly title: string;
  readonly severity: 'warning' | 'error' | 'fatal';
  /** What the finding says, in one line: of a row of several, what one of them says. */
  readonly sentence: string;
  /** The name of the object: of a row of several, that of their owner. */
  readonly name: string;
  /** The object, to link to: of a row of several, one of them. */
  readonly target?: GraphResourceTarget | undefined;
  /** How many findings the row stands for. */
  readonly members: number;
  /** The finding holds and is not confirmed: what it says may be old. */
  readonly stale: boolean;
};

/** A type of the connection that was not checked, or not all of it, and the host's word for why, as in `FindingsV1`; `quarantined` says that a check was stopped, `undecided` that a check did not judge all of it. */
export type NotCheckedV1 = { readonly type: string; readonly why: string };

/**
 * What is known of the open findings of the plugin's own checks on a connection. Notes (`info` and below), snoozed and suppressed findings are not among them: of those `muted` and `mutedTargets` speak.
 *
 * - `loading`, `unavailable`: as in `FindingsV1`.
 * - `ready` with `checked: true`: every check of the plugin that is on judged all it was to, and they had something to look at, so with no finding and `muted` at 0 nothing is wrong. A check that is off, shipped so or switched off, is not a gap,
 *   nor is a type with every check of it off, nor a type the connection does not have. Within a `scope` only the types scoped by its dimension count, as looked at and as gaps.
 * - `ready` with `checked: false`: it was not all checked. `why` says why of the whole connection (`off`, `no-check`, `nothing-checked` where no check of the plugin that is on looks at a type the connection has, `not-loaded` for a check of the
 *   plugin that was refused, `left-out` for findings past the bounds of the host's list, `bad-scope`, `not-yet` where there is nothing to show and the host cannot yet say that its list holds what the checks of this connection say, or the word for why
 *   it is not read), and `notChecked` names the types.
 *
 * `findings` are at most 200 rows, and `total` counts the findings, those of rows that are left out among them. `muted` counts the findings that somebody snoozed or suppressed: they are in neither, and with any, an empty list is not "nothing is
 * wrong".
 *
 * `mutedTargets` are the objects that those are on, so that a page that says by its own lists what fails leaves them out. They are read for at most 5,000 muted findings: where `muted` is more than their counts together, not every object is
 * told. Absent on a host that predates it.
 */
export type ConnectionFindingsV1 =
  | { readonly state: 'loading' }
  | { readonly state: 'unavailable' }
  | {
      readonly state: 'ready';
      readonly checked: true;
      readonly total: number;
      readonly muted: number;
      readonly mutedTargets?: readonly MutedTargetV1[] | undefined;
      readonly findings: readonly ConnectionFindingV1[];
    }
  | {
      readonly state: 'ready';
      readonly checked: false;
      readonly why?: string | undefined;
      readonly notChecked: readonly NotCheckedV1[];
      readonly total: number;
      readonly muted: number;
      readonly mutedTargets?: readonly MutedTargetV1[] | undefined;
      readonly findings: readonly ConnectionFindingV1[];
    };

/** An object with muted findings, and how many it has. Nothing else is said of them: not what they say, nor which checks made them. */
export type MutedTargetV1 = { readonly target: GraphResourceTarget; readonly count: number };

const LOADING: { readonly state: 'loading' } = { state: 'loading' };
const UNAVAILABLE: { readonly state: 'unavailable' } = { state: 'unavailable' };
const nothing = (): void => undefined;

/**
 * The findings of the plugin's checks on one of its own resources, followed while the component is mounted. `host` is `context.findings`, absent on a host that predates it, which is `unavailable`. `target` names the resource; `undefined`, while the
 * page has not read it, is `loading`.
 */
export function useFindings(
  host: FindingsHostV1 | undefined,
  target: GraphResourceTarget | undefined,
): FindingsV1 {
  'use no memo';

  // By its text: a page may write its target anew at each render, which is no other resource.
  const named = JSON.stringify(target) as string | undefined;
  const held = useMemo(() => named && (JSON.parse(named) as GraphResourceTarget), [named]) as
    | GraphResourceTarget
    | undefined;
  const subscribe = useCallback(
    (listener: () => void) => (host && held ? host.subscribe(held, listener) : nothing),
    [host, held],
  );
  return useSyncExternalStore(subscribe, () =>
    !host ? UNAVAILABLE : ((held && host.getSnapshot(held)) ?? LOADING),
  );
}

/** `useFindings` for a whole connection, or a part of it. A host that predates it is `unavailable`. `of` is `undefined` while the page does not know yet what to ask, which is `loading`. */
export function useConnectionFindings(
  host: FindingsHostV1 | undefined,
  of: ConnectionFindingsOfV1 | undefined,
): ConnectionFindingsV1 {
  'use no memo';

  const read = host?.connection;
  const named = JSON.stringify(of) as string | undefined;
  const held = useMemo(() => named && (JSON.parse(named) as ConnectionFindingsOfV1), [named]) as
    | ConnectionFindingsOfV1
    | undefined;
  const subscribe = useCallback(
    (listener: () => void) => (read && held ? read.subscribe(held, listener) : nothing),
    [read, held],
  );
  return useSyncExternalStore(subscribe, () =>
    !read ? UNAVAILABLE : ((held && read.getSnapshot(held)) ?? LOADING),
  );
}
