import { Button } from '@omniviewdev/kit';
import { useId, useLayoutEffect, useRef, useSyncExternalStore } from 'react';
import { rememberFocus, restoreFocus } from '../../palette/focus';
import type { PasteGuard, PastePrompt as Prompt } from './pasteGuard';
import styles from './PastePrompt.module.css';

// The question a multi-line paste asks (#697 step 5): a modal dialog with the question as its title, the terminal it is for, the first three lines of the text (30 characters each) and how many more, and three buttons, Cancel (which
// has the keyboard, so that Enter on it is "no" and a key pressed twice by mistake pastes nothing), Paste as one line and Paste. It is the browser's own modal (`showModal`), as the close question and the palette are: the top layer, the
// rest of the window inert, Escape and a press outside it say no, and the focus goes back where it was (the emulator's input, which is a real control). What is drawn is text: a pasted line is never markup, and a control character
// is its picture (`pastePolicy.ts`). When it is asked and what is sent are `pastePolicy.ts`'s and `pasteGuard.ts`'s.

const count = (n: number): string => n.toLocaleString('en-US');

type PromptDialogProps = { readonly guard: PasteGuard; readonly prompt: Prompt };

function PromptDialog({ guard, prompt }: PromptDialogProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const ids = useId();
  const titleId = `${ids}-title`;
  const bodyId = `${ids}-body`;
  const { preview } = prompt;

  useLayoutEffect(() => {
    const element = dialog.current;
    if (element === null) {
      return undefined;
    }

    const remembered = rememberFocus();
    if (!element.open) {
      element.showModal();
    }

    element.querySelector<HTMLElement>('[data-paste-prompt="cancel"]')?.focus({ preventScroll: true });
    return () => {
      queueMicrotask(() => {
        restoreFocus(remembered);
      });
    };
  }, []);

  return (
    <dialog
      ref={dialog}
      className={styles.scrim}
      role="alertdialog"
      aria-labelledby={titleId}
      aria-describedby={bodyId}
      data-shell-part="pastePrompt"
      onCancel={(event) => {
        // Escape: the browser would close the dialog itself, and the guard would still be asking.
        event.preventDefault();
        guard.cancel();
      }}
      onClick={(event) => {
        // A press on the scrim, outside the frame, is a no.
        if (event.target === event.currentTarget) {
          guard.cancel();
        }
      }}
    >
      <div className={styles.frame}>
        <h2 id={titleId} className={styles.title}>
          {`Paste ${count(preview.total)} lines?`}
        </h2>
        <p className={styles.name} dir="auto">
          {prompt.name}
        </p>
        <div id={bodyId}>
          <ul className={styles.preview} aria-label="The first lines of the text">
            {preview.lines.map((line, index) => (
              // The lines are in the order they were pasted and never change while the question is on screen: the position is their identity.
              <li key={index} className={styles.line} data-shell-part="pasteLine" dir="auto">
                {line}
              </li>
            ))}
          </ul>
          {preview.more === 0 ? null : <p className={styles.more}>{`and ${count(preview.more)} more ${preview.more === 1 ? 'line' : 'lines'}`}</p>}
        </div>
        <div className={styles.actions}>
          <Button
            variant="secondary"
            data-paste-prompt="cancel"
            onClick={() => {
              guard.cancel();
            }}
          >
            Cancel
          </Button>
          <Button
            variant="secondary"
            data-paste-prompt="one-line"
            onClick={() => {
              guard.pasteAsOneLine();
            }}
          >
            Paste as one line
          </Button>
          <Button
            variant="primary"
            data-paste-prompt="paste"
            onClick={() => {
              guard.paste();
            }}
          >
            Paste
          </Button>
        </div>
      </div>
    </dialog>
  );
}

/** The dialog of a window's paste guard: nothing while nothing is asked, and a new dialog for each question. */
export function PastePrompt({ guard }: { readonly guard: PasteGuard }) {
  const prompt = useSyncExternalStore(guard.subscribe, guard.getSnapshot);
  return prompt === null ? null : <PromptDialog key={`${prompt.name}:${String(prompt.preview.total)}:${prompt.preview.lines.join('|')}`} guard={guard} prompt={prompt} />;
}
