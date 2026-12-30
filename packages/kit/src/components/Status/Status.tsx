import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { refinementInk } from './refinement';
import { hasStatusGlyph, type StatusIndicator } from './roles';
import styles from './Status.module.css';
import { StatusGlyph, statusPaintClass } from './StatusGlyph';

export type { StatusRole } from './roles';

type StatusWord = {
  /** The platform's own word for the state, in its own spelling ("Running", "Shutting down"). It names the state: the glyph never does. */
  readonly children: string;
  /** Active progress turns by default. Use still for a snapshot, paused replay or disconnected source. */
  readonly motion?: 'auto' | 'still' | undefined;
  /** `muted` draws the word quietly: the state that most rows of a list are in, so that the others stand out. */
  readonly tone?: 'muted' | undefined;
} & DataAttributes;

export type StatusProps = StatusWord & StatusIndicator;

/**
 * A state: the glyph of its role and the platform's word, side by side and on one line, so a state is never colour alone (design 13
 * S1, SR1). The role is from the closed table of seven; it fixes the glyph and the word keeps its spelling. A refinement of that role may
 * change the glyph's ink. A bare boolean is not a state: it prints as plain words with no glyph (SR2). Props are closed: no `className`, no `style`, no icon of the caller's;
 * `data-*` passes through.
 * @category Status & feedback
 * @icon circle-check
 */
export function Status({
  role,
  children,
  queued,
  refinement,
  motion = 'auto',
  tone,
  ...rest
}: StatusProps) {
  if (!hasStatusGlyph(children)) {
    return children;
  }

  return (
    <span
      {...dataAttributes(rest)}
      className={statusPaintClass(styles.root, role)}
      data-ov-role={role}
      data-ov-tone={tone}
      style={{ '--_status-refinement': refinementInk(role, refinement) }}
    >
      <StatusGlyph role={role} queued={queued} motion={motion} />
      {children}
    </span>
  );
}
