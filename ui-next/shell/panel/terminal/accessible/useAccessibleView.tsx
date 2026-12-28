import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import styles from './AccessibleView.module.css';
import type { ReaderSession } from './readerSession';
import { ACCESSIBLE_VIEW_HINT, ACCESSIBLE_VIEW_LABEL } from './words';

// The accessible scrollback view of a terminal (#698 item 18; VS Code's accessible buffer is the reference): a read only, focusable text of everything the emulator holds, with the keyboard in it and the cursor at its end, so
// that arrow keys and a screen reader's browse commands work on it, and Escape gives the keyboard back to the emulator. The emulator draws its output where a screen reader does not look, and its screen reader mode costs work
// on every line it parses; the view costs one read of the buffer, when it is opened, and nothing while it is closed. It is a copy: what is printed while it is open is in the next one.

export type AccessibleView = {
  /** Takes the buffer as it is now and opens the view with the keyboard in it. Open already: takes it again. Nothing before the emulator is made. */
  readonly open: () => void;
  /** Closes the view and gives the keyboard back to the emulator. */
  readonly close: () => void;
  readonly isOpen: boolean;
  /** The view, or nothing while it is closed: for the body to draw over the screen. */
  readonly element: ReactNode;
};

export type UseAccessibleViewOptions = {
  /** What the view reads: the screen's text of the buffer (`TerminalScreen.scrollback`) and the way to put the keyboard back in the emulator (`TerminalScreen.focus`). */
  readonly screen: {
    readonly scrollback: () => Promise<string | undefined>;
    readonly focus: () => boolean;
  };
  /** The body is on screen. A body that is not has no view: a view that is open when it is hidden is closed, and keeps nothing of the keyboard. */
  readonly visible: boolean;
  /** The session the screen's chord opens the view through: bound while this hook lives. Absent: only `open` opens it. */
  readonly session?: ReaderSession | undefined;
};

export function useAccessibleView({
  screen,
  visible,
  session,
}: UseAccessibleViewOptions): AccessibleView {
  const [opened, setOpened] = useState<
    { readonly text: string; readonly generation: number } | undefined
  >(undefined);
  const root = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const hintId = useId();
  /** The openings asked for: an answer that comes after a later opening, a close or a hide is not drawn. */
  const asked = useRef(0);
  /** Whether the hook is mounted and its body is on screen: an answer that comes when it is not is not drawn. */
  const live = useRef(visible);
  useEffect(() => {
    live.current = visible;
    return () => {
      live.current = false;
    };
  }, [visible]);

  const open = useCallback(() => {
    asked.current += 1;
    const mine = asked.current;
    void screen.scrollback().then((text) => {
      if (text !== undefined && live.current && asked.current === mine) {
        setOpened((before) => ({ text, generation: (before?.generation ?? 0) + 1 }));
      }
    });
  }, [screen]);

  /** Closes the view; `refocus` is whether the keyboard goes back to the emulator (it does for a person who closed it, and does not for a body that was hidden or a keyboard that went elsewhere). */
  const dismiss = useCallback(
    (refocus: boolean) => {
      asked.current += 1;
      setOpened(undefined);
      if (refocus) {
        screen.focus();
      }
    },
    [screen],
  );

  const close = useCallback(() => {
    dismiss(true);
  }, [dismiss]);

  useEffect(() => session?.bind(open), [session, open]);

  // A body that is hidden has no view open: it is closed as the body is hidden (state derived from the prop, in the render that sees it), and the keyboard is not taken from where it went.
  const [wasVisible, setWasVisible] = useState(visible);
  if (visible !== wasVisible) {
    setWasVisible(visible);
    if (!visible) {
      setOpened(undefined);
    }
  }

  // Each opening puts the keyboard in the text with the cursor at its end, and the end in view. Before the paint, so that the keyboard is not seen to be elsewhere.
  const generation = opened?.generation;
  useLayoutEffect(() => {
    const text = field.current;
    if (generation === undefined || text === null) {
      return;
    }

    text.focus();
    text.setSelectionRange(text.value.length, text.value.length);
    text.scrollTop = text.scrollHeight;
  }, [generation]);

  const onKeyDown = useCallback(
    (event: KeyboardEvent<HTMLDivElement>) => {
      const plain = !event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey;
      const chord =
        event.code === 'F2' && event.altKey && !event.shiftKey && !event.ctrlKey && !event.metaKey;
      if ((event.key === 'Escape' && plain) || chord) {
        // What closes the view is the view's: the shell's own Escape moves the keyboard to the page, and the window's chords do not see it.
        event.preventDefault();
        event.stopPropagation();
        close();
      }
    },
    [close],
  );

  // The keyboard went to another part of the window (Tab, F6, a click): the view is not where it is, and takes nothing from where it went. A blur to nowhere (the window lost the focus) leaves it as it is.
  const onBlur = useCallback(
    (event: FocusEvent<HTMLDivElement>) => {
      const next = event.relatedTarget;
      if (next instanceof Element && root.current?.contains(next) !== true) {
        dismiss(false);
      }
    },
    [dismiss],
  );

  const element =
    opened === undefined ? null : (
      <div
        ref={root}
        className={styles.reader}
        data-shell-part="terminalReader"
        onKeyDown={onKeyDown}
        onBlur={onBlur}
      >
        <textarea
          ref={field}
          className={styles.text}
          readOnly
          spellCheck={false}
          value={opened.text}
          aria-label={ACCESSIBLE_VIEW_LABEL}
          aria-describedby={hintId}
        />
        <span id={hintId} className={styles.hint}>
          {ACCESSIBLE_VIEW_HINT}
        </span>
      </div>
    );

  return { open, close, isOpen: opened !== undefined, element };
}
