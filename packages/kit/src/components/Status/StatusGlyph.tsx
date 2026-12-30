import { Icon, type IconSize } from '../Icon';
import { QUEUED_GLYPH, STATUS_GLYPHS, type StatusRole } from './roles';
import styles from './StatusGlyph.module.css';

/** Scope the status ink and optional tint to the element holding the glyph. */
export function statusPaintClass(
  className: string | undefined,
  role: StatusRole | undefined,
  tint = false,
) {
  return role === undefined
    ? className
    : `${className ?? ''} ${styles.paint}${tint ? ` ${styles.tinted}` : ''}`;
}

type StatusGlyphProps = {
  readonly role: StatusRole;
  readonly size?: IconSize | undefined;
  readonly queued?: boolean | undefined;
  readonly motion?: 'auto' | 'still' | 'spin' | undefined;
};

/** The only glyph for this meaning. A refinement can change its ink, not its shape or the contrasting mark. */
export function StatusGlyph({ role, size, queued, motion = 'still' }: StatusGlyphProps) {
  const waiting = queued === true && role === 'progress';
  const spin = !waiting && (motion === 'spin' || (motion === 'auto' && role === 'progress'));
  return (
    <Icon
      name={waiting ? QUEUED_GLYPH : STATUS_GLYPHS[role]}
      size={size}
      motion={spin ? 'spin' : undefined}
      data-ov-status-glyph=""
    />
  );
}
