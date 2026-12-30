import { Status } from '@omniviewdev/kit';
import type { HomeConnectionRow } from './Home';
import styles from './Home.module.css';

/** The state of a connection, in a mark and a word. */
export const StateOf = ({ row }: { readonly row: HomeConnectionRow }) => (
  <span className={styles.line} data-ov-clip="">
    <Status role={row.role}>{row.word}</Status>
  </span>
);
