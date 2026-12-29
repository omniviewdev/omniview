import {
  Icon,
  IconButton,
  Text,
  hoverCard,
  hoverCardAnchor,
  menuTrigger,
  tip,
  useMenu,
  type MenuItem,
} from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import { CutParts } from '../CutName';
import { useCommandChord } from '../chords/useKeymap';
import { TITLE_MAX, type SessionId, type ToolId } from '../core/panel';
import { useTabLabels } from '../labels';
import { useMaybeNotices } from '../notices/context';
import { StripListSeat } from '../StripListSeat';
import { useTablist } from '../tablist';
import { useTabs } from '../tabs/context';
import { askBodyFocus } from './bodyFocus';
import { usePanel } from './context';
import type { PanelNewSessionMenu } from './host';
import { focusTab } from './focus';
import {
  pageContextOf,
  useActiveSession,
  useSessionIds,
  useSessionItem,
  useSessionMark,
  useToolItem,
} from './hooks';
import styles from './Header.module.css';
import { useRenaming } from './renaming';
import { SessionLead } from './SessionLead';
import { SessionRename } from './SessionRename';
import { sessionName, sessionTabId } from './words';

// The list of all sessions and its button, read once there are tabs that could be out of view.
const loadAllSessions = async () => (await import('../stripLists')).AllSessions;

type SessionTabProps = {
  readonly id: SessionId;
  readonly stop: boolean;
  readonly selected: boolean;
  readonly controls: string;
  readonly prefix: string;
  /** The id of the strip's menu, which the tab is a context trigger of. */
  readonly menu: string;
  /** The name is being edited: the tab draws the field in place of its button. */
  readonly renaming: boolean;
  readonly onRenamed: (id: SessionId, title: string | null, refocus: boolean) => void;
  /** Starts the rename of this tab (a double click, F2). */
  readonly onRename: (id: SessionId) => void;
};

/**
 * One session tab (ch16 S113, SCT1): the anatomy of a document tab. ONE 16 px lead slot (the tool's glyph, or the session's state while it is not steady), 4 px, the name as a head that
 * gives way with an end ellipsis and a tail that keeps its end (a generated suffix, an ordinal), then the muted scope, which CSS never cuts, since the part that was cut could be the one that tells two places apart: a long one is cut by the model (`SessionItem.cut`), which keeps that part, and so is a long name (`SessionItem.short`) but for the only one of a strip (`data-lone`). Nothing is measured. The scope says where
 * the session is, only when that could be mistaken (the model's `SessionItem.scope`). The accessible name is the words the tab draws and the state, so it
 * holds the visible text (WCAG 2.5.3, axe's `label-content-name-mismatch`): the name and the scope are two parts the layout sets 4 px apart, and the DOM keeps them apart with a space the flex row does not
 * draw, so the text a tool reads off the tab is `title scope`, as the name says it, and not the two words run together. The card (hover and keyboard focus, SCD1) takes the place of a plain-text
 * tooltip. The close control is the pointer's, as the document tab's is: a tablist owns tabs and nothing else, so it is hidden from the accessibility tree and out of the tab order, and the keyboard
 * closes a session with Delete.
 */
