import { Button, CellView, Stack, Text, type Cell } from '@omniviewdev/kit';
import { useState } from 'react';

import styles from './RowNote.module.css';

export type RowNoteProps = {
  /** The row's state, title and trailing value, as the host admitted them. */
  readonly state: Cell | undefined;
  readonly title: Cell | undefined;
  readonly meta: Cell | undefined;
  readonly note: string;
};

/** The card of a list row that has a note: what the row says, when, and the note whole, to select or to copy. */
export function RowNote({ state, title, meta, note }: RowNoteProps) {
  // What was copied, so that a note that has changed since is offered again.
  const [outcome, setOutcome] = useState<{ readonly of: string; readonly label: string }>();
  const at = meta?.kind === 'age' ? meta.at : undefined;
  const words = [state?.kind === 'status' ? state.label : '', title?.kind === 'text' ? title.text : '', at === undefined ? '' : new Date(at).toISOString(), note];
  const all = words.filter(Boolean).join('\n');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(all);
      setOutcome({ of: all, label: 'Copied' });
    } catch {
      setOutcome({ of: all, label: 'Copy failed' });
    }
  };

  return (
    <Stack gap={8}>
      <Stack direction="row" gap={8} align="center">
        {state === undefined ? null : <CellView cell={state} />}
        {title === undefined ? null : <Text><CellView cell={title} /></Text>}
      </Stack>
      {at === undefined ? null : <Text variant="caption" tone="muted"><CellView cell={{ kind: 'time', at }} /></Text>}
      <div className={styles.note} data-ov-selectable="">{note}</div>
      <Stack direction="row">
        <Button variant="ghost" size="compact" icon="copy" onClick={() => {
          void copy();
        }}>{outcome?.of === all ? outcome.label : 'Copy'}</Button>
      </Stack>
    </Stack>
  );
}
