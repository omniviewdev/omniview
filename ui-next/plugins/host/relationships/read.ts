import type { GraphHistoryNeighbourhood } from '@omniviewdev/runtime/models';
import type { GraphHistorySignal } from '@omniviewdev/runtime/api';
import { ErrorTypes, isCancelledError, parseAppError, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { cancellable, createLane, type Cancellable } from '../../../graph/core/lane';
import { sameNeighbourhood } from '../../../graph/core/refresh';
import { line } from '../../../shell/core/notices/text';
import { relationshipsOf, type KindNames, type Relationships } from './model';
import type { RelationshipsPort } from './port';

// How the Relationships section reads: framework-free, one per object it is shown for, and everything it decides. React reads it with `useSyncExternalStore` (`getSnapshot`, `subscribe`) and draws what it holds.
//
// WHAT IT READS. One read of the neighbourhood of the object, one step each way, and the names of the kinds its plugin gives (so that the rows say "Gadget" and not a token). The hub answers the first from the history of the connection when it records
// one and from the connection as it is now when it does not, in the same model: which one is in the edges (`origin`). Nothing else is read, and nothing is read for the object's own page: a page that is hidden holds no read, and one that is shown again reads once.
//
// WHEN IT READS. On `start` (the section is drawn), when the page's Refresh is asked (`refresh`), and when the host says that the history of the connection changed or that what it records of the connection did (the window's follower: `data` and `recording`),
// and on no other cause. No timer reads. One read is in flight at a time: signals that come while it runs are one more read after it, however many they are, and never a pile. A person's Refresh and a Retry end the read in flight and begin another.
//
// WHAT IT SAYS OF A FAILURE. The host's sentence, and whether asking again can change the answer: a refusal of the request itself, or of the caller's reach, is the same each time, so it offers no Retry and no signal reads it again.

/** The step the section reads each way around the object. */
const STEPS = 1;

/** What the section is about: one object of one connection of a plugin. */
export type RelationshipsRequest = {
  readonly plugin: string;
  readonly connection: string;
  readonly reference: ResourceReference;
};

/** What the host said of a read that failed: its sentence, and whether asking again can change the answer. */
export type Problem = { readonly detail: string; readonly retry: boolean };

export type RelationshipsState =
  /** The first read has not answered: nothing is drawn. */
  | { readonly kind: 'loading' }
  /** The read failed. `busy`: the person asked again and the new read has not answered. */
  | { readonly kind: 'failed'; readonly problem: Problem; readonly busy: boolean }
  | { readonly kind: 'ready'; readonly relationships: Relationships };

export type RelationshipsRead = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => RelationshipsState;
  /** Follows the history of the object's connection and reads. Answers the function that stops it, which ends the read in flight: what a page that is hidden does. It may begin again. */
  readonly start: () => () => void;
  /** The person's Refresh or Retry: ends the read in flight and makes another. Nothing while the read is not started. */
  readonly refresh: () => void;
};

type Read = { readonly answer: GraphHistoryNeighbourhood; readonly names: KindNames };

const LOADING: RelationshipsState = { kind: 'loading' };

/** What stands in for the names of the kinds when the catalog cannot be read: the types name themselves. */
const NO_NAMES: KindNames = new Map();

/** The classes of refusal that asking again does not change: the request is refused as it is made, or the caller may not read what it names. */
const FINAL: ReadonlySet<string> = new Set([ErrorTypes.VALIDATION, ErrorTypes.RESOURCE_FORBIDDEN, ErrorTypes.RESOURCE_UNAUTHORIZED, ErrorTypes.NOT_IMPLEMENTED]);

/** What a failed read says: the host's sentence, cleaned to one line, and whether a Retry can help. */
export function problemOf(error: unknown): Problem {
  const { type, detail } = parseAppError(error);
  return { detail: line(detail, 300), retry: !FINAL.has(type) };
}

/** One read: the neighbourhood and the names of the kinds, which stand for themselves when the catalog cannot be read. Ending it ends both. */
function readOf(port: RelationshipsPort, { plugin, connection, reference }: RelationshipsRequest): Cancellable<Read> {
  const around = port.neighbourhood({ target: { pluginID: plugin, route: { connection }, reference }, up: STEPS, down: STEPS });
  const kinds = port.kinds(plugin, connection);
  const both = Promise.all([around, Promise.resolve(kinds).catch((): KindNames => NO_NAMES)]).then(([answer, names]): Read => ({ answer, names }));
  return cancellable(both, () => {
    around.cancel();
    kinds.cancel();
  });
}

export function createRelationshipsRead(port: RelationshipsPort, request: RelationshipsRequest): RelationshipsRead {
  const listeners = new Set<() => void>();
  const lane = createLane<undefined, Read>(() => readOf(port, request));
  let state: RelationshipsState = LOADING;
  /** What the state that is ready draws, to tell an answer that says what the last said. */
  let held: Read | undefined;
  /** A signal came while a read was in flight. */
  let owed = false;
  let running = false;

  const say = (next: RelationshipsState): void => {
    state = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const read = (): void => {
    lane.start('read', undefined, (outcome) => {
      if (outcome.ok) {
        const { answer, names } = outcome.answer;
        // A read that says what the last said changes nothing that is drawn.
        const unchanged = state.kind === 'ready' && held?.names === names && sameNeighbourhood(held.answer, answer);
        if (!unchanged) {
          held = outcome.answer;
          say({ kind: 'ready', relationships: relationshipsOf(answer, names) });
        }
      } else if (!isCancelledError(outcome.error)) {
        say({ kind: 'failed', problem: problemOf(outcome.error), busy: false });
      }

      if (owed) {
        owed = false;
        read();
      }
    });
  };

  const changed = ({ data, recording }: GraphHistorySignal): void => {
    // What the history holds changed, or what the host records of the connection did (recording began, so the answer is the history's and not the connection's; it stopped, so it is the other way round).
    if ((!data && !recording) || (state.kind === 'failed' && !state.problem.retry)) {
      return;
    }

    if (lane.busy()) {
      owed = true;
    } else {
      read();
    }
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => state,
    start: () => {
      running = true;
      // Following begins before the first read, so that a change that comes after the read began is told and read again, and one that came before is in the read.
      const stopFollowing = port.changes.onChange({ pluginID: request.plugin, connectionID: request.connection }, changed, { data: true });
      read();
      return () => {
        running = false;
        stopFollowing();
        lane.stop();
        owed = false;
      };
    },
    refresh: () => {
      if (!running) {
        return;
      }

      owed = false;
      if (state.kind === 'failed') {
        say({ ...state, busy: true });
      }

      read();
    },
  };
}
