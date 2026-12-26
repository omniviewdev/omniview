import { Status, tip } from '@omniviewdev/kit';
import styles from './Problems.module.css';
import type { Condition } from './types';
import { ROLE_OF } from './words';

/**
 * The Condition cell: the severity's glyph and the source's own word, the kit's status, with the full sentence as its tooltip (a tip never alone carries a fact: design 13 R2, so the sentence is also in the cell, for a
 * screen reader, unless it is the word itself). The status is a direct child of the cell, where the table's own rules take it out of the line's baseline and keep the row 24 px high.
 */
export function ConditionCell({ condition }: { readonly condition: Condition }) {
  if (condition.line !== undefined) {
    return (
      <span className={styles.clip} data-ov-clip="">
        {condition.label}
        <span className={styles.line}>{condition.line}</span>
      </span>
    );
  }

  // When it resolved stands where the state of an open one does.
  const state = condition.resolved ?? condition.state;
  const status = (
    <Status role={ROLE_OF[condition.severity]} data-problem-member={condition.member === true ? '' : undefined} {...tip(state === undefined ? condition.title : `${condition.title} (${state})`)}>
      {state === undefined ? condition.label : `${condition.label} (${state})`}
    </Status>
  );
  return (
    <>
      {condition.resolved === undefined ? status : <span className={styles.gone}>{status}</span>}
      {condition.title === condition.label ? null : <span className={styles.description}>{condition.title}</span>}
    </>
  );
}
