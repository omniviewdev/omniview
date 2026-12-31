import { runAction } from '../action/service';
import { parseAppError } from '../errors/parseAppError';
import type {
  AccessRoute,
  ResourceReference,
  TypeActionTarget,
  Value,
} from '../resource/v2/domain';
import { observeResourceCall } from '../resource/v2/observeCall';
import { encodeRequestJSON } from '../resource/v2/requestJSON';
import { rejection } from './callAction';

/** What a page's `createObject` asks for. */
export type CreateOptions = {
  readonly route: AccessRoute;
  /** The type to create, and the scope that the object is made in. */
  readonly target: TypeActionTarget;
  /** The name of the object, for a type whose objects a person names. */
  readonly name?: string | undefined;
  readonly object: Value;
  /** `newPress()`, made once for one press of the person. The same press with the same content is the same run: it is asked about once and sent once, also after a restart. */
  readonly press: string;
  /** The `id` of an earlier run that can have made the object already. The question names it. */
  readonly after?: string | undefined;
  /** Takes back the question. Never a write that was sent: the call then answers with the run. */
  readonly signal?: AbortSignal | undefined;
};

/** What the host knows of one create, as it stands now. */
export type RunView = {
  readonly id: string;
  /** Whether it can still change. */
  readonly open: boolean;
  /** How it ended. */
  readonly outcome?: 'succeeded' | 'failed' | 'unknown' | 'refused';
  /** How much of it was done. `unknown` is never "nothing". */
  readonly effect: 'none' | 'some' | 'all' | 'unknown';
  /** The name of the object, or the ID that it got. Missing where neither is known. */
  readonly name?: string;
  /** Made by the host. A page shows it and makes none. */
  readonly words: string;
  /** A sentence of the plugin's backend. It is shown on a line of its own, under the plugin's name (`RunLine` does). */
  readonly said?: string;
  /** What the plugin warned of. Shown under its name. */
  readonly warnings?: readonly string[];
  /** The object that was made: only while the connection is up and reaches the account that it was made in. */
  readonly reference?: ResourceReference;
  /** What a person can do about it now. */
  readonly can: ReadonlyArray<
    'open' | 'signIn' | 'connect' | 'check' | 'look' | 'stopChecking' | 'createAgain' | 'dismiss'
  >;
};

/**
 * What came of a `createObject`. A page reads `status` first.
 *
 * - `run`: it was sent, now or by an earlier call of the same press. It does **not** mean that it worked: `run` says how it stands, and `useRun(run.id)` how it goes on. Open the object only when `run.can` has `open`.
 * - `refused`: the host or the plugin's backend did not take it. `message` says why, and `fields` which input is wrong. Where the plugin stops while the question stands, it is this too. With the code `PRESS_USED` the press was used for other content, `run` is the first run where it can be read, and that run can have made its object. Make a new press for the next try: a refusal after the send, and one of a used press, is the answer of that press from then on.
 * - `denied`: the person said no, or was not asked (`code`; `PAUSED` with the seconds that are left), or the page is not the one on screen. Nothing was sent.
 * - `cancelled`: the signal took back the question before the person's yes. Nothing was sent.
 */
export type CreateOutcome =
  | { readonly status: 'run'; readonly run: RunView }
  | {
      readonly status: 'refused';
      readonly message: string;
      readonly fields?: Readonly<Record<string, string>>;
      readonly code?: string;
      readonly run?: RunView;
    }
  | {
      readonly status: 'denied';
      readonly code?: 'PAUSED' | 'FORBIDDEN' | 'UNAUTHORIZED';
      readonly retryAfterSeconds?: number;
    }
  | { readonly status: 'cancelled' };

/**
 * A new word for one press of the person. Make it when the form opens, keep it while the form stands, so that a call that was lost can be asked again, and make another after `refused`.
 * A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
 */
export function newPress(): string {
  return crypto.randomUUID();
}

/**
 * Asks the host to create one object of the page's own plugin. The host asks the person, always and in its own window, saves the run, sends the write once and follows it, also after a restart of Omniview.
 *
 * It answers at the first answer of the backend, or 5 s after the send with the run still open; `useRun` shows the rest, `useRuns` finds the runs again after a restart, and `RunLine` draws one. **It rejects when the call was lost:** nothing is known
 * then, not even that nothing was sent. Call it again with the same `press` and the same content: a run that exists is answered, asks nobody and sends nothing twice. Never make a new press after a rejection.
 *
 * Only the page on screen may call it, for its own plugin, in the connection that it is shown in; any other reads `denied`. The page never skips the question, never says who the person is and never names an outcome.
 *
 * The host's loader replaces the function in the entry it serves to a page, since only the loader knows whose page it is. Anywhere else it rejects. A MINOR addition, on the terms of rule 4.
 */
export async function createObject(options: CreateOptions): Promise<CreateOutcome> {
  void options;
  throw new Error('createObject runs in a page of a plugin.');
}

