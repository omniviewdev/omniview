import { Icon, tip, useMenu, type MenuItem } from '@omniviewdev/kit';
import { useContext, useEffect } from 'react';
import { platformOf } from '../core/chords';
import { isNativeWindow } from '../core/native';
import type { TabId } from '../core/tabs';
import { useMaybeNotices } from '../notices/context';
import { copyToClipboard } from '../panel/logs/clipboard';
import { stripReceiver } from '../stripDrag';
import { StripListSeat } from '../StripListSeat';
import { useTablist } from '../tablist';
import { tabCommands, TAB_MENU_GROUPS, WINDOW_GROUP } from './commands';
import { TabAddressContext, useTabs, useWindowTabs } from './context';
import type { AllTabsPlaces } from './AllTabs';
import { useActiveId, useTabIds, useTabsSelector } from './hooks';
import { Tab } from './Tab';
import { NEW_FRAME } from '../newFrame';
import styles from './TabStrip.module.css';

// The list of all tabs and its button, read once there are tabs that could be out of view.
const loadAllTabs = async () => (await import('../stripLists')).AllTabs;

type TabStripProps = {
  readonly prefix: string;
  readonly panelId: string;
  /** What the new-tab control does, and New tab to the right of a tab's menu (the tab it is right of). Absent: the strip has neither. The mock's control opens a menu (ch16 S34); until the menu exists the host answers it with a plain new tab. */
  readonly onNewTab: ((after?: TabId) => void) | undefined;
  /** The places of the window, where the strip has the tabs of one of them: the order in which the list of all tabs has the others. */
  readonly places?: AllTabsPlaces | undefined;
};

/**
 * The strip of the top row (ch16 S4, S53, S54): the tabs in one scroller, then the new-tab control. The faces share the strip's width equally, 208 px at most, and give way together
 * down to 136 px before the scroller scrolls; the wheel scrolls it sideways and the tab on screen is always brought into view. It is a roving tablist with one tab stop: the arrows
 * move the focus and never load a page, Home and End jump, Enter and Space select, Delete closes and puts the focus on the neighbour, Alt+Shift with those keys moves the tab (`useTablist`, the contract every strip of the shell
 * shares). A tab's context menu (S55) is one menu for the strip, resolved for the tab it opens on, and its rows are `commands.ts`'s, the palette's too. It reads the order and the tab on screen and nothing else: each `Tab` reads its own slice, so a change in one tab does not render the strip. Kit part it should become: TabStrip.
 */
