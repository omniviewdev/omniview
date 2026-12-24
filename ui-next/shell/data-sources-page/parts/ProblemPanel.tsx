import { Disclosure, KeyValue, StatusMark } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './ProblemPanel.module.css';

export type ProblemFact = { readonly label: string; readonly value: string };

export type ProblemPanelProps = {
  /** `error` (the default) for a source that does not work, `warning` for one that needs a look. */
  readonly tone?: 'error' | 'warning' | undefined;
  /** What is wrong, on one line: it holds the name of the source. */
  readonly title: string;
  /** The host's own sentence: since when, what stopped, what to do. It wraps. */
  readonly children?: string | undefined;
  /** What to do about it: a `Button` or two. */
  readonly actions?: ReactNode;
  /** What is known about it, behind "Details". */
  readonly facts?: readonly ProblemFact[] | undefined;
  /** Announces the panel: `alert` for a problem that appears after an action. */
  readonly live?: 'alert' | 'status' | undefined;
};

/** A problem of a source in a box of its tone: a title, a sentence, what to do, and the facts held back. A failure with no facts inside another part is a `Notice`. */
export function ProblemPanel({ tone = 'error', title, children, actions, facts, live }: ProblemPanelProps) {
  return (
    <div className={styles.root} data-ov-tone={tone} role={live}>
      <StatusMark role={tone === 'error' ? 'error' : 'attention'} />
      <div className={styles.body}>
        <strong className={styles.title} data-ov-clip="">
          {title}
        </strong>
        {children === undefined || children === '' ? null : <span className={styles.line}>{children}</span>}
        {facts === undefined || facts.length === 0 ? null : (
          <Disclosure title="Details" level={4}>
            <KeyValue
              labelWidth={130}
              rows={facts.map((fact) => ({
                label: fact.label,
                value: (
                  <span className={styles.value} data-ov-clip="">
                    {fact.value}
                  </span>
                ),
              }))}
            />
          </Disclosure>
        )}
      </div>
      {actions === undefined ? null : <div className={styles.actions}>{actions}</div>}
    </div>
  );
}
