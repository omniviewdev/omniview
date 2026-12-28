import { memo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IconName } from '../Icon';
import { KindTile, type KindTileTone } from '../KindTile/KindTile';
import styles from './BrandMark.module.css';
import { brandMarkArtwork, isBrandMarkId } from './marks';

export type BrandMarkProps = {
  /**
   * The id of a brand mark (`BRAND_MARK_IDS`). An id the kit does not have, and no id, draw the tile of `icon` and `tone`: a kind whose brand has no mark is drawn as every other kind is.
   * The caller's data says which kind is which brand; the kit knows no kind.
   */
  readonly brand?: string | undefined;
  /** The glyph of the kind: drawn when there is no mark for `brand`. */
  readonly icon: IconName;
  /** The hue of the tile of `icon`. The mark carries its own colour, and takes none. */
  readonly tone?: KindTileTone | undefined;
  /** The box in pixels, as `KindTile`'s: 20 beside a name in a list, 16 in a dense tree, 24 in a card. The mark is 16 px in the first two and 20 in the last, as the glyph is, and is never larger: it has no 32 px box. */
  readonly size?: 16 | 20 | 24 | undefined;
  /** Draws the mark on a dark plate, in one version for every theme: for a place that has only the mark and sits on fills of its own (the rail), where a brand colour could meet a fill it vanishes into. The plate is the box's size, and the mark 16 px in it. */
  readonly plate?: boolean | undefined;
} & DataAttributes;

function BrandMarkBox({ brand, icon, tone, size = 20, plate = false, ...rest }: BrandMarkProps) {
  if (!isBrandMarkId(brand)) {
    return <KindTile {...dataAttributes(rest)} icon={icon} tone={tone} size={size} />;
  }

  const { onLight, onDark, onPlate } = brandMarkArtwork(brand);
  if (plate) {
    return (
      <span
        {...dataAttributes(rest)}
        className={styles.root}
        aria-hidden="true"
        data-ov-brand={brand}
        data-ov-size={size}
        data-ov-plate=""
      >
        <img
          className={styles.plate}
          src={onPlate}
          alt=""
          width={size}
          height={size}
          decoding="async"
          draggable={false}
        />
      </span>
    );
  }

  const side = size === 24 ? 20 : 16;
  // The two versions are both in the document and the theme shows one (BrandMark.module.css): the part reads no theme, so it draws with or without a provider.
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      aria-hidden="true"
      data-ov-brand={brand}
      data-ov-size={size}
    >
      <img
        className={styles.onDark}
        src={onDark}
        alt=""
        width={side}
        height={side}
        decoding="async"
        draggable={false}
      />
      <img
        className={styles.onLight}
        src={onLight}
        alt=""
        width={side}
        height={side}
        decoding="async"
        draggable={false}
      />
    </span>
  );
}

/**
 * The mark of a brand, in the box of a kind's tile: the owner's own artwork, unaltered, in the version that suits the theme, or the tile of the kind's glyph where the kit has no mark for the brand.
 * It says that a kind is of that brand and nothing more: it is decoration, hidden from assistive technology, because the kind's name stands beside it; and it is the secondary mark beside the name, never larger than a glyph.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Icons & identity
 * @icon badge-check
 */
export const BrandMark = memo(BrandMarkBox);
