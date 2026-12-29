import type { ToolBadge } from '../badge';
import type { Fixes, Severity } from './types';
import type { Subject, OpenSubject } from '../subject';
import type { SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { ResolvedAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import type { FindingApi } from '../../checks/api';
import type { LeftOpen } from '../../activity/leftopen/types';

export type HostProblems = {
  /** What the tool's tab carries, whether something resolved and whether something was not read, and, exactly while the tab has its quiet dot, the connections that are lost, each as its plugin and its key with a line break between; the same object until it says another thing. */
  readonly getSnapshot: () => {
    readonly badge: ToolBadge | undefined;
    readonly resolved?: boolean | undefined;
    readonly unread?: boolean | undefined;
    readonly lost?: readonly string[] | undefined;
  };
  /** Called after each change of what the tab carries. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the badge and follows the host's changes until the function it answers is called. */
  readonly attach: () => () => void;
  /** Replaces what this window says of one of its sources. */
  readonly publish: (source: WindowSource, rows: readonly Published[]) => void;
  /** The commands offered for firing alerts, by the id of each alert's record. */
  readonly fixes: (byRecord: ReadonlyMap<string, Fixes>) => void;
  /** A name changed, of a plugin or a connection: what names one is made again. */
  readonly renamed: () => void;

  // What the list is made from.
  readonly api: ProblemsApi | undefined;
  readonly nameOfPlugin: (plugin: string) => string;
  /** What the window calls a connection, or nothing where it has no name for it. */
  readonly nameOfConnection: (plugin: string, connection: string) => string | undefined;
  /** The connections that are being made: what will be found of them is not known yet. */
  readonly connecting: () => ReadonlyArray<{
    readonly plugin: string;
    readonly connection: string;
  }>;
  readonly offered: () => ReadonlyMap<string, Fixes>;
  /** Calls `changed` when the host's list may be another, and `made` when only what the window adds to its rows is. While `counts` says yes, the follower's own answers count for the tab (`counted`), and nothing else is asked for it. */
  readonly follow: (changed: () => void, made: () => void, counts?: () => boolean) => () => void;
  /** What an answer says of the whole list, whatever it was asked: the tab and the list then say one number, at one time. */
  readonly counted: (found: Counted) => void;
  /** The list was not read, so its answers no longer count for the tab: the host is asked for it. */
  readonly recount: () => void;
};

// What a window needs of the host's list of problems before anybody opens it: the badge of the tool's tab, and the publication of what only the window knows (a plugin whose interface did not load, the activity
// service it cannot observe, extensions it refused). The list itself (`./list.ts`) is loaded with the tool's body.

/** The sources a window may publish. */
export type WindowSource = 'plugins' | 'activity' | 'extensions';

/** One row a window says, before the host lists it. */
export type Published = {
  readonly key: string;
  readonly severity: Severity;
  readonly label: string;
  readonly title: string;
  readonly source: { readonly id: string; readonly name: string };
  readonly target: string | undefined;
  readonly subject: Subject | undefined;
};

/** What each answer of the host says of its whole list. */
export type Counted = Pick<
  SearchAnswer,
  'open' | 'worst' | 'resolved' | 'unread' | 'lost' | 'lostConnections'
>;

/** The host's problems service as the window calls it: every request is one JSON text, which the service reads strictly. */
export type ProblemsApi = {
  readonly search: (encoded: string) => PromiseLike<SearchAnswer | null>;
  /** What resolved, where a test answers it: a window reads the host's own, which is loaded with what shows it. */
  readonly resolved?: ((encoded: string) => PromiseLike<ResolvedAnswer | null>) | undefined;
  readonly publish: (encoded: string) => PromiseLike<unknown>;
  /** Calls `changed` when the list may be another, and `reconnected` when the window reaches its host again. Answers the function that stops both. */
  readonly onChange: (changed: () => void, reconnected: () => void) => () => void;
  /** What the sheet of a finding asks, loaded with the first sheet. */
  readonly findings: () => Promise<FindingApi>;
};

/** What Home asks of the window's problems, to show what resolved. */
export type HomeProblems = {
  readonly host: HostProblems;
  readonly open: OpenSubject;
  /** Shows the Problems tool. */
  readonly showProblems: () => void;
  /** What the person left open, which stands over what resolved, and the way to Activity for all of it. Absent: the window keeps none. */
  readonly leftOpen?: HomeLeft | undefined;
};

export type HomeLeft = { readonly list: LeftOpen; readonly showActivity: () => void };
