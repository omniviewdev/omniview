import { Text, type TextProps } from '@omniviewdev/kit';
import { PLACE_RULE, splitTitle } from './core/title';
import styles from './CutName.module.css';

/** The name of a place, cut in its middle where it does not fit (`splitTitle`): two names are often the same but for their end, so the end stays and the beginning gives way with an ellipsis. */
export function CutName({
  text,
  parts,
  rest,
  ...drawn
}: {
  readonly text: string;
  /** Its cut where the usual one would make it look like another of its row (`cutAlike`). */
  readonly parts?: readonly string[] | undefined;
  /** The end of the text that stays whole, where what is before it is short already: the layout cuts that alone, at its end. */
  readonly rest?: string | undefined;
} & Pick<TextProps, 'variant' | 'tone'>) {
  if (rest !== undefined) {
    return (
      <span className={styles.name} data-shell-part="cutName">
        <span className={styles.head}>
          <Text {...drawn}>{text.slice(0, -rest.length)}</Text>
        </span>
        <span className={styles.rest} data-shell-part="cutRest">
          <Text {...drawn}>{rest}</Text>
        </span>
      </span>
    );
  }

  if (parts !== undefined) {
    return (
      <span className={styles.name} data-shell-part="cutName">
        <span className={styles.head}>
          <Text {...drawn}>
            <CutParts parts={parts} />
          </Text>
        </span>
      </span>
    );
  }

  const [head, tail] = splitTitle(text, PLACE_RULE);
  return (
    <span className={styles.name} data-shell-part="cutName">
      <span
        className={styles.head}
        data-cut={tail === '' || head.length < 4 ? undefined : ''}
        data-shell-part="cutHead"
      >
        <Text {...drawn}>{head}</Text>
      </span>
      {tail === '' ? null : (
        <span className={styles.tail} data-shell-part="cutTail">
          <span>
            <Text {...drawn}>{tail}</Text>
          </span>
        </span>
      )}
    </span>
  );
}

/** A name in the parts of `cutNames`: an ellipsis stands for each part that is left out, whose text is still in the element for what reads it. */
export function CutParts({ parts }: { readonly parts: readonly string[] }) {
  return parts.map((part, at) =>
    at % 2 === 0 ? (
      part
    ) : (
      <span key={at} className={styles.gone} data-shell-part="cutGone">
        <span>{part}</span>
      </span>
    ),
  );
}
