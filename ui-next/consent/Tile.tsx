import { Avatar } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { ConnectionTile } from '../../consent-ui/ConsentPage';
import styles from './ActionConfirm.module.css';

/** The name of a connection beside its tile, as the host sent that with the question: this window has no visual store. Without a tile the name stands as it is. */
export function Tiled({
  tile,
  name,
  children,
}: {
  readonly tile: ConnectionTile | undefined;
  readonly name: string;
  readonly children: ReactNode;
}): ReactNode {
  if (tile === undefined) {
    return children;
  }

  const { mask, ...look } = tile;
  return (
    <span className={styles.tiled}>
      <Avatar
        // oxlint-disable-next-line kit/no-hand-made-identity -- this window has no visual store, and the look is the one that was sent
        identity={{ visual: '', name }}
        size={16}
        preview={{ ...look, mode: mask === true ? 'mask' : 'image' }}
      />
      {children}
    </span>
  );
}
