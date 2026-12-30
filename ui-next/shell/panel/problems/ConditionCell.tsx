import { Icon, Status, tip } from '@omniviewdev/kit';
import { createContext, useContext } from 'react';
import styles from './Problems.module.css';
import type { Condition } from './types';
import { causeLabel, inTheList, RESOLVED_LABEL, ROLE_OF, snoozedWords, underIt } from './words';

/** What a press on the button of a line does. */
export const LineContext = createContext<((key: string) => void) | null>(null);

/**
 * The Condition cell: the severity's glyph and the source's own word, the kit's status, with the full sentence as its tooltip (a tip never alone carries a fact: design 13 R2, so the sentence is also in the cell, for a
 * screen reader, unless it is the word itself). The status is a direct child of the cell, where the table's own rules take it out of the line's baseline and keep the row 24 px high.
 */
export function ConditionCell({ condition }: { readonly condition: Condition }) {
  const toggle = useContext(LineContext);
  const { line, resolved, more } = condition;
  if (line !== undefined) {
    const words = (
      <>
        {condition.label}
        <span className={styles.lineText}>{line.text}</span>
      </>
    );
    return line.open === undefined ? (
      <span className={styles.clip} data-ov-clip="">
        {words}
      </span>
    ) : (
      <button
        type="button"
        tabIndex={0}
        className={styles.head}
        aria-expanded={line.open}
        onClick={(event) => {
          event.stopPropagation();
          toggle?.(condition.key);
        }}
      >
        <Icon name={line.open ? 'chevron-down' : 'chevron-right'} />
        {words}
      </button>
    );
  }

  const state =
    resolved ??
    (condition.state === 'snoozed' ? snoozedWords(condition.snoozedUntil) : condition.state);
  const said = state === undefined ? condition.title : `${condition.title} (${state})`;
  const status = (
    <Status
      role={ROLE_OF[condition.severity]}
      data-problem-member={
        condition.member === true ? (condition.deep === true ? 'deep' : '') : undefined
      }
      {...tip(said)}
    >
      {condition.state === undefined ? condition.label : `${condition.label} (${condition.state})`}
    </Status>
  );
  // What stands beside the word is never cut: the word gives way to it.
  // Where nothing is listed under it, of a muted cause or a resolved one, the count is quiet.
  const quiet =
    condition.under === undefined ? null : (
      <span
        className={styles.under}
        {...tip(underIt(condition.under))}
      >{`${String(condition.under)} under it`}</span>
    );
  const count =
    condition.group?.under === true && resolved === undefined ? (
      <span
        className={styles.count}
        data-severity={condition.group.worst ?? condition.severity}
        {...tip(underIt(condition.group.count))}
      >{`${String(condition.group.count)} under it`}</span>
    ) : (
      (quiet ??
      (condition.inList !== undefined && resolved === undefined ? (
        <span
          className={styles.cause}
          {...tip(inTheList(condition.inList))}
        >{`${String(condition.inList)} in the list`}</span>
      ) : null))
    );
  const cause =
    condition.cause !== undefined && condition.member !== true && resolved === undefined ? (
      <span
        className={styles.cause}
        {...tip(causeLabel(condition.cause))}
      >{`\u21b3 ${condition.cause.name}`}</span>
    ) : null;
  return (
    <>
      {resolved === undefined ? (
        count === null && cause === null ? (
          status
        ) : (
          <span className={styles.beside}>
            <span className={styles.word}>{status}</span>
            {count}
            {cause}
          </span>
        )
      ) : (
        // When it resolved is never cut: how often gives way first, then the word.
        <span className={styles.gone}>
          <span className={styles.word}>{status}</span>
          {quiet}
          <span className={styles.description}>{RESOLVED_LABEL}</span>
          <span className={styles.when}>{resolved}</span>
          {more === undefined ? null : <span className={styles.more}>{more}</span>}
        </span>
      )}
      {condition.title === condition.label ? null : (
        <span className={styles.description}>{condition.title}</span>
      )}
    </>
  );
}
