import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { KindTile, type KindTileProps } from '../KindTile';
import { statusGlyph, type StatusIndicator } from '../Status/roles';
import styles from './FacetLabel.module.css';

/**
 * An identity has a registered glyph and optional brand hue, and may have an image of its own (a plugin's icon): the image is drawn in place of the glyph, and the glyph stands in for an image that cannot be drawn.
 * A state uses the design system's status vocabulary instead.
 */
export type FacetVisual =
  | (Pick<KindTileProps, 'icon' | 'tone'> & {
    /** The identity's own image: a path on the window's own origin (the address the host serves a plugin's icon at), never a remote or data URL. Anything else, and an image that fails to load: the glyph. */
    readonly image?: string | undefined;
  })
  | StatusIndicator;

export type FacetLabelProps = {
  readonly children: string;
  readonly visual?: FacetVisual | undefined;
} & DataAttributes;

/** A facet or choice name in running text. Its container decides whether the name wraps or ellipsizes. */
export function FacetLabel({ children, visual, ...rest }: FacetLabelProps) {
  const state = visual !== undefined && 'role' in visual ? visual : undefined;
  const glyph = state === undefined ? undefined : statusGlyph(children, state.role, state.queued);
  return (
    <span data-ov-part="facet-label" {...dataAttributes(rest)} className={styles.label} data-ov-role={state?.role}>
      {visual !== undefined && 'icon' in visual ? <KindTile icon={visual.icon} tone={visual.tone} size={16} visual={visual.image === undefined ? undefined : { src: visual.image }} /> : null}
      {glyph === undefined ? null : <Icon name={glyph} />}
      {children}
    </span>
  );
}
