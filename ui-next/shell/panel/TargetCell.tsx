import { ResourceGlyph, type IconName } from '@omniviewdev/kit';
import { connectionVisualKey } from '@omniviewdev/runtime/ui/v2';
import type { Subject } from './subject';
import styles from './TargetCell.module.css';

// The Target of a row of Problems or Operations: the words of what the row is about, cut with an ellipsis in a box that carries the clip marker (so the window's one tooltip says the whole name while it is cut), and, where the row
// is about a connection, the connection's glyph before them. The glyph is what the window's visual store draws for that connection (`conn:` key of the plugin it belongs to: a picture or a glyph and a tone a pack or a rule of the
// person's gave it), and the server until the store says. A row about a plugin has no glyph: its Source says which. A row that is of one of several connections says that connection's name after the target.

/** The glyph a connection has until the window's visual store has one for it: the one the plugins draw a connection as. */
const CONNECTION_GLYPH: IconName = 'server';

export function TargetCell({ name, connection, subject }: { readonly name: string; readonly connection?: string | undefined; readonly subject: Subject | undefined }) {
  const named = (
    <span className={styles.name} data-ov-clip="">
      {name}
    </span>
  );
  // In a box of its own, cut apart from the name, so that a long name does not take the connection's out of the cell.
  const words = connection === undefined ? named : (
    <span className={styles.target}>
      {named}
      <span className={styles.connection} data-ov-clip="">
        {connection}
      </span>
    </span>
  );
  if (subject?.kind !== 'connection') {
    return words;
  }

  return (
    <span className={styles.target}>
      <span className={styles.glyph}>
        <ResourceGlyph visual={connectionVisualKey(subject.plugin, subject.connection)} fallback={CONNECTION_GLYPH} size={16} label={name} />
      </span>
      {words}
    </span>
  );
}
