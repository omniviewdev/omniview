import { useId, type ReactNode } from 'react';
import { StatusMark } from '@omniviewdev/kit';
import type { Standing } from '../model';
import { GivesStrip, type Gives } from './GivesStrip';
import styles from './SourceCard.module.css';
import { SourceMark } from './SourceMark';

type Props = {
  readonly name: string;
  readonly address: string;
  readonly icon: string;
  readonly standing: Standing;
  /** Which plugin an installed plugin's source is from. */
  readonly maker?: string | undefined;
  readonly gives: readonly Gives[];
  readonly users: ReactNode;
  readonly onOpen: () => void;
};

/** One saved source as a card, which opens it. */
export function SourceCard({ name, address, icon, standing, maker, gives, users, onOpen }: Props) {
  const id = useId();
  const bad = standing.role === 'error' || standing.role === 'attention';
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.root}
      aria-labelledby={`${id}-name`}
      aria-describedby={`${id}-address ${id}-state ${id}-users${maker === undefined ? '' : ` ${id}-maker`}`}
      onClick={onOpen}
    >
      <span className={styles.head}>
        <SourceMark icon={icon} status={bad ? standing.role : undefined} />
        <span className={styles.names}>
          <strong id={`${id}-name`} className={styles.line} data-ov-clip="">
            {name}
          </strong>
          <span id={`${id}-address`} className={styles.muted} data-ov-clip="">
            {address}
          </span>
          {maker === undefined ? null : (
            <span id={`${id}-maker`} className={styles.muted} data-ov-clip="">
              {maker}
            </span>
          )}
        </span>
      </span>
      <span id={`${id}-state`} className={styles.state}>
        <StatusMark role={standing.role} />
        {standing.word}
      </span>
      <span className={styles.foot}>
        <GivesStrip gives={gives} />
        <span id={`${id}-users`} className={styles.users} data-ov-clip="">
          {users}
        </span>
      </span>
    </button>
  );
}
