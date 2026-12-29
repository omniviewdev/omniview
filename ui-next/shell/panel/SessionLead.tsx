import { isIconName, type IconName } from '@omniviewdev/kit';
import type { SessionItem, SessionState } from '../core/panel';
import { SessionGlyph } from '../SubjectGlyph';
import { useToolItem } from './hooks';
import styles from './Header.module.css';

/** What the lead slot draws while a session is not steady (ch16 S116): the loader while it starts, an info mark when it ended, the error mark when it failed. A running session shows its tool's glyph. */
const STATE_GLYPHS: Readonly<Record<Exclude<SessionState, 'running'>, IconName>> = {
  starting: 'loader',
  ended: 'status-info',
  failed: 'status-error',
};

const FALLBACK_GLYPH = 'box';

/** The lead slot of a session, in its tab and in the list of all sessions. */
export function SessionLead({ item }: { readonly item: SessionItem }) {
  const tool = useToolItem(item.tool);
  const stateGlyph = item.state === 'running' ? undefined : STATE_GLYPHS[item.state];
  const toolGlyph = tool !== undefined && isIconName(tool.icon) ? tool.icon : FALLBACK_GLYPH;
  return (
    <span
      className={styles.lead}
      data-shell-part="sessionLead"
      data-state={item.state === 'running' ? undefined : item.state}
    >
      <SessionGlyph icon={stateGlyph ?? toolGlyph} subject={item.subject} />
    </span>
  );
}
