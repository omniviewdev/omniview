import type { ConnectionKey } from '../../organization/environment';
import { oneLineOf, previewOf, type PastePreview } from './pastePolicy';
import { addListener, tellPresent } from '../../../listen';

// The question a paste asks (#697 step 5, the setting `multiLinePasteWarning`). The emulator's ONE paste path asks the screen before it sends a text; the screen, when the setting says so, hands the text to this guard and the
// paste waits. The dialog (`PastePrompt.tsx`) reads the question from here, and the person's answer sends the text back through the callback the terminal gave: the emulator's own paste path, which sanitises it as it always
// does (a pasted ESC [ 2 0 1 ~ cannot end the bracket), with no question the second time.
//
// ONE question is on screen at a time and the answer is for it: the dialog is modal, and a click meant for the question on screen must never land on another. A question that comes while another is on screen WAITS, in the order it
// came, and is asked when the one on screen is answered; one whose terminal is gone is dropped (`drop`).

export type PasteRequest = {
  /** The text, as it was pasted. */
  readonly text: string;
  /** What the terminal is called, as its tab says. */
  readonly name: string;
  /** Whose connection it runs on: `undefined` for a shell of this computer. */
  readonly of: ConnectionKey | undefined;
  /** Sends a text through the terminal's paste path: what the person chose (the text, or one line of it). */
  readonly send: (text: string) => void;
  /** Whose question this is, for `drop`: the terminal that asked. */
  readonly owner?: string | undefined;
};

/** What the dialog draws: whose paste, and what of it. */
export type PastePrompt = {
  readonly name: string;
  readonly of: ConnectionKey | undefined;
  readonly preview: PastePreview;
};

export type PasteGuard = {
  /** A paste waits for the person's answer. */
  readonly ask: (request: PasteRequest) => void;
  /** What the dialog reads: the same object until the question changes, `null` while nothing is asked. */
  readonly getSnapshot: () => PastePrompt | null;
  readonly subscribe: (listener: () => void) => () => void;
  /** Paste: the text as it was. */
  readonly paste: () => void;
  /** Paste as one line: the lines joined by a space. */
  readonly pasteAsOneLine: () => void;
  /** Cancel: nothing is sent. */
  readonly cancel: () => void;
  /** The terminal is gone: its questions, the one on screen included, are dropped, and nothing is sent. */
  readonly drop: (owner: string) => void;
};

export function createPasteGuard(): PasteGuard {
  const listeners = new Set<() => void>();
  const waiting: PasteRequest[] = [];
  let current: { readonly request: PasteRequest; readonly prompt: PastePrompt } | undefined;

  const tell = (): void => {
    tellPresent(listeners);
  };

  /** The next question that waits is on screen. */
  const next = (): void => {
    const request = waiting.shift();
    current =
      request === undefined
        ? undefined
        : {
            request,
            prompt: { name: request.name, of: request.of, preview: previewOf(request.text) },
          };
  };

  /** Answers the question on screen: it is gone before the text is sent, so that what the send does cannot find it still asked. */
  const answer = (text: (request: PasteRequest) => string | undefined): void => {
    const asked = current;
    if (asked === undefined) {
      return;
    }

    next();
    tell();
    const sent = text(asked.request);
    if (sent !== undefined) {
      asked.request.send(sent);
    }
  };

  return {
    ask: (request) => {
      waiting.push(request);
      if (current === undefined) {
        next();
        tell();
      }
    },
    getSnapshot: () => current?.prompt ?? null,
    subscribe: (listener) => addListener(listeners, listener),
    paste: () => {
      answer((request) => request.text);
    },
    pasteAsOneLine: () => {
      answer((request) => oneLineOf(request.text));
    },
    cancel: () => {
      answer(() => undefined);
    },
    drop: (owner) => {
      // What waits is not drawn: dropping it tells nobody.
      waiting.splice(0, waiting.length, ...waiting.filter((request) => request.owner !== owner));
      if (current?.request.owner === owner) {
        next();
        tell();
      }
    },
  };
}
