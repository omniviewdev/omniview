import { KeyHint } from '@omniviewdev/kit';
import type { PaletteState } from '../core/palette';
import styles from './Palette.module.css';

// The footer (ch16 S70, A5): one muted line of the real keys of the active row, drawn as keycaps by the kit's `KeyHint`, which writes each chord for the platform and says its keys in words.
// The owner ruled keycaps on 2026-12-19, where the mock still says plain text (ch 15:313). A key that is not valid for the row is not shown; a command shows
// `Enter Run`; a row that cannot be used shows its reason in place of keys; where only other connections have rows, it says so before the key that goes to them. What the last refusal said takes the line until the next change, because a live region alone leaves a sighted user with nothing.

type FootProps = { readonly state: PaletteState };

export function Foot({ state }: FootProps) {
  const active = state.rows[state.activeIndex];
  const reason =
    state.notice !== ''
      ? state.notice
      : state.view === 'results' && active?.availability.state === 'unavailable'
        ? active.availability.reason || 'Unavailable'
        : '';
  return (
    <div
      className={styles.foot}
      aria-hidden={!state.frameCurrent || undefined}
      data-palette-part="foot"
    >
      {reason === '' ? (
        <span className={styles.hints}>
          {state.nothing === '' ? null : <span>{`${state.nothing}.`}</span>}
          {state.hints.map((hint) => (
            <KeyHint key={hint.keys} keys={hint.keys} label={hint.label} data-palette-part="hint" />
          ))}
        </span>
      ) : (
        <span className={styles.reason}>{reason}</span>
      )}
    </div>
  );
}
