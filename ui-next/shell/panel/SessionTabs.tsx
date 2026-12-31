import {
  Avatar,
  Icon,
  IconButton,
  MiddleEllipsis,
  Text,
  hoverCard,
  hoverCardAnchor,
  menuTrigger,
  tip,
  useMenu,
  type MenuItem,
} from '@omniviewdev/kit';
import { useImperativeHandle, useSyncExternalStore, type RefObject } from 'react';
import { CutParts } from '../CutName';
import { pressRepeats } from '../doublePress';
import { useCommandChord } from '../chords/useKeymap';
import type { SessionId, ToolId } from '../core/panel';
import { connectionGroup } from '../core/tabs/context';
import { normaliseIdentity } from '../core/tabs/subject';
import { useTabLabels } from '../labels';
import { useMaybeNotices } from '../notices/context';
import { useSlide } from '../frame/useSlide';
import { useTablist } from '../tablist';
import { askBodyFocus } from './bodyFocus';
import { usePanel } from './context';
import type { PanelNewSessionMenu } from './host';
import { closeSessions } from './afterClose';
import { focusTab, focusWhatStays } from './focus';
import {
  useActiveSession,
  usePanelSelector,
  useSessionIds,
  useTabItem,
  useSessionMark,
  useToolItem,
} from './hooks';
import styles from './Header.module.css';
import { useRenaming } from './renaming';
import { SessionLead, SessionStateMark } from './SessionLead';
import { SessionRename } from './SessionRename';
import { sessionName, sessionTabId } from './words';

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
  /** The first of another connection than the tab before it. */
  readonly leads: boolean;
  readonly onRenamed: (id: SessionId, title: string | null, refocus: boolean) => void;
  /** Starts the rename of this tab (a double click, F2). */
  readonly onRename: (id: SessionId) => void;
};

/**
 * One session tab (ch16 S113, SCT1). Every tab of the strip has one width, so that nothing moves when a session is renamed, ends or rings: the tile of its connection (the tool's glyph for one of no connection), the name as a head that gives way with an ellipsis and
 * a tail that keeps its end (a generated suffix, an ordinal), the word of its plugin that tells twins apart, and at the end how the session stands where it is not steady. The close control comes over the end under the pointer. The tile stands for the
 * connection; a connection that has none is said in words. The accessible name is the words the tab draws, the connection and the state, whatever page is beside it. The card (hover and keyboard focus, SCD1) takes the place of a plain-text tooltip. The close
 * control is the pointer's, as the document tab's is: a tablist owns tabs and nothing else, so it is hidden from the accessibility tree and out of the tab order, and the keyboard closes a session with Delete.
 */
