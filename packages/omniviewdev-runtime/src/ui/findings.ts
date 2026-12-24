import { useCallback, useSyncExternalStore } from 'react';
import { addressKey } from '../resource/v2/addressKey';
import type { GraphResourceTarget } from './graphHost';

// What a plugin's page reads of what its own checks found on one of its own objects (`ContextV1.findings`). It is what the Findings section of the object's page shows, narrowed to the checks of the plugin: the open findings, and whether the empty list
// means anything. It reads and never writes, and holds no evidence.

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
 * What is known of the findings of one object.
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

/** One object as the host is asked about it: its plugin, its connection, its type and the key of its address. */
export type FindingsObjectV1 = { readonly pluginID: string; readonly connection: string; readonly type: string; readonly addressKey: string };

/** What the host gives a page to read findings through (`ContextV1.findings`), one for each plugin. It answers for the plugin's own objects alone. A page reads it with `useFindings`. */
export type FindingsHostV1 = {
  /** Reads the object's findings and follows their changes until the function it answers is called; `listener` is called after each change. Readers of one object share one read. */
  readonly subscribe: (object: FindingsObjectV1, listener: () => void) => () => void;
  /** What is known now: the same object until another is known. */
  readonly getSnapshot: (object: FindingsObjectV1) => FindingsV1;
};

const LOADING: FindingsV1 = Object.freeze({ state: 'loading' });
const UNAVAILABLE: FindingsV1 = Object.freeze({ state: 'unavailable' });
const nothing = (): void => undefined;

/**
 * The findings of the plugin's checks on one of its own resources, followed while the component is mounted. `host` is `context.findings`, absent on a host that predates it, which is `unavailable`. `target` names the resource as `ctx.graph` is asked
 * about it; `undefined`, while the page has not read it, is `loading`.
 */
export function useFindings(host: FindingsHostV1 | undefined, target: GraphResourceTarget | undefined): FindingsV1 {
  const pluginID = target?.pluginID;
  const connection = target?.route.connection;
  const type = target?.reference.address.type;
  const key = target === undefined ? undefined : addressKey(target.reference.address);

  const subscribe = useCallback((listener: () => void) => (host === undefined || pluginID === undefined || connection === undefined || type === undefined || key === undefined
    ? nothing
    : host.subscribe({ pluginID, connection, type, addressKey: key }, listener)), [host, pluginID, connection, type, key]);

  return useSyncExternalStore(subscribe, () => {
    if (host === undefined) {
      return UNAVAILABLE;
    }

    if (target === undefined) {
      return LOADING;
    }

    // An address that the host would refuse has no key.
    return pluginID === undefined || connection === undefined || type === undefined || key === undefined
      ? UNAVAILABLE
      : host.getSnapshot({ pluginID, connection, type, addressKey: key });
  });
}
