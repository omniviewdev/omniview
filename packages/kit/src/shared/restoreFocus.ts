/** Whether a close left focus on the document instead of another control. */
function lostFocus(doc: Document): boolean {
  const { activeElement } = doc;
  return (
    activeElement === null || activeElement === doc.body || activeElement === doc.documentElement
  );
}

/** Restore lost focus to the opener; do not override focus that moved elsewhere. */
export function restoreFocus(doc: Document, opener: HTMLElement | null, onLost?: () => void): void {
  if (!lostFocus(doc)) {
    return;
  }

  if (opener?.isConnected === true) {
    opener.focus({ preventScroll: true });
  }

  if (onLost !== undefined && lostFocus(doc)) {
    onLost();
  }
}
