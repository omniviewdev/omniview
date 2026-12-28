import type { ClipboardEvent } from 'react';
import { normalised, pasteRefusal } from './textSize';

/** The limit a paste answers to: the bytes the field may hold, and what to tell its owner when a paste is refused. */
export type PasteLimit = {
  readonly maxBytes: number | undefined;
  readonly refused: (words: string) => void;
};

/**
 * A paste into a field of several lines, taken from the clipboard as it is. WebKit's own paste into a textarea changes the end of the text (it
 * drops a line break from one that ends in several, and adds one to a masked field's), and a key or a certificate is the one text that must
 * reach the host exactly as it was copied. The text goes in at the selection with `setRangeText`, and the field's `input` event tells its
 * owner as a keystroke would. This is also instant: WebKit's own insertion of a masked, multi-line text takes seconds at 16 KiB.
 * The engine still turns a CRLF into a line break, as it does for every textarea. A paste that would take the text past `limit.maxBytes` is
 * refused whole: nothing goes in, and `limit.refused` is told the words (`pasteRefusal`).
 */
export function pasteExactly(
  event: ClipboardEvent<HTMLInputElement | HTMLTextAreaElement>,
  limit?: PasteLimit,
): void {
  const field = event.currentTarget;
  // Line endings are made line feeds before anything is measured or inserted: a trailing CR beside a line feed that is already there would join it into one CRLF, which the field reads as one break.
  const text = normalised(event.clipboardData.getData('text/plain'));
  if (field.readOnly || text === '') {
    return;
  }

  event.preventDefault();
  const end = field.value.length;
  const from = field.selectionStart ?? end;
  const to = field.selectionEnd ?? end;
  const refusal = pasteRefusal(field.value, from, to, text, limit?.maxBytes);
  if (refusal !== undefined) {
    limit?.refused(refusal);
    return;
  }

  field.setRangeText(text, from, to, 'end');
  field.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertFromPaste' }));
}
