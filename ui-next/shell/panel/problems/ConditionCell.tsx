import { Status, tip } from '@omniviewdev/kit';
import styles from './Problems.module.css';
import type { Condition } from './types';
import { ROLE_OF } from './words';

/**
 * The Condition cell: the severity's glyph and the source's own word, the kit's status, with the full sentence as its tooltip (a tip never alone carries a fact: design 13 R2, so the sentence is also in the cell, for a
 * screen reader, unless it is the word itself). The status is a direct child of the cell, where the table's own rules take it out of the line's baseline and keep the row 24 px high.
 */
export function ConditionCell({ condition }: { readonly condition: Condition }) {
  return (
    <>
      <Status role={ROLE_OF[condition.severity]} data-problem-member={condition.member === true ? '' : undefined} {...tip(condition.title)}>
        {condition.state === undefined ? condition.label : `${condition.label} (${condition.state})`}
      </Status>
      {condition.title === condition.label ? null : <span className={styles.description}>{condition.title}</span>}
    </>
  );
}
