import type { GraphHistoryNeighbourhood } from '@omniviewdev/runtime/models';
import { sameNeighbourhood, type GraphHistoryFollowed, type GraphHistoryFollowing, type GraphHistorySignal } from '@omniviewdev/runtime/api';
import { ErrorTypes, isCancelledError, parseAppError, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { cancellable, createLane, type Cancellable } from '../../../graph/core/lane';
import { linkedConnectionsOf } from '../../../graph/core/linked';
import { line } from '../../../shell/core/notices/text';
import { relationshipsOf, type KindNames, type Relationships } from './model';
import type { RelationshipsPort } from './port';

// How the Relationships section reads: framework-free, one per object it is shown for, and everything it decides. React reads it with `useSyncExternalStore` (`getSnapshot`, `subscribe`) and draws what it holds.
//
// WHAT IT READS. One read of the neighbourhood of the object, one step each way, and the names of the kinds its plugin gives (so that the rows say "Gadget" and not a token). The hub answers the first from the history of the connection when it records
// one and from the connection as it is now when it does not, in the same model: which one is in the edges (`origin`). Nothing else is read, and nothing is read for the object's own page: a page that is hidden holds no read, and one that is shown again reads once.
// The hub holds the read to the incarnation the object names. If that object is not found, hide its section until the page supplies a new identity.
//
// WHAT IT FOLLOWS. The connection of the object, and the connections that the links of what it has read reach (`linkedConnectionsOf`): a link opens or closes when keys change at either end of it, and the host tells the window only of the connections that its follower names.
// A link to a connection that no link of the answer reaches yet is found by the next read, whatever caused it.
//
// WHEN IT READS. On `start` (the section is drawn), when the page's Refresh is asked (`refresh`), and when the host says that the history of the connection changed or that what it records of the connection did (the window's follower: `data` and
// `recording`), and on no other cause. No timer reads. One read is in flight at a time: signals that come while it runs are one more read after it, however many they are, and never a pile. A person's Refresh and a Retry end the read in flight and begin
// another. A window that is hidden reads nothing, whatever was due (a first read, a signal, a Refresh, the read that signals were waiting for): what was due is one read when the window is shown.
//
// WHAT IT SAYS OF A FAILURE. The host's sentence, and whether asking again can change the answer: a refusal of the request itself, or of the caller's reach, is the same each time, so it offers no Retry, no signal reads it again, and the signals that
// were waiting for the read that was refused are dropped with it. A read that ended with no answer (it was cancelled) is no longer waited for: the Retry that asked for it is no longer busy.
//
// THE NAMES OF THE KINDS. Asked of the plugin once for as long as the section is drawn, and again when the person asks (a Refresh or a Retry) and when what the host records of the connection changed (it connected, stopped, or began to record a kind: its
// catalog may be another one). A plugin that loads again is another page, so another section, so another ask: no name outlives the load of the plugin that gave it. One that failed is asked again by the next read.

/** The step the section reads each way around the object. */
const STEPS = 1;

/** What the section is about: one object of one connection of a plugin. */
export type RelationshipsRequest = {
  readonly plugin: string;
  readonly connection: string;
  readonly reference: ResourceReference;
};

/** What the host said of a read that failed: its sentence, and whether asking again can change the answer. */
export type Problem = { readonly type: string; readonly detail: string; readonly retry: boolean };

export type RelationshipsState =
  /** The first read has not answered: nothing is drawn. */
  | { readonly kind: 'loading' }
  /** The object named by the page is no longer at this address. */
  | { readonly kind: 'missing' }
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
  return { type, detail: line(detail, 300), retry: !FINAL.has(type) };
}

/** One read: the neighbourhood of the object, joined with the names of the kinds. Ending it ends the neighbourhood's call and leaves the names to whoever asked for them. */
function readOf(port: RelationshipsPort, { plugin, connection, reference }: RelationshipsRequest, names: Promise<KindNames>): Cancellable<Read> {
  const around = port.neighbourhood({ target: { pluginID: plugin, route: { connection }, reference }, up: STEPS, down: STEPS });
  return cancellable(Promise.all([around, names]).then(([answer, kinds]): Read => ({ answer, names: kinds })), () => {
    around.cancel();
  });
}

