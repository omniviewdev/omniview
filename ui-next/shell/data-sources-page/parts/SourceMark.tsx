import {
  brandMarkOfIconName,
  isIconName,
  isStatusRole,
  PluginIcon,
  type StatusRole,
} from '@omniviewdev/kit';
import { sourceMarkImage } from './marks';
import styles from './SourceMark.module.css';

export type SourceMarkProps = {
  /** The name the plugin gives for the icon of a source or of a type: a brand's (`SiPostgresql`) or a glyph's. Any other name draws a plain box. */
  readonly icon: string;
  /** The tile in pixels: 32 on a card and beside a title, 24 in a row. */
  readonly size?: 24 | 32 | undefined;
  /** What is wrong with the source, as a badge on the corner. It is drawn and never announced: a word beside the mark says the state. */
  readonly status?: StatusRole | undefined;
};

/** The mark of a source or of a type of source in its tile: the brand's mark, else the glyph, with the state on the corner. It is decoration: the name stands beside it. */
export function SourceMark({ icon, size = 32, status }: SourceMarkProps) {
  const image = sourceMarkImage(icon);
  // The mark is 20 px in the large tile and 16 px in the small one. An image fills its box; the kit's own marks and glyphs sit 4 px inside a box of 24.
  const box = size === 24 ? 16 : image === undefined ? 24 : 20;
  return (
    <span className={styles.root} data-ov-size={size} aria-hidden="true">
      <PluginIcon
        src={image}
        brand={brandMarkOfIconName(icon)}
        fallback={isIconName(icon) ? icon : 'box'}
        size={box}
        status={status !== undefined && isStatusRole(status) ? status : undefined}
      />
    </span>
  );
}