export function TabStrip({ prefix, panelId, onNewTab, places }: TabStripProps) {
  const store = useTabs();
  const ids = useTabIds(store);
  const count = useTabsSelector(useWindowTabs(), ({ order }) => order.length);
  const active = useActiveId(store);
  const notices = useMaybeNotices();
  const say = notices?.announcer.polite.announce;
  const addressOfTab = useContext(TabAddressContext);
  // The model's own reorder decides where the tab lands and whether it crosses the pinned boundary; a drop beside the separator of the pinned tabs says which side it is on. The strip says where the tab went (ch16 S45).
  const onMove = (id: TabId, to: number, pinned?: boolean): boolean => {
    const before = store.getSnapshot().tabs[id];
    if (before === undefined || store.reorder(id, to, { pinned }).status !== 'done') {
      return false;
    }

    const { order, tabs } = store.getSnapshot();
    const { face, flags } = tabs[id] ?? before;
    say?.(
      `${face.title} moved to position ${String(order.indexOf(id) + 1)} of ${String(order.length)}${flags.pinned === before.flags.pinned ? '' : flags.pinned ? ', pinned' : ', unpinned'}`,
    );
    return true;
  };

  // Where the app has windows, a tab the pointer takes out of the strip goes over them: it joins the strip it is released on, or opens a window of its own under the pointer (S58); and this strip is where a tab from another window lands. A browser tab has one
  // window, and there the drag puts the tab back.
  const { windows } = store;
  const { ref, stop, focus, handlers } = useTablist({
    ids,
    selected: active,
    onClose: (id) => store.close(id).status === 'done',
    onMove,
    onDragOut: windows?.dragOut,
  });
  useEffect(() => {
    const strip = ref.current;
    return strip === null ? undefined : windows?.receive(stripReceiver(strip));
  }, [windows, ref]);

  // The menu gives the focus back to the tab it opened on before a row runs. A row that moves that tab in the strip (Pin) or takes it out of it (a close, a move to a window) would leave the focus on the page's body: after a close it goes to the tab the model shows next,
  // after a move to a window, which takes the tab out a moment later, to the tab on screen once it has gone, and after any other row to the tab the row was for.
  const menu = useMenu((key) => {
    const tab = key === undefined ? undefined : store.getSnapshot().tabs[key];
    if (key === undefined || tab === undefined) {
      return null;
    }

    const commands = tabCommands(
      { tabs: store, platform: platformOf(navigator), native: isNativeWindow(), onNewTab },
      key,
    );
    const groups =
      store.windows === undefined
        ? TAB_MENU_GROUPS.filter((group) => group !== WINDOW_GROUP)
        : TAB_MENU_GROUPS;
    // A link that the view draws does not say where it goes (its plugin is not told the connection), so the window hands out the address itself. Not in the app's own window, where nothing can open one.
    const address = isNativeWindow() ? undefined : addressOfTab?.(tab.location.route);
    const copy: MenuItem[] =
      address === undefined
        ? []
        : [
            {
              kind: 'action',
              id: 'copy-link',
              label: 'Copy link',
              onSelect: () => {
                // A copy that worked is said; one that did not is a notice, or the person pastes something old.
                void copyToClipboard(new URL(address, window.location.href).href).then((copied) => {
                  if (copied) {
                    say?.('Link copied');
                  } else {
                    notices?.store.notify({
                      severity: 'warning',
                      title: 'Couldn’t copy. The clipboard isn’t available here.',
                      initiator: 'user',
                    });
                  }
                });
              },
            },
          ];
    return groups.flatMap((group, at): MenuItem[] => [
      ...(at === 0 ? [] : [{ kind: 'separator' as const, id: `group-${String(at)}` }]),
      ...group.map((id): MenuItem => {
        const { title, shortcut, unavailable, choices } = commands[id];
        const select = (choice?: string) => () => {
          const answer = commands[id].run(choice);
          if (answer.status !== 'done') {
            return;
          }

          const { active, order } = store.getSnapshot();
          const index = order.indexOf(key);
          const staying = key === active ? (order[index + 1] ?? order[index - 1]) : active;
          const next = 'active' in answer ? answer.active : group === WINDOW_GROUP ? staying : key;
          if (next !== null && next !== undefined) {
            focus(next);
          }
        };

        return choices === undefined
          ? {
              kind: 'action',
              id,
              label: title,
              shortcut,
              disabled: unavailable ?? false,
              onSelect: select(),
            }
          : {
              kind: 'submenu',
              id,
              label: title,
              disabled: unavailable ?? false,
              items: choices.map((choice) => ({
                kind: 'action',
                id: choice.id,
                label: choice.title,
                onSelect: select(choice.id),
              })),
            };
      }),
      ...(at === 0 ? copy : []),
    ]);
  }, ids);

  return (
    <div
      className={styles.strip}
      data-shell-part="tabStrip"
      data-joined={NEW_FRAME ? '' : undefined}
    >
      <div
        ref={ref}
        className={styles.scroller}
        // Its end goes with what stands after it.
        data-slide="scroller"
        data-slide-part="body"
        role={ids.length === 0 ? undefined : 'tablist'}
        aria-label={ids.length === 0 ? undefined : 'Open tabs'}
        {...handlers}
      >
        {ids.map((id) => (
          <Tab
            key={id}
            id={id}
            stop={id === (stop ?? ids[0])}
            active={id === active}
            prefix={prefix}
            panelId={panelId}
            menu={menu}
          />
        ))}
      </div>
      {onNewTab === undefined ? null : (
        <button
          type="button"
          tabIndex={0}
          className={styles.new}
          data-slide="new"
          aria-label="New tab"
          {...tip('New tab')}
          onClick={() => {
            onNewTab();
          }}
        >
          <Icon name="plus" />
        </button>
      )}
      {count > 1 || count > ids.length ? (
        <StripListSeat
          scroller={ref}
          ids={ids}
          beyond={count > ids.length}
          what="the list of all tabs"
          load={loadAllTabs}
          given={{ places }}
          say={say}
        />
      ) : null}
    </div>
  );
}
