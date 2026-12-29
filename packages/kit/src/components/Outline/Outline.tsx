import { memo, useLayoutEffect, useMemo, useRef } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useMarkdownHeadings, type MarkdownHeading, type MarkdownOutline } from '../Markdown';
import { RovingGroup } from '../RovingGroup';
import styles from './Outline.module.css';

export type OutlineProps = {
  /** From `useMarkdownOutline`, and given to the `Markdown` whose headings these are. */
  readonly outline: MarkdownOutline;
  /** The heading over the list, and its name. */
  readonly label?: string | undefined;
} & DataAttributes;

/** The rows that stay in sight before and after the current one. */
const AROUND = 2;

/** The most rows. A text can be nothing but headings, and a list of all of them would hold the page. */
const MOST = 1000;
/** With fewer than this left, the levels say nothing of the text: then it is the first ones that are listed. */
const FEWEST = 100;

type Listed = {
  readonly rows: readonly MarkdownHeading[];
  /** The level of the rows that begin at the edge. */
  readonly least: number;
  /** The headings that are not listed. */
  readonly left: number;
};

/**
 * The headings that have words, without the name of the document: the only one of the first level, at the top. The page says that already. Of too many the deepest go first, so that a long manual keeps its chapters.
 */
function listed(headings: readonly MarkdownHeading[]): Listed {
  const named = headings.filter(({ text }) => text !== '');
  const [first, ...rest] = named;
  const all = first?.level === 1 && rest.every(({ level }) => level > 1) ? rest : named;
  const least = all.reduce((lowest, { level }) => Math.min(lowest, level), 6);
  let rows = all;
  for (let deepest = 5; rows.length > MOST && deepest >= least; deepest -= 1) {
    const fewer = rows.filter(({ level }) => level <= deepest);
    if (fewer.length < FEWEST) {
      break;
    }

    rows = fewer;
  }

  rows = rows.slice(0, MOST);
  return { rows, least, left: all.length - rows.length };
}

/** The row to mark: that of the heading in view, or of the last one before it that is listed. */
function markedIn(
  rows: readonly MarkdownHeading[],
  headings: readonly MarkdownHeading[],
  current: string | undefined,
): string | undefined {
  if (current === undefined || rows.some(({ id }) => id === current)) {
    return current;
  }

  const shown = new Set(rows.map(({ id }) => id));
  const at = headings.findIndex(({ id }) => id === current);
  return headings.slice(0, at + 1).findLast(({ id }) => shown.has(id))?.id;
}

const Row = memo(function Row({
  heading: { id, text },
  depth,
  isCurrent,
  onGo,
}: {
  readonly heading: MarkdownHeading;
  readonly depth: number;
  readonly isCurrent: boolean;
  readonly onGo: (id: string) => void;
}) {
  return (
    <li>
      <button
        type="button"
        role="link"
        className={styles.row}
        aria-current={isCurrent ? 'location' : undefined}
        data-ov-clip=""
        style={{ '--_depth': depth }}
        onClick={() => {
          onGo(id);
        }}
      >
        {text}
      </button>
    </li>
  );
});

/**
 * The headings of a `Markdown` document that is drawn elsewhere on the page. The one whose text is in view is marked, and a press scrolls the document to its heading. It takes the height it is given and scrolls by itself, so that the
 * current heading stays in sight. The list is one Tab stop, and the arrows move in it. Nothing is drawn while there is no heading to go to. Of more than 1,000 headings the deepest are left out, and the list says how many.
 * @category Navigation
 * @icon list
 */
export function Outline({ outline, label = 'Outline', ...rest }: OutlineProps) {
  const { headings, current } = useMarkdownHeadings(outline);
  const list = useRef<HTMLDivElement>(null);
  const { rows, least, left } = useMemo(() => listed(headings), [headings]);
  const marked = markedIn(rows, headings, current);
  useLayoutEffect(() => {
    const box = list.current;
    const row = box?.querySelector<HTMLElement>('[aria-current]');
    // Whoever moves in the list by keys or pointer is not taken elsewhere. The focus that a press leaves on a row is neither.
    if (!box || !row || box.matches(':hover') || box.querySelector(':focus-visible') !== null) {
      return;
    }

    // Not `scrollIntoView`, which would scroll the page around the list too.
    const view = box.getBoundingClientRect();
    const { top, bottom, height } = row.getBoundingClientRect();
    if (top < view.top + AROUND * height || bottom > view.bottom - AROUND * height) {
      box.scrollTop += (top + bottom - view.top - view.bottom) / 2;
    }
  }, [marked, rows]);
  if (rows.length === 0) {
    return null;
  }

  return (
    <nav {...dataAttributes(rest)} className={styles.root} aria-label={label}>
      <div className={styles.label} aria-hidden="true">
        {label}
      </div>
      <div ref={list} className={styles.list}>
        <RovingGroup label={label} kind="column">
          <ul>
            {rows.map((heading) => (
              <Row
                key={heading.id}
                heading={heading}
                depth={heading.level - least}
                isCurrent={heading.id === marked}
                onGo={outline.scrollTo}
              />
            ))}
          </ul>
        </RovingGroup>
        {left > 0 ? <p className={styles.left}>{`${left.toLocaleString('en-US')} more`}</p> : null}
      </div>
    </nav>
  );
}
