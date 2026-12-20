import { pieces } from '../model';
import styles from './Report.module.css';

/** A text with the scrubber's replacement markers (`<user>`, `<home>`, `<redacted>`) marked, so that a person sees what was replaced. */
export function Highlight({ text }: { readonly text: string }) {
  return (
    <>
      {pieces(text).map((piece, index) =>
        piece.marker ? (
          <mark key={index} className={styles.marker} data-report-part="marker">
            {piece.text}
          </mark>
        ) : (
          <span key={index}>{piece.text}</span>
        ),
      )}
    </>
  );
}
