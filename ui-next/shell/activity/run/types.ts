import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import type { Subject } from '../../panel/subject';

// How a run stands, as the runtime's `activityClient.readRun` answers it, read structurally: only the members the view draws.

export type RunState =
  | 'waiting'
  | 'running'
  | 'blocked'
  | 'done'
  | 'failed'
  | 'unknown'
  | 'skipped'
  | /** Only the view says these: the run was stopped before this ended, or ended before this began. */ 'stopped'
  | 'unstarted';

export type RunPhase = {
  readonly id: string;
  readonly title: string;
  readonly state: RunState;
  readonly reason?: string | undefined;
  readonly started?: string | undefined;
  readonly ended?: string | undefined;
  /** When the work gives up on what the phase waits for. */
  readonly until?: string | undefined;
};

export type RunGroup = {
  readonly id: string;
  /** The id of its phase. */
  readonly phase?: string | undefined;
  readonly title: string;
  readonly kind?: string | undefined;
  readonly state: RunState;
  readonly reason?: string | undefined;
  readonly message?: string | undefined;
  readonly done?: number | undefined;
  readonly failed?: number | undefined;
  /** Absent: not known. */
  readonly total?: number | undefined;
  /** Items of what the run replaces that are still there. */
  readonly old?: number | undefined;
  readonly resource?: ResourceReference | undefined;
};

export type RunItem = {
  readonly id: string;
  readonly group?: string | undefined;
  readonly title: string;
  readonly state: RunState;
  readonly old?: boolean | undefined;
  readonly reason?: string | undefined;
  readonly message?: string | undefined;
  /** The text `message` came in, where it says it in other words. */
  readonly raw?: string | undefined;
  /** Where the name of a member of a batch goes. */
  readonly subject?: Subject | undefined;
  readonly resource?: ResourceReference | undefined;
};

export type RunDetail = {
  readonly phases?: readonly RunPhase[] | undefined;
  readonly groups?: readonly RunGroup[] | undefined;
  readonly items?: readonly RunItem[] | undefined;
  readonly morePhases?: number | undefined;
  readonly moreGroups?: number | undefined;
  readonly moreItems?: number | undefined;
  /** The last lines of the producer's log. They are drawn and kept nowhere. */
  readonly log?: readonly string[] | undefined;
};

/** The answer to a read: `run` is absent where the host holds none any more. */
export type RunAnswer = { readonly revision: number; readonly run?: RunDetail | null | undefined };
