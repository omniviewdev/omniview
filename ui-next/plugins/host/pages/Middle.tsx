import type { ReactNode } from 'react';
import styles from './Middle.module.css';

/** The place of a state that is all a page shows. */
export function Middle({ children }: { readonly children: ReactNode }) {
  return <div className={styles.root}>{children}</div>;
}