function SessionTab({
  id,
  stop,
  selected,
  controls,
  prefix,
  menu,
  renaming,
  onRenamed,
  onRename,
}: SessionTabProps) {
  const { store } = usePanel();
  const item = useSessionItem(id);
  const mark = useSessionMark(id);
  const labels = useTabLabels();
  if (item === undefined) {
    return null;
  }

  if (renaming) {
    return (
      <div
        className={styles.sessionItem}
        data-tab-id={id}
        data-selected={selected ? '' : undefined}
        data-shell-part="sessionTab"
      >
        <SessionRename
          title={item.title}
          onDone={(title, refocus) => {
            onRenamed(id, title, refocus);
          }}
        />
      </div>
    );
  }

  return (
    <div
      className={styles.sessionItem}
      data-tab-id={id}
      data-selected={selected ? '' : undefined}
      data-lone={
        item.short === undefined && item.scope === '' && item.title.length > TITLE_MAX
          ? ''
          : undefined
      }
      data-shell-part="sessionTab"
      data-labels={labels === 'full' ? undefined : labels}
      data-ov-menu-label={`Actions for ${item.name}`}
      {...menuTrigger(menu, id, 'context')}
      {...hoverCardAnchor()}
    >
      <button
        type="button"
        role="tab"
        id={sessionTabId(prefix, id)}
        className={styles.sessionTab}
        aria-selected={selected}
        data-ov-menu-label={`Actions for ${item.name}`}
        {...menuTrigger(menu, id, 'context')}
        aria-controls={controls}
        aria-keyshortcuts="F2 Delete"
        aria-label={mark === undefined ? sessionName(item) : `${sessionName(item)}, ${mark.label}`}
        tabIndex={stop ? 0 : -1}
        data-tab-id={id}
        {...hoverCard(id, { arrow: 'down' })}
        onClick={(event) => {
          // WebKit does not necessarily focus a clicked button. Keep a stop
          // while the selected session connects, even from a page field.
          event.currentTarget.focus();
          store.activateSession(id);
          // Choosing a session by pressing is wanting to work in it: the keyboard goes into its body (./bodyFocus.ts), which takes it when it can.
          askBodyFocus(store, id);
        }}
        onDoubleClick={() => {
          onRename(id);
        }}
        onKeyDown={(event) => {
          if (
            event.key === 'F2' &&
            !event.altKey &&
            !event.ctrlKey &&
            !event.metaKey &&
            !event.shiftKey
          ) {
            event.preventDefault();
            onRename(id);
          }
        }}
        onAuxClick={(event) => {
          if (event.button === 1) {
            event.preventDefault();
            store.closeSession(id);
          }
        }}
        onMouseDown={(event) => {
          // The middle button would start the browser's autoscroll before it closes the session.
          if (event.button === 1) {
            event.preventDefault();
          }
        }}
      >
        <SessionLead item={item} />
        {labels === 'icon' ? null : (
          <span className={styles.sessionLabel} data-shell-part="sessionLabel" dir="auto">
            <span className={styles.sessionTitle}>
              <span className={styles.sessionHead} data-shell-part="sessionHead">
                <Text>
                  {item.short === undefined ? item.head : <CutParts parts={item.short} />}
                </Text>
              </span>
              {item.short !== undefined || item.tail === '' ? null : (
                <span className={styles.sessionTail} data-shell-part="sessionTail">
                  <Text>{item.tail}</Text>
                </span>
              )}
            </span>
            {item.scope === '' ? null : (
              <>
                {' '}
                <span className={styles.sessionScope} data-shell-part="sessionScope">
                  <Text variant="caption" tone="muted">
                    {item.cut === undefined ? item.scope : <CutParts parts={item.cut} />}
                  </Text>
                </span>
              </>
            )}
          </span>
        )}
        {mark === undefined ? null : (
          <span className={styles.sessionMark} data-shell-part="sessionMark" />
        )}
      </button>
      <button
        type="button"
        className={styles.sessionClose}
        data-shell-part="sessionClose"
        tabIndex={-1}
        aria-hidden="true"
        {...tip(`Close ${item.name}`)}
        onClick={() => {
          store.closeSession(id);
        }}
      >
        <Icon name="close" />
      </button>
    </div>
  );
}

type SessionTabsProps = {
  readonly tool: ToolId;
  readonly prefix: string;
  /** The id of the region the tabs switch. */
  readonly controls: string;
};

/**
 * The session tabs of the tool on screen, "<Tool> sessions" (S113): a scroller of faces, one tab stop, the keyboard contract of every strip of the shell (`useTablist`), Alt+Shift with an arrow, Home or End (or a drag with the pointer) moves a session within the strip, Delete closes the
 * session and hands the focus to its neighbour; the last session has none, and the focus goes to the tool's own tab (as the close chord does, `usePanelChords`) and not to the document, the
 * tab that had it being gone. It scrolls sideways only and keeps each tab's width: a strip squeezed to a minimum width is illegible (SCT1).
 */
