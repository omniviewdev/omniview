import type { NoticesStore } from '../../../shell/core/notices';

/** What the host says once a data source that this window saved was added, or sends elsewhere now (`signals/changed`). */
export type SourceChanges = (heard: (data: unknown) => void) => () => void;

/** Tells each in the window's list. No question: this is where a person reads it back, and where one who did not save it sees it. */
export function watchSourceChanges(
  changes: SourceChanges,
  notices: Pick<NoticesStore, 'notify'>,
): () => void {
  return changes((data) => {
    const { added, name, address } = data as {
      readonly added: boolean;
      readonly name: string;
      readonly address: string;
    };
    notices.notify({
      title: added ? 'Source added' : 'Address changed',
      detail: address === '' ? name : address,
      initiator: 'user',
    });
  });
}