export function createRelationshipsRead(port: RelationshipsPort, request: RelationshipsRequest): RelationshipsRead {
  const listeners = new Set<() => void>();
  /** The names of the kinds, as far as they are asked, and the ask that is under way. */
  let named: Promise<KindNames> | undefined;
  let asking: Cancellable<KindNames> | undefined;
  /** The names may be other ones now: the person asked again, or what the host records of the connection changed. */
  let stale = false;
  const namesOf = async (): Promise<KindNames> => {
    if (named === undefined || stale) {
      stale = false;
      asking?.cancel();
      const call = port.kinds(request.plugin, request.connection);
      asking = call;
      // The types name themselves when the catalog cannot be read, and the next read asks again.
      const mine: Promise<KindNames> = Promise.resolve(call).catch((): KindNames => {
        if (named === mine) {
          named = undefined;
        }

        return NO_NAMES;
      });
      named = mine;
    }

    return named;
  };

  const lane = createLane<undefined, Read>(() => readOf(port, request, namesOf()));
  const centre: GraphHistoryFollowed = { pluginID: request.plugin, connectionID: request.connection };
  /** What follows the history of the object's connection while the section is started, and the other connections that the links of what it has read reach, which it follows too. */
  let following: GraphHistoryFollowing | undefined;
  let linked: readonly GraphHistoryFollowed[] = [];
  let state: RelationshipsState = LOADING;
  /** What the state that is ready draws, to tell an answer that says what the last said. */
  let held: Read | undefined;
  /** A signal came while a read was in flight. */
  let owed = false;
  /** A read was due while the window was hidden. */
  let missed = false;
  let running = false;

  const say = (next: RelationshipsState): void => {
    state = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** The last read was refused for good: nothing but the person reads it again. */
  const refused = (): boolean => state.kind === 'missing' || (state.kind === 'failed' && !state.problem.retry);

  const read = (): void => {
    if (document.hidden) {
      missed = true;
      return;
    }

    missed = false;
    lane.start('read', undefined, (outcome) => {
      if (outcome.ok) {
        const { answer, names } = outcome.answer;
        // A read that says what the last said changes nothing that is drawn.
        const unchanged = state.kind === 'ready' && held?.names === names && sameNeighbourhood(held.answer, answer);
        if (!unchanged) {
          held = outcome.answer;
          say({ kind: 'ready', relationships: relationshipsOf(answer, names) });
        }

        linked = linkedConnectionsOf(answer, centre);
        following?.links(linked);
      } else if (!isCancelledError(outcome.error)) {
        const problem = problemOf(outcome.error);
        if (problem.type === ErrorTypes.RESOURCE_NOT_FOUND && (request.reference.incarnation ?? '') !== '') {
          held = undefined;
          linked = [];
          say({ kind: 'missing' });
          following?.links(linked);
        } else {
          say({ kind: 'failed', problem, busy: false });
        }
      } else if (state.kind === 'failed' && state.busy) {
        // The call the person asked for ended with no answer: they are not waiting for it any more.
        say({ ...state, busy: false });
      }

      if (owed) {
        owed = false;
        if (!refused()) {
          read();
        }
      }
    });
  };

  const changed = ({ data, recording }: GraphHistorySignal): void => {
    // What the history holds changed, or what the host records of the connection did (recording began, so the answer is the history's and not the connection's; it stopped, so it is the other way round, and its catalog may be another).
    if ((!data && !recording) || refused()) {
      return;
    }

    stale ||= recording;
    if (lane.busy()) {
      owed = true;
    } else {
      read();
    }
  };

  const shown = (): void => {
    if (missed && !document.hidden) {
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
      following = port.changes.onChange(centre, changed, { data: true, links: linked });
      const stopFollowing = following;
      document.addEventListener('visibilitychange', shown);
      read();
      return () => {
        running = false;
        following = undefined;
        stopFollowing();
        document.removeEventListener('visibilitychange', shown);
        lane.stop();
        // A section that is not drawn holds no call, the catalog's included, and asks again when it is drawn.
        asking?.cancel();
        asking = undefined;
        named = undefined;
        owed = false;
        missed = false;
      };
    },
    refresh: () => {
      if (!running) {
        return;
      }

      owed = false;
      stale = true;
      if (state.kind === 'failed') {
        say({ ...state, busy: true });
      }

      read();
    },
  };
}
