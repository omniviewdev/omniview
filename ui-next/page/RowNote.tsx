import { Button, CellView, Stack, Text, type Cell } from '@omniviewdev/kit';
import { useEffect, useRef, useState } from 'react';

import styles from './RowNote.module.css';

export type RowNoteProps = {
  /** The row's state, title and trailing value, as the host admitted them. */
  readonly state: Cell | undefined;
  readonly title: Cell | undefined;
  readonly meta: Cell | undefined;
  readonly note: string;
};

/** The card of a list row that has a note, or a state and a time: what the row says, when, and the note whole, to select or to copy. */
export function RowNote({ state, title, meta, note }: RowNoteProps) {
  // What was copied, so that a note that has changed since is offered again.
  const [outcome, setOutcome] = useState<{ readonly of: string; readonly label: string }>();
  // The card is its own chunk: when it comes after its panel, the panel may have lost the focus, and then neither Tab goes into the card nor Escape back to the row.
  const card = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const panel = card.current?.closest<HTMLElement>('[role="dialog"]');
    if (panel && !panel.contains(document.activeElement)) {
      panel.focus({ preventScroll: true });
    }
  }, []);
  const at = meta?.kind === 'age' ? meta.at : undefined;
  const words = [
    state?.kind === 'status' ? state.label : '',
    title?.kind === 'text' ? title.text : '',
    at === undefined ? '' : new Date(at).toISOString(),
    note,
  ];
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
    <div ref={card} className={styles.card}>
      <div className={styles.head}>
        {state === undefined ? null : <CellView cell={state} />}
        {title === undefined ? null : (
          <Text>{title.kind === 'text' ? title.text : <CellView cell={title} />}</Text>
        )}
      </div>
      {at === undefined ? null : (
        <Text variant="caption" tone="muted">
          <CellView cell={{ kind: 'time', at }} />
        </Text>
      )}
      {note === '' ? null : (
        <div className={styles.note} data-ov-selectable="">
          {note}
        </div>
      )}
      <Stack direction="row">
        <Button
          variant="ghost"
          size="compact"
          icon="copy"
          onClick={() => {
            void copy();
          }}
        >
          {outcome?.of === all ? outcome.label : 'Copy'}
        </Button>
      </Stack>
    </div>
  );
}
