import { IconButton, RovingGroup, tip } from '@omniviewdev/kit';
import { hidePanel, togglePanelMaximized } from './focus';
import { usePanel } from './context';
import { useActiveTool, useOpen, useSessionIds, useToolItem } from './hooks';
import { useRef } from 'react';
import { useMaybeNotices } from '../notices/context';
import { StripListSeat } from '../StripListSeat';
import styles from './Header.module.css';
import { NewSession, SessionTabs } from './SessionTabs';
import { ToolTabs } from './ToolTabs';
import { useCommandChord } from '../chords/useKeymap';
import type { Platform } from '../core/chords';

type PanelHeaderProps = {
  readonly prefix: string;
  /** The id of the body region the tabs switch. */
  readonly controls: string;
  readonly platform: Platform;
  readonly maximized: boolean;
};

// The list of all sessions and its button, read once there are tabs that could be out of view.
const loadAllSessions = async () => (await import('../stripLists')).AllSessions;

/**
 * The panel's header, one row of 34 px (ch16 S113): the tools, the sessions of the tool on screen, and at the end, where nothing moves them, the list of all sessions while some have no room, the `+` that starts one, and what maximizes and hides the panel. It
 * reads which tool is on screen and which sessions it has, and nothing of a session: a session changing state renders its own tab.
 */
export function PanelHeader({ prefix, controls, maximized, platform }: PanelHeaderProps) {
  const { store, newSessionOf } = usePanel();
  const open = useOpen();
  const tool = useActiveTool();
  const sessions = useSessionIds(tool);
  const add = tool === null ? undefined : newSessionOf(tool);
  const scroller = useRef<HTMLDivElement>(null);
  const label = useToolItem(tool ?? '')?.label ?? 'Tool';
  const say = useMaybeNotices()?.announcer.polite.announce;
  const maximize = useCommandChord('host.panel.maximize', { platform, native: true });
  const toggle = useCommandChord('host.panel.toggle', { platform, native: true });
  return (
    <div className={styles.header} data-shell-part="panelHeader">
      <ToolTabs prefix={prefix} controls={controls} />
      {tool === null || (sessions.length === 0 && add === undefined) ? null : (
        <span className={styles.separator} aria-hidden="true" data-shell-part="panelSeparator" />
      )}
      {tool === null || sessions.length === 0 ? (
        <span className={styles.sessions} />
      ) : (
        <div className={styles.sessions} data-shell-part="panelSessions">
          <SessionTabs tool={tool} prefix={prefix} controls={controls} scroller={scroller} />
        </div>
      )}
      {tool === null || sessions.length < 2 ? null : (
        <StripListSeat
          key={tool}
          scroller={scroller}
          ids={sessions}
          what={`the list of all ${label} sessions`}
          load={loadAllSessions}
          given={{ tool, label }}
          say={say}
        />
      )}
      {add === undefined ? null : (
        <NewSession
          label={add.label}
          where={add.where}
          onStart={add.start}
          // A closed panel stays mounted, and asks the tool, and the tool the host, for nothing.
          {...(add.menu === undefined || !open ? {} : { menu: add.menu })}
        />
      )}
      <div className={styles.actions} data-shell-part="panelActions">
        <RovingGroup label="Panel actions" gap={4}>
          <IconButton
            icon={maximized ? 'minimize-2' : 'maximize-2'}
            label="Maximize panel"
            pressed={maximized}
            variant="ghost"
            {...tip(
              `${maximized ? 'Restore panel size' : 'Maximize panel'}${maximize === undefined ? '' : `\n${maximize.text}`}`,
            )}
            onClick={() => {
              togglePanelMaximized(store);
            }}
          />
          <IconButton
            icon="chevron-down"
            label="Hide panel"
            variant="ghost"
            data-shell-part="panelHide"
            data-shell-focus={tool === null ? '' : undefined}
            {...tip(`Hide panel${toggle === undefined ? '' : `\n${toggle.text}`}`)}
            onClick={() => {
              hidePanel(store);
            }}
          />
        </RovingGroup>
      </div>
    </div>
  );
}
