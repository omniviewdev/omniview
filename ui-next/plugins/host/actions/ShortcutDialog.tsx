import { Sheet, ShortcutRecorder, Text } from '@omniviewdev/kit';
import { useId, useState } from 'react';
import type { KeymapBindings, KeymapSnapshot } from '../../../shell/chords/bindings';
import type { Platform } from '../../../shell/core/chords';
import { nameOf, refusal, type Row } from './keymapModel';
import { KEYMAP_PROBLEMS } from './project/chords';
import styles from './KeymapPage.module.css';

const DRAFT_CHANGED = 'This shortcut changed. Close the editor and try again.';

/**
 * The dialog that gives a row a shortcut: the recorder records it, says why it cannot be used (another command has it, the platform keeps it, a newer binding replaced the one this was opened on) and saves it. A command keeps the
 * chords it has and gains this one; an action has one chord, and this replaces it.
 */
export function ShortcutDialog({
  row,
  rows,
  snapshot,
  bindings,
  platform,
  onClose,
  onSaved,
}: {
  readonly row: Row;
  readonly rows: readonly Row[];
  readonly snapshot: KeymapSnapshot;
  readonly bindings: KeymapBindings;
  readonly platform: Platform;
  readonly onClose: () => void;
  readonly onSaved: (message: string) => void;
}) {
  const [opened] = useState(() => (row.kind === 'action' ? row.binding?.revision : undefined));
  const [error, setError] = useState<string>();
  const note = useId();
  const stale = row.kind === 'action' && row.binding?.revision !== opened;
  const name = nameOf(row);

  const validate = (chord: string): string | undefined => {
    if (stale) {
      return DRAFT_CHANGED;
    }

    return refusal(row, chord, { bindings, snapshot, rows, platform });
  };

  const save = (chord: string): void => {
    const change =
      row.kind === 'command'
        ? bindings.setChords(row.id, [...new Set([...row.chords, chord])])
        : bindings.setAction(row.key, chord, opened);
    void change.then((problem) => {
      if (problem === undefined) {
        onSaved(`Saved ${name}`);
        onClose();
      } else {
        setError(KEYMAP_PROBLEMS[problem]);
      }
    });
  };

  return (
    <Sheet
      title={row.kind === 'command' && row.chords.length > 0 ? 'Add shortcut' : 'Set shortcut'}
      meta={name}
      size="narrow"
      describedBy={note}
      onClose={onClose}
    >
      <div id={note} className={styles.dialogBody}>
        <ShortcutRecorder
          label="New shortcut"
          value={undefined}
          platform={platform}
          validate={validate}
          onCommit={save}
          onCancel={onClose}
        />
        {error === undefined ? null : (
          <div role="alert" className={styles.error}>
            <Text variant="caption">{error}</Text>
          </div>
        )}
      </div>
    </Sheet>
  );
}
