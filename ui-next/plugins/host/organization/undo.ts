import type { NoticesStore } from '../../../shell/core/notices';
import { refusalOf } from './refusal';
import type { OrganizationStore } from '../../../shell/organization/contracts';

/** The button of a notice that takes a change back. */
export const undoAction = (undo: () => Promise<unknown>, label = 'Undo') => ({
  id: 'undo',
  label,
  run: () => {
    void undo();
  },
});

/**
 * Takes the change of a revision back, and tells the person what became of it. `of` is what the change was made to. A change is undone once, whoever asks: a second try, another notice and another window are the same operation, and get its first answer.
 */
export const createUndo =
  (organization: Pick<OrganizationStore, 'undo'>, notify: NoticesStore['notify']) =>
  (revision: number, of: string | undefined): (() => Promise<void>) => {
    // Each notice is its own: two that fold into one would have one Undo for two changes.
    const tell = (notice: Parameters<typeof notify>[0]): void => {
      notify({ key: `undo:${crypto.randomUUID()}`, initiator: 'user', ...notice });
    };

    /** A try got no answer, so it may be the one that is answered now. */
    let isUnanswered = false;
    const undo = async (): Promise<void> => {
      let again: boolean | undefined;
      try {
        ({ again } = await organization.undo(`undo:${String(revision)}`, revision));
      } catch (error) {
        const refused = refusalOf(error);
        isUnanswered ||= refused === undefined;
        // It stays offered: what is in its way may be undone too.
        tell({
          severity: 'error',
          title: "Couldn't undo",
          detail: refused ?? `It is not known whether ${of ?? 'this'} was changed back.`,
          actions: [undoAction(undo, 'Try again')],
        });
        return;
      }

      const title = again === true && !isUnanswered ? 'Already undone' : 'Change undone';
      isUnanswered = false;
      tell({ severity: 'info', title, detail: of });
    };

    return undo;
  };
