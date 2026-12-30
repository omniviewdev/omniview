import { Avatar } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { ConnectionEnvironment, ConnectionTile } from '../../consent-ui/ConsentPage';
import { Plate, PlateInWords } from '../shell/Plate';
import styles from './ActionConfirm.module.css';

/** The name of a connection between its tile and the word of its environment, as the host sent both with the question: this window has no store of either. Without them the name stands as it is. */
export function Tiled({
  tile,
  environment,
  name,
  brief = false,
  children,
}: {
  readonly tile: ConnectionTile | undefined;
  readonly environment: ConnectionEnvironment | undefined;
  readonly name: string;
  /** On one line with others: why the word may not hold is in its tip. */
  readonly brief?: boolean | undefined;
  readonly children: ReactNode;
}): ReactNode {
  if (tile === undefined && environment === undefined) {
    return children;
  }

  const { mask, ...look } = tile ?? {};
  const Word = brief ? Plate : PlateInWords;
  return (
    <span className={styles.tiled}>
      {tile === undefined ? null : (
        <Avatar
          // oxlint-disable-next-line kit/no-hand-made-identity -- this window has no visual store, and the look is the one that was sent
          identity={{ visual: '', name }}
          size={16}
          preview={{ ...look, mode: mask === true ? 'mask' : 'image' }}
        />
      )}
      <span className={brief ? styles.beside : styles.named}>
        {children}
        {/* A space of its own: the name and the word are read as two. */}
        {environment === undefined ? null : ' '}
        <Word
          environment={environment && { production: undefined, doubt: undefined, ...environment }}
        />
      </span>
    </span>
  );
}
