import { Text, tip } from '@omniviewdev/kit';
import { CutName } from '../../../shell/CutName';
import type { HomeConnectionRow } from './Home';
import styles from './Home.module.css';

/** A name of so many characters is never cut in the list, and is one piece of text. */
const SHORT = 16;

/** What a connection is called. A long name, and one that another connection has too, is cut in its middle where there is no room, for its end tells it from the others, and is said whole when pointed at. `more` is what else is said then: what the row has no room for. */
export function ConnectionName({
  row,
  variant,
  more = '',
}: {
  readonly row: HomeConnectionRow;
  /** `title` where it heads a card. In a list the name is text as the rest of its row is. */
  readonly variant?: 'title';
  readonly more?: string | undefined;
}) {
  const isCut = row.given !== undefined || row.name.length > SHORT;
  const drawn = { variant, tone: row.closed === true ? 'muted' : undefined } as const;
  return (
    <span
      className={styles.line}
      data-home-part="name"
      data-ov-clip=""
      {...(isCut || more !== '' ? tip([row.name, more].filter(Boolean).join('\n')) : {})}
    >
      {isCut ? <CutName text={row.name} {...drawn} /> : <Text {...drawn}>{row.name}</Text>}
    </span>
  );
}
