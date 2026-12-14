import type { ReactElement, ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './SectionGrid.module.css';

export type SectionGridSection = {
  /** Keys the section: unique among the sections. */
  readonly id: string;
  /** What the section is (a `SectionCard`, a table, a chart), drawn in a cell of its own. A section with nothing to draw (null, false or an empty string) takes no cell and leaves no gap. */
  readonly content: ReactNode;
  /** `full` takes the whole row, whatever the number of columns, between the sections before it and the ones after. Absent: the section takes one column of a row that it shares with its neighbours. */
  readonly span?: 'full' | undefined;
};

export type SectionGridProps = {
  readonly sections: readonly SectionGridSection[];
} & DataAttributes;

/** A node that draws something: not absent, null, false or an empty string. */
const drawn = (node: ReactNode) => node !== undefined && node !== null && node !== false && node !== '';

/** The sections in order, grouped in runs: each run is the sections that take one column and stand next to one another, and a section that takes the whole row is a group of its own. */
function groupsOf(sections: readonly SectionGridSection[]): ReadonlyArray<readonly SectionGridSection[]> {
  const groups: SectionGridSection[][] = [];
  for (const section of sections) {
    const last = groups.at(-1);
    if (section.span === 'full' || last === undefined || last[0]?.span === 'full') {
      groups.push([section]);
    } else {
      last.push(section);
    }
  }

  return groups;
}

function Cell({ section }: { readonly section: SectionGridSection }) {
  return (
    <div className={styles.section} data-ov-part="section" data-ov-section={section.id} data-ov-span={section.span}>
      {section.content}
    </div>
  );
}

/**
 * The sections of a page laid out in as many columns as the width holds: the sections that take one column share the width in columns of 20 rem at the least (one column where the place is narrower than that, so the sections stack), and a
 * section that takes the whole row stands on a row of its own between them. The sections that stand next to one another share the row equally, so two of them split the width in half and three in thirds, rather than leave a column empty. The
 * order is the order of the sections in both directions, so reading, Tab and layout agree. A section is as high as it is: sections are not stretched to the height of the tallest in their row. It draws no edge and no fill: the sections are
 * `SectionCard`s, tables and the like, which have theirs. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Layout
 */
export function SectionGrid({ sections, ...rest }: SectionGridProps): ReactElement {
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="section-grid">
      {groupsOf(sections.filter((section) => drawn(section.content))).map((group) =>
        group[0]?.span === 'full' ? (
          <Cell key={group[0].id} section={group[0]} />
        ) : (
          <div key={group[0]?.id} className={styles.run} data-ov-part="run">
            {group.map((section) => (
              <Cell key={section.id} section={section} />
            ))}
          </div>
        ),
      )}
    </div>
  );
}
