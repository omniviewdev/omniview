import { memo, useLayoutEffect, useRef } from 'react';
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

/** The one heading of the first level at the top is the name of the document, which the page says already. */
function listed(headings: readonly MarkdownHeading[]): readonly MarkdownHeading[] {
  const [first, ...rest] = headings;
  return first?.level === 1 && rest.every(({ level }) => level > 1) ? rest : headings;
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
 * current heading stays in sight. The list is one Tab stop, and the arrows move in it. Nothing is drawn while there is no heading to go to.
 * @category Navigation
 * @icon list
 */
export function Outline({ outline, label = 'Outline', ...rest }: OutlineProps) {
  const { headings, current } = useMarkdownHeadings(outline);
  const list = useRef<HTMLDivElement>(null);
  const rows = listed(headings);
  useLayoutEffect(() => {
    const box = list.current;
    const row = box?.querySelector<HTMLElement>('[aria-current]');
    // Whoever moves in the list by keys or pointer is not taken elsewhere.
    if (!box || !row || box.matches(':hover, :focus-within')) {
      return;
    }

    // Not `scrollIntoView`, which would scroll the page around the list too.
    const view = box.getBoundingClientRect();
    const { top, bottom, height } = row.getBoundingClientRect();
    if (top < view.top + AROUND * height || bottom > view.bottom - AROUND * height) {
      box.scrollTop += (top + bottom - view.top - view.bottom) / 2;
    }
  }, [current, headings]);
  if (rows.length === 0) {
    return null;
  }

  const least = Math.min(...rows.map(({ level }) => level));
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
                isCurrent={heading.id === current}
                onGo={outline.scrollTo}
              />
            ))}
          </ul>
        </RovingGroup>
      </div>
    </nav>
  );
}
