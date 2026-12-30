import { Window } from '@omniviewdev/runtime/runtime';
import { useEffect, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import type { ChromeSeat } from './chrome/types';
import { isFramelessWindow, isFullscreenWindow, isNativeWindow } from './core/native';
import type { TabId } from './core/tabs';
import { useMaybePalette } from './palette/context';
import { Search } from './palette/Search';
import { useMaybeSettings } from './settings/context';
import { Gear } from './settings/Gear';
import { TopRowButton } from './TopRowButton';
import { NavButtons } from './tabs/NavButtons';
import { TabStrip } from './tabs/TabStrip';
import styles from './TopRow.module.css';
import { WindowControls } from './WindowControls';

type TopRowProps = {
  readonly prefix: string;
  readonly panelId: string;
  readonly onNewTab: ((after?: TabId) => void) | undefined;
  readonly scope: ReactNode;
  /** The items the host adds, once it has them: seated after the scope and before the window actions, taking their width from the drag lane (`chrome/`). Absent, and while the host has nothing to give: the row is as it was. */
  readonly chrome?: ChromeSeat | undefined;
};

/** A double click where the row drags the window, as the Wails runtime tells it, and so not on a control or in a popover: the app's window on Windows has no title bar of its own to do it, and the runtime does it on macOS alone. */
const toggleMaximise = (event: MouseEvent<HTMLElement>) => {
  if (event.target instanceof Element && getComputedStyle(event.target).getPropertyValue('--wails-draggable').trim() === 'drag') {
    void Window.ToggleMaximise();
  }
};

/**
 * The window's top row: OS controls, Back and Forward, the tab strip and its drag lane, the active page's optional scope, the items the host adds and window actions.
 * Scope stays outside the tablist so each picker keeps its own Tab stop. It sits in a track of its own, the same size on every page (`.scope`): a page with no faces leaves the track empty, so the tabs keep their width and place from page to page.
 */
export function TopRow({ prefix, panelId, onNewTab, scope, chrome }: TopRowProps) {
  const palette = useMaybePalette();
  const settings = useMaybeSettings();
  const commands = palette?.windowCommands;
  const row = useRef<HTMLElement>(null);
  const lane = useRef<HTMLDivElement>(null);
  // The native window draws the real window controls in the safe area, and the 84 px stay theirs. A browser has no window controls, a fullscreen window hides them, and on Linux
  // they are in the desktop's own title bar: in all three the area goes, and the row's content starts at the left edge. The app's window on Windows is frameless: the row draws its
  // caption buttons at the end instead, and keeps them whatever `isFullscreenWindow` says. Its size test takes a maximised window whose taskbar hides itself for a fullscreen one.
  const [frameless] = useState(isFramelessWindow);
  const [native] = useState(() => isNativeWindow() && !window.navigator.platform.startsWith('Linux'));
  const [fullscreen, setFullscreen] = useState(isFullscreenWindow);
  useEffect(() => {
    const update = () => {
      setFullscreen(isFullscreenWindow());
    };

    window.addEventListener('resize', update);
    return () => {
      window.removeEventListener('resize', update);
    };
  }, []);
  return (
    <header ref={row} className={styles.topRow} data-shell-region="topRow" aria-label="Window" onDoubleClick={frameless ? toggleMaximise : undefined}>
      {native && !frameless && !fullscreen ? <div className={styles.safeArea} data-shell-part="safeArea" aria-hidden="true" /> : null}
      <NavButtons />
      <div className={styles.gap} aria-hidden="true" />
      <div className={styles.tracks}>
        <TabStrip prefix={prefix} panelId={panelId} onNewTab={onNewTab} />
        <div ref={lane} className={styles.dragLane} data-shell-part="dragLane" />
      </div>
      <div className={styles.scope} data-shell-part="scopeTrack">
        {scope}
      </div>
      {chrome === undefined ? null : <chrome.Items bar={chrome.bar} yields={lane} region={row} />}
      {palette === null && settings === null ? (
        <div className={styles.actions} data-shell-part="actions" aria-hidden="true" />
      ) : (
        <div className={styles.actions} data-shell-part="actions" role="group" aria-label="Window actions">
          {commands === undefined
            ? null
            : commands.items.map(({ id, title, icon, needs }) => (
              <TopRowButton key={id} part={`${id.replace(/^host\./, '')}Button`} label={title} icon={icon} command={id} needs={needs} onPress={() => {
                commands.run(id); 
              }} />
            ))}
          {palette === null ? null : <Search />}
          {settings === null ? null : <Gear />}
        </div>
      )}
      {frameless ? <WindowControls /> : null}
    </header>
  );
}
