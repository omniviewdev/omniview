import { Fragment } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import {
  capsName,
  keyCaps,
  keyJoiner,
  keyboardPlatform,
  type KeyboardPlatform,
} from '../../shared/keys';
import styles from './KeyHint.module.css';

export type KeyHintProps = {
  /** The keys to show: the chord of the SDK's grammar (`Mod+Shift+T`) when the caller has it, or the text a platform writes (`⌘⇧T`, `Ctrl+Shift+T`). The part writes it for the platform. A list shows several chords, one after the other. */
  readonly keys: string | readonly string[];
  /** Action text shown beside the keys. */
  readonly label?: string | undefined;
  /** The platform to write the keys for. The default is the platform this window runs on. */
  readonly platform?: KeyboardPlatform | undefined;
  /** `inline` stands in a line of text on its baseline. `caps` is a row's trailing slot: each key an outlined cap, 20 px high, centred on the row. */
  readonly variant?: 'inline' | 'caps' | undefined;
} & DataAttributes;

type ChordProps = {
  readonly chord: string;
  readonly platform: KeyboardPlatform;
  readonly variant: 'inline' | 'caps';
  readonly attributes: DataAttributes;
};

function Chord({ chord, platform, variant, attributes }: ChordProps) {
  const caps = keyCaps(chord, platform);
  const between = keyJoiner(chord, platform);
  return (
    <kbd
      className={styles.chord}
      data-ov-variant={variant}
      dir="ltr"
      {...dataAttributes(attributes)}
    >
      <span aria-hidden="true" className={styles.caps}>
        {caps.map((cap, index) => (
          <Fragment key={`${index}${cap.glyph}`}>
            {index > 0 && between !== '' ? <span data-ov-key-joiner="">+</span> : null}
            <span className={styles.cap} data-ov-key-cap="">
              {cap.glyph}
            </span>
          </Fragment>
        ))}
      </span>
      <span className={styles.spoken} data-ov-key-spoken="">
        {capsName(caps)}
      </span>
    </kbd>
  );
}

/**
 * A keyboard shortcut as keycaps: one small key per key of the chord, the Mac's glyphs on a Mac and words joined by a plus elsewhere. It binds no keys and makes no control. The spoken words of the
 * keys ride along hidden, so a screen reader says Command K where the page draws ⌘K. Given several chords it draws each as its own group of keys, 8 px apart.
 * @category Text
 * @icon square
 */
export function KeyHint({ keys, label, platform, variant = 'inline', ...rest }: KeyHintProps) {
  const written = platform ?? keyboardPlatform();
  const chords = typeof keys === 'string' ? [keys] : keys;
  if (chords.length === 0) {
    return null;
  }

  const own = dataAttributes(label === undefined ? rest : {});
  const group =
    chords.length === 1 ? (
      <Chord chord={chords[0] ?? ''} platform={written} variant={variant} attributes={own} />
    ) : (
      <span className={styles.chords} data-ov-variant={variant} {...dataAttributes(own)}>
        {chords.map((chord, index) => (
          <Chord
            key={`${index}${chord}`}
            chord={chord}
            platform={written}
            variant={variant}
            attributes={{}}
          />
        ))}
      </span>
    );

  if (label === undefined) {
    return group;
  }

  return (
    <span {...dataAttributes(rest)} className={styles.pair}>
      {group} <span>{label}</span>
    </span>
  );
}

export type { KeyboardPlatform } from '../../shared/keys';
export { chordGlyphs, chordKeys, chordName, keyboardPlatform } from '../../shared/keys';
