import type { ActionQuestion } from '../../../../packages/omniviewdev-runtime/src/action/host';
import type { ActionRequest, PluginActionRequest } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { watchHostActionReadiness } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { changedPage, remade, type ActionDialog, type Asked } from './run';
import type { ActionItemV1 } from './types';

// The part of the runner that stands while the host's question is with the person. It is asked for where actions are offered, with the dialog that draws it (`preloadDialogPart`).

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
};

/** Puts `question` to the person and answers their word. While it cannot be approved it stands with the reason said, and only leaves as a no. */
export async function putQuestion(seat: QuestionSeat, { about, stands, why, follows }: Asked, question: ActionQuestion): Promise<boolean> {
  const { id, signal, show } = seat;
  if (signal.aborted) {
    return false;
  }

  return new Promise<boolean>(resolve => {
    const reason = () => why?.() ?? (seat.ready() ? (stands() ? undefined : changedPage) : remade);
    const unfollow = follows && watchHostActionReadiness(follows.pluginID, follows.route, seat.lose);
    const recheck = () => {
      const blocked = reason();
      const dialog = seat.shown();
      if (dialog?.kind === 'question' && dialog.blocked !== blocked) {
        show({ ...dialog, blocked });
      }
    };

    const answer = (yes: boolean) => {
      if (yes && reason() !== undefined) {
        recheck();
        return;
      }

      seat.hold(undefined);
      unfollow?.();
      signal.removeEventListener('abort', refuse);
      show(null);
      resolve(yes);
    };

    const refuse = () => {
      answer(false);
    };

    seat.hold(recheck);
    signal.addEventListener('abort', refuse, { once: true });
    show({ id, about, kind: 'question', question, blocked: reason(), answer, dismiss: refuse });
  });
}

/** A page's request as its question says what it is on. */
export function itemOfRequest(pluginID: string, request: ActionRequest | PluginActionRequest, question: ActionQuestion): ActionItemV1 {
  const { route, action, expectedDescriptor, reference, typeTarget } = request;
  return {
    ref: { action, target: { pluginID, route, ...(reference === undefined ? { typeTarget } : { reference }) } },
    descriptor: expectedDescriptor ?? { id: action, label: question.label, description: '', icon: '', scope: 'instance', streaming: false, effect: question.destructive === true ? 'destructive' : 'write' },
  };
}
