import { RovingGroup } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './ToolColumn.module.css';

type ToolColumnProps = {
  /** Names the toolbar: what its commands are for ("Operations tools"). */
  readonly label: string;
  /** The tool's commands: the kit's icon commands, in the order they stand. */
  readonly children: ReactNode;
};

/**
 * The column of a tool's commands at the left of its body (the mock's `.panel__tools`, shell-regions.js 314-320: `role="toolbar" aria-orientation="vertical"`, 40 px wide, its 28 px commands 4 px apart and 4 px under the body's top), as the Logs and
 * Terminal tools draw theirs. The commands are one Tab stop with the arrows of a column; the body's content is the box beside it, and a tool with no command draws no column.
 */
export function ToolColumn({ label, children }: ToolColumnProps) {
  return (
    <div className={styles.tools}>
      <RovingGroup label={label} kind="column" role="toolbar" gap={4} align="center">
        {children}
      </RovingGroup>
    </div>
  );
}
