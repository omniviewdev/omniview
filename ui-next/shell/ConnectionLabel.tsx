import { Avatar } from '@omniviewdev/kit';
import { connectionIdentity, type NamedConnection } from '@omniviewdev/runtime/ui/v2';
import styles from './ConnectionLabel.module.css';

/** A connection in a cell or a line of a row: its tile and its name, which is cut with an ellipsis in the box that carries the clip marker (the window's one tooltip says it whole while it is cut). */
export function ConnectionLabel({
  connection,
  more = '',
}: {
  readonly connection: NamedConnection;
  /** What follows the name on its line. */
  readonly more?: string | undefined;
}) {
  return (
    <span className={styles.root}>
      <Avatar identity={connectionIdentity(connection)} size={16} />
      <span className={styles.name} data-ov-clip="">
        {`${connection.name}${more}`}
      </span>
    </span>
  );
}
