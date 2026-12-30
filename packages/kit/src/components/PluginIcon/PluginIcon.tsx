import { memo, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { BrandMark } from '../BrandMark/BrandMark';
import { isBrandMarkId } from '../BrandMark/marks';
import { Icon, type IconName, type IconSize } from '../Icon';
import { isLocalSource, useSchemedSource, type KindTileTone } from '../KindTile/KindTile';
import { refinementInk, statusRoleOf, type StatusRefinement } from '../Status/refinement';
import type { StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './PluginIcon.module.css';

/** The box in pixels: 16 in a dense tree or a tab, 20 in the rail, 24 beside a name in a list, 28 in the header of a page. */
export type PluginIconSize = 16 | 20 | 24 | 28;

/**
 * The colour of the fallback glyph: the icon role (`neutral`), one of the brand hues of the design, or the colour of the surface the icon stands on (`inherit`), for a control that
 * recolours its glyph by state, as the rail does for the entry that is open. A hue shows from 24 px up. The plugin's own image carries its own colours and takes none of these.
 */
export type PluginIconTone = KindTileTone | 'inherit';

export type PluginIconProps = {
  /**
   * The plugin's own image: a path on the window's own origin (the address the host serves the plugin's icon at), never a remote or data URL. Absent, or an image that fails to load: the `fallback` glyph, in the same box.
   * An address that ends `scheme=auto` is asked for in the scheme of the theme (`light` or `dark`), so that a picture with colours for both follows the app and not the system.
   */
  readonly src?: string | undefined;
  /** The glyph drawn while the plugin has no image and no brand mark, and when its image cannot be loaded and there is no mark. */
  readonly fallback: IconName;
  /** The id of the brand the plugin is the product of (`BRAND_MARK_IDS`): its mark is drawn in place of the glyph while the plugin has no image, or its image cannot be loaded. An id the kit has no mark for is no brand. */
  readonly brand?: string | undefined;
  /** Draws the brand's mark on a plate (`BrandMark`'s `plate`): for an icon-only place that has fills of its own, as the rail. */
  readonly plate?: boolean | undefined;
  readonly tone?: PluginIconTone | undefined;
  readonly size?: PluginIconSize | undefined;
  /** The size of the fallback glyph, when it should not follow the box: the rail draws a 24 px glyph in its 24 px box. Absent: 16 px in a tile and in a 16 px box, 20 px in any other. */
  readonly glyph?: IconSize | undefined;
  /** The fallback glyph stands on a tint of its tone, as the plugin's tile in a list does (a 16 px glyph in the box). The plugin's own image is drawn as it is, over nothing. */
  readonly tint?: boolean | undefined;
  /**
   * What is going on with the plugin, as a badge on the icon's corner (a role of `Status`): it failed, it is starting or stopping, it needs a look. The icon is never replaced by it: the plugin stays what it is and the badge says what happened to it.
   * The badge is drawn and never announced: `label`, or the words beside the icon, say the state.
   */
  readonly status?: StatusRole | StatusRefinement | undefined;
  /** Gives it a name for assistive technology: it is then an image. Without it the icon is decoration, hidden, because the name of the plugin is beside it. */
  readonly label?: string | undefined;
} & DataAttributes;

function Mark({
  src,
  fallback,
  brand,
  plate,
  tone = 'neutral',
  size = 20,
  glyph,
  tint = false,
  status,
  label,
  ...rest
}: PluginIconProps) {
  // The source that failed, and not whether one did: an image that is another one is tried, and the glyph stands only for the one that cannot be loaded.
  const [failed, setFailed] = useState<string | undefined>(undefined);
  const source = useSchemedSource(src);
  const image = isLocalSource(source) && source !== failed ? source : undefined;
  const marked = image === undefined && isBrandMarkId(brand) ? brand : undefined;
  const named = label !== undefined && label.trim() !== '';
  const role = statusRoleOf(status);
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      role={named ? 'img' : undefined}
      aria-label={named ? label : undefined}
      aria-hidden={named ? undefined : true}
      data-ov-size={size}
      data-ov-tone={tone}
      data-ov-tint={tint ? 'true' : undefined}
      data-ov-status={role}
    >
      <span
        className={styles.face}
        data-ov-face={image !== undefined ? 'image' : marked !== undefined ? 'brand' : 'glyph'}
      >
        {marked !== undefined ? (
          // The owner's artwork, as `BrandMark` draws it: 16 px in a box of 16 or 20, 20 px in the boxes above, never recoloured, and over no tint.
          <BrandMark
            brand={marked}
            icon={fallback}
            size={size === 16 || size === 20 ? size : 24}
            plate={plate}
          />
        ) : image === undefined ? (
          // 16 px in a tile and in a 16 px icon, 20 px in any other box: the glyph fills the box up to the largest of the scale.
          <Icon name={fallback} size={glyph ?? (tint || size === 16 ? 16 : 20)} />
        ) : (
          <img
            className={styles.image}
            src={image}
            alt=""
            width={size}
            height={size}
            decoding="async"
            draggable={false}
            onError={() => {
              setFailed(image);
            }}
          />
        )}
      </span>
      {role === undefined ? null : (
        <span
          className={statusPaintClass(styles.badge, role)}
          data-ov-role={role}
          style={{
            '--_status-refinement': refinementInk(
              role,
              typeof status === 'string' ? undefined : status,
            ),
          }}
        >
          <StatusGlyph role={role} size={12} motion="auto" />
        </span>
      )}
    </span>
  );
}

/**
 * The icon of a plugin: the image the plugin declares for itself, else the mark of its brand, else a glyph, in a fixed square, with the state the plugin is in as a badge on its corner. Whatever happens to the plugin (it fails, it starts again, it needs a look) the
 * icon stays and the badge says it, so a plugin is found by its own mark in a state as in any other. The box is the same whether the image has loaded, failed or not arrived yet, and the badge is outside the layout: nothing moves.
 * The icon is decoration unless it has a `label`. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon puzzle
 */
export const PluginIcon = memo(Mark);
