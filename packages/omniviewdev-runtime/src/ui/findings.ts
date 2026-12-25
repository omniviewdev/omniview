import { useCallback, useMemo, useSyncExternalStore } from 'react';
import type { GraphResourceTarget } from './graphHost';

// What a plugin's page reads of what its own checks found on one of its own objects (`ContextV1.findings`). It is what the Findings section of the object's page shows, narrowed to the checks of the plugin: the open findings, and whether the empty list
// means anything. It reads and never writes, and holds no evidence. The Findings section can still show findings of a person's or another plugin's checks.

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
 * - `ready` with `checked: false`: an empty list does not mean that nothing is wrong, and `why` says why. `no-check`: no check of the plugin targets the type. `not-yet`: a check has not judged the type yet. `could-not-judge`: no check could judge the object.
 *   `off`: checks are off for the connection. `turned-off`: every check of the type is turned off. Otherwise the word for why the type is not read: `waiting`, `unsupported`, `denied`, `unavailable`, `over-limit`, `incomplete` (only part of it was listed),
 *   `no-body`, `withheld-labels`, and words that a later host adds. The findings the host holds all the same are listed.
 * - `ready` with `checked: true`: the findings, none of them meaning that no check of the plugin that judged the object found anything. `couldNotJudge` counts the checks that are known not to have judged it.
 */
export type FindingsV1 =
  | { readonly state: 'loading' }
  | { readonly state: 'unavailable' }
  | { readonly state: 'ready'; readonly checked: true; readonly couldNotJudge: number; readonly findings: readonly FindingV1[] }
  | { readonly state: 'ready'; readonly checked: false; readonly why: string; readonly findings: readonly FindingV1[] };

/** What the host gives a page to read findings through (`ContextV1.findings`), one for each plugin. It answers for the plugin's own resources alone, named as `ctx.graph` is asked about one. A page reads it with `useFindings`. */
export type FindingsHostV1 = {
  /** Reads the resource's findings and follows their changes until the function it answers is called; `listener` is called after each change. Readers of one resource share one read. */
  readonly subscribe: (target: GraphResourceTarget, listener: () => void) => () => void;
  /** What is known now, the same object until another is known; `undefined` before anything is. */
  readonly getSnapshot: (target: GraphResourceTarget) => FindingsV1 | undefined;
};

const LOADING: FindingsV1 = { state: 'loading' };
const UNAVAILABLE: FindingsV1 = { state: 'unavailable' };
const nothing = (): void => undefined;

/**
 * The findings of the plugin's checks on one of its own resources, followed while the component is mounted. `host` is `context.findings`, absent on a host that predates it, which is `unavailable`. `target` names the resource; `undefined`, while the
 * page has not read it, is `loading`.
 */
export function useFindings(host: FindingsHostV1 | undefined, target: GraphResourceTarget | undefined): FindingsV1 {
  'use no memo';

  // By its text: a page may write its target anew at each render, which is no other resource.
  const named = JSON.stringify(target) as string | undefined;
  const held = useMemo(() => named && JSON.parse(named) as GraphResourceTarget, [named]) as GraphResourceTarget | undefined;
  const subscribe = useCallback((listener: () => void) => (host && held ? host.subscribe(held, listener) : nothing), [host, held]);
  return useSyncExternalStore(subscribe, () => (!host ? UNAVAILABLE : (held && host.getSnapshot(held)) ?? LOADING));
}
