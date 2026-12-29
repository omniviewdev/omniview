import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { Avatar } from '../Avatar';
import { BrandMark } from '../BrandMark/BrandMark';
import { isBrandMarkId } from '../BrandMark/marks';
import { KindTile, type KindTileProps } from '../KindTile';
import { refinementInk } from '../Status/refinement';
import { hasStatusGlyph, type StatusIndicator } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './FacetLabel.module.css';

/**
 * An identity has a registered glyph and optional brand hue, and may have an image of its own (a plugin's icon): the image is drawn in place of the glyph, and the glyph stands in for an image that cannot be drawn.
 * A state uses the design system's status vocabulary instead.
 */
export type FacetVisual =
  | (Pick<KindTileProps, 'icon' | 'tone'> & {
      /** The identity's own image: a path on the window's own origin (the address the host serves a plugin's icon at), never a remote or data URL. Anything else, and an image that fails to load: the glyph. */
      readonly image?: string | undefined;
      /** The id of the brand the identity is the product of (`BRAND_MARK_IDS`): its mark is drawn in place of the glyph when there is no image. An id the kit has no mark for is no brand. */
      readonly brand?: string | undefined;
    })
  | StatusIndicator;

export type FacetLabelProps = {
  readonly children: string;
  readonly visual?: FacetVisual | undefined;
  /** The connection the choice is: its tile stands before the name, in place of `visual`. */
  readonly identity?: IdentityRef | undefined;
} & DataAttributes;

/**
 * A facet or choice name in running text. Its container decides whether the name wraps or ellipsizes.
 * @category Filters
 * @icon bookmark
 */
export function FacetLabel({ children, visual, identity, ...rest }: FacetLabelProps) {
  const state =
    visual !== undefined && 'role' in visual && hasStatusGlyph(children) ? visual : undefined;
  return (
    <span
      data-ov-part="facet-label"
      {...dataAttributes(rest)}
      className={statusPaintClass(styles.label, state?.role)}
      data-ov-role={state?.role}
      style={{ '--_status-refinement': refinementInk(state?.role, state?.refinement) }}
    >
      {identity !== undefined ? (
        <Avatar identity={identity} size={16} />
      ) : visual !== undefined && 'icon' in visual ? (
        visual.image === undefined && isBrandMarkId(visual.brand) ? (
          <BrandMark brand={visual.brand} icon={visual.icon} tone={visual.tone} size={16} />
        ) : (
          <KindTile
            icon={visual.icon}
            tone={visual.tone}
            size={16}
            visual={visual.image === undefined ? undefined : { src: visual.image }}
          />
        )
      ) : null}
      {state === undefined ? null : <StatusGlyph role={state.role} queued={state.queued} />}
      {children}
    </span>
  );
}
