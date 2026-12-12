import { Icon, type IconSize } from '../Icon';
import { refinementInk, type StatusRefinement } from './refinement';
import { QUEUED_GLYPH, STATUS_GLYPHS, type StatusRole } from './roles';
import styles from './StatusGlyph.module.css';

/** Scope the ink and tint to the element already holding the glyph. Other icons and the status word keep their own colours. */
export function statusPaint(className: string | undefined, role: StatusRole | undefined, refinement?: StatusRefinement, tint = false) {
  const ink = role === undefined || refinement === undefined ? undefined : refinementInk(role, refinement);
  return {
    className: role === undefined ? className : `${className ?? ''} ${styles.paint}${tint ? ` ${styles.tinted}` : ''}`,
    'data-ov-role': role,
    style: ink === undefined ? undefined : { '--_status-refinement': ink },
  };
}

type StatusGlyphProps = {
  readonly role: StatusRole;
  readonly size?: IconSize | undefined;
  readonly queued?: boolean | undefined;
};

/** The only glyph for this meaning. A refinement can change its ink, not its shape or the contrasting mark. */
export function StatusGlyph({ role, size, queued }: StatusGlyphProps) {
  return <Icon name={queued === true && role === 'progress' ? QUEUED_GLYPH : STATUS_GLYPHS[role]} size={size} data-ov-status-glyph="" />;
}
