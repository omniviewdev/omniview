import { createElement, useEffect, useRef, useState, type ReactNode } from 'react';
import { CloseQuestion } from './CloseQuestion';
import type { FolderAnswer, Folders } from '../../../shell/organization/contracts';
import { whyNot } from './folders';

export type NotSaved = Exclude<FolderAnswer, { kind: 'saved' }>;

/**
 * One change at a time, for a sheet that closes once it is saved. `answer` is why it was not. After one that nobody answered, every further press sends that same change again. What the host answers after the sheet was closed is told in a notice.
 * `close` is what Cancel and the sheet itself ask for: with something typed (`isDirty`), or a change that has no answer, it asks first, by `question`, which the sheet draws beside itself.
 */
export function useSaving({
  name,
  isDirty,
  actions,
  onClose,
}: {
  readonly name: string;
  readonly isDirty: boolean;
  readonly actions: Pick<Folders, 'unsaved'>;
  readonly onClose: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [answer, setAnswer] = useState<NotSaved>();
  const [asking, setAsking] = useState(false);
  const isOpen = busy || answer?.kind === 'unknown';
  const question: ReactNode = asking
    ? createElement(CloseQuestion, {
        unanswered: isOpen ? 'The change may still be made.' : undefined,
        onConfirm: onClose,
        onCancel: () => {
          setAsking(false);
        },
      })
    : null;
  const isGone = useRef(false);
  const isBusy = useRef(false);
  useEffect(() => {
    isGone.current = false;
    return () => {
      isGone.current = true;
    };
  }, []);

  return {
    busy,
    answer,
    question,
    close: () => {
      if (isDirty || isOpen) {
        setAsking(true);
      } else {
        onClose();
      }
    },
    /** The person changed something since. */
    forget: () => {
      setAnswer((was) => (was?.kind === 'unknown' ? was : undefined));
    },
    save: async (make: () => Promise<FolderAnswer>): Promise<void> => {
      if (isBusy.current) {
        return;
      }

      isBusy.current = true;
      setBusy(true);
      const next = await (answer?.kind === 'unknown' ? answer.again : make)();
      isBusy.current = false;
      if (isGone.current) {
        if (next.kind !== 'saved') {
          actions.unsaved(name, whyNot(next));
        }

        return;
      }

      setBusy(false);
      setAnswer(next.kind === 'saved' ? undefined : next);
      if (next.kind === 'saved') {
        onClose();
      }
    },
  };
}
