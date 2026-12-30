import type { LookTone } from '../../../shell/connections/contracts';
import type { ConfirmSubject } from '@omniviewdev/kit';
import type { ConnectionVerbResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { connectionIdentity, parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { ConnectionsApi } from './api';
import { CANCELLED, createQuestions } from './questions';
import { type Question, type Questions } from '../../../shell/connections/contracts';
import type { Reach } from './reach';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ConnectionBusy, HostConnection } from '../../../shell/connections/types';
import {
  faceOf,
  NOT_LISTED,
  refusalOf,
  unhealthyReason,
  verbFailure,
} from '../../../shell/connections/words';
import { dropConnectionDrafts } from '../../../shell/core/keptDrafts';
import { labelOf } from '../../../shell/connections/labels';

// What a page of a plugin may do to its connections besides opening one (KL4; `ConnectionsHostV1`): start one without opening a page, check one, stop one, remove one, rename one (LH3b), and load them again. Each answers `{ ok: true }` or why not in a
// sentence, and never rejects; each is the host's call, attributed to the plugin whose handle made it (`connectionsHost.ts` gives the plugin).
//
// ONE VERB AT A TIME on a connection: the list marks the connection with what is being done (`busy`, `store.ts`, `hold`) and a verb that finds it marked is refused in a sentence. A connection that is connecting is not held, stopped,
// checked or removed either: the host's own stop waits behind a start that does not end (backend catalog B-56), so it is refused instead of left waiting.
//
// A STOP AND A REMOVAL ASK FIRST, and the host asks (`questions.ts`): the dialog names the connection and, for a stop, how many tabs and sessions of it are open. A verb that would be refused is refused before it asks, and when the person says
// yes the operation runs, holding the connection, inside the dialog.
//
// A RENAME HOLDS NOTHING and asks nothing: it changes nothing a start, a check or a stop depends on, so it runs beside them.

export type ConnectionVerbs = {
  /** Starts the connection and opens nothing; answers when it is connected (a connection that is connected is already). */
  readonly connect: (plugin: string, key: string) => Promise<ConnectionVerbResultV1>;
  /** Asks the plugin whether the connection is healthy, and reads the list again: `{ ok: true }` when it is, else what is wrong with it. */
  readonly check: (plugin: string, key: string) => Promise<ConnectionVerbResultV1>;
  /** Asks the person, and then stops the connection. */
  readonly disconnect: (plugin: string, key: string) => Promise<ConnectionVerbResultV1>;
  /** Asks the person, and then removes the connection from the plugin's list. When the host knows a history of the connection that no other connection has, the question offers to clear it too, unchecked: with it checked the history is cleared first, once however many times the removal is tried, and a clearing that fails leaves the connection and its history as they were. */
  readonly remove: (plugin: string, key: string) => Promise<ConnectionVerbResultV1>;
  /** Gives the connection the name a person typed, or the source's own name back when `name` is empty, and answers once the list was read again; the host's sentence when it refuses. */
  readonly rename: (plugin: string, key: string, name: string) => Promise<ConnectionVerbResultV1>;
  /** Hands the host a colour that a plugin kept for the connection, which it takes where the person chose none. */
  readonly offerTone: (
    plugin: string,
    key: string,
    tone: LookTone,
  ) => Promise<ConnectionVerbResultV1>;
  /** Asks the plugin's backend to load its connections again, and reads the list. Never rejects. */
  readonly refresh: (plugin: string) => Promise<void>;
  /** The window's one question, which the dialog draws (`ConnectionQuestion.tsx`). */
  readonly questions: Questions;
};

export type ConnectionVerbsDeps = {
  /** The window's list, which holds a connection for a verb while it runs (`store.hold`). */
  readonly store: ConnectionsStore;
  /** The host's own calls. */
  readonly api: Pick<
    ConnectionsApi,
    'check' | 'stop' | 'stopInUse' | 'remove' | 'removeInUse' | 'rename' | 'history' | 'looks'
  >;
  /** What a stop would reach, asked when the question is made. */
  readonly reach: (plugin: string, key: string) => Reach | Promise<Reach>;
};

const OK: ConnectionVerbResultV1 = Object.freeze({ ok: true });

/** What a person is told when the host rejected a verb with no line of its own to show: what did not happen. */
const CHECK_FAILED = 'The connection could not be checked.';
const STOP_FAILED = 'The connection did not stop.';
const REMOVE_FAILED = 'The connection was not removed.';
const CLEAR_OPTION = {
  label: 'Also clear its recorded history',
  detail: 'Deletes everything recorded in its history. This cannot be undone.',
} as const;
const OFFER_FAILED = 'The color was not kept.';
const RENAME_FAILED = 'The connection was not renamed.';

/** Who a question is about: the connection by its name, its description and where it stands, in the host's words. */
function subjectOf(entry: HostConnection): ConfirmSubject {
  const { role, word } = faceOf(entry);
  return {
    name: labelOf(entry),
    identity: connectionIdentity(entry),
    kind: 'Connection',
    meta: entry.detail,
    status: { role, label: word },
  };
}

/** The question of a stop: what it reaches, in the host's words, and a verb that fills the button with the error role, as the design's Tier 1 confirmations do (the mock's K58.2). */
function disconnectQuestion(
  entry: HostConnection,
  { tabs, unsaved, sessions, also }: Reach,
): Question {
  const reached = [
    tabs === 0 ? '' : `${String(tabs)} open ${tabs === 1 ? 'tab' : 'tabs'}`,
    sessions === 0 ? '' : `${String(sessions)} ${sessions === 1 ? 'session' : 'sessions'}`,
    ...(also?.split(', ') ?? []),
  ].filter((part) => part !== '');
  return {
    title: 'Disconnect',
    icon: 'unplug',
    tone: 'danger',
    subject: subjectOf(entry),
    of: entry,
    message:
      reached.length === 0
        ? `Stops browsing ${labelOf(entry)}.`
        : `${reached.join(', ').replace(/, (?=[^,]*$)/, ' and ')} of ${labelOf(entry)} will lose the connection.`,
    ...(unsaved === undefined || unsaved === 0 ? {} : { unsaved }),
    confirmLabel: 'Disconnect',
  };
}

/** The question of a removal: the connection leaves the plugin's list, and what it points to is not touched. `clearable` offers to clear the history the connection recorded into too. */
function removeQuestion(entry: HostConnection, clearable: boolean): Question {
  return {
    title: 'Remove connection',
    icon: 'trash',
    tone: 'danger',
    subject: subjectOf(entry),
    of: entry,
    message: 'Nothing it points to is changed.',
    confirmLabel: 'Remove',
    option: clearable ? CLEAR_OPTION : undefined,
  };
}

export function createConnectionVerbs({ store, api, reach }: ConnectionVerbsDeps): ConnectionVerbs {
  const questions = createQuestions();

  /** Runs `work` while the verb holds the connection, or answers why it cannot be held. The hold goes after the list was read again, whichever way `work` ended. */
  const holding = async (
    plugin: string,
    key: string,
    busy: Exclude<ConnectionBusy, 'connecting'>,
    work: () => Promise<ConnectionVerbResultV1>,
  ): Promise<ConnectionVerbResultV1> => {
    const held = store.hold(plugin, key, busy);
    if (!held.ok) {
      return { ok: false, reason: held.reason };
    }

    try {
      return await work();
    } finally {
      await held.release();
    }
  };

  /** The operation of a verb that asked first, once the person said yes: the host's call, and what it said if it threw. */
  const confirmed = async (
    plugin: string,
    key: string,
    busy: 'disconnecting' | 'removing',
    call: () => Promise<unknown>,
    fallback: string,
  ): Promise<ConnectionVerbResultV1> =>
    holding(plugin, key, busy, async () => {
      try {
        await call();
        return OK;
      } catch (error) {
        return parseAppError(error).code === 'DECLINED'
          ? CANCELLED
          : { ok: false, reason: verbFailure(error, fallback) };
      }
    });

  /**
   * What runs on the connection is the host's to ask about, and it then asks for the whole verb: a person is never asked twice. `undefined` where nothing runs, and the host asked and did nothing: the window asks its own question.
   */
  const askedByHost = async (
    plugin: string,
    key: string,
    busy: 'disconnecting' | 'removing',
    inUse: (plugin: string, key: string) => Promise<boolean>,
    fallback: string,
  ): Promise<ConnectionVerbResultV1 | undefined> => {
    let asked = true;
    const result = await confirmed(
      plugin,
      key,
      busy,
      async () => {
        asked = await inUse(plugin, key);
      },
      fallback,
    );
    return asked ? result : undefined;
  };

  /** The connection a verb that asks first is about, or the sentence of why it is not asked at all: it is not listed, or something is being done to it. */
  const askable = (plugin: string, key: string): HostConnection | string => {
    const entry = store
      .getSnapshot()
      .connections.find((candidate) => candidate.plugin === plugin && candidate.key === key);
    return entry === undefined ? NOT_LISTED : (refusalOf(entry) ?? entry);
  };

  return {
    connect: async (plugin, key) => {
      // A connection that moved is connected to only on a person's word: the plugin's Connect asks for it.
      const asked = store.moves()?.ask(
        questions,
        store
          .getSnapshot()
          .connections.find((entry) => entry.plugin === plugin && entry.key === key),
      );
      if (asked !== undefined) {
        return asked;
      }

      const outcome = await store.connect(plugin, key);
      return outcome.status === 'connected'
        ? OK
        : outcome.cancelled === true
          ? CANCELLED
          : { ok: false, reason: outcome.reason };
    },
    check: async (plugin, key) =>
      holding(plugin, key, 'checking', async () => {
        try {
          const reason = unhealthyReason(await api.check(plugin, key));
          return reason === undefined ? OK : { ok: false, reason };
        } catch (error) {
          return { ok: false, reason: verbFailure(error, CHECK_FAILED) };
        }
      }),
    disconnect: async (plugin, key) => {
      const entry = askable(plugin, key);
      if (typeof entry === 'string') {
        return { ok: false, reason: entry };
      }

      const answered =
        api.stopInUse === undefined
          ? undefined
          : await askedByHost(plugin, key, 'disconnecting', api.stopInUse, STOP_FAILED);
      if (answered !== undefined) {
        return answered;
      }

      const reached = reach(plugin, key);
      // Only an answer that has to be waited for is: a window alone asks in the same turn.
      return questions.ask(
        disconnectQuestion(entry, reached instanceof Promise ? await reached : reached),
        async () =>
          confirmed(plugin, key, 'disconnecting', async () => api.stop(plugin, key), STOP_FAILED),
      );
    },
    remove: async (plugin, key) => {
      const entry = askable(plugin, key);
      if (typeof entry === 'string') {
        return { ok: false, reason: entry };
      }

      const answered =
        api.removeInUse === undefined
          ? undefined
          : await askedByHost(plugin, key, 'removing', api.removeInUse, REMOVE_FAILED);
      if (answered !== undefined) {
        if (answered.ok) {
          dropConnectionDrafts(plugin, key);
        }

        return answered;
      }

      /** The question of the removal, asked once it is known whether the history is offered. */
      const ask = async (clearable: boolean): Promise<ConnectionVerbResultV1> => {
        // The host takes a choice to clear once: when the removal fails after it did, the dialog stays open, and the next yes goes straight to the removal (the clearing may be done by then, and a history that is gone has nothing to choose about).
        let cleared = false;
        return questions.ask(removeQuestion(entry, clearable), async (clear) =>
          confirmed(
            plugin,
            key,
            'removing',
            async () => {
              // The history first: a clearing the host refuses leaves the connection in the list, and the dialog says why. The host does not delete before it has written the choice, so nothing is half done.
              if (clearable && clear && !cleared) {
                await api.history?.clear(plugin, key);
                cleared = true;
              }

              await api.remove(plugin, key);
              dropConnectionDrafts(plugin, key);
            },
            REMOVE_FAILED,
          ),
        );
      };

      // A window with no history to offer asks at once, as it always did. Otherwise whether the history is offered is asked of the host before the person is: a host that cannot say asks the question without it, and never holds a removal back.
      if (api.history === undefined) {
        return ask(false);
      }

      const offered = await api.history.offer(plugin, key).then(
        (yes) => yes,
        () => false,
      );
      return ask(offered);
    },
    rename: async (plugin, key, name) => {
      try {
        await api.rename(plugin, key, name);
      } catch (error) {
        return { ok: false, reason: verbFailure(error, RENAME_FAILED) };
      }

      await store.changed();
      return OK;
    },
    offerTone: async (plugin, key, tone) => {
      if (api.looks === undefined) {
        return { ok: false, reason: OFFER_FAILED };
      }

      try {
        await api.looks.offerTone(plugin, key, tone);
        return OK;
      } catch (error) {
        return { ok: false, reason: verbFailure(error, OFFER_FAILED) };
      }
    },
    refresh: async (plugin) => store.reload(plugin),
    questions,
  };
}
