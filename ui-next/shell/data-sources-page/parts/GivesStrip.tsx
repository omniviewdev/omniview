import { Icon, isIconName, tip } from '@omniviewdev/kit';
import styles from './GivesStrip.module.css';

/** One kind a source gives ("Metrics"), with the name of its glyph. */
export type Gives = { readonly icon: string; readonly label: string };

export type GivesStripProps = {
  readonly gives: readonly Gives[];
  /** The name of the list, where no words beside it say what it is. */
  readonly label?: string | undefined;
  /** Only the glyphs are drawn; each keeps its word for a screen reader and as its tip. */
  readonly glyphsOnly?: boolean | undefined;
  /** The id of the list, for a control that is described by it. */
  readonly id?: string | undefined;
};

/** What a source gives, each kind as a glyph and its word, side by side. They are spans, so that the strip can stand inside a button. */
export function GivesStrip({ gives, label, glyphsOnly = false, id }: GivesStripProps) {
  if (gives.length === 0) {
    return null;
  }

  return (
    <span className={styles.root} role="list" aria-label={label} id={id}>
      {gives.map((kind, index) => (
        <span
          key={`${String(index)}:${kind.label}`}
          className={styles.item}
          role="listitem"
          {...(glyphsOnly ? tip(kind.label) : {})}
        >
          <Icon name={isIconName(kind.icon) ? kind.icon : 'box'} size={12} />
          <span
            className={glyphsOnly ? styles.unseen : styles.word}
            data-ov-clip={glyphsOnly ? undefined : ''}
          >
            {kind.label}
          </span>
        </span>
      ))}
    </span>
  );
}
