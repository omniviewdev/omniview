import { tip } from '@omniviewdev/kit';
import { Window } from '@omniviewdev/runtime/runtime';
import { useEffect, useState, type ReactNode } from 'react';
import styles from './WindowControls.module.css';

/** Whether the window is maximised. Maximise, restore and a snap all resize it, so it is read again once a resize settles. */
function useMaximised(): boolean {
  const [maximised, setMaximised] = useState(false);
  useEffect(() => {
    let current = true;
    let timer: number | undefined;
    const read = () => {
      Window.IsMaximised()
        .then((value) => {
          if (current) {
            setMaximised(value);
          }
        })
        .catch((error: unknown) => {
          console.warn('[window] cannot tell whether the window is maximised', error);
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

function Glyph({ children }: { readonly children: ReactNode }) {
  return (
    <svg className={styles.glyph} viewBox="0 0 10 10" aria-hidden="true">
      {children}
    </svg>
  );
}

/**
 * The caption buttons of the app's window on Windows, at the end of the top row as Windows 11 draws them: Minimize, Maximize or Restore, and Close, 46 px each and the row's full height.
 * That window is frameless (`isFramelessWindow`), so these are its only ones. Close is the window's close, the same as the native one: it asks about unsaved changes, and the last window's quits the app.
 */
export function WindowControls() {
  const maximised = useMaximised();
  const restore = maximised ? 'Restore' : 'Maximize';
  return (
    <div
      className={styles.controls}
      role="group"
      aria-label="Window controls"
      data-shell-part="windowControls"
    >
      <button
        type="button"
        className={styles.button}
        aria-label="Minimize"
        {...tip('Minimize')}
        onClick={() => {
          void Window.Minimise();
        }}
      >
        <Glyph>
          <path d="M0 5.5h10" />
        </Glyph>
      </button>
      <button
        type="button"
        className={styles.button}
        aria-label={restore}
        {...tip(restore)}
        onClick={() => {
          void Window.ToggleMaximise();
        }}
      >
        <Glyph>
          {maximised ? (
            <>
              <rect x="0.5" y="2.5" width="7" height="7" rx="1" />
              <path d="M2.5 2.5v-1a1 1 0 0 1 1-1h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-1" />
            </>
          ) : (
            <rect x="0.5" y="0.5" width="9" height="9" rx="1" />
          )}
        </Glyph>
      </button>
      <button
        type="button"
        className={`${styles.button} ${styles.close}`}
        aria-label="Close"
        {...tip('Close')}
        onClick={() => {
          void Window.Close();
        }}
      >
        <Glyph>
          <path d="M0.5 0.5l9 9M9.5 0.5l-9 9" />
        </Glyph>
      </button>
    </div>
  );
}