function SessionTab({
  id,
  stop,
  selected,
  controls,
  prefix,
  menu,
  renaming,
  leads,
  onRenamed,
  onRename,
}: SessionTabProps) {
  const { store } = usePanel();
  const item = useTabItem(id);
  const mark = useSessionMark(id);
  const labels = useTabLabels();
  if (item === undefined) {
    return null;
  }

  const { connection } = item.context;
  const identity = connection && normaliseIdentity(connection);
  const beside = identity === undefined ? item.scope : item.qualifier;
  const group = connectionGroup(item.context) ?? '';

  if (renaming) {
    return (
      <div
        className={styles.sessionItem}
        data-tab-id={id}
        data-group={group}
        data-leads={leads ? '' : undefined}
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
      data-group={group}
      data-leads={leads ? '' : undefined}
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
        aria-controls={selected ? controls : undefined}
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
            closeSessions(store, item.tool, [id]);
          }
        }}
        onMouseDown={(event) => {
          // The middle button would start the browser's autoscroll before it closes the session.
          if (event.button === 1) {
            event.preventDefault();
          }
        }}
      >
        {identity === undefined ? (
          <SessionLead item={item} plain />
        ) : (
          <Avatar identity={identity} size={16} data-shell-part="sessionLead" />
        )}
        {labels === 'icon' ? null : (
          <span className={styles.sessionLabel} data-shell-part="sessionLabel" dir="auto">
            <span className={styles.sessionTitle}>
              {item.short === undefined && item.tail !== '' ? (
                <MiddleEllipsis tail={Array.from(item.tail).length} data-shell-part="sessionHead">
                  {item.head + item.tail}
                </MiddleEllipsis>
              ) : (
                <span className={styles.sessionHead} data-shell-part="sessionHead">
                  <Text>
                    {item.short === undefined ? item.head : <CutParts parts={item.short} />}
                  </Text>
                </span>
              )}
            </span>
            {beside === '' ? null : (
              <>
                {' '}
                <span className={styles.sessionScope} data-shell-part="sessionScope">
                  <Text variant="caption" tone="muted">
                    {identity !== undefined || item.cut === undefined ? (
                      beside
                    ) : (
                      <CutParts parts={item.cut} />
                    )}
                  </Text>
                </span>
              </>
            )}
          </span>
        )}
        <span className={styles.sessionSlot}>
          {mark === undefined ? (
            <SessionStateMark state={item.state} />
          ) : (
            <span className={styles.sessionMark} data-shell-part="sessionMark" />
          )}
        </span>
      </button>
      <button
        type="button"
        className={styles.sessionClose}
        data-shell-part="sessionClose"
        {...pressRepeats('session')}
        tabIndex={-1}
        aria-hidden="true"
        {...tip(`Close ${item.name}`)}
        onClick={() => {
          closeSessions(store, item.tool, [id]);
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
  /** The scroller of the tabs, for the list of all of them, which stands elsewhere in the header. */
  readonly scroller: RefObject<HTMLDivElement | null>;
};

/**
 * The session tabs of the tool on screen, "<Tool> sessions" (S113): a scroller of faces, one tab stop, the keyboard contract of every strip of the shell (`useTablist`), Alt+Shift with an arrow, Home or End (or a drag with the pointer) moves a session within the strip, Delete closes the
 * session and hands the focus to its neighbour; the last session has none, and the focus goes to the tool's own tab (as the close chord does, `usePanelChords`) and not to the document, the
 * tab that had it being gone. It scrolls sideways only and keeps each tab's width: a strip squeezed to a minimum width is illegible (SCT1).
 */
export function SessionTabs({ tool, prefix, controls, scroller }: SessionTabsProps) {
  const { store, stopOf, terminalMenu } = usePanel();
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
    const { pair } = store.getSnapshot();
    const closed = store.closeSession(id);
    if (pair !== null && store.getSnapshot().pair === null) {
      focusWhatStays(store);
    } else if (closed.status === 'done' && closed.active === null) {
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
        closeSessions(store, tool, set);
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
          // The menu gave the focus back to the tab it opened on, which this takes away.
          closeSessions(store, tool, [key]);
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
    const { sessions } = store.getSnapshot();
    const over = ids.filter((one) => ['ended', 'failed'].includes(sessions[one]?.state ?? ''));
    items.push(closing('close-ended', 'Close ended sessions', over, 'No session has ended'));
    const context = sessions[key]?.context;
    const name = context?.connection?.name;
    if (context !== undefined && name !== undefined && name !== '') {
      const group = connectionGroup(context);
      items.push(
        closing(
          'close-connection',
          `Close all sessions in ${name}`,
          ids.filter((one) => connectionGroup(sessions[one]?.context ?? {}) === group),
          'There are no sessions',
        ),
      );
    }

    return terminalMenu?.(key, 'session-tab', items) ?? items;
  }, ids);
  // The strip says where the session went, as the page strip does (ch16 S45).
  const onMove = (id: SessionId, to: number): boolean => {
    if (store.reorderSession(id, to).status !== 'done') {
      return false;
    }

    const state = store.getSnapshot();
    say?.(
      `${store.selectors.sessionItem(state, id)?.name ?? ''} moved to position ${String(store.selectors.sessionIds(state, tool).indexOf(id) + 1)} of ${String(ids.length)}`,
    );
    return true;
  };

  const { ref, stop, handlers } = useTablist({ ids, selected: active, onClose: close, onMove });
  useImperativeHandle(scroller, () => ref.current!);
  useSlide(ref, {
    items: '[data-shell-part="sessionTab"]',
    nameOf: (item) => item.dataset.tabId,
    arrangement: ids.join(' '),
    group: tool,
  });
  const groups = usePanelSelector((state) =>
    ids
      .map((id) => connectionGroup(store.selectors.session(state, id)?.context ?? {}) ?? '')
      .join('\n'),
  ).split('\n');
  if (ids.length === 0) {
    return null;
  }

  return (
    <div
      ref={ref}
      className={styles.sessionList}
      role="tablist"
      tabIndex={-1}
      aria-label={`${label} sessions`}
      data-shell-part="sessionTabs"
      {...handlers}
    >
      {ids.map((id, at) => (
        <SessionTab
          key={id}
          id={id}
          stop={id === stop}
          selected={id === active}
          controls={controls}
          prefix={prefix}
          menu={menu}
          renaming={id === renaming}
          leads={at > 0 && groups[at] !== groups[at - 1]}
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
  );
}

/**
 * The `+` of a tool that can start a session: a ghost icon button, last in the strip, which starts the tool's default. A tool that offers a choice of what to start (the Terminal tool's shells) has an arrow beside it, which
 * opens the choice on the window's menu host; a tool whose choice is empty draws no arrow, and keeps its room.
 */
export function NewSession({
  label,
  where,
  onStart,
  menu,
}: {
  readonly label: string;
  readonly where?: string | undefined;
  readonly onStart: () => void;
  readonly menu?: PanelNewSessionMenu;
}) {
  return (
    <div className={styles.add} data-shell-part="sessionAdd">
      <IconButton
        icon="plus"
        label={label}
        variant="ghost"
        onClick={onStart}
        {...tip(where === undefined ? label : `${label}\n${where}`)}
      />
      {menu === undefined ? null : <NewSessionChoice menu={menu} />}
    </div>
  );
}

function NewSessionChoice({ menu }: { readonly menu: PanelNewSessionMenu }) {
  const items = useSyncExternalStore(menu.subscribe, menu.getSnapshot);
  const id = useMenu(items, items);
  // The choice may come after the panel is drawn: the `+` does not leave its place for it, or the arrow would come under the pointer.
  if (items.length === 0) {
    return <span className={styles.addRoom} data-shell-part="sessionAddRoom" />;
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
