// An element of the plugin's header that holds the focus is going: the focus goes to an action that remains there, or to the detail itself.

export function handFocusOn(leaving: Element, toDetail = false): void {
  const doc = leaving.ownerDocument;
  const pane = leaving.closest<HTMLElement>('[data-pl-part="detail"]');
  queueMicrotask(() => {
    if (pane?.isConnected === true && doc.activeElement === doc.body) {
      const next = toDetail
        ? pane
        : (pane.querySelector<HTMLElement>(
            '[data-pl-part="head-actions"] button:not(:disabled):not([aria-disabled="true"])',
          ) ?? pane);
      next.focus();
    }
  });
}
