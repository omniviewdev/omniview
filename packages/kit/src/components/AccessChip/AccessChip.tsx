import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './AccessChip.module.css';

/** How a thing is opened: for reading alone, for writing alone, or for both. */
export type AccessMode = 'read-only' | 'write-only' | 'read-write';

/** The code the chip draws, and the words a screen reader and the tip give. */
const ACCESS: Readonly<Record<AccessMode, { readonly code: string; readonly words: string }>> = {
  'read-only': { code: 'RO', words: 'Read only' },
  'write-only': { code: 'WO', words: 'Write only' },
  'read-write': { code: 'RW', words: 'Read and write' },
};

export type AccessChipProps = {
  readonly mode: AccessMode;
} & DataAttributes;

/**
 * How a file, a mount or a handle is opened, as a small bordered chip: `RO` with a lock, `WO` or `RW`. The code is short and the words are whole: a screen reader reads "Read only",
 * and so does the tip. Read access alone is muted and drawn with the lock, so a thing that is safe to read is quiet; a thing that can be written takes the info tone. The mode is
 * never colour alone: the code and the lock say it. It is a box as tall as a line of text, so it never makes a table row taller. Props are closed: no `className`, no `style`, no
 * tone, no text of the caller's; `data-*` passes through.
 */
export function AccessChip({ mode, ...rest }: AccessChipProps) {
  const { code, words } = ACCESS[mode];
  return (
    <span {...dataAttributes(rest)} {...dataAttributes(tip(words))} className={styles.root} data-ov-part="access-chip" data-ov-mode={mode}>
      {mode === 'read-only' ? <Icon name="lock" size={12} /> : null}
      <span aria-hidden="true">{code}</span>
      <span className={styles.words}>{words}</span>
    </span>
  );
}