export function SessionTabs({ tool, prefix, controls }: SessionTabsProps) {
  const { store, stopOf, terminalMenu } = usePanel();
  const pages = useTabs();
  const label = useToolItem(tool)?.label ?? 'Tool';
  const ids = useSessionIds(tool);
  const active = useActiveSession(tool);
  // The rename of a tab is asked for from the tab (a double click, F2, the menu) and from the tool's own toolbar (the Terminal's Rename session): one request for the window, which the strip draws.
  const renames = useRenaming();
  const renaming = useSyncExternalStore(renames.subscribe, renames.current);
  const rename = (id: SessionId): void => {
    if (store.getSnapshot().sessions[id]?.held !== true) {
      renames.request(id);
    }
  };

  const say = useMaybeNotices()?.announcer.polite.announce;
  const closeShortcut = useCommandChord('host.panel.session.close', { native: true })?.text;
  const close = (id: SessionId): boolean => {
    const closed = store.closeSession(id);
    if (closed.status === 'done' && closed.active === null) {
      focusTab('panelTools', tool);
    }

    return closed.status === 'done';
  };

  // One menu for the strip, keyed by the session it opened on (docs/ui-next/status/kit-menus.md). Every close is the panel's own `closeSession`: a terminal that runs something asks first, one question at a time.
  const menu = useMenu((key) => {
    const at = key === undefined ? -1 : ids.indexOf(key);
    if (key === undefined || at < 0) {
      return null;
    }

    const closing = (
      id: string,
      text: string,
      set: readonly SessionId[],
      none: string,
    ): MenuItem => ({
      kind: 'action',
      id,
      label: text,
      disabled: set.length === 0 ? none : false,
      onSelect: () => {
        for (const one of set) {
          store.closeSession(one);
        }
      },
    });
    // Read when asked and again when chosen: a session that failed or ended while the menu was open is not stopped, which would overwrite what it says.
    const stoppable = (id: SessionId): boolean =>
      stopOf?.(id) !== undefined &&
      ['starting', 'running'].includes(store.getSnapshot().sessions[id]?.state ?? '');
    const items: MenuItem[] = [
      {
        kind: 'action',
        id: 'rename',
        label: 'Rename session…',
        disabled:
          store.getSnapshot().sessions[key]?.held === true
            ? 'The plugin was unloaded: this session stays as it is until it is closed.'
            : false,
        onSelect: () => {
          rename(key);
        },
      },
      ...(stopOf === undefined
        ? []
        : [
            {
              kind: 'action' as const,
              id: 'stop',
              label: 'Stop session',
              disabled: stoppable(key) ? false : "The session isn't running.",
              onSelect: () => {
                if (stoppable(key)) {
                  stopOf(key)?.();
                }
              },
            },
          ]),
      { kind: 'separator', id: 'close-group' },
      {
        kind: 'action',
        id: 'close',
        label: 'Close session',
        shortcut: closeShortcut,
        onSelect: () => {
          // The menu gave the focus back to the tab it opened on, which this takes away: the focus goes to the session on screen next, as a close from the keyboard hands it to the neighbour.
          if (close(key)) {
            const next = store.selectors.activeSession(store.getSnapshot(), tool);
            if (next !== null) {
              focusTab('sessionTabs', next);
            }
          }
        },
      },
      closing(
        'close-others',
        'Close other sessions',
        ids.filter((one) => one !== key),
        'There are no other sessions',
      ),
      closing(
        'close-right',
        'Close sessions to the right',
        ids.slice(at + 1),
        'There are no sessions to the right',
      ),
      closing(
        'close-left',
        'Close sessions to the left',
        ids.slice(0, at),
        'There are no sessions to the left',
      ),
    ];
    return terminalMenu?.(key, 'session-tab', items) ?? items;
  }, ids);
  // The strip says where the session went, as the page strip does (ch16 S45).
  const onMove = (id: SessionId, to: number): boolean => {
    if (store.reorderSession(id, to).status !== 'done') {
      return false;
    }

    const state = store.getSnapshot();
    say?.(
      `${store.selectors.sessionItem(state, id, pageContextOf(pages))?.name ?? ''} moved to position ${String(store.selectors.sessionIds(state, tool).indexOf(id) + 1)} of ${String(ids.length)}`,
    );
    return true;
  };

  const { ref, stop, handlers } = useTablist({ ids, selected: active, onClose: close, onMove });
  if (ids.length === 0) {
    return null;
  }

  return (
    <>
      <div
        ref={ref}
        className={styles.sessionList}
        role="tablist"
        tabIndex={-1}
        aria-label={`${label} sessions`}
        data-shell-part="sessionTabs"
        {...handlers}
      >
        {ids.map((id) => (
          <SessionTab
            key={id}
            id={id}
            stop={id === stop}
            selected={id === active}
            controls={controls}
            prefix={prefix}
            menu={menu}
            renaming={id === renaming}
            onRename={rename}
            onRenamed={(session, title, refocus) => {
              renames.clear();
              // A field left as it was reports nothing (`SessionRename`): any other value is the person's, an empty one clears their name.
              if (title !== null) {
                store.renameSession(session, title);
              }

              if (refocus) {
                focusTab('sessionTabs', session);
              }
            }}
          />
        ))}
      </div>
      {ids.length > 1 ? (
        <StripListSeat
          scroller={ref}
          ids={ids}
          what={`the list of all ${label} sessions`}
          load={loadAllSessions}
          given={{ tool, label }}
          say={say}
        />
      ) : null}
    </>
  );
}

/**
 * The `+` of a tool that can start a session: a ghost icon button, last in the strip, which starts the tool's default. A tool that offers a choice of what to start (the Terminal tool's shells) has an arrow beside it, which
 * opens the choice on the window's menu host; a tool whose choice is empty draws no arrow.
 */
export function NewSession({
  label,
  onStart,
  menu,
}: {
  readonly label: string;
  readonly onStart: () => void;
  readonly menu?: PanelNewSessionMenu;
}) {
  return (
    <div className={styles.add} data-shell-part="sessionAdd">
      <IconButton icon="plus" label={label} variant="ghost" onClick={onStart} {...tip(label)} />
      {menu === undefined ? null : <NewSessionChoice menu={menu} />}
    </div>
  );
}

function NewSessionChoice({ menu }: { readonly menu: PanelNewSessionMenu }) {
  const items = useSyncExternalStore(menu.subscribe, menu.getSnapshot);
  const id = useMenu(items, items);
  if (items.length === 0) {
    return null;
  }

  return (
    <IconButton
      icon="chevron-down"
      label={menu.label}
      variant="ghost"
      data-shell-part="sessionAddChoice"
      data-ov-menu-label={menu.label}
      {...tip(menu.label)}
      {...menuTrigger(id)}
    />
  );
}