/** As the host says it (`createPluginEnded` in Go). The window hears that a plugin stopped before the host has ended the plugin's questions, so the host can only answer that the question was taken back. */
const pluginStopped = (): CreateOutcome => ({
  status: 'refused',
  code: 'UNAVAILABLE',
  message: 'The plugin stopped. Nothing was sent.',
});

/** `createObject` for one load of a plugin's pages, as the window's loader makes it. `load` ends with that load, when the plugin stops. `onScreen` says whether the page that asks is the one on screen, in the connection of the call. Not exported from `ui/v2`. */
export function pageCreates(
  pluginID: string,
  load: AbortSignal,
): (options: CreateOptions, onScreen: () => boolean) => Promise<CreateOutcome> {
  // The presses whose run the host may hold: a call of it is out, or one was answered with a run or as used, or got no answer (`kept`). Such a press is always asked about again: "denied" or "cancelled" by this side would say that nothing was sent, and nobody here knows that.
  const presses = new Map<string, { out: number; kept: boolean }>();
  // By connection and type: the first run of a press that was used for other content. The next question there warns of it, until a create is sent.
  const earlier = new Map<string, string>();

  /** Why nobody is asked about a press that this load does not know, or nothing where the person is. */
  const unasked = (
    signal: AbortSignal | undefined,
    onScreen: () => boolean,
  ): CreateOutcome | undefined => {
    if (signal?.aborted === true) return { status: 'cancelled' };
    if (load.aborted) return pluginStopped();
    return onScreen() ? undefined : { status: 'denied' };
  };

  return async ({ route, target, name, object, press, after, signal }, onScreen) => {
    // Read once: what is remembered for a place is what was sent for it.
    const { connection } = route;
    const { type } = target;
    const place = JSON.stringify([connection, type]);
    const used = (outcome: CreateOutcome): boolean => {
      if (outcome.status !== 'refused' || outcome.code !== 'PRESS_USED') return false;
      if (outcome.run) earlier.set(place, outcome.run.id);
      return true;
    };

    const own = presses.has(press) ? undefined : unasked(signal, onScreen);
    if (own !== undefined) {
      // An earlier load of the page, or an earlier start of Omniview, can have sent it. The host looks it up, and neither asks nor sends.
      try {
        const { create: found } = await runAction(
          pluginID,
          'create',
          encodeRequestJSON({ press, route: { connection }, target, name, object, known: true }, [
            pluginID,
            'create',
          ]),
        );
        if (found.status === 'unknown-press') return own;
        used(found);
        return found;
      } catch (cause) {
        throw rejection(parseAppError(cause));
      }
    }

    const warned = after ?? earlier.get(place);
    // Names this one call, so that taking it back cannot take back a later call of the same press.
    const call = crypto.randomUUID();
    try {
      const encoded = encodeRequestJSON(
        { press, call, route: { connection }, target, name, object, after: warned },
        [pluginID, 'create'],
      );
      /** What took the question back first. A page that goes with its plugin ends its own signal too, afterwards. */
      let by: AbortSignal | undefined;
      const takeBack = (ended: AbortSignal) => {
        if (by !== undefined) return;
        by = ended;
        // It is called after the create, but nothing tells when the host has a call, and a large create travels in pieces: the host takes the two in either order.
        // Where this is lost the question stands, and the person or the first call answers it.
        runAction(
          pluginID,
          'create-withdraw',
          encodeRequestJSON({ press, call }, [pluginID, 'create-withdraw']),
        ).catch(() => undefined);
      };

      const settled = new AbortController();
      const known = presses.get(press) ?? { out: 0, kept: false };
      presses.set(press, known);
      known.out++;
      let outcome: CreateOutcome;
      try {
        // The call itself is never cancelled: its answer would be lost, and with it the run.
        const running = observeResourceCall(
          'action',
          pluginID,
          runAction(pluginID, 'create', encoded),
          type,
        );
        for (const ends of [signal, load]) {
          if (ends?.aborted === true) takeBack(ends);
          else
            ends?.addEventListener('abort', () => takeBack(ends), {
              once: true,
              signal: settled.signal,
            });
        }

        const { create: answered } = await running;
        if (answered.status === 'unknown-press') throw new Error('Not an answer to a create.');
        outcome = answered;
        if (outcome.status === 'run' || used(outcome)) known.kept = true;
      } catch (cause) {
        known.kept = true;
        throw cause;
      } finally {
        settled.abort();
        known.out--;
        if (known.out === 0 && !known.kept) presses.delete(press);
      }

      if (outcome.status === 'run' && warned === earlier.get(place)) earlier.delete(place);

      return outcome.status === 'cancelled' && by === load ? pluginStopped() : outcome;
    } catch (cause) {
      // The host's public problem and nothing else: not the object, not the text of a transport failure.
      throw rejection(parseAppError(cause));
    }
  };
}
