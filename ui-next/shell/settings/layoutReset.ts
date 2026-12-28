import type { HostDocument, HostDocumentId } from './hostDocument';

// The layout document as Settings reaches it: the setting that holds it, and the one thing Settings does to it, a reset of everything. The document is the host's (`internal/settings/layout.go`) and the window's store of it is the page's
// (`page/columnLayout`); Settings reads none of its members, so a reset is a fresh document and nothing else.

/** The setting that holds the layout document. */
export const LAYOUT_DOCUMENT: HostDocumentId = { category: 'layout', setting: 'document' };

/** A document that says nothing: no list, detail page or bar has a choice in it. The host's default, at the revision the write sets. */
const FRESH: Readonly<Record<string, unknown>> = Object.freeze({
  version: 1,
  lists: {},
  details: {},
  chrome: {},
});

/** The tries a reset makes against other windows that write while it does. */
const ATTEMPTS = 3;

/**
 * Replaces the layout with a fresh document, on the revision the host holds now. Another window's write between the read and the write is read again and the reset is made over it. Rejects with the reason, in a sentence of the person's:
 * the host could not be asked, or another window kept changing the layout, or the host would not keep it.
 */
export async function resetLayout(document: HostDocument): Promise<void> {
  for (let attempt = 0; attempt < ATTEMPTS; attempt += 1) {
    const held = await document.read();
    if (held.phase !== 'ready') {
      throw new Error('The layout could not be read.');
    }

    const answer = await document.swap(held.revision, FRESH);
    if (answer.kind === 'swapped') {
      return;
    }

    if (answer.kind === 'failed') {
      throw new Error('The layout could not be reset.');
    }
  }

  throw new Error('The layout could not be reset: another window kept changing it.');
}
