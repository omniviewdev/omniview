import { Icon, tip } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import { useCommandChord } from './chords/useKeymap';
import type { Platform } from './core/chords';
import { usePanel } from './panel/context';
import { togglePanel } from './panel/focus';
import { useOpen, useToolIds } from './panel/hooks';
import { ToolWords } from './panel/ToolTabs';
import styles from './StatusBar.module.css';

/**
 * What the status bar has of the panel. While it is closed, its tools, each of which opens it (`ToolWords`); while it is open, and for a panel that has no tool, one toggle, in the place of the first of them.
 *
 * The toggle (ch16 S90, S91; the mock's `H.statusItem` with `id: 'panel'`): a 24 px target with a 16 px glyph, `aria-pressed` while the panel is open, named "Panel",
 * its chord in the tip and in `aria-keyshortcuts`. It is the first stop of the panel's keyboard path: Enter or Space opens the panel and moves the focus to its tool on screen. It reads
 * `open` and nothing else, so a session changing state does not render it.
 */
function Control({ platform }: { readonly platform: Platform }) {
  const { store } = usePanel();
  const open = useOpen();
  const tools = useToolIds();
  const chord = useCommandChord('host.panel.toggle', { platform });
  if (!open && tools.length > 0) {
    return <ToolWords chord={chord?.keys} />;
  }

  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.toggle}
      aria-label="Panel"
      aria-pressed={open}
      aria-keyshortcuts={chord?.keys}
      data-shell-part="panelToggle"
      {...tip(chord === undefined ? 'Panel' : `Panel\n${chord.text}`)}
      onClick={(event) => {
        // The second press of a double click on a word of the bar, which this took the place of, is no press of its own.
        if (event.detail < 2) {
          togglePanel(store);
        }
      }}
    >
      <Icon name="panel-bottom" />
    </button>
  );
}

export function StatusToggle({ platform }: { readonly platform: Platform }) {
  const open = useOpen();
  const root = useRef<HTMLDivElement>(null);
  // One control takes the place of the other as the panel opens and closes: the keyboard that was on the one that went goes on to the one that came.
  const had = useRef<Element | null>(null);
  useLayoutEffect(() => {
    if (
      had.current !== null &&
      !had.current.isConnected &&
      (document.activeElement === null || document.activeElement === document.body)
    ) {
      root.current?.querySelector<HTMLElement>('[data-shell-part="panelToggle"]')?.focus();
    }
  }, [open]);
  return (
    <div
      ref={root}
      className={styles.items}
      data-shell-part="panelToggles"
      onFocus={(event) => {
        had.current = event.target;
      }}
      onBlur={(event) => {
        if (event.target.isConnected) {
          had.current = null;
        }
      }}
    >
      <Control platform={platform} />
    </div>
  );
}
