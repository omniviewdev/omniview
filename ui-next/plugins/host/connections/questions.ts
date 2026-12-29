import type { ConnectionVerbResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { addListener } from '../../../listen';
import type { Questions, OpenQuestion } from '../../../shell/connections/contracts';

/** What a person who answered no is told, to a plugin that shows what it is told: nothing ran, and `cancelled` says so. */
export const CANCELLED: ConnectionVerbResultV1 = Object.freeze({ ok: false, reason: 'Cancelled.', cancelled: true });

const OCCUPIED = 'Another question is waiting for an answer.';

/** The question that is open, with what the window keeps of it. */
type Open = {
  readonly shown: OpenQuestion;
  readonly run: (checked: boolean) => Promise<ConnectionVerbResultV1>;
  readonly settle: (result: ConnectionVerbResultV1) => void;
  /** How the last try came to an end when it failed: what a person who leaves after it answers with. */
  readonly failure: ConnectionVerbResultV1 | undefined;
};

export function createQuestions(): Questions {
  const listeners = new Set<() => void>();
  let count = 0;
  let open: Open | null = null;

  const show = (next: Open | null): void => {
    open = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const ask: Questions['ask'] = async (question, run) => {
    if (open !== null) {
      return { ok: false, reason: OCCUPIED };
    }

    // The app's TypeScript library (ES2023) has no `Promise.withResolvers`: the promise is made with the executor.
    return new Promise<ConnectionVerbResultV1>((settle) => {
      count += 1;
      show({ shown: { ...question, id: count, busy: false, checked: false, error: undefined }, run, settle, failure: undefined });
    });
  };

  const confirm = (): void => {
    const asked = open;
    if (asked === null || asked.shown.busy) {
      return;
    }

    show({ ...asked, shown: { ...asked.shown, busy: true, error: undefined } });
    void asked.run(asked.shown.checked).then((result) => {
      const stays = open?.shown.id === asked.shown.id;
      if (result.ok || result.cancelled === true || !stays) {
        // Worked, or the person took it back in the host's own window, or left while it ran: the dialog goes (it is gone already when they left), and the answer is what the operation came to.
        if (stays) {
          show(null);
        }

        asked.settle(result);
        return;
      }

      show({ ...asked, shown: { ...asked.shown, busy: false, error: result.reason }, failure: result });
    });
  };

  const setChecked = (checked: boolean): void => {
    if (open === null || open.shown.busy) {
      return;
    }

    show({ ...open, shown: { ...open.shown, checked } });
  };

  const cancel = (): void => {
    const asked = open;
    if (asked === null) {
      return;
    }

    show(null);
    // An operation that is running answers for itself when it ends (`confirm`); a question that is not answers with how the last try ended, if one did, and with the no otherwise.
    if (!asked.shown.busy) {
      asked.settle(asked.failure ?? CANCELLED);
    }
  };

  return {
    getSnapshot: () => open?.shown ?? null,
    subscribe: (listener) => addListener(listeners, listener),
    ask,
    setChecked,
    confirm,
    cancel,
  };
}
