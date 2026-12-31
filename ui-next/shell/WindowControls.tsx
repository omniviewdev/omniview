import { tip } from '@omniviewdev/kit';
import { Window } from '@omniviewdev/runtime/runtime';
import { useEffect, useState, type MouseEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { isFramelessWindow } from './core/native';
import styles from './WindowControls.module.css';

/** Says in the console why the window did not do what a caption button, or a double click on the row, asked of it. */
const refused = (error: unknown) => {
  console.warn('[window] the window did not do what was asked of it', error);
};

const minimise = () => {
  Window.Minimise().catch(refused);
};

/** Maximises the window, or restores it. */
export const toggleMaximise = () => {
  Window.ToggleMaximise().catch(refused);
};

/** A double click where the row drags the window, as the Wails runtime tells it, and so not on a control or in a popover: the app's window on Windows has no title bar of its own to do it, and the runtime does it on macOS alone. */
export const maximiseByDragRegion = (event: MouseEvent<HTMLElement>) => {
  if (
    event.target instanceof Element &&
    getComputedStyle(event.target).getPropertyValue('--wails-draggable').trim() === 'drag'
  ) {
    toggleMaximise();
  }
};

const close = () => {
  Window.Close().catch(refused);
};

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
 * The modal dialog that lies over the window, the last one opened: all that is outside it is inert.
 * The kit, the shell and each plugin open their own, so the document is what knows. One is modal until it is closed or leaves the document with the attribute on, as when React takes it out.
 */
function useTopDialog(): HTMLDialogElement | undefined {
  const [top, setTop] = useState<HTMLDialogElement>();
  useEffect(() => {
    // In the order in which they were opened.
    let open = [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')];
    const tell = () => {
      open = open.filter((dialog) => dialog.matches(':modal'));
      setTop(open.at(-1));
      // What comes and goes in the document matters only while one lies over it.
      observer.observe(document, {
        subtree: true,
        attributeFilter: ['open'],
        childList: open.length > 0,
      });
    };

    const observer = new MutationObserver((changes) => {
      for (const { type, target } of changes) {
        if (type === 'attributes' && target instanceof HTMLDialogElement) {
          open = [...open.filter((dialog) => dialog !== target), target];
        }
      }

      tell();
    });
    tell();
    return () => {
      observer.disconnect();
    };
  }, []);
  return top;
}

/**
 * The caption buttons of the app's window on Windows, at the end of the top row as Windows 11 draws them: Minimize, Maximize or Restore, and Close, 46 px each and the row's full height.
 * That window is frameless (`isFramelessWindow`), so these are its only ones. Close is the window's close, the same as the native one: it asks about unsaved changes, and the last window's quits the app.
 */
export function WindowControls() {
  const dialog = useTopDialog();
  return (
    <>
      <Buttons />
      {/* A dialog takes the pointer from the whole window, and a person still minimizes and closes it, as by a title bar of the system. */}
      {dialog === undefined ? null : createPortal(<Buttons over />, dialog)}
    </>
  );
}

function Buttons({ over = false }: { readonly over?: boolean }) {
  const maximised = useMaximised();
  const tabIndex = over ? -1 : undefined;
  const restore = maximised ? 'Restore' : 'Maximize';
  return (
    <div
      className={styles.controls}
      role="group"
      aria-label="Window controls"
      data-shell-part="windowControls"
      data-over={over ? '' : undefined}
      // A press leaves the focus where it is in the dialog, as one on a title bar of the system does.
      onMouseDown={
        over
          ? (event) => {
              event.preventDefault();
            }
          : undefined
      }
    >
      <button
        type="button"
        tabIndex={tabIndex}
        className={styles.button}
        aria-label="Minimize"
        {...tip('Minimize')}
        onClick={minimise}
      >
        <Glyph>
          <path d="M0 5.5h10" />
        </Glyph>
      </button>
      <button
        type="button"
        tabIndex={tabIndex}
        className={styles.button}
        aria-label={restore}
        {...tip(restore)}
        onClick={toggleMaximise}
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
        tabIndex={tabIndex}
        className={`${styles.button} ${styles.close}`}
        aria-label="Close"
        {...tip('Close')}
        onClick={close}
      >
        <Glyph>
          <path d="M0.5 0.5l9 9M9.5 0.5l-9 9" />
        </Glyph>
      </button>
    </div>
  );
}

/** The top of the app's window on Windows while it shows no top row (it waits for the host, or failed to display): it moves the window and holds the caption buttons. Nothing in any other window. */
export function CaptionBar() {
  const [frameless] = useState(isFramelessWindow);
  return frameless ? (
    <div className={styles.bar} data-shell-part="captionBar">
      <WindowControls />
    </div>
  ) : null;
}
