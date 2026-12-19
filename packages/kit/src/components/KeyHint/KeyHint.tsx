import { Fragment } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { capsName, keyCaps, keyJoiner, keyboardPlatform, type KeyboardPlatform } from '../../shared/keys';
import styles from './KeyHint.module.css';

export type KeyHintProps = {
  /** The keys to show: the chord of the SDK's grammar (`Mod+Shift+T`) when the caller has it, or the text a platform writes (`⌘⇧T`, `Ctrl+Shift+T`). The part writes it for the platform. */
  readonly keys: string;
  /** Action text shown beside the keys. */
  readonly label?: string | undefined;
  /** The platform to write the keys for. The default is the platform this window runs on. */
  readonly platform?: KeyboardPlatform | undefined;
} & DataAttributes;

/**
 * A keyboard shortcut as keycaps: one small key per key of the chord, the Mac's glyphs on a Mac and words joined by a plus elsewhere. It binds no keys and makes no control. The spoken words of the
 * keys ride along hidden, so a screen reader says Command K where the page draws ⌘K.
 * @category Text
 * @icon square
 */
export function KeyHint({ keys, label, platform, ...rest }: KeyHintProps) {
  const written = platform ?? keyboardPlatform();
  const caps = keyCaps(keys, written);
  const between = keyJoiner(keys, written);
  const chord = (
    <kbd className={styles.chord} dir="ltr" {...dataAttributes(label === undefined ? rest : {})}>
      <span aria-hidden="true" className={styles.caps}>
        {caps.map((cap, index) => (
          <Fragment key={`${index}${cap.glyph}`}>
            {index > 0 && between !== '' ? <span data-ov-key-joiner="">+</span> : null}
            <span className={styles.cap} data-ov-key-cap="">{cap.glyph}</span>
          </Fragment>
        ))}
      </span>
      <span className={styles.spoken} data-ov-key-spoken="">{capsName(caps)}</span>
    </kbd>
  );

  if (label === undefined) {
    return chord;
  }

  return (
    <span {...dataAttributes(rest)} className={styles.pair}>
      {chord}
      {' '}
      <span>{label}</span>
    </span>
  );
}

export type { KeyboardPlatform } from '../../shared/keys';
export { chordGlyphs, chordKeys, chordName, keyboardPlatform } from '../../shared/keys';
