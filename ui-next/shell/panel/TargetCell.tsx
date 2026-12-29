import { ConnectionLabel } from '../ConnectionLabel';
import type { Subject } from './subject';
import styles from './TargetCell.module.css';

// The Target of a row of Problems or Operations: the words of what the row is about, cut with an ellipsis in a box that carries the clip marker (so the window's one tooltip says the whole name while it is cut), and, where the row
// is about a connection, the connection's tile before them. A row about a plugin has no tile: its Source says which.

export function TargetCell({
  name,
  subject,
}: {
  readonly name: string;
  readonly subject: Subject | undefined;
}) {
  return subject?.kind === 'connection' ? (
    <ConnectionLabel connection={{ plugin: subject.plugin, key: subject.connection, name }} />
  ) : (
    <span className={styles.name} data-ov-clip="">
      {name}
    </span>
  );
}
