import React from 'react';
import { IconButton } from '@omniviewdev/base-ui';
import { Window } from '@omniviewdev/runtime/runtime';
import styles from './WindowControls.module.css';

/**
 * Whether the page is in the app's own window on Windows: WebView2 gives it `chrome.webview`, through which the
 * Wails runtime talks to the app, and a browser (server mode, the dev server in a tab) has none. That window is
 * frameless (framelessWindows, window_options.go), so the page draws its caption buttons. `System.IsWindows()`
 * cannot tell at the first render: it reads `_wails.environment`, which WebView2 receives once the page has loaded.
 */
function isFramelessWindow(): boolean {
  // WebView2's global, which the DOM types do not declare; a browser has no `chrome.webview` at all.
  const host = window as { readonly chrome?: { readonly webview?: { readonly postMessage?: unknown } } };
  return typeof host.chrome?.webview?.postMessage === 'function';
}

/** Whether the window is maximised. Maximise, restore and a snap all resize it, so it is read again once a resize settles. */
function useMaximised(): boolean {
  const [maximised, setMaximised] = React.useState(false);
  React.useEffect(() => {
    let current = true;
    let timer: number | undefined;
    const read = () => {
      Window.IsMaximised().then((value) => {
        if (current) {
          setMaximised(value);
        }
      }).catch((err: unknown) => {
        console.error(err);
      });
    };

    const settle = () => {
      window.clearTimeout(timer);
      timer = window.setTimeout(read, 100);
    };

    read();
    window.addEventListener('resize', settle);
    return () => {
      current = false;
      window.clearTimeout(timer);
      window.removeEventListener('resize', settle);
    };
  }, []);
  return maximised;
}

const Glyph: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <svg className={styles.Glyph} viewBox='0 0 10 10' aria-hidden='true'>{children}</svg>
);

// A double click on a button is two clicks on it, not a double click on the title bar around it (toggleMaximise.ts).
const keepClickInControls: React.MouseEventHandler = (event) => {
  event.stopPropagation();
};

const CaptionButtons: React.FC = () => {
  const maximised = useMaximised();
  const restoreLabel = maximised ? 'Restore' : 'Maximize';
  return (
    <div className={styles.Controls} role='group' aria-label='Window controls' onClick={keepClickInControls}>
      <IconButton className={styles.Button} variant='ghost' color='neutral' aria-label='Minimize' title='Minimize' onClick={() => {
        void Window.Minimise();
      }}>
        <Glyph><path d='M0 5.5h10' /></Glyph>
      </IconButton>
      <IconButton className={styles.Button} variant='ghost' color='neutral' aria-label={restoreLabel} title={restoreLabel} onClick={() => {
        void Window.ToggleMaximise();
      }}>
        {maximised
          ? <Glyph><rect x='0.5' y='2.5' width='7' height='7' rx='1' /><path d='M2.5 2.5v-1a1 1 0 0 1 1-1h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-1' /></Glyph>
          : <Glyph><rect x='0.5' y='0.5' width='9' height='9' rx='1' /></Glyph>}
      </IconButton>
      <IconButton className={`${styles.Button} ${styles.Close}`} variant='ghost' color='neutral' aria-label='Close' title='Close' onClick={() => {
        void Window.Close();
      }}>
        <Glyph><path d='M0.5 0.5l9 9M9.5 0.5l-9 9' /></Glyph>
      </IconButton>
    </div>
  );
};

/**
 * Minimise, Maximise or Restore, and Close at the end of a title bar, as Windows 11 draws them. Only the app's
 * window on Windows has them; everywhere else the OS keeps its own and this draws nothing. Close is the window's
 * close, the same as the native one: the main window hides, any other window closes.
 */
export const WindowControls: React.FC = () => (isFramelessWindow() ? <CaptionButtons /> : null);
