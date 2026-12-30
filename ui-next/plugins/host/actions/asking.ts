import type { ActionQuestion } from '../../../../packages/omniviewdev-runtime/src/action/host';
import type {
  ActionRequest,
  PluginActionRequest,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { watchHostActionReadiness } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { changedPage, shown, type ActionDialog, type Asked } from './run';
import type { ActionItemV1 } from './types';

// The part of the runner that stands while the host's question is with the person. It is asked for where actions are offered, with the dialog that draws it (`preloadDialogPart`).

/** What is said of a question whose connection went away, or was made again, under it. */
const lost = 'Connection lost. Nothing was sent.';

/** How long the host holds a question: a yes given before it waits no longer for it. */
const QUESTION_LIFE_MS = 120_000;

/** What a run hands its question: the runner's own state, for as long as the question is open. */
export type QuestionSeat = {
  readonly id: number;
  readonly signal: AbortSignal;
  readonly show: (next: ActionDialog | null) => void;
  readonly shown: () => ActionDialog | null;
  /** Gives what is to be heard at each change under the question; nothing once it is answered. */
  readonly hold: (recheck: (() => void) | undefined) => void;
  /** Whether the connection the run was sent on still stands as it did. */
  readonly ready: () => boolean;
  /** Says that the connection changed. */
  readonly lose: () => void;
  /** Takes the run back from the host, where the person left before it asked or it did not ask in time. */
  readonly withdraw: (why: 'left' | 'unanswered') => void;
};

/** What the dialog shows of a question, beside what it is about. */
type Drawn = Pick<
  Extract<ActionDialog, { readonly kind: 'question' }>,
  'question' | 'reading' | 'pressed' | 'notice' | 'mount'
>;

/** A question that the dialog of a run can be asked, more than once. */
export type Standing = {
  /** Draws the dialog before the host has asked: what the window holds says what it is on. */
  readonly open: () => void;
  /** Puts the host's question to the person and answers their word. */
  readonly ask: (question: ActionQuestion) => Promise<boolean>;
  /** Takes a dialog that was never answered off the window: its run is over. */
  readonly close: () => void;
};

/** The verb of a delete, before the host says it. */
const READING: ActionQuestion = { id: '', title: '', label: 'Delete', destructive: true };

/** While a question cannot be approved it stands with the reason said, and only leaves as a no. */
export function standQuestion(
  seat: QuestionSeat,
  { about, stands, why, follows }: Asked,
): Standing {
  const { id, signal, show } = seat;
  let drawn: Drawn | undefined;
  let heard: (yes: boolean, typed: string | undefined) => void = () => undefined;
  let unfollow: (() => void) | undefined;
  /** The yes given before the host asked, with what was typed for it; `no` once the person left instead. */
  let early: { readonly typed: string | undefined } | 'no' | undefined;
  let asked = false;
  /** Ends the wait of an early yes for a host that does not answer, as one does that still shows a connection to a cluster that stopped. */
  let deadline: ReturnType<typeof setTimeout> | undefined;
  /** Whether the person left before the question came. */
  const closed = () => early === 'no';
  const reason = () => why?.() ?? (seat.ready() ? (stands() ? undefined : changedPage) : lost);
  const draw = (next: Drawn) => {
    drawn = next;
    show({ ...next, id, about, kind: 'question', blocked: reason(), answer, dismiss });
  };

  const recheck = () => {
    const dialog = seat.shown();
    if (drawn === undefined || dialog?.kind !== 'question' || dialog.blocked === reason()) {
      return;
    }

    // A yes given early is forgotten with the first thing that stands against it: nothing runs later by itself.
    if (early !== 'no') {
      early = undefined;
    }

    draw({ ...drawn, pressed: false });
  };

  const leave = () => {
    if (drawn === undefined) {
      return;
    }

    drawn = undefined;
    clearTimeout(deadline);
    seat.hold(undefined);
    unfollow?.();
    signal.removeEventListener('abort', dismiss);
    show(null);
  };

  const answer = (yes: boolean, typed?: string) => {
    if (yes && reason() !== undefined) {
      recheck();
    } else {
      heard(yes, typed);
    }
  };

  const dismiss = () => {
    answer(false);
  };

  const stand = () => {
    if (drawn === undefined) {
      seat.hold(recheck);
      signal.addEventListener('abort', dismiss, { once: true });
      unfollow = follows && watchHostActionReadiness(follows.pluginID, follows.route, seat.lose);
    }
  };

  const put = async (next: Drawn) =>
    new Promise<boolean>((resolve) => {
      stand();
      heard = (yes) => {
        leave();
        resolve(yes);
      };

      draw(next);
    });

  return {
    open: () => {
      if (signal.aborted || asked) {
        return;
      }

      stand();
      heard = (yes, typed) => {
        if (yes && drawn !== undefined) {
          early = { typed };
          deadline = setTimeout(() => {
            seat.withdraw('unanswered');
          }, QUESTION_LIFE_MS);
          draw({ ...drawn, pressed: true });
        } else {
          early = 'no';
          leave();
          seat.withdraw('left');
        }
      };

      draw({ question: READING, mount: 'early', reading: true, pressed: false });
    },
    ask: async (question) => {
      const first = !asked;
      asked = true;
      clearTimeout(deadline);
      if (signal.aborted || early === 'no') {
        return false;
      }

      // One question at a time: where the host asks in its own window, this one draws none and sends at once.
      if (question.apart) {
        leave();
        return true;
      }

      if (!first || (drawn === undefined && early === undefined)) {
        return put({ question });
      }

      // The yes given early stands for what was shown. What depends on it is a courtesy to who waits for it; another word to type, or a warning the host marks, asks again.
      const given = early;
      if (
        given !== undefined &&
        !question.warning &&
        (!question.typedName || question.typedName === given.typed)
      ) {
        // As any unsent write, it waits for a window out of sight to show. What happens meanwhile takes the yes back.
        await shown(signal).catch(() => undefined);
        if (signal.aborted || closed()) {
          return false;
        }

        if (early !== undefined && reason() === undefined) {
          leave();
          return true;
        }
      }

      early = undefined;
      return put({
        question,
        mount: 'early',
        pressed: false,
        notice: given === undefined ? undefined : 'This was not known when you pressed Delete.',
      });
    },
    close: leave,
  };
}

/** A page's request as its question says what it is on. */
export function itemOfRequest(
  pluginID: string,
  request: ActionRequest | PluginActionRequest,
  question: ActionQuestion,
): ActionItemV1 {
  const { route, action, expectedDescriptor, reference, typeTarget } = request;
  return {
    ref: {
      action,
      target: { pluginID, route, ...(reference === undefined ? { typeTarget } : { reference }) },
    },
    descriptor: expectedDescriptor ?? {
      id: action,
      label: question.label,
      description: '',
      icon: '',
      scope: 'instance',
      streaming: false,
      effect: question.destructive === true ? 'destructive' : 'write',
    },
  };
}
